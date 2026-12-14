package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"panel/internal/sec"
	"panel/internal/store"
)

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	typ := r.URL.Query().Get("type")
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, _ := strconv.Atoi(r.URL.Query().Get("size"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 20
	}
	var items []logItem
	var err error
	switch typ {
	case "ssh":
		items, err = s.collectSSHLogs(q)
	case "db":
		items, err = s.collectAuditLogs(q, "/dbs")
	default:
		typ = "op"
		items, err = s.collectAuditLogs(q, "")
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var stats map[string]int
	if typ == "op" {
		stats = s.auditStats()
	}
	total := len(items)
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"items": items[start:end], "total": total, "page": page, "size": size, "type": typ, "stats": stats,
	})
}

func (s *Server) collectSSHLogs(q string) ([]logItem, error) {
	recs, err := sec.SSHLoginRecords(0)
	if err != nil {
		return nil, err
	}
	out := []logItem{}
	for _, rc := range recs {
		users := strings.Join(rc.Users, ", ")
		if users == "" {
			users = "-"
		}
		loc := rc.Location
		if loc == "" {
			loc = "-"
		}
		sub := fmt.Sprintf("失败 %d · 成功 %d · 用户 %s · %s", rc.Failed, rc.Accepted, users, loc)
		if q != "" && !strings.Contains(strings.ToLower(rc.IP+" "+users+" "+loc), q) {
			continue
		}
		locDisp := rc.Location
		if locDisp == "" {
			locDisp = sec.IPLocation(rc.IP)
		}
		out = append(out, logItem{Time: rc.LastSeen, Level: "warn", Operator: users, IP: strings.ReplaceAll(locDisp, " ", "-"), Kind: "SSH 登录", Message: rc.IP, Detail: sub})
	}
	return out, nil
}

func (s *Server) audit(r *http.Request, action, detail string) {
	if s.store == nil {
		return
	}
	user, _ := r.Context().Value(ctxUser).(string)
	if user == "" {
		user = "-"
	}
	detail = truncateRunes(detail, 500)
	_ = s.store.AddAudit(store.Audit{Time: time.Now().Unix(), User: user, Action: action, Detail: detail, IP: clientIP(r)})
}

func (s *Server) collectAuditLogs(q, filter string) ([]logItem, error) {
	if s.store == nil {
		return []logItem{}, nil
	}
	recs, err := s.store.AuditList(5000)
	if err != nil {
		return nil, err
	}
	out := []logItem{}
	for _, a := range recs {
		if filter != "" && !strings.Contains(strings.ToLower(a.Action), strings.ToLower(filter)) {
			continue
		}
		sub := fmt.Sprintf("用户 %s · %s", a.User, a.IP)
		msg := a.Detail
		if msg == "" {
			msg = a.Action
		}
		if q != "" && !strings.Contains(strings.ToLower(a.Action+" "+a.Detail+" "+a.User), q) {
			continue
		}
		det := describeAudit(a)
		out = append(out, logItem{
			Time:     time.Unix(a.Time, 0).Format("2006-01-02 15:04:05"),
			Level:    auditLevel(a),
			Operator: a.User, IP: strings.ReplaceAll(sec.IPLocation(a.IP), " ", "-"), Kind: a.Action, Message: msg, Detail: det, Sub: sub,
		})
	}
	return out, nil
}

