package sec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSSHDConfig(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "sshd_config")
	content := `# comment
Port 2222
PasswordAuthentication no
PermitRootLogin prohibit-password

Match User anonc
    PasswordAuthentication yes
`
	os.WriteFile(conf, []byte(content), 0644)

	cfg, err := parseSSHDConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	// 只解析白名单 key；Match 块内的同名 key 也会覆盖（已知行为）
	if cfg["Port"] != "2222" {
		t.Errorf("Port = %q", cfg["Port"])
	}
	if cfg["PasswordAuthentication"] != "yes" {
		t.Errorf("PasswordAuthentication = %q (Match block overwrites)", cfg["PasswordAuthentication"])
	}
	if cfg["PermitRootLogin"] != "prohibit-password" {
		t.Errorf("PermitRootLogin = %q", cfg["PermitRootLogin"])
	}
	// 不在白名单的 key 不应出现
	for k := range cfg {
		found := false
		for _, wk := range sshdConfigKeys {
			if strings.EqualFold(k, wk) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("non-whitelist key leaked: %q", k)
		}
	}
}

func TestParseSSHDConfigMissing(t *testing.T) {
	cfg, err := parseSSHDConfig(filepath.Join(t.TempDir(), "nope"))
	if err == nil {
		t.Error("missing file should error")
	}
	if len(cfg) != 0 {
		t.Error("missing file should give empty map")
	}
}

func TestParseJailEnabled(t *testing.T) {
	text := `[DEFAULT]
enabled = false
bantime = 10m

[sshd]
enabled = true
port = ssh

[nginx-botsearch]
enabled = false

[custom]
# enabled = true  # 注释不生效
other = yes
`
	m := parseJailEnabled(text)
	// DEFAULT 的 enabled=false 记到 "DEFAULT" 键
	if m["DEFAULT"] != false {
		t.Errorf("DEFAULT enabled = %v", m["DEFAULT"])
	}
	if m["sshd"] != true {
		t.Error("sshd should be enabled")
	}
	if m["nginx-botsearch"] != false {
		t.Error("nginx-botsearch should be disabled")
	}
	// custom 段无 enabled 行 → 不在 map 中（缺省视为启用由调用方处理）
	if _, ok := m["custom"]; ok {
		t.Error("custom without enabled line should not appear")
	}
}

func TestParseJailSections(t *testing.T) {
	text := `[DEFAULT]
x = 1

[sshd]
enabled = true

[nginx-botsearch]
enabled = false

[recidive]
enabled = true
`
	got := parseJailSections(text)
	want := []string{"sshd", "nginx-botsearch", "recidive"}
	if len(got) != len(want) {
		t.Fatalf("sections = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("section[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	// DEFAULT 被排除
	for _, s := range got {
		if s == "DEFAULT" {
			t.Error("DEFAULT should be excluded")
		}
	}
}

func TestF2BNameValidation(t *testing.T) {
	// Fail2BanUnban：jail/ip 校验在 exec 前
	for _, jail := range []string{"", "bad jail", "a]b", "x\ny", "-bad"} {
		if err := Fail2BanUnban(jail, "1.2.3.4"); err == nil {
			t.Errorf("jail %q should be rejected", jail)
		}
	}
	for _, ip := range []string{"", "not-an-ip", "1.2.3.4;id", "999.1.1.1"} {
		if err := Fail2BanUnban("sshd", ip); err == nil {
			t.Errorf("ip %q should be rejected", ip)
		}
	}
	// Fail2BanSetJail：name 校验在文件操作前
	for _, name := range []string{"", "DEFAULT", "bad name", "a]b", "x\ny"} {
		if err := Fail2BanSetJail(name, true); err == nil {
			t.Errorf("jail name %q should be rejected", name)
		}
	}
}

func TestFail2BanSaveConfigEmpty(t *testing.T) {
	if err := Fail2BanSaveConfig("   \n  "); err == nil {
		t.Error("empty config should fail")
	}
}

func TestSSHCheckPort(t *testing.T) {
	// 必然不通的端口 → false（不依赖 sshd 是否运行）
	if SSHCheckPort(1) {
		t.Error("port 1 should not accept connections in test env")
	}
	// port<=0 按 22 处理——结果取决于环境，只验证不 panic
	_ = SSHCheckPort(0)
	_ = SSHCheckPort(-1)
}
