package sdk

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.0", "2.0", true},
		{"1.9", "1.10", true},
		{"v1.2.3", "v1.2.10", true},
		{"2.0", "1.9", false},
		{"1.2", "1.2.0", true},  // 更少段数视为更小
		{"1.2.0", "1.2", false}, // 反向
		{"1.0", "1.0", false},   // 相等
	}
	for _, c := range cases {
		if got := versionLess(c.a, c.b); got != c.want {
			t.Errorf("versionLess(%q,%q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestParseSysVersion(t *testing.T) {
	// node: "v22.14.0"
	if v := parseSysVersion("node", "v22.14.0\n"); v != "v22.14.0" {
		t.Errorf("node = %q", v)
	}
	// html/nginx: "nginx version: nginx/1.24.0 (Ubuntu)"
	if v := parseSysVersion("html", "nginx version: nginx/1.24.0 (Ubuntu)"); v != "1.24.0" {
		t.Errorf("nginx = %q", v)
	}
	// go: "go version go1.22.5 linux/amd64"
	if v := parseSysVersion("go", "go version go1.22.5 linux/amd64"); v == "" {
		t.Error("go version should parse")
	}
	// 空输出 → 空
	if v := parseSysVersion("node", "  \n"); v != "" {
		t.Errorf("empty = %q", v)
	}
}

func TestHasBin(t *testing.T) {
	dir := t.TempDir()
	if hasBin(dir) {
		t.Error("empty dir should have no bin")
	}
	os.MkdirAll(filepath.Join(dir, "bin"), 0755)
	if !hasBin(dir) {
		t.Error("dir with bin/ should pass")
	}
	// 嵌套一层：sub/bin
	dir2 := t.TempDir()
	os.MkdirAll(filepath.Join(dir2, "jdk-21", "bin"), 0755)
	if !hasBin(dir2) {
		t.Error("nested bin should pass")
	}
}

// makeTarGz 构造测试用 tar.gz：entries 为 name→content
func makeTarGz(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	for name, content := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCommonTopDir(t *testing.T) {
	dir := t.TempDir()

	// 单一顶层目录 → 返回该目录名
	p1 := filepath.Join(dir, "single.tar.gz")
	makeTarGz(t, p1, map[string]string{
		"node-v22/bin/node": "x",
		"node-v22/lib/a":    "y",
	})
	top, err := commonTopDir(p1)
	if err != nil || top != "node-v22" {
		t.Errorf("single top = %q err=%v", top, err)
	}

	// 多个顶层 → 空
	p2 := filepath.Join(dir, "multi.tar.gz")
	makeTarGz(t, p2, map[string]string{
		"a/f1": "x", "b/f2": "y",
	})
	if top, _ := commonTopDir(p2); top != "" {
		t.Errorf("multi top = %q, want empty", top)
	}

	// 根级文件 → 空（无包装目录）
	p3 := filepath.Join(dir, "root.tar.gz")
	makeTarGz(t, p3, map[string]string{
		"README": "x", "bin/app": "y",
	})
	if top, _ := commonTopDir(p3); top != "" {
		t.Errorf("root file top = %q, want empty", top)
	}

	// ./ 前缀应被归一化
	p4 := filepath.Join(dir, "dot.tar.gz")
	makeTarGz(t, p4, map[string]string{
		"./pkg/bin/x": "x", "./pkg/lib/y": "y",
	})
	if top, _ := commonTopDir(p4); top != "pkg" {
		t.Errorf("./ prefix top = %q, want pkg", top)
	}
}

func TestExtractTarGz(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "app.tar.gz")
	dest := filepath.Join(dir, "out")
	os.MkdirAll(dest, 0755)

	// 带公共顶层目录 → 应剥掉
	makeTarGz(t, src, map[string]string{
		"wrapper/bin/run":  "#!/bin/sh\necho hi\n",
		"wrapper/conf/cfg": "x",
	})
	if err := extractTarGz(src, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "bin", "run")); err != nil {
		t.Errorf("stripped extract missing bin/run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "wrapper")); !os.IsNotExist(err) {
		t.Error("wrapper dir should be stripped")
	}

	// 无公共顶层 → 原样解压
	src2 := filepath.Join(dir, "flat.tar.gz")
	dest2 := filepath.Join(dir, "out2")
	os.MkdirAll(dest2, 0755)
	makeTarGz(t, src2, map[string]string{
		"file1.txt": "a", "dir/file2.txt": "b",
	})
	if err := extractTarGz(src2, dest2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest2, "file1.txt")); err != nil {
		t.Error("flat extract missing file1.txt")
	}
	if _, err := os.Stat(filepath.Join(dest2, "dir", "file2.txt")); err != nil {
		t.Error("flat extract missing dir/file2.txt")
	}
}

func TestBinDir(t *testing.T) {
	m := New(t.TempDir())
	// 未安装 → 空
	if m.BinDir("node/20.0.0") != "" {
		t.Error("uninstalled sdk should give empty BinDir")
	}
	// 非法 ref → 空
	if m.BinDir("badref") != "" || m.BinDir("a/b/c") != "" {
		t.Error("malformed sdk ref should give empty")
	}
}

func TestDeleteValidation(t *testing.T) {
	m := New(t.TempDir())
	// 路径穿越必须被拒
	for _, v := range []string{"../x", "a/b", "..", ""} {
		if err := m.Delete("node", v); err == nil {
			t.Errorf("version %q should be rejected", v)
		}
	}
	if err := m.Delete("", "1.0"); err == nil {
		t.Error("empty type should fail")
	}
}

func TestStatus(t *testing.T) {
	m := New(t.TempDir())
	if st := m.Status("node", "1.0"); st != "" {
		t.Errorf("missing task status = %q", st)
	}
	m.tasks["node/1.0"] = &task{status: "running"}
	if st := m.Status("node", "1.0"); st != "running" {
		t.Errorf("status = %q", st)
	}
	m.tasks["node/1.0"].status = "done"
	if st := m.Status("node", "1.0"); st != "done" {
		t.Errorf("status = %q", st)
	}
	// 相邻 key 不应串扰
	if st := m.Status("node", "2.0"); st != "" {
		t.Errorf("other version status = %q", st)
	}
}

func TestLogMissing(t *testing.T) {
	m := New(t.TempDir())
	if _, err := m.Log("node", "1.0"); err == nil {
		t.Error("missing task should error")
	}
}

func TestDetectPM(t *testing.T) {
	pm := detectPM()
	for _, ok := range []string{"", "apt", "dnf", "yum", "apk"} {
		if pm == ok {
			return
		}
	}
	t.Errorf("detectPM = %q unexpected", pm)
}

func TestManagerRoot(t *testing.T) {
	root := t.TempDir()
	m := New(root)
	// dir() 应在 root/type/version 下
	d := m.dir("node", "20.0.0")
	if !strings.HasPrefix(d, root) {
		t.Errorf("dir = %q not under root", d)
	}
}
