package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"panel/internal/auth"
	"panel/internal/config"
	"panel/internal/store"
)

func testServer(t *testing.T, st *store.Store) *Server {
	t.Helper()
	// 用 config.Load 拿到带 path 的 Config，否则 saveFileConfig 无处可写
	cfg, err := config.Load(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.FileRoot = t.TempDir()
	cfg.DBPath = filepath.Join(t.TempDir(), "t.db")
	cfg.Mode = "test"
	mgr := auth.New(st, "test-secret")
	return NewServer(cfg, mgr, nil, st)
}

func loginReq(t *testing.T, s *Server, user, pass string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	r := httptest.NewRequest("POST", "/api/login", bytes.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	s.handleLogin(w, r)
	return w
}

func TestLoginRateLimitPersists(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if db, err := st.DB(); err == nil {
			db.Close()
		}
	}()

	s1 := testServer(t, st)
	if err := s1.auth.SetPassword("admin", "abcde"); err != nil {
		t.Fatal(err)
	}

	// 前 8 次错误密码 → 401；第 9 次起 → 429
	for i := 0; i < maxLoginFails; i++ {
		if w := loginReq(t, s1, "admin", "bad-pass-1"); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: want 401, got %d", i, w.Code)
		}
	}
	if w := loginReq(t, s1, "admin", "bad-pass-1"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("after %d fails want 429, got %d", maxLoginFails, w.Code)
	}
	// 锁定期间正确密码也被拒
	if w := loginReq(t, s1, "admin", "abcde"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("locked: correct password should get 429, got %d", w.Code)
	}

	// 模拟重启：新 Server 实例共享同一 DB → 锁定状态应保留
	s2 := testServer(t, st)
	if w := loginReq(t, s2, "admin", "abcde"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("after restart lock should persist, got %d", w.Code)
	}
}

func TestLoginSuccessClearsFails(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer func() {
		if db, err := st.DB(); err == nil {
			db.Close()
		}
	}()
	s := testServer(t, st)
	s.auth.SetPassword("admin", "abcde")

	loginReq(t, s, "admin", "bad")
	loginReq(t, s, "admin", "bad")
	// 中途一次成功登录应清零计数
	if w := loginReq(t, s, "admin", "abcde"); w.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", w.Code, w.Body.String())
	}
	// 再错 7 次仍不应锁（计数已清零，只累计到 7 < 8）
	for i := 0; i < maxLoginFails-1; i++ {
		loginReq(t, s, "admin", "bad")
	}
	if w := loginReq(t, s, "admin", "bad"); w.Code != http.StatusUnauthorized {
		t.Fatalf("fails should have reset after success, got %d", w.Code)
	}
}

// loginReqFrom 同 loginReq 但可指定来源 IP。
func loginReqFrom(t *testing.T, s *Server, user, pass, ip string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	r := httptest.NewRequest("POST", "/api/login", bytes.NewReader(body))
	r.RemoteAddr = ip + ":12345"
	w := httptest.NewRecorder()
	s.handleLogin(w, r)
	return w
}

func loginToken(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Token == "" {
		t.Fatalf("no token in response: %s", w.Body.String())
	}
	return resp.Token
}

// 同 user+IP 的重复登录（网络重试/双击）应返回同一 token，
// 而不是签发新会话把上一个踢掉。
func TestLoginIdempotentRetry(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer func() {
		if db, err := st.DB(); err == nil {
			db.Close()
		}
	}()
	s := testServer(t, st)
	s.auth.SetPassword("admin", "abcde")

	w1 := loginReqFrom(t, s, "admin", "abcde", "10.0.0.1")
	if w1.Code != http.StatusOK {
		t.Fatalf("first login: %d %s", w1.Code, w1.Body.String())
	}
	tok1 := loginToken(t, w1)

	// 窗口期内同 IP 重试 → 同一 token
	w2 := loginReqFrom(t, s, "admin", "abcde", "10.0.0.1")
	if w2.Code != http.StatusOK {
		t.Fatalf("retry login: %d", w2.Code)
	}
	if tok2 := loginToken(t, w2); tok2 != tok1 {
		t.Error("idempotent retry should return same token")
	}
	// 且两个 token 都应有效（同一会话）
	if _, err := s.auth.Validate(tok1); err != nil {
		t.Errorf("first token should still validate: %v", err)
	}

	// 不同 IP 登录 → 新会话，旧 token 被踢
	w3 := loginReqFrom(t, s, "admin", "abcde", "10.0.0.2")
	if w3.Code != http.StatusOK {
		t.Fatalf("other-IP login: %d", w3.Code)
	}
	tok3 := loginToken(t, w3)
	if tok3 == tok1 {
		t.Error("different IP should get a fresh token")
	}
	if _, err := s.auth.Validate(tok1); err == nil {
		t.Error("old token should be revoked after different-IP login")
	}
	if _, err := s.auth.Validate(tok3); err != nil {
		t.Errorf("new token should validate: %v", err)
	}
}

func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("hello", 10); got != "hello" {
		t.Fatalf("short string changed: %q", got)
	}
	// 中文按字符截断，不切断多字节
	s := strings.Repeat("测", 600)
	got := truncateRunes(s, 500)
	if len([]rune(got)) != 500 {
		t.Fatalf("rune count = %d, want 500", len([]rune(got)))
	}
	if !utf8.ValidString(got) {
		t.Fatal("truncated string is not valid UTF-8")
	}
}

func TestValidDomainName(t *testing.T) {
	// validDomainName 是注入防护（字符集白名单），不是 RFC 校验：
	// 允许 * 通配、允许 ..、- 在中间/末尾，只拒绝空、前导 - 和非法字符
	valid := []string{
		"example.com", "a-b.c-d.example.cn", "x.io",
		"*.example.com",        // 通配证书有意放行
		"bad-.com", "a..b.com", // 宽松但无注入风险
	}
	for _, d := range valid {
		if !validDomainName(d) {
			t.Errorf("%q should be valid", d)
		}
	}
	invalid := []string{
		"", "-bad.com", "-x", // 前导 - 会被下游 CLI 当选项
		"a_b.com", "example.com;rm -rf", "example.com/x",
		"exa mple.com", "example.com'", "example.com\"",
		"example.com$(id)", "例子.com",
	}
	for _, d := range invalid {
		if validDomainName(d) {
			t.Errorf("%q should be invalid", d)
		}
	}
}

func TestValidProxyDomain(t *testing.T) {
	for _, d := range []string{"proxy.example.com", "a.b.co", "1.2.3.4", "example.com:8080"} {
		if !validProxyDomain(d) {
			t.Errorf("%q should be valid", d)
		}
	}
	for _, d := range []string{"", "-x.com", "x.com/path", "x.com;id", "x.com:0", "x.com:99999", "x.com:abc", "a:b:c"} {
		if validProxyDomain(d) {
			t.Errorf("%q should be invalid", d)
		}
	}
}
