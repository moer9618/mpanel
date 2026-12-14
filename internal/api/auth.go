package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"panel/internal/auth"
)

// loginFailRec 是 loginFails 的持久化结构（settings 表 JSON）
type loginFailRec struct {
	Fails  int   `json:"f"`
	Locked int64 `json:"l"` // lockedUntil unix 秒
}

// loadLoginFails 首次登录尝试时从 DB 恢复限流状态（重启不丢）。
// 调用方须持有 s.loginMu。
func (s *Server) loadLoginFails() {
	if s.loginLoaded {
		return
	}
	s.loginLoaded = true
	if s.store == nil {
		return
	}
	v, ok, err := s.store.GetSettingOK("loginfails")
	if err != nil || !ok || v == "" {
		return
	}
	var m map[string]loginFailRec
	if json.Unmarshal([]byte(v), &m) != nil {
		return
	}
	now := time.Now()
	for ip, r := range m {
		// 顺手清理已过期且无失败计数的残留条目，防止 loginfails JSON 膨胀
		if r.Fails == 0 && now.After(time.Unix(r.Locked, 0)) {
			continue
		}
		s.loginFails[ip] = &loginAttempt{fails: r.Fails, lockedUntil: time.Unix(r.Locked, 0)}
	}
}

// persistLoginFails 把限流状态写回 DB。调用方须持有 s.loginMu。
func (s *Server) persistLoginFails() {
	if s.store == nil {
		return
	}
	m := make(map[string]loginFailRec, len(s.loginFails))
	for ip, a := range s.loginFails {
		m[ip] = loginFailRec{Fails: a.fails, Locked: a.lockedUntil.Unix()}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	_ = s.store.SetSetting("loginfails", string(b))
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)

	s.loginMu.Lock()
	s.loadLoginFails()
	att := s.loginFails[ip]
	if att == nil {
		att = &loginAttempt{}
		s.loginFails[ip] = att
	}
	// bound the map: purge stale entries when it grows large
	if len(s.loginFails) > 4096 {
		now := time.Now()
		for k, v := range s.loginFails {
			if now.After(v.lockedUntil) && v.fails == 0 {
				delete(s.loginFails, k)
			}
		}
		s.persistLoginFails()
	}
	if time.Now().Before(att.lockedUntil) {
		s.loginMu.Unlock()
		writeErr(w, http.StatusTooManyRequests, s.l10n("失败次数过多，请稍后再试", "too many failed attempts, try again later"))
		return
	}
	s.loginMu.Unlock()

	var req struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		CaptchaID   string `json:"captcha_id"`
		CaptchaCode string `json:"captcha_code"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, s.l10n("请求格式错误", "invalid request body"))
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		writeErr(w, http.StatusBadRequest, s.l10n("用户名和密码必填", "username and password required"))
		return
	}

	// captcha gate (one-time upstream verify; failure does not count as login fail)
	if s.cfg.Captcha {
		if req.CaptchaID == "" || req.CaptchaCode == "" || !verifyCaptcha(req.CaptchaID, req.CaptchaCode) {
			writeErr(w, http.StatusBadRequest, "验证码错误或已过期")
			return
		}
	}

	if !s.auth.Verify(req.Username, req.Password) {
		ru := r.WithContext(context.WithValue(r.Context(), ctxUser, req.Username))
		s.audit(ru, "login fail", req.Username)
		s.loginMu.Lock()
		att.fails++
		if att.fails >= maxLoginFails {
			att.lockedUntil = time.Now().Add(loginLockDur)
			att.fails = 0
		}
		s.persistLoginFails()
		s.loginMu.Unlock()
		writeErr(w, http.StatusUnauthorized, s.l10n("用户名或密码错误", "invalid username or password"))
		return
	}

	s.loginMu.Lock()
	delete(s.loginFails, ip)
	s.persistLoginFails()
	s.loginMu.Unlock()

	// 幂等登录：同 user+IP 在窗口期内重复登录（网络重试/双击提交）
	// 复用已签发的 token，而不是 IssueToken 踢掉上一个会话。
	rlKey := req.Username + "|" + ip
	s.recentMu.Lock()
	if rl, ok := s.recentLogins[rlKey]; ok && time.Since(rl.at) < loginIdemWindow && time.Now().Before(rl.exp) {
		tok, exp := rl.token, rl.exp
		s.recentMu.Unlock()
		s.writeLoginOK(w, r, req.Username, tok, exp)
		return
	}
	s.recentMu.Unlock()

	token, exp, err := s.auth.IssueToken(req.Username)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, s.l10n("令牌签发失败", "failed to issue token"))
		return
	}
	s.recentMu.Lock()
	// 顺手清理过期条目，map 不会无限膨胀
	if len(s.recentLogins) > 4096 {
		now := time.Now()
		for k, v := range s.recentLogins {
			if now.Sub(v.at) > loginIdemWindow {
				delete(s.recentLogins, k)
			}
		}
	}
	s.recentLogins[rlKey] = recentLogin{token: token, exp: exp, at: time.Now()}
	s.recentMu.Unlock()
	s.writeLoginOK(w, r, req.Username, token, exp)
}

// writeLoginOK 完成登录成功的收尾：审计、下发 HttpOnly cookie、返回 token。
func (s *Server) writeLoginOK(w http.ResponseWriter, r *http.Request, username, token string, exp time.Time) {
	ru := r.WithContext(context.WithValue(r.Context(), ctxUser, username))
	s.audit(ru, "login", username)
	// HttpOnly cookie 供 entrance 中间件识别已登录浏览器：
	// 登录成功后前端会用 history.replaceState 隐藏 /{sec_path}/ 前缀，
	// 之后刷新页面仍能通过 cookie 校验访问静态资源。
	http.SetCookie(w, &http.Cookie{
		Name:     "panel_auth",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Expires:  exp,
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"token":      token,
		"expires_at": exp,
		"username":   username,
	})
}

// handleLogout expires the panel_auth cookie so the security-entrance
// middleware stops honoring this browser after sign-out.

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	// Revoke the server-side session so the Bearer token (and any other
	// token minted for this login) stops validating immediately.
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		if user, err := s.auth.Validate(strings.TrimPrefix(h, "Bearer ")); err == nil && user != "" {
			s.auth.InvalidateSession(user)
			ru := r.WithContext(context.WithValue(r.Context(), ctxUser, user))
			s.audit(ru, "logout", user)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "panel_auth",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value(ctxUser).(string)
	writeJSON(w, http.StatusOK, map[string]string{"username": user})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value(ctxUser).(string)
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len([]rune(req.NewPassword)) < 5 {
		writeErr(w, http.StatusBadRequest, "new password must be at least 5 characters")
		return
	}
	if !s.auth.Verify(user, req.OldPassword) {
		writeErr(w, http.StatusUnauthorized, "current password is incorrect")
		return
	}
	if err := s.auth.SetPassword(user, req.NewPassword); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to update password")
		return
	}
	// Password changed: revoke the session so any token minted before the
	// change (including a stolen one) stops working; the user logs in again.
	s.auth.InvalidateSession(user)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleChangeUsername(w http.ResponseWriter, r *http.Request) {
	user, _ := r.Context().Value(ctxUser).(string)
	var req struct {
		NewUsername string `json:"new_username"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.NewUsername)
	valid := len([]rune(name)) >= 5 && len([]rune(name)) <= 32
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '_' || c == '.' || c == '-') {
			valid = false
			break
		}
	}
	if !valid {
		writeErr(w, http.StatusBadRequest, "用户名需为 5-32 位字母/数字/._-")
		return
	}
	if name == user {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "username": name})
		return
	}
	if s.store == nil {
		writeErr(w, http.StatusInternalServerError, "store unavailable")
		return
	}
	if err := s.store.RenameUser(user, name); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// The account was renamed: kill the session bound to the old username so
	// the caller must log in again under the new name.
	s.auth.InvalidateSession(user)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "username": name})
}

