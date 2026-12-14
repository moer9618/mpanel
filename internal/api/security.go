package api

import (
	"net/http"
	"strconv"
	"strings"

	"panel/internal/sec"
)

func fwRuleKey(kind, target, proto, action string) string {
	return strings.ToLower(kind) + "|" + strings.ToLower(target) + "|" +
		strings.ToLower(proto) + "|" + strings.ToLower(action)
}

func (s *Server) handleFWGet(w http.ResponseWriter, r *http.Request) {
	st, err := sec.Firewall()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	times := s.store.FWRuleTimes()
	for i := range st.Rules {
		r := &st.Rules[i]
		if t, ok := times[fwRuleKey(r.Kind, r.Target, r.Proto, r.Action)]; ok {
			r.CreatedAt, r.UpdatedAt = t[0], t[1]
		}
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleFWAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string            `json:"action"`
		Params map[string]string `json:"params"`
	}
	if err := readJSON(r, &req); err != nil || req.Action == "" {
		writeErr(w, http.StatusBadRequest, "missing action")
		return
	}
	if req.Params == nil {
		req.Params = map[string]string{}
	}
	if err := sec.FWAction(req.Action, req.Params); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// 规则类操作（allow/deny/reject/limit）记录添加/更新时间
	if req.Params["kind"] != "" {
		target := req.Params["port"]
		if target == "" {
			target = req.Params["value"]
		}
		s.store.TouchFWRule(fwRuleKey(req.Params["kind"], target, req.Params["proto"], req.Action))
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleFWPorts(w http.ResponseWriter, r *http.Request) {
	ports, err := sec.ListenPorts()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"ports": ports})
}

func (s *Server) handleSSHLogins(w http.ResponseWriter, r *http.Request) {
	recs, err := sec.SSHLoginRecords(100)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"records": recs})
}

func (s *Server) handleSSHGet(w http.ResponseWriter, r *http.Request) {
	info, err := sec.SSHStatus()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// include whether the configured port accepts connections
	port := 22
	if p, err := strconv.Atoi(info.Config["Port"]); err == nil && p > 0 {
		port = p
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"installed": info.Installed, "active": info.Active,
		"config_path": info.ConfigPath, "config": info.Config,
		"supported": info.Supported, "port": port,
		"port_open": sec.SSHCheckPort(port),
	})
}

func (s *Server) handleSSHPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Config map[string]string `json:"config"`
	}
	if err := readJSON(r, &req); err != nil || len(req.Config) == 0 {
		writeErr(w, http.StatusBadRequest, "missing config")
		return
	}
	// whitelist editable keys
	allowed := map[string]bool{
		"Port": true, "PasswordAuthentication": true, "PermitRootLogin": true,
		"PubkeyAuthentication": true, "PermitEmptyPasswords": true,
		"MaxAuthTries": true, "X11Forwarding": true, "AllowUsers": true,
		"AllowGroups": true, "ClientAliveInterval": true,
		"ClientAliveCountMax": true, "LoginGraceTime": true, "MaxStartups": true,
		"ListenAddress": true,
	}
	updates := map[string]string{}
	for k, v := range req.Config {
		if allowed[k] {
			updates[k] = v
		}
	}
	if len(updates) == 0 {
		writeErr(w, http.StatusBadRequest, "无有效配置项")
		return
	}
	if err := sec.SSHSetConfig(updates); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	portChanged := updates["Port"] != ""
	if err := sec.SSHReload(portChanged); err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"status": "saved", "warning": "配置已保存但重载失败: " + err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleSSHService(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil || req.Action == "" {
		writeErr(w, http.StatusBadRequest, "missing action")
		return
	}
	if err := sec.SSHService(req.Action); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleF2BGet(w http.ResponseWriter, r *http.Request) {
	st, err := sec.Fail2BanStatus()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleF2BAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := sec.Fail2BanAction(req.Action); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleF2BUnban(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Jail string `json:"jail"`
		IP   string `json:"ip"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := sec.Fail2BanUnban(req.Jail, req.IP); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleF2BCfgGet(w http.ResponseWriter, r *http.Request) {
	cfg, err := sec.Fail2BanGetConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"config": cfg})
}

func (s *Server) handleF2BCfgPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Config string `json:"config"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := sec.Fail2BanSaveConfig(req.Config); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleF2BJail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := sec.Fail2BanSetJail(req.Name, req.Enabled); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleTZGet(w http.ResponseWriter, r *http.Request) {
	tz, err := sec.Timezone()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"timezone": tz})
}

func (s *Server) handleTZSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Timezone string `json:"timezone"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := sec.SetTimezone(req.Timezone); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// nginxConfPath 定位全局 nginx 配置：优先 SDK 版（软件商店安装），回退系统 /etc/nginx
