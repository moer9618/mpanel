package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"panel/internal/config"
	"panel/internal/files"
)

func (s *Server) wwwPath(sub string) string {
	if s.fm.Root == "/" {
		return "/www/" + sub
	}
	return filepath.Join(s.fm.Root, sub)
}

func siteFolderName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "/", "-")
	s = strings.ReplaceAll(s, "\\", "-")
	s = strings.Join(strings.Fields(s), "-")
	s = strings.Trim(s, ".-")
	return s
}

// validProxyDomain 反代绑定地址：域名、IP，或 host:port（端口 1-65535）

func validProxyDomain(s string) bool {
	host := s
	if i := strings.LastIndex(s, ":"); i > 0 {
		pn, err := strconv.Atoi(s[i+1:])
		if err != nil || pn < 1 || pn > 65535 || strings.Contains(s[:i], ":") {
			return false
		}
		host = s[:i]
	}
	return validDomainName(host)
}

func validDomainName(s string) bool {
	if s == "" {
		return false
	}
	// 前导 "-" 会被下游 CLI（acme.sh 等）当作选项解析，一并拒绝
	if s[0] == '-' {
		return false
	}
	for _, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '*'
		if !ok {
			return false
		}
	}
	return true
}

func (s *Server) siteDir() string {
	if s.cfg.SiteDir != "" {
		return s.cfg.SiteDir
	}
	return s.wwwPath("wwwroot")
}