// auditSecretKeys are request-body/query fields whose values must never be
// persisted verbatim into the audit log: passwords, DB credentials, tokens
// and the security entrance path (recording it would leak the secret URL).
var auditSecretKeys = map[string]bool{
	"password": true, "new_password": true, "old_password": true,
	"pass": true, "passwd": true, "pwd": true,
	"token": true, "secret": true, "jwt_secret": true, "sec_path": true,
}

// auditBulkKeys name document-sized payloads — file contents and certificate
// material. They are not useful audit evidence, and storing them verbatim
// would copy arbitrary (often credential-bearing) server files into the DB.
// "key" is the TLS private key field of PUT /api/projects/{id}/ssl-files; a
// short EC key would otherwise slip past the length guard below.
var auditBulkKeys = map[string]bool{
	"content": true, "cert": true, "fullchain": true, "chain": true,
	"key": true, "private_key": true, "privkey": true, "priv_key": true,
}

// auditMaxStr elides any remaining string value longer than this.
const auditMaxStr = 1024

// sanitizeAuditBody reduces a captured request body to an audit-safe summary.
// JSON keeps its structure with sensitive values masked; anything that is not
// JSON (uploads, raw text) is reduced to a content-type/size descriptor so no
// payload bytes reach the database.

// truncateRunes 按字符数截断，避免按字节截断把多字节字符切成乱码

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func sanitizeAuditBody(ct string, b []byte) string {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return ""
	}
	if !strings.Contains(strings.ToLower(ct), "json") {
		return fmt.Sprintf("<%s %d bytes>", auditContentTypeLabel(ct), len(b))
	}
	var v interface{}
	if err := json.Unmarshal(b, &v); err != nil {
		return fmt.Sprintf("<unparsed json %d bytes>", len(b))
	}
	elideAudit(v)
	out, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(out)
}