func describeAudit(a store.Audit) string {
	parts := strings.SplitN(a.Action, " ", 2)
	method, path := "", a.Action
	if len(parts) == 2 {
		method, path = parts[0], parts[1]
	}
	body := strings.TrimSpace(a.Detail)
	var m map[string]interface{}
	if body != "" {
		_ = json.Unmarshal([]byte(body), &m)
	}
	q := map[string]string{}
	if m == nil && strings.Contains(body, "=") {
		if vals, err := url.ParseQuery(body); err == nil {
			for k := range vals {
				q[k] = vals.Get(k)
			}
		}
	}
	param := func(k string) string {
		if m != nil {
			if v, ok := m[k]; ok {
				return strings.TrimSpace(fmt.Sprint(v))
			}
		}
		return q[k]
	}
	switch {
	case a.Action == "login":
		return "登录面板"
	case a.Action == "login fail":
		return "登录面板失败"
	case strings.HasPrefix(a.Action, "cron"):
		name := strings.TrimSpace(strings.SplitN(a.Detail, "|", 2)[0])
		if name == "" {
			name = "任务"
		}
		return "定时任务执行 " + name
	case strings.HasPrefix(a.Action, "terminal"):
		return "打开 Web 终端"
	case strings.HasSuffix(path, "/sdk/download"):
		return "下载 SDK " + param("type") + "/" + param("version")
	case strings.HasSuffix(path, "/sdk/delete"):
		return "删除 SDK " + param("type") + "/" + param("version")
	case strings.HasSuffix(path, "/sdk/default"):
		return "设置默认 SDK"
	case strings.HasSuffix(path, "/auth/password"):
		return "修改密码"
	case strings.HasSuffix(path, "/auth/username"):
		return "修改用户名"
	case path == "/api/config":
		if m != nil {
			if v, ok := m["captcha"]; ok {
				if b, _ := v.(bool); !b {
					return "关闭登录验证码"
				}
				return "开启登录验证码"
			}
			var keys []string
			for _, k := range []string{"sec_path", "site_dir", "backup_dir", "compose_dir", "listen", "lang"} {
				if _, ok := m[k]; ok {
					keys = append(keys, k)
				}
			}
			if len(keys) > 0 {
				return "更新面板配置（" + strings.Join(keys, "、") + "）"
			}
		}
		return "更新面板配置"
	case strings.HasSuffix(path, "/files/delete"):
		return "删除 " + param("path")
	case strings.HasSuffix(path, "/files/share"):
		return "创建分享 " + param("path")
	case strings.HasSuffix(path, "/files/compress"):
		return "压缩 " + param("path")
	case strings.HasSuffix(path, "/files/extract"):
		return "解压 " + param("path")
	case strings.Contains(path, "/files/recycle/restore"):
		return "恢复回收站 " + param("path")
	case strings.Contains(path, "/files/recycle/delete"):
		return "彻底删除 " + param("path")
	case strings.Contains(path, "/files/recycle/empty"):
		return "清空回收站"
	case method == "POST" && strings.HasSuffix(path, "/projects"):
		return "新建项目 " + param("name")
	case method == "DELETE" && strings.Contains(path, "/projects/"):
		return "删除项目"
	case path == "/api/exec":
		return "执行命令 " + param("command")
	case strings.HasSuffix(path, "/files/write"):
		return "写入文件 " + param("path")
	case strings.HasSuffix(path, "/files/mkdir"):
		return "新建目录 " + param("path")
	case strings.HasSuffix(path, "/files/rename"):
		return "重命名 " + param("path")
	case strings.HasSuffix(path, "/files/copy"):
		return "复制 " + param("from") + " 到 " + param("dir")
	case strings.HasSuffix(path, "/files/chmod"):
		return "修改权限 " + param("path")
	case strings.HasSuffix(path, "/files/upload"):
		return "上传文件"
	case method == "PUT" && strings.Contains(path, "/projects/"):
		return "修改项目"
	case strings.Contains(path, "/projects/") && strings.HasSuffix(path, "/action"):
		return "项目操作 " + param("action")
	case strings.HasSuffix(path, "/backup"):
		return "备份项目"
	case strings.Contains(path, "/backup/"):
		if method == "DELETE" {
			return "删除备份"
		}
		return "下载备份"
	case strings.HasSuffix(path, "/ssl"):
		return "申请 SSL 证书"
	case strings.HasSuffix(path, "/proxy"):
		return "配置反向代理"
	case strings.HasSuffix(path, "/nginx-conf"):
		return "修改 Nginx 配置"
	case strings.Contains(path, "/projects/") && strings.Contains(path, "/waf"):
		return "修改项目 WAF"
	case strings.HasSuffix(path, "/api/cron"):
		if method == "POST" {
			return "新建定时任务"
		}
		if method == "PUT" {
			return "修改定时任务"
		}
		if method == "DELETE" {
			return "删除定时任务"
		}
		return "定时任务"
	case strings.HasSuffix(path, "/run"):
		return "手动运行定时任务"
	case strings.HasSuffix(path, "/dbs/creds"):
		return "修改数据库凭据"
	case strings.Contains(path, "/dbs/mysql/query"):
		return "执行 SQL"
	case strings.Contains(path, "/dbs/mysql/export"):
		return "导出数据库"
	case strings.Contains(path, "/dbs/mysql/import"):
		return "导入数据库"
	case strings.Contains(path, "/dbs/redis"):
		return "Redis 操作"
	case strings.Contains(path, "/dbs/") && strings.HasSuffix(path, "/service"):
		return "数据库服务操作"
	case strings.HasSuffix(path, "/sec/firewall"):
		return "防火墙操作"
	case path == "/api/sec/ssh" || strings.HasPrefix(path, "/api/sec/ssh"):
		if strings.HasSuffix(path, "/service") {
			return "SSH 服务操作"
		}
		if method == "PUT" {
			return "修改 SSH 配置"
		}
		return "SSH 操作"
	case strings.Contains(path, "/sec/fail2ban"):
		return "Fail2ban 操作"
	case strings.Contains(path, "/sec/"):
		return "安全设置"
	case strings.HasSuffix(path, "/docker/images/pull"):
		return "拉取镜像 " + param("image")
	case strings.HasSuffix(path, "/docker/mirror"):
		if method == "POST" {
			return "修改镜像加速"
		}
		return "查看镜像加速"
	case strings.HasSuffix(path, "/docker/compose/action"):
		return "Compose 操作 " + param("action")
	case strings.HasSuffix(path, "/docker/compose/file"):
		if method == "PUT" {
			return "修改 Compose 文件"
		}
		return "查看 Compose 文件"
	case strings.Contains(path, "/docker/") && strings.HasSuffix(path, "/action"):
		return "容器操作 " + param("action")
	case method == "DELETE" && strings.Contains(path, "/docker/"):
		return "删除 Docker 资源"
	case strings.Contains(path, "/docker/"):
		return "Docker 操作"
	case strings.Contains(path, "/waf"):
		return "WAF 操作"
	case strings.Contains(path, "/dbs/"):
		return "数据库操作"
	default:
		p := strings.ReplaceAll(strings.TrimPrefix(path, "/api/"), "/", " ")
		if p == "" {
			p = path
		}
		if v := param("path"); v != "" {
			return method + " " + p + " " + v
		}
		return method + " " + p
	}
}

