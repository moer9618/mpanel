package soft

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogIntegrity(t *testing.T) {
	if len(Catalog) == 0 {
		t.Fatal("catalog empty")
	}
	seen := map[string]bool{}
	validPMs := map[string]bool{"apt": true, "dnf": true, "yum": true, "apk": true}
	for _, sw := range Catalog {
		if sw.ID == "" || sw.Name == "" || sw.Desc == "" || sw.Icon == "" {
			t.Errorf("%q: missing required field", sw.ID)
		}
		if seen[sw.ID] {
			t.Errorf("duplicate id %q", sw.ID)
		}
		seen[sw.ID] = true
		if len(sw.Pkg) == 0 {
			t.Errorf("%s: empty Pkg map", sw.ID)
		}
		for pm, pkg := range sw.Pkg {
			if !validPMs[pm] {
				t.Errorf("%s: unknown pm key %q", sw.ID, pm)
			}
			if strings.TrimSpace(pkg) == "" {
				t.Errorf("%s: empty pkg for pm %s", sw.ID, pm)
			}
		}
		for _, b := range sw.Bins {
			if strings.ContainsAny(b, "/ \t\n") {
				t.Errorf("%s: suspicious bin name %q", sw.ID, b)
			}
		}
	}
}

func TestActionValidation(t *testing.T) {
	m := New()
	// 注意：只测拒绝路径——合法参数会真实执行包管理器安装！
	if err := m.Action("no-such-soft", "install", ""); err == nil {
		t.Error("unknown id should fail")
	}
	id := Catalog[0].ID
	if err := m.Action(id, "explode", ""); err == nil {
		t.Error("bad action should fail")
	}
	// 版本号注入字符必须被拒（会拼进 sh -c）
	for _, v := range []string{"1.0; rm -rf /", "1.0$(id)", "1.0`id`", "1.0\"x\"", "1.0'", "1.0\nevil"} {
		if err := m.Action(id, "install", v); err == nil {
			t.Errorf("version %q should be rejected", v)
		}
	}
	// 不存在的 PM → 在 spawn 前报错
	m2 := New()
	m2.PM = "bogus-pm"
	if err := m2.Action(id, "install", ""); err == nil || !strings.Contains(err.Error(), "包管理器") {
		t.Errorf("bogus pm should fail with pm error, got %v", err)
	}
}

func TestValidVersionRe(t *testing.T) {
	valid := []string{"1.0", "2.4.1-3", "1.0+dfsg", "8u202", "1:2.3-4ubuntu1", "3.11.2~rc1", "v1.2.3"}
	for _, v := range valid {
		if !validVersionRe.MatchString(v) {
			t.Errorf("version %q should be valid", v)
		}
	}
	invalid := []string{"", "1.0;id", "1.0$(x)", "1.0`x`", "1.0 x", "1.0\tx", "1.0\nx", "1.0&x", "1.0|x", "1.0>x", "1.0<x"}
	for _, v := range invalid {
		if validVersionRe.MatchString(v) {
			t.Errorf("version %q should be invalid", v)
		}
	}
}

func TestProbeVersion(t *testing.T) {
	// 伪造一个 --version 可执行文件
	dir := t.TempDir()
	fake := filepath.Join(dir, "fakebin")
	os.WriteFile(fake, []byte("#!/bin/sh\necho 'fakepkg 1.2.3'\n"), 0755)
	if v := probeVersion(fake); v != "fakepkg 1.2.3" {
		t.Errorf("probeVersion = %q", v)
	}
	// 不存在的二进制 → 空串（--version 和 -v 都失败）
	if v := probeVersion(filepath.Join(dir, "nonexistent")); v != "" {
		t.Errorf("missing bin should give empty, got %q", v)
	}
	// 超长首行截断到 60 字符
	long := filepath.Join(dir, "longbin")
	os.WriteFile(long, []byte("#!/bin/sh\necho '"+strings.Repeat("x", 100)+"'\n"), 0755)
	if v := probeVersion(long); len(v) > 60 {
		t.Errorf("version not truncated: len=%d", len(v))
	}
}

func TestRewriteRepoFile(t *testing.T) {
	base := "https://mirrors.aliyun.com/rocky"
	content := `[baseos]
name=Rocky Linux $releasever - BaseOS
metalink=https://mirrors.rockylinux.org/metalink?repo=BaseOS-$basearch-$releasever
mirrorlist=https://mirrors.rockylinux.org/mirrorlist?repo=BaseOS-$basearch-$releasever
gpgcheck=1

[appstream]
name=AppStream
baseurl=https://dl.rockylinux.org/$contentdir/\$releasever/AppStream/\$basearch/os

[extras]
name=Extras
metalink=https://example.com/mirror

[custom-section]
name=Custom
baseurl=https://example.com/custom
`
	out, changed := rewriteRepoFile(content, base)
	if !changed {
		t.Fatal("should report changed")
	}
	// baseos/appstream/extras 是映射段：注入 baseurl、注释 metalink/mirrorlist/baseurl
	for _, want := range []string{
		"baseurl=" + base + "/$releasever/BaseOS/$basearch",
		"baseurl=" + base + "/$releasever/AppStream/$basearch",
		"baseurl=" + base + "/$releasever/extras/$basearch",
		"# panel-mirror: metalink=",
		"# panel-mirror: mirrorlist=",
		"# panel-mirror: baseurl=",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}
	// custom-section 不在映射表：baseurl 保持原样未被注释
	if !strings.Contains(out, "baseurl=https://example.com/custom") {
		t.Error("unmapped section baseurl should be untouched")
	}
	if strings.Contains(out, "# panel-mirror: baseurl=https://example.com/custom") {
		t.Error("unmapped section should not be rewritten")
	}
	// gpgcheck 等非镜像行不受影响
	if !strings.Contains(out, "gpgcheck=1") {
		t.Error("non-mirror lines should pass through")
	}
}

