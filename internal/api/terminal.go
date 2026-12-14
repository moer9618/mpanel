package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"panel/internal/remote"
	"panel/internal/store"
)

func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	// Browsers cannot set headers on WebSocket handshakes, so the credential
	// is the panel_auth cookie issued at login (SameSite=Strict, Path=/).
	// The JWT is deliberately not accepted via ?token= anymore: query strings
	// end up in nginx/access logs and browser history.
	var token string
	if c, err := r.Cookie("panel_auth"); err == nil {
		token = c.Value
	}
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "missing token")
		return
	}
	user, err := s.auth.Validate(token)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}
	if s.store != nil {
		_ = s.store.AddAudit(store.Audit{Time: time.Now().Unix(), User: user, Action: "terminal", Detail: "打开 Web 终端", IP: clientIP(r)})
	}
	// inject installed SDK bin dirs into the shell PATH so `node -v` etc work
	var sdkBins []string
	for _, typ := range []string{"node", "python", "go", "java"} {
		for _, ver := range s.sdk.Installed(typ) {
			if b := s.sdk.BinDir(typ + "/" + ver); b != "" {
				sdkBins = append(sdkBins, b)
			}
		}
	}
	var extraEnv []string
	if len(sdkBins) > 0 {
		extraEnv = append(extraEnv, "PATH="+strings.Join(sdkBins, string(os.PathListSeparator))+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	// cwd: 相对文件管理根目录的路径（空=根目录），解析后限制在根内
	cwd := ""
	if raw := strings.Trim(r.URL.Query().Get("cwd"), "/"); raw != "" {
		abs := filepath.Join(s.fm.Root, filepath.Clean(raw))
		if st, err := os.Stat(abs); err == nil && st.IsDir() {
			cwd = abs
		}
	}
	// Re-validate the token periodically so a session revoked by a newer
	// login (or logout) kills the shell instead of leaving it running.
	stillValid := func() bool {
		_, err := s.auth.Validate(token)
		return err == nil
	}
	remote.HandleTerminal(w, r, cwd, stillValid, extraEnv...)
}

// secPathAttr 返回可安全写入 HTML 属性的安全入口路径（仅保留字母数字/_-）。

func secPathAttr(p string) string {
	return strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, strings.Trim(p, "/"))
}
