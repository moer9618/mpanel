package api

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
