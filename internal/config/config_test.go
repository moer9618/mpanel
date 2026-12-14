package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissing(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "" || c.FileRoot != "" {
		t.Error("missing file should give zero config")
	}
}

func TestLoadInvalidJSON(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(p, []byte("{not json"), 0644)
	if _, err := Load(p); err == nil {
		t.Error("invalid JSON should error")
	}
}

func TestSaveLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	c, _ := Load(p)
	c.Listen = "127.0.0.1:8080"
	c.FileRoot = "/data"
	c.SecPath = "abc123"
	c.Captcha = true
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	// 文件权限应为 600
	if st, _ := os.Stat(p); st.Mode().Perm() != 0600 {
		t.Errorf("config perm = %o, want 600", st.Mode().Perm())
	}
	c2, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c2.Listen != "127.0.0.1:8080" || c2.FileRoot != "/data" || c2.SecPath != "abc123" || !c2.Captcha {
		t.Errorf("roundtrip mismatch: %+v", c2)
	}
	// 原子写：不应留下 .tmp
	if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
		t.Error("tmp file should not remain")
	}
}

func TestSaveNoPath(t *testing.T) {
	c := &Config{}
	if err := c.Save(); err == nil {
		t.Error("Save without path should error")
	}
}

func TestConfigDir(t *testing.T) {
	c := &Config{path: "/a/b/config.json"}
	if c.Dir() != "/a/b" {
		t.Errorf("Dir = %q", c.Dir())
	}
	c2 := &Config{}
	if c2.Dir() != "." {
		t.Errorf("empty path Dir = %q, want .", c2.Dir())
	}
}

func TestGeneratePassword(t *testing.T) {
	for i := 0; i < 20; i++ {
		p, err := GeneratePassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(p) != 16 {
			t.Errorf("password len = %d, want 16", len(p))
		}
		for _, r := range p {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
				t.Errorf("password has non-alnum char %q", r)
			}
		}
	}
	// 两次生成应不同（概率极高）
	p1, _ := GeneratePassword()
	p2, _ := GeneratePassword()
	if p1 == p2 {
		t.Error("passwords should differ")
	}
}

func TestGenerateSecret(t *testing.T) {
	s, err := GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	if len(s) < 16 {
		t.Errorf("secret too short: %d", len(s))
	}
}

func TestDirPathHelpers(t *testing.T) {
	dir, err := Dir()
	if err != nil || dir == "" {
		t.Fatalf("Dir failed: %v %q", err, dir)
	}
	p, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p) != "config.json" || filepath.Dir(p) != dir {
		t.Errorf("Path = %q, want %s/config.json", p, dir)
	}
}

func TestFixLegacyPaths(t *testing.T) {
	// DBPath 指向 legacy 目录时应重写为当前 Dir()/panel.db
	ld, err := LegacyDir()
	if err != nil {
		t.Skip("no user config dir")
	}
	c := &Config{DBPath: filepath.Join(ld, "panel.db"), path: "/tmp/x/config.json"}
	c.FixLegacyPaths()
	if c.DBPath == filepath.Join(ld, "panel.db") {
		t.Error("DBPath should be rewritten away from legacy dir")
	}
	// 非 legacy 路径不受影响
	c2 := &Config{DBPath: "/data/custom.db", path: "/tmp/x/config.json"}
	c2.FixLegacyPaths()
	if c2.DBPath != "/data/custom.db" {
		t.Error("non-legacy DBPath should be untouched")
	}
}
