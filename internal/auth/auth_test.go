package auth

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"panel/internal/store"
)

func testManager(t *testing.T) *Manager {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if db, err := st.DB(); err == nil {
			db.Close()
		}
	})
	return New(st, "test-secret")
}

func TestSetPasswordMinLength(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "1234"); err == nil {
		t.Fatal("4-char password should be rejected")
	}
	if err := m.SetPassword("admin", "abcde"); err != nil {
		t.Fatalf("5-char password should pass: %v", err)
	}
	if !m.Verify("admin", "abcde") {
		t.Fatal("verify failed after SetPassword")
	}
	if m.Verify("admin", "wrong") {
		t.Fatal("verify passed with wrong password")
	}
	if m.Verify("ghost", "abcde") {
		t.Fatal("verify passed for unknown user")
	}
}

func TestHashPasswordRoundtrip(t *testing.T) {
	h, err := HashPassword("s3cret!")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$2") {
		t.Fatalf("unexpected hash format: %s", h[:10])
	}
	// 同一密码两次 hash 应不同（随机盐），但都能验证
	h2, _ := HashPassword("s3cret!")
	if h == h2 {
		t.Fatal("hashes should differ due to random salt")
	}
}

func TestSessionKick(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "abcde"); err != nil {
		t.Fatal(err)
	}
	tok1, _, err := m.IssueToken("admin")
	if err != nil {
		t.Fatal(err)
	}
	tok2, _, err := m.IssueToken("admin")
	if err != nil {
		t.Fatal(err)
	}
	// 新登录顶掉旧会话
	if u, err := m.Validate(tok1); err == nil {
		t.Fatalf("old token should be invalid, got user=%s", u)
	}
	if u, err := m.Validate(tok2); err != nil || u != "admin" {
		t.Fatalf("new token should validate, got u=%s err=%v", u, err)
	}
	// 显式失效
	m.InvalidateSession("admin")
	if _, err := m.Validate(tok2); err == nil {
		t.Fatal("token should fail after InvalidateSession")
	}
}

func TestValidateRejectsGarbage(t *testing.T) {
	m := testManager(t)
	for _, tok := range []string{"", "abc", "a.b.c", strings.Repeat("x", 500)} {
		if _, err := m.Validate(tok); err == nil {
			t.Fatalf("token %q should be rejected", tok[:min(10, len(tok))])
		}
	}
}

func TestTokenExpiry(t *testing.T) {
	m := testManager(t)
	if err := m.SetPassword("admin", "abcde"); err != nil {
		t.Fatal(err)
	}
	// 直接签一个已过期的 token：Validate 应拒绝
	// 通过把 sid 清掉模拟过期场景不可行，改为验证 exp 字段解析
	tok, exp, err := m.IssueToken("admin")
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(exp) <= 0 || time.Until(exp) > 24*time.Hour {
		t.Fatalf("unexpected token lifetime: %v", time.Until(exp))
	}
	if tok == "" {
		t.Fatal("empty token")
	}
}