func (s *Server) backupDir() string {
	if s.cfg.BackupDir != "" {
		return s.cfg.BackupDir
	}
	return s.wwwPath("wwwbackup")
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func (s *Server) setCfgSetting(key, val string) {
	if s.store != nil {
		_ = s.store.SetSetting(key, val)
	}
}

// loadDBSettings overlays DB-backed settings onto cfg. Missing keys are
// migrated from config.json into the DB so the database becomes authoritative.

func (s *Server) loadDBSettings() {
	if s.store == nil {
		return
	}
	get := func(key string) (string, bool) {
		v, ok, err := s.store.GetSettingOK(key)
		if err != nil {
			return "", false
		}
		return v, ok
	}
	set := func(key, val string) { _ = s.store.SetSetting(key, val) }
	str := func(key string, dst *string) {
		if v, ok := get(key); ok {
			*dst = v
		} else {
			set(key, *dst)
		}
	}
	str("cfg.sec_path", &s.cfg.SecPath)
	if v, ok := get("cfg.sec_err_code"); ok {
		if n, err := strconv.Atoi(v); err == nil {
			s.cfg.SecErrCode = n
		}
	} else {
		set("cfg.sec_err_code", strconv.Itoa(s.secErrCode()))
	}
	str("cfg.lang", &s.cfg.Lang)
	str("cfg.site_dir", &s.cfg.SiteDir)
	str("cfg.backup_dir", &s.cfg.BackupDir)
	str("cfg.compose_dir", &s.cfg.ComposeDir)
	str("cfg.update_url", &s.cfg.UpdateURL)
	if v, ok := get("cfg.captcha"); ok {
		s.cfg.Captcha = v == "true" || v == "1"
	} else {
		set("cfg.captcha", boolStr(s.cfg.Captcha))
	}
	if v, ok := get("cfg.db_creds"); ok {
		var m map[string]config.DBCred
		if json.Unmarshal([]byte(v), &m) == nil {
			s.cfg.DBCreds = m
		}
	} else if s.cfg.DBCreds != nil {
		if b, err := json.Marshal(s.cfg.DBCreds); err == nil {
			set("cfg.db_creds", string(b))
		}
	}
}

// saveFileConfig persists only bootstrap/structural fields to config.json;
// runtime settings live in the DB.

func (s *Server) saveFileConfig() error {
	fc := *s.cfg
	fc.SecPath = ""
	fc.SecErrCode = 0
	fc.Lang = ""
	fc.Captcha = false
	fc.SiteDir = ""
	fc.BackupDir = ""
	fc.ComposeDir = ""
	fc.UpdateURL = ""
	fc.DBCreds = nil
	return fc.Save()
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"listen":       s.cfg.Listen,
		"file_root":    s.fm.Root,
		"mode":         s.cfg.Mode,
		"db_path":      s.cfg.DBPath,
		"sdk_root":     s.cfg.SDKRoot,
		"sec_path":     s.cfg.SecPath,
		"sec_err_code": s.secErrCode(),
		"lang":         s.cfg.Lang,
		"captcha":      s.cfg.Captcha,
		"site_dir":     s.siteDir(),
		"backup_dir":   s.backupDir(),
		"compose_dir":  s.cfg.ComposeDir,
		"update_url":   s.cfg.UpdateURL,
		"version":      s.effectiveVersion(),
		"users":        s.auth.Users(),
	})
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Listen     *string `json:"listen"`
		FileRoot   *string `json:"file_root"`
		SDKRoot    *string `json:"sdk_root"`
		SecPath    *string `json:"sec_path"`
		SecErrCode *int    `json:"sec_err_code"`
		Lang       *string `json:"lang"`
		Captcha    *bool   `json:"captcha"`
		SiteDir    *string `json:"site_dir"`
		BackupDir  *string `json:"backup_dir"`
		ComposeDir *string `json:"compose_dir"`
		UpdateURL  *string `json:"update_url"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Listen != nil && *req.Listen != "" {
		s.cfg.Listen = *req.Listen
	}
	if req.FileRoot != nil && *req.FileRoot != "" {
		s.cfg.FileRoot = *req.FileRoot
		s.fm = files.NewManager(*req.FileRoot)
	}
	if req.SecPath != nil {
		sp := strings.Trim(strings.TrimSpace(*req.SecPath), "/")
		valid := true
		if sp != "" {
			valid = len(sp) >= 4 && len(sp) <= 64
			for _, c := range sp {
				if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
					c == '_' || c == '-') {
					valid = false
					break
				}
			}
		}
		if !valid {
			writeErr(w, http.StatusBadRequest, "安全入口需为 4-64 位字母/数字/_-")
			return
		}
		s.cfg.SecPath = sp
	}
	if req.SecErrCode != nil {
		c := *req.SecErrCode
		if !((c >= 400 && c <= 599) || c == 444) {
			writeErr(w, http.StatusBadRequest, "错误响应码需为 400-599（或 444）")
			return
		}
		s.cfg.SecErrCode = c
	}
	if req.Lang != nil {
		l := strings.TrimSpace(*req.Lang)
		if l != "" && l != "zh" && l != "en" {
			writeErr(w, http.StatusBadRequest, "lang must be zh or en")
			return
		}
		s.cfg.Lang = l
	}
	if req.Captcha != nil {
		s.cfg.Captcha = *req.Captcha
	}
	if req.SiteDir != nil {
		s.cfg.SiteDir = strings.TrimSpace(*req.SiteDir)
		if s.cfg.SiteDir != "" {
			_ = os.MkdirAll(s.cfg.SiteDir, 0755)
		}
	}
	if req.BackupDir != nil {
		s.cfg.BackupDir = strings.TrimSpace(*req.BackupDir)
		if s.cfg.BackupDir != "" {
			_ = os.MkdirAll(s.cfg.BackupDir, 0755)
		}
	}
	if req.ComposeDir != nil {
		s.cfg.ComposeDir = strings.TrimSpace(*req.ComposeDir)
		if s.cfg.ComposeDir != "" {
			_ = os.MkdirAll(s.cfg.ComposeDir, 0755)
		}
	}
	if req.UpdateURL != nil {
		s.cfg.UpdateURL = strings.TrimSpace(*req.UpdateURL)
	}
	if req.SDKRoot != nil {
		s.cfg.SDKRoot = strings.TrimSpace(*req.SDKRoot)
		root := s.cfg.SDKRoot
		if root == "" {
			root = filepath.Join(s.cfg.Dir(), "sdks")
		}
		s.sdk.SetRoot(root)
	}
	if req.SecPath != nil {
		s.setCfgSetting("cfg.sec_path", s.cfg.SecPath)
	}
	if req.SecErrCode != nil {
		s.setCfgSetting("cfg.sec_err_code", strconv.Itoa(s.cfg.SecErrCode))
	}
	if req.Lang != nil {
		s.setCfgSetting("cfg.lang", s.cfg.Lang)
	}
	if req.Captcha != nil {
		s.setCfgSetting("cfg.captcha", boolStr(s.cfg.Captcha))
	}
	if req.SiteDir != nil {
		s.setCfgSetting("cfg.site_dir", s.cfg.SiteDir)
	}
	if req.BackupDir != nil {
		s.setCfgSetting("cfg.backup_dir", s.cfg.BackupDir)
	}
	if req.ComposeDir != nil {
		s.setCfgSetting("cfg.compose_dir", s.cfg.ComposeDir)
	}
	if req.UpdateURL != nil {
		s.setCfgSetting("cfg.update_url", s.cfg.UpdateURL)
	}
	if err := s.saveFileConfig(); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to save config")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":    "ok",
		"listen":    s.cfg.Listen,
		"file_root": s.fm.Root,
		"sdk_root":  s.sdk.Root(),
		"note":      "listen address changes require a restart",
	})
}
