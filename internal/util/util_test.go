package util

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsPrivateIP(t *testing.T) {
	private := []string{
		"10.0.0.1", "10.255.255.255",
		"127.0.0.1", "127.53.0.1",
		"172.16.0.1", "172.31.255.255", // 172.16-31 私有
		"192.168.1.1", "192.168.0.254",
		"169.254.1.1",                               // link-local
		"224.0.0.1", "239.1.1.1", "255.255.255.255", // 组播/保留 >=224
		// IPv6 一律按私有处理（跳过 geo 查询）
		"::1", "2001:db8::1", "fe80::1",
		// 畸形输入按私有处理（保守策略）
		"", "not-an-ip", "1.2.3", "1.2.3.4.5", "999.1.1.1",
	}
	for _, ip := range private {
		if !IsPrivateIP(ip) {
			t.Errorf("%q should be private", ip)
		}
	}
	public := []string{
		"8.8.8.8", "1.1.1.1", "172.15.0.1", "172.32.0.1", // 172 段边界外
		"192.167.1.1", "11.0.0.1", "223.255.255.255",
	}
	for _, ip := range public {
		if IsPrivateIP(ip) {
			t.Errorf("%q should be public", ip)
		}
	}
}

func TestShQuote(t *testing.T) {
	cases := map[string]string{
		"simple":     "'simple'",
		"":           "''",
		"a b":        "'a b'",
		"it's":       `'it'\''s'`,
		"$(rm -rf)":  `'$(rm -rf)'`,
		"'; DROP":    `''\''; DROP'`,
		"multi'ple'": `'multi'\''ple'\'''`,
	}
	for in, want := range cases {
		if got := ShQuote(in); got != want {
			t.Errorf("ShQuote(%q) = %q, want %q", in, got, want)
		}
	}
	// 注入尝试：含单引号的 payload 不应逃逸出引号
	got := ShQuote("'; rm -rf /; echo '")
	// 结果必须以 ' 开头结尾，内部所有 ' 都被 '\'' 转义
	if got[0] != '\'' || got[len(got)-1] != '\'' {
		t.Fatalf("unbalanced quoting: %q", got)
	}
}

func TestFileExistsIsFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	os.WriteFile(f, []byte("x"), 0644)

	if !FileExists(f) || !IsFile(f) {
		t.Error("existing file should pass both")
	}
	if !FileExists(dir) {
		t.Error("existing dir should pass FileExists")
	}
	if IsFile(dir) {
		t.Error("dir should not pass IsFile")
	}
	missing := filepath.Join(dir, "nope")
	if FileExists(missing) || IsFile(missing) {
		t.Error("missing path should fail both")
	}
}