func TestRewriteRepoFileNoChange(t *testing.T) {
	// 无映射段 → changed=false，内容原样
	content := "[custom]\nname=x\nbaseurl=https://a.com\n"
	out, changed := rewriteRepoFile(content, "https://mirror.example.com")
	if changed {
		t.Error("unmapped content should not change")
	}
	if out != content {
		t.Error("content should be identical")
	}
}

func TestVersions(t *testing.T) {
	m := New()
	// 未知软件 → nil
	if v := m.Versions("nope"); v != nil {
		t.Error("unknown id should give nil")
	}
	// mariadb + apt → 固定系列列表
	m.PM = "apt"
	if v := m.Versions("mariadb"); len(v) != 3 {
		t.Errorf("mariadb apt versions = %v", v)
	}
	// PM 为空 → nil
	m.PM = ""
	if v := m.Versions(Catalog[0].ID); v != nil {
		t.Error("empty PM should give nil")
	}
}

func TestManagerSmoke(t *testing.T) {
	m := New()
	// List 返回全部 catalog 条目，字段齐全
	list := m.List()
	if len(list) != len(Catalog) {
		t.Fatalf("List = %d, want %d", len(list), len(Catalog))
	}
	for _, item := range list {
		for _, k := range []string{"id", "name", "desc", "icon", "installed", "version", "pm"} {
			if _, ok := item[k]; !ok {
				t.Errorf("item %v missing key %q", item["id"], k)
			}
		}
	}
	// Mirrors 返回结构完整
	mir := m.Mirrors()
	for _, k := range []string{"pm", "distro", "supported", "options"} {
		if _, ok := mir[k]; !ok {
			t.Errorf("Mirrors missing key %q", k)
		}
	}
	// detectPM 返回已知值或空
	pm := detectPM()
	for _, ok := range []string{"", "apt", "dnf", "yum", "apk"} {
		if pm == ok {
			return
		}
	}
	t.Errorf("detectPM = %q unexpected", pm)
}

func TestStatusUninstalled(t *testing.T) {
	m := New()
	// 不存在的二进制 → 未安装
	installed, version, sdkVer := m.status(Software{ID: "ghost", Bins: []string{"definitely-not-a-real-bin-xyz"}})
	if installed || version != "" || sdkVer != "" {
		t.Errorf("ghost bin should be uninstalled, got %v %q %q", installed, version, sdkVer)
	}
	// 无 Bins 的条目 → 未安装
	installed, _, _ = m.status(Software{ID: "nobin"})
	if installed {
		t.Error("no bins should be uninstalled")
	}
}

func TestSoftIDForSDKType(t *testing.T) {
	cases := map[string]string{
		"html": "nginx", "python": "python3", "node": "nodejs",
		"go": "golang", "java": "openjdk",
	}
	for typ, want := range cases {
		if got := SoftIDForSDKType(typ); got != want {
			t.Errorf("SoftIDForSDKType(%q) = %q, want %q", typ, got, want)
		}
	}
	if got := SoftIDForSDKType("rust"); got != "" {
		t.Errorf("unmapped type should give empty, got %q", got)
	}
}

func TestStatusSDKVersion(t *testing.T) {
	m := New()
	m.SetSDKVersions(func(typ string) []string {
		if typ == "node" {
			return []string{"v22.14.0", "v20.18.1"}
		}
		return nil
	})
	// nodejs 映射到 SDK "node"：系统未装但 SDK 有 → sdkVer 取最新
	_, _, sdkVer := m.status(Software{ID: "nodejs", Bins: []string{"definitely-not-a-real-bin-xyz"}})
	if sdkVer != "v22.14.0" {
		t.Errorf("sdkVer = %q, want v22.14.0", sdkVer)
	}
	// 无映射的条目不受影响
	_, _, sdkVer = m.status(Software{ID: "vim", Bins: []string{"definitely-not-a-real-bin-xyz"}})
	if sdkVer != "" {
		t.Errorf("unmapped software should have no sdkVer, got %q", sdkVer)
	}
	// 未注入 lookup → 恒空
	m2 := New()
	_, _, sdkVer = m2.status(Software{ID: "nodejs", Bins: []string{"definitely-not-a-real-bin-xyz"}})
	if sdkVer != "" {
		t.Errorf("nil lookup should give empty sdkVer, got %q", sdkVer)
	}
}

func TestYumMirrorBasesCoverage(t *testing.T) {
	// 每个镜像源应覆盖主流 RHEL 系发行版
	for _, id := range []string{"aliyun", "tuna", "ustc"} {
		bases, ok := yumMirrorBases[id]
		if !ok {
			t.Fatalf("missing mirror %s", id)
		}
		for _, distro := range []string{"centos", "rocky", "almalinux"} {
			if bases[distro] == "" {
				t.Errorf("mirror %s missing distro %s", id, distro)
			}
		}
	}
	// 每个映射段都应有对应 repo 子路径
	for section := range yumRepoPaths {
		if section == "" {
			t.Error("empty section key")
		}
	}
}