func auditLevel(a store.Audit) string {
	act := strings.ToLower(a.Action)
	if strings.Contains(act, "login fail") {
		return "warn"
	}
	for _, k := range []string{"delete", "remove", "empty", "revoke", "drop", "/stop", "disable", "kill"} {
		if strings.Contains(act, k) {
			return "danger"
		}
	}
	for _, k := range []string{"login", "/sec", "config", "password", "username", "firewall", "ssh"} {
		if strings.Contains(act, k) {
			return "warn"
		}
	}
	return "info"
}

func (s *Server) auditStats() map[string]int {
	st := map[string]int{"total": 0, "login": 0, "files": 0, "dbs": 0, "docker": 0, "projects": 0, "waf": 0, "services": 0, "sec": 0, "cron": 0, "softwares": 0, "settings": 0, "other": 0}
	if s.store == nil {
		return st
	}
	recs, err := s.store.AuditList(5000)
	if err != nil {
		return st
	}
	for _, a := range recs {
		st["total"]++
		act := strings.ToLower(a.Action)
		switch {
		case act == "login" || act == "login fail":
			st["login"]++
		case strings.Contains(act, "/files"):
			st["files"]++
		case strings.Contains(act, "/docker"):
			st["docker"]++
		case strings.Contains(act, "/dbs"):
			st["dbs"]++
		case strings.Contains(act, "/waf"):
			st["waf"]++
		case strings.Contains(act, "/projects"):
			st["projects"]++
		case strings.Contains(act, "/services"):
			st["services"]++
		case strings.Contains(act, "/sec"):
			st["sec"]++
		case strings.Contains(act, "/cron"):
			st["cron"]++
		case strings.Contains(act, "/softwares"):
			st["softwares"]++
		case strings.Contains(act, "/config") || strings.Contains(act, "/settings"):
			st["settings"]++
		default:
			st["other"]++
		}
	}
	return st
}