// elideAudit masks sensitive and oversized string values in a decoded JSON
// document, in place.

func elideAudit(v interface{}) {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, val := range t {
			lk := strings.ToLower(k)
			if auditSecretKeys[lk] {
				t[k] = "***"
				continue
			}
			if s, ok := val.(string); ok && (auditBulkKeys[lk] || len(s) > auditMaxStr) {
				t[k] = fmt.Sprintf("<%d chars>", len(s))
				continue
			}
			elideAudit(val)
		}
	case []interface{}:
		for i, it := range t {
			if s, ok := it.(string); ok && len(s) > auditMaxStr {
				t[i] = fmt.Sprintf("<%d chars>", len(s))
				continue
			}
			elideAudit(it)
		}
	}
}

// auditQuery summarizes a query string with sensitive parameters masked.

func auditQuery(q string) string {
	if q == "" {
		return ""
	}
	vals, err := url.ParseQuery(q)
	if err != nil {
		return fmt.Sprintf("<unparsed query %d bytes>", len(q))
	}
	for k := range vals {
		if auditSecretKeys[strings.ToLower(k)] {
			vals[k] = []string{"***"}
		}
	}
	return vals.Encode()
}

// auditContentTypeLabel keeps only the media type, dropping parameters that
// may themselves carry data.

func auditContentTypeLabel(ct string) string {
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	if ct = strings.TrimSpace(ct); ct == "" {
		return "body"
	}
	return ct
}

// authMW validates the Bearer JWT and stores the username in context.

func (s *Server) authMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, "Bearer ") {
			writeErr(w, http.StatusUnauthorized, "missing token")
			return
		}
		user, err := s.auth.Validate(strings.TrimPrefix(h, "Bearer "))
		if err != nil {
			if err == auth.ErrSessionReplaced {
				writeJSON(w, http.StatusUnauthorized, map[string]string{
					"error": "您的会话已失效：账号可能已在其他设备登录",
					"code":  "session_replaced",
				})
				return
			}
			writeErr(w, http.StatusUnauthorized, "invalid or expired token")
			return
		}
		detail := auditQuery(r.URL.RawQuery)
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Body != nil {
			if b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10)); err == nil {
				r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(b), r.Body))
				if d := sanitizeAuditBody(r.Header.Get("Content-Type"), b); d != "" {
					detail = d
				}
			}
		}
		ctx := context.WithValue(r.Context(), ctxUser, user)
		rr := r.WithContext(ctx)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			defer func() { s.audit(rr, r.Method+" "+r.URL.Path, detail) }()
		}
		next.ServeHTTP(w, rr)
	})
}

// ---------- system ----------

// handleLang returns the effective UI language (public, pre-login).
