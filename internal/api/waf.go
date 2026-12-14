package api

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"panel/internal/proj"
	"panel/internal/util"
)

func wafActStatus(act string) int {
	switch act {
	case "503":
		return 503
	case "444":
		return 444
	default:
		return 403
	}
}

// aclGeoEntries 将逗号分隔的 IP/网段 ACL 列表转成 nginx geo 条目（"ip 1;" 列表）。
// 仅当全部条目均为合法 IP 或 CIDR 时返回 ok=true；否则调用方应退回 allow/deny 指令。

func aclGeoEntries(list string) (string, bool) {
	var ents []string
	for _, e := range strings.Split(list, ",") {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if net.ParseIP(e) == nil {
			if _, _, err := net.ParseCIDR(e); err != nil {
				return "", false
			}
		}
		ents = append(ents, e+" 1;")
	}
	if len(ents) == 0 {
		return "", false
	}
	return strings.Join(ents, " "), true
}

func normalizeProxyTarget(t string) string {
	t = strings.TrimSpace(t)
	if t == "" || len(t) > 200 || strings.ContainsAny(t, "'\";{}\\ \t\n") {
		return "http://127.0.0.1:1" // 非法目标兜底，避免生成坏配置
	}
	if strings.HasPrefix(t, "unix:") {
		return t
	}
	if !strings.Contains(t, "://") {
		t = "http://" + t
	}
	return t
}

// nginxBin 定位 nginx 可执行文件：SDK 版在 <root>/sbin/nginx，否则用 PATH

func (s *Server) nginxBin(confPath string) string {
	root := filepath.Dir(filepath.Dir(confPath))
	if alt := filepath.Join(root, "sbin", "nginx"); util.FileExists(alt) {
		return alt
	}
	if p, err := exec.LookPath("nginx"); err == nil {
		return p
	}
	return ""
}

// ensureNginxRunning 确保全局 nginx 在运行：pid 存活则跳过，否则后台拉起

func (s *Server) ensureNginxRunning(confPath string) {
	bin := s.nginxBin(confPath)
	if bin == "" {
		return
	}
	root := filepath.Dir(filepath.Dir(confPath))
	_ = os.MkdirAll(filepath.Join(root, "logs"), 0o755)
	pidFile := filepath.Join(root, "logs", "nginx.pid")
	if b, err := os.ReadFile(pidFile); err == nil {
		if pid, perr := parsePID(b); perr == nil &&
			exec.Command("kill", "-0", strconv.Itoa(pid)).Run() == nil {
			return // 已在运行
		}
	}
	// nginx 默认 daemonize，调用即返回
	_ = exec.Command(bin, "-p", root+"/", "-c", confPath).Run()
}

func (s *Server) handleProjWAFGet(w http.ResponseWriter, r *http.Request) {
	for _, p := range s.proj.List() {
		if p["id"] == r.PathValue("id") {
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"block": p["waf_block"], "allow": p["waf_allow"], "custom": p["waf_custom"],
				"region": p["waf_region"], "region_md": p["waf_region_md"], "ban_time": p["waf_bantime"], "action": p["waf_block_act"],
			})
			return
		}
	}
	writeErr(w, http.StatusNotFound, "项目不存在")
}

func (s *Server) handleProjWAFPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Block    string `json:"block"`
		Allow    string `json:"allow"`
		Custom   string `json:"custom"`
		Region   string `json:"region"`
		RegionMd string `json:"region_md"`
		BanTime  int    `json:"ban_time"`
		Action   string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.proj.SetWAF(r.PathValue("id"), req.BanTime, req.Block, req.Allow, req.Custom, req.Region, req.RegionMd, req.Action); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	// 使新 WAF 配置生效：html 项目重启（启动时重写 nginx conf）；
	// 反代项目重写全局 nginx server 块（writeProxyConf 自带校验+reload）
	if p := s.projByID(r.PathValue("id")); p != nil {
		if dom, _ := p["proxy_domain"].(string); dom != "" {
			port, _ := p["port"].(int)
			fs, _ := p["force_ssl"].(bool)
			_ = s.writeProxyConf(r.PathValue("id"), dom, port, "", "", fs)
		} else {
			_ = s.proj.Action(r.PathValue("id"), "restart")
		}
	} else {
		_ = s.proj.Action(r.PathValue("id"), "restart")
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleProjWAFBans 返回该站点封禁 IP 列表（含自动/手动来源、时间、时长、操作者）

func (s *Server) handleProjWAFBans(w http.ResponseWriter, r *http.Request) {
	recs, err := s.proj.BanRecords(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	if recs == nil {
		recs = []proj.BanRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"bans": recs})
}

// handleProjWAFBan 把 IP 立即加入该站点封禁名单

func (s *Server) handleProjWAFBan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IP string `json:"ip"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user, _ := r.Context().Value(ctxUser).(string)
	if err := s.proj.BanIP(r.PathValue("id"), req.IP, user); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleProjWAFUnban 把 IP 从自动封禁名单移除

func (s *Server) handleProjWAFUnban(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IP string `json:"ip"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user, _ := r.Context().Value(ctxUser).(string)
	if err := s.proj.UnbanIP(r.PathValue("id"), req.IP, user); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleProjWAFStats(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	stats, err := s.proj.WAFAccessStats(r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}
