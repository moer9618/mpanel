package api

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (s *Server) nginxConfPath() string {
	matches, _ := filepath.Glob(filepath.Join(s.sdk.Root(), "html", "*", "conf", "nginx.conf"))
	if len(matches) > 0 {
		return matches[0]
	}
	return "/etc/nginx/nginx.conf"
}

func (s *Server) handleNginxConfGet(w http.ResponseWriter, r *http.Request) {
	p := s.nginxConfPath()
	b, err := os.ReadFile(p)
	if err != nil {
		writeErr(w, http.StatusNotFound, "nginx.conf not found: "+p)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": p, "content": string(b)})
}

func (s *Server) handleNginxConfPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	p := s.nginxConfPath()
	old, err := os.ReadFile(p)
	if err != nil {
		writeErr(w, http.StatusNotFound, "nginx.conf not found: "+p)
		return
	}
	_ = os.WriteFile(p+".bak", old, 0644)
	if err := os.WriteFile(p, []byte(req.Content), 0644); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 校验配置，失败回滚
	if out, err := exec.Command("nginx", "-t", "-c", p).CombinedOutput(); err != nil {
		_ = os.WriteFile(p, old, 0644)
		writeErr(w, http.StatusBadRequest, "nginx 配置校验失败，已回滚: "+strings.TrimSpace(string(out)))
		return
	}
	_ = exec.Command("nginx", "-s", "reload").Run()
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "path": p})
}

// globalNginx 返回面板托管的全局 nginx（80/443 反代入口）定位信息：
// SDK 版优先（sdks/html/*/sbin/nginx + 同目录 conf），回退系统 nginx。
func (s *Server) globalNginx() (bin, root, conf, pidFile string, ok bool) {
	conf = s.nginxConfPath()
	bin = s.nginxBin(conf)
	if bin == "" {
		return "", "", "", "", false
	}
	root = filepath.Dir(filepath.Dir(conf))
	pidFile = filepath.Join(root, "logs", "nginx.pid")
	return bin, root, conf, pidFile, true
}

func nginxPIDAlive(pidFile string) (int, bool) {
	b, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, false
	}
	pid, err := parsePID(b)
	if err != nil {
		return 0, false
	}
	if exec.Command("kill", "-0", strconv.Itoa(pid)).Run() != nil {
		return 0, false
	}
	return pid, true
}

// handleNginxServiceGet 返回全局 nginx 运行状态（SDK 商店卡片的服务控制用）。
func (s *Server) handleNginxServiceGet(w http.ResponseWriter, r *http.Request) {
	bin, root, conf, pidFile, ok := s.globalNginx()
	if !ok {
		writeErr(w, http.StatusNotFound, "nginx 不可用")
		return
	}
	pid, running := nginxPIDAlive(pidFile)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"running": running, "pid": pid, "bin": bin, "root": root, "conf": conf,
	})
}

// handleNginxServiceAction 控制全局 nginx：start/stop/restart/reload。
// 与 ensureNginxRunning/reloadNginx 同一套 pid+HUP 机制。
func (s *Server) handleNginxServiceAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	bin, root, conf, pidFile, ok := s.globalNginx()
	if !ok {
		writeErr(w, http.StatusNotFound, "nginx 不可用")
		return
	}
	switch req.Action {
	case "start":
		s.ensureNginxRunning(conf)
	case "reload":
		s.reloadNginx(bin, root, conf)
	case "stop":
		if pid, alive := nginxPIDAlive(pidFile); alive {
			// QUIT 优雅退出：处理完现有请求再退
			_ = exec.Command("kill", "-QUIT", strconv.Itoa(pid)).Run()
		}
	case "restart":
		if pid, alive := nginxPIDAlive(pidFile); alive {
			_ = exec.Command("kill", "-QUIT", strconv.Itoa(pid)).Run()
			// 等 master 退出（最长 5s），避免新旧进程并存抢端口
			for i := 0; i < 50; i++ {
				if exec.Command("kill", "-0", strconv.Itoa(pid)).Run() != nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		s.ensureNginxRunning(conf)
	default:
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("未知操作 %q", req.Action))
		return
	}
	pid, running := nginxPIDAlive(pidFile)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status": "ok", "running": running, "pid": pid,
	})
}

func (s *Server) handleProjNginxConfGet(w http.ResponseWriter, r *http.Request) {
	path, content, err := s.proj.ReadNginxConf(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path, "content": content})
}

func (s *Server) handleProjNginxConfPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.proj.WriteNginxConf(r.PathValue("id"), req.Content); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleProjSSL 为网站域名申请 SSL 证书（acme.sh webroot 验证）并写入站点 nginx 配置
