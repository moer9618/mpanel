package proj

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBanMetaRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".panel-nginx-bans.jsonl")

	// 空文件 → 空 map
	os.WriteFile(path, nil, 0644)
	if m := banMetaRead(path); len(m) != 0 {
		t.Fatalf("empty file should give empty map, got %d", len(m))
	}

	// 事件行格式：封禁 {"ip","at","dur","src","op"}，解封 {"ip","unban","ubt","op"}
	now := time.Now().Unix()
	content := fmt.Sprintf(`{"ip":"1.2.3.4","at":%d,"dur":3600,"src":"auto"}
{"ip":"5.6.7.8","at":%d,"dur":0,"src":"manual","op":"admin"}
{"ip":"1.2.3.4","unban":%d,"ubt":"manual","op":"admin"}
{bad json

`, now, now, now+60)
	os.WriteFile(path, []byte(content), 0644)

	m := banMetaRead(path)
	if len(m) != 2 {
		t.Fatalf("expected 2 ips, got %d", len(m))
	}
	r1 := m["1.2.3.4"]
	if r1.At != now || r1.Dur != 3600 || r1.Source != "auto" {
		t.Fatalf("ban record mismatch: %+v", r1)
	}
	if r1.UnbanAt != now+60 || r1.UnbanBy != "manual" {
		t.Fatalf("unban fields mismatch: %+v", r1)
	}
	r2 := m["5.6.7.8"]
	if r2.Operator != "admin" || r2.Dur != 0 {
		t.Fatalf("manual record mismatch: %+v", r2)
	}
}

func TestBanMetaReadMissing(t *testing.T) {
	m := banMetaRead(filepath.Join(t.TempDir(), "nonexistent.jsonl"))
	if len(m) != 0 {
		t.Fatal("missing file should give empty map")
	}
}

func TestValidType(t *testing.T) {
	for _, v := range ValidTypes {
		if !validType(v) {
			t.Errorf("%q should be valid", v)
		}
	}
	for _, v := range []string{"", "PHP", "shell", "html;rm", "nodejs"} {
		if validType(v) {
			t.Errorf("%q should be invalid", v)
		}
	}
}

func TestValidDenyAddr(t *testing.T) {
	valid := []string{"1.2.3.4", "::1", "10.0.0.0/8", "192.168.1.0/24", "2001:db8::/32"}
	for _, s := range valid {
		if !validDenyAddr(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	invalid := []string{
		"", "999.1.1.1", "1.2.3.4/33", "evil.com",
		// 注入字符：引号、分号、花括号、反斜杠、空白、换行
		`1.2.3.4;deny all`, `1.2.3.4"x"`, "1.2.3.4\nlocation / { return 444; }",
		"1.2.3.4 5.6.7.8", "a{b}", `1.2.3.4\`, string(make([]byte, 70)),
	}
	for _, s := range invalid {
		if validDenyAddr(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func TestAclGeoEntries(t *testing.T) {
	ents, ok := aclGeoEntries("1.2.3.4, 10.0.0.0/8 ,, ::1")
	if !ok || ents == "" {
		t.Fatalf("valid list rejected: ok=%v ents=%q", ok, ents)
	}
	for _, want := range []string{"1.2.3.4 1;", "10.0.0.0/8 1;", "::1 1;"} {
		if !strings.Contains(ents, want) {
			t.Errorf("missing %q in %q", want, ents)
		}
	}
	// 含非法条目 → ok=false（调用方退回 allow/deny 路径）
	if _, ok := aclGeoEntries("1.2.3.4,evil.com"); ok {
		t.Error("mixed invalid list should fail")
	}
	if _, ok := aclGeoEntries(""); ok {
		t.Error("empty list should fail")
	}
	if _, ok := aclGeoEntries(" , ,"); ok {
		t.Error("blank list should fail")
	}
}

func TestWAFStatus(t *testing.T) {
	if wafStatus("503") != 503 || wafStatus("444") != 444 {
		t.Error("explicit codes not honored")
	}
	for _, act := range []string{"", "deny", "403", "200", "evil"} {
		if wafStatus(act) != 403 {
			t.Errorf("act %q should map to 403, got %d", act, wafStatus(act))
		}
	}
}

func TestCheckACLList(t *testing.T) {
	if err := checkACLList("1.2.3.4, 10.0.0.0/8"); err != nil {
		t.Fatalf("valid list rejected: %v", err)
	}
	if err := checkACLList(""); err != nil {
		t.Fatal("empty list should pass")
	}
	for _, bad := range []string{
		"1.2.3.4\nlocation / { return 444; }",
		"1.2.3.4;deny all",
		"evil.com",
		"1.2.3.4, bad;injection",
	} {
		if err := checkACLList(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestRegionCodeValidation(t *testing.T) {
	// regionCodeRe 只允许两位字母
	for _, ok := range []string{"CN", "us", "JP"} {
		if !regionCodeRe.MatchString(ok) {
			t.Errorf("%q should match", ok)
		}
	}
	for _, bad := range []string{"", "C", "CHN", "C1", "C)", `C"`, "CN\n"} {
		if regionCodeRe.MatchString(bad) {
			t.Errorf("%q should not match", bad)
		}
	}
}

func TestTwoQuotedStrings(t *testing.T) {
	a, b := twoQuotedStrings(`GET /a "1.2.3.4" "Mozilla/5.0"`)
	if a != "1.2.3.4" || b != "Mozilla/5.0" {
		t.Fatalf("got %q %q", a, b)
	}
	if a, b := twoQuotedStrings("no quotes"); a != "" || b != "" {
		t.Fatal("no-quote input should give empty")
	}
	if a, _ := twoQuotedStrings(`"only one"`); a != "only one" {
		t.Fatalf("single quoted = %q", a)
	}
}

func TestTopCounts(t *testing.T) {
	m := map[string]int{"a": 5, "b": 10, "c": 1, "d": 10}
	out := topCounts(m, 2)
	if len(out) != 2 {
		t.Fatalf("want 2, got %d", len(out))
	}
	if out[0]["count"].(int) != 10 {
		t.Fatalf("top count wrong: %+v", out[0])
	}
	// n 超过长度 → 返回全部
	if out := topCounts(m, 100); len(out) != 4 {
		t.Fatalf("want 4, got %d", len(out))
	}
	// 空 map
	if out := topCounts(map[string]int{}, 5); len(out) != 0 {
		t.Fatal("empty map should give empty")
	}
}

func TestWriteNginxConfEx(t *testing.T) {
	dir := t.TempDir()
	conf, err := writeNginxConfEx(dir, 8080, "1.2.3.4,10.0.0.0/8", "9.9.9.9", "", "CN,US", "block", "503")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	c := string(b)
	// 合法 IP/CIDR → geo 路径
	for _, want := range []string{"geo $waf_block", "geo $waf_allow", "return 503", "listen 8080", "root '" + dir} {
		if !strings.Contains(c, want) {
			t.Errorf("conf missing %q", want)
		}
	}
	// 无 regionMd=allow 时是阻断模式正则
	if !strings.Contains(c, `~* "^(CN|US)$"`) {
		t.Error("region regex missing")
	}
	// 自包含文件都应生成
	for _, f := range []string{".panel-nginx.conf", ".panel-nginx.mime.types", ".panel-nginx-bans.conf"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing generated file %s", f)
		}
	}
}

func TestWriteNginxConfExAllowMode(t *testing.T) {
	dir := t.TempDir()
	conf, err := writeNginxConfEx(dir, 8081, "", "1.2.3.4", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(conf)
	c := string(b)
	// allow 白名单 + 默认 deny all
	if !strings.Contains(c, "geo $waf_allow") || !strings.Contains(c, "return 403") {
		t.Error("allow-mode directives missing")
	}
	// 纯 block 无 allow → 不应有 deny all
	if strings.Contains(c, "deny all") {
		t.Error("unexpected deny all in allow-only config")
	}
}

func TestDefaultCommands(t *testing.T) {
	cmds := DefaultCommands()
	if len(cmds) == 0 {
		t.Fatal("empty default commands")
	}
	for k, v := range cmds {
		if k == "" {
			t.Error("empty command key")
		}
		// custom 类型允许空默认命令
		if v == "" && k != "custom" {
			t.Errorf("empty command value for %q", k)
		}
	}
}

// ---------- 各项目类型实现测试 ----------

func testManager(t *testing.T) *Manager {
	t.Helper()
	return New(filepath.Join(t.TempDir(), "projects.json"), nil, nil)
}

func touch(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestDepCommand(t *testing.T) {
	m := testManager(t)
	cases := []struct {
		typ     string
		files   []string
		wantCmd string
	}{
		// python：requirements.txt 优先，其次 pyproject.toml
		{"python", []string{"requirements.txt"}, "python3 -m pip install -r requirements.txt"},
		{"python", []string{"pyproject.toml"}, "python3 -m pip install -e ."},
		{"python", []string{"requirements.txt", "pyproject.toml"}, "python3 -m pip install -r requirements.txt"},
		{"python", nil, ""},
		// node：按 lockfile 选包管理器
		{"node", []string{"package.json"}, "npm install"},
		{"node", []string{"package.json", "pnpm-lock.yaml"}, "pnpm install"},
		{"node", []string{"package.json", "yarn.lock"}, "yarn install --frozen-lockfile || yarn install || npm install"},
		{"node", []string{"package.json", "pnpm-lock.yaml", "yarn.lock"}, "pnpm install"},
		{"node", nil, ""},
		// go：仅 go.mod
		{"go", []string{"go.mod"}, "go mod download"},
		{"go", nil, ""},
		// java：maven 优先 gradle；mvnw/gradlew 包装器优先
		{"java", []string{"pom.xml"}, "mvn -q -DskipTests dependency:resolve"},
		{"java", []string{"pom.xml", "mvnw"}, "./mvnw -q -DskipTests dependency:resolve"},
		{"java", []string{"build.gradle"}, "gradle -q dependencies"},
		{"java", []string{"build.gradle.kts", "gradlew"}, "./gradlew -q dependencies"},
		{"java", nil, ""},
		// 无依赖管理的类型恒为空
		{"html", []string{"requirements.txt", "package.json", "go.mod"}, ""},
		{"custom", []string{"go.mod"}, ""},
		{"proxy", []string{"package.json"}, ""},
	}
	for _, c := range cases {
		dir := t.TempDir()
		for _, f := range c.files {
			touch(t, dir, f)
		}
		got := m.depCommand(Project{Type: c.typ, WorkDir: dir})
		if got != c.wantCmd {
			t.Errorf("depCommand(%s, %v) = %q, want %q", c.typ, c.files, got, c.wantCmd)
		}
	}
}

func TestCreateValidation(t *testing.T) {
	m := testManager(t)

	if _, err := m.Create(Project{Name: "", Type: "html", WorkDir: t.TempDir()}); err == nil {
		t.Error("empty name should fail")
	}
	if _, err := m.Create(Project{Name: "x", Type: "php", WorkDir: t.TempDir()}); err == nil {
		t.Error("invalid type should fail")
	}
	if _, err := m.Create(Project{Name: "x", Type: "html", WorkDir: t.TempDir(), Port: 70000}); err == nil {
		t.Error("port 70000 should fail")
	}
	if _, err := m.Create(Project{Name: "x", Type: "custom", WorkDir: t.TempDir(), Command: ""}); err == nil {
		t.Error("custom without command should fail")
	}
	// proxy 免启动命令要求
	pd, err := m.Create(Project{Name: "px", Type: "proxy", WorkDir: t.TempDir(), ProxyTarget: "http://127.0.0.1:9"})
	if err != nil {
		t.Fatalf("proxy create failed: %v", err)
	}
	if pd.Command != "" {
		t.Error("proxy should not get a default command")
	}
	// html 自动生成 index.html + 默认命令
	hd, err := m.Create(Project{Name: "site", Type: "html", WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if hd.Command != "nginx" {
		t.Errorf("html default command = %q, want nginx", hd.Command)
	}
	if _, err := os.Stat(filepath.Join(hd.WorkDir, "index.html")); err != nil {
		t.Error("index.html not auto-created")
	} else if b, _ := os.ReadFile(filepath.Join(hd.WorkDir, "index.html")); !strings.Contains(string(b), "site") {
		t.Error("index.html missing project name")
	}
	// custom 显式命令
	if _, err := m.Create(Project{Name: "c1", Type: "custom", WorkDir: t.TempDir(), Command: "sleep 1"}); err != nil {
		t.Fatalf("custom create failed: %v", err)
	}
}

func TestUpdateValidation(t *testing.T) {
	m := testManager(t)
	p, err := m.Create(Project{Name: "u1", Type: "custom", WorkDir: t.TempDir(), Command: "sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	// 不存在的 ID
	if err := m.Update(Project{ID: "nope", Name: "x", Type: "custom", WorkDir: t.TempDir(), Command: "x"}); err == nil {
		t.Error("update nonexistent should fail")
	}
	// 命令留空保留原值
	p2 := *p
	p2.Command = ""
	p2.Name = "u1-renamed"
	if err := m.Update(p2); err != nil {
		t.Fatal(err)
	}
	got := m.find(p.ID)
	if got.Command != "sleep 60" {
		t.Errorf("empty command should preserve old, got %q", got.Command)
	}
	if got.Name != "u1-renamed" {
		t.Errorf("name not updated: %q", got.Name)
	}
}

func TestActionProxyNoop(t *testing.T) {
	m := testManager(t)
	p, err := m.Create(Project{Name: "px2", Type: "proxy", WorkDir: t.TempDir(), ProxyTarget: "http://127.0.0.1:9"})
	if err != nil {
		t.Fatal(err)
	}
	// proxy 无本地进程：任何 action 都在类型判断处短路返回（含未知 action）
	for _, act := range []string{"start", "stop", "restart", "bogus"} {
		if err := m.Action(p.ID, act); err != nil {
			t.Errorf("proxy action %s: %v", act, err)
		}
	}
	if rs := m.running[p.ID]; rs != nil {
		t.Error("proxy should not spawn a process")
	}
	// 未知 action 在非 proxy 项目上应报错
	cp, err := m.Create(Project{Name: "c-bogus", Type: "custom", WorkDir: t.TempDir(), Command: "sleep 1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Action(cp.ID, "bogus"); err == nil {
		t.Error("unknown action on custom should fail")
	}
}

func TestCustomLifecycle(t *testing.T) {
	m := testManager(t)
	dir := t.TempDir()
	p, err := m.Create(Project{Name: "lc", Type: "custom", WorkDir: dir, Command: "sleep 60", Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Action(p.ID, "start"); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	defer func() {
		// 确保测试结束进程被清理
		_ = m.Action(p.ID, "stop")
	}()

	rs := m.running[p.ID]
	if rs == nil || rs.exited {
		t.Fatal("project should be running")
	}
	// pid 文件落盘
	if b, err := os.ReadFile(pidFile(dir)); err != nil || strings.TrimSpace(string(b)) != fmt.Sprint(rs.pid) {
		t.Errorf("pid file mismatch: %q err=%v", b, err)
	}
	// PANEL_PROJECT 环境变量标记：/proc 扫描应能找到项目进程。
	// 注意 rs.pid 是 sh 包装进程，部分 /bin/sh 会 fork 出真正的工作进程，
	// 二者都带该环境变量——断言"能扫到"而非"pid 相等"
	found := scanPanelProcs()[p.Name]
	if found == 0 {
		t.Fatal("scanPanelProcs should find the project process")
	}
	if !isPanelProjectProc(found, p.Name) {
		t.Error("isPanelProjectProc should recognize scanned pid")
	}
	// 重复启动应被拒绝
	if err := m.Action(p.ID, "start"); err == nil {
		t.Error("double start should fail")
	}
	// 日志接口可用
	if _, err := m.Log(p.ID); err != nil {
		t.Errorf("Log failed: %v", err)
	}
	// 停止
	if err := m.Action(p.ID, "stop"); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
	// sleep 60 被 TERM 后应退出；给 Wait goroutine 一点时间
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		ex := m.running[p.ID].exited
		m.mu.Unlock()
		if ex {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	m.mu.Lock()
	ex := m.running[p.ID].exited
	m.mu.Unlock()
	if !ex {
		t.Error("process should have exited after stop")
	}
}

func TestRunDepsNoop(t *testing.T) {
	m := testManager(t)
	// 无依赖标记文件的 python 项目 → depCommand 空 → 直接标记完成
	p, err := m.Create(Project{Name: "nd", Type: "python", WorkDir: t.TempDir(), Command: "python3 app.py"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.runDeps(*p); err != nil {
		t.Fatalf("runDeps failed: %v", err)
	}
	got := m.find(p.ID)
	if !got.DepsDone || got.DepsStatus != "ok" {
		t.Errorf("deps state = done:%v status:%q", got.DepsDone, got.DepsStatus)
	}
	// html/proxy/custom 同样无依赖
	for _, typ := range []string{"html", "custom", "proxy"} {
		pp, err := m.Create(Project{Name: "nd-" + typ, Type: typ, WorkDir: t.TempDir(),
			Command:     map[string]string{"html": "nginx", "custom": "sleep 1"}[typ],
			ProxyTarget: "http://127.0.0.1:9"})
		if err != nil {
			t.Fatalf("create %s: %v", typ, err)
		}
		if err := m.runDeps(*pp); err != nil {
			t.Errorf("runDeps %s: %v", typ, err)
		}
		if !m.find(pp.ID).DepsDone {
			t.Errorf("%s deps not marked done", typ)
		}
	}
}

func TestTailFileText(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "big.log")
	// 10KB 内容，tail 4KB 应只返回末尾
	content := strings.Repeat("a", 5120) + strings.Repeat("b", 5120)
	os.WriteFile(f, []byte(content), 0644)
	out, err := tailFileText(f, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 4096 || !strings.HasSuffix(out, strings.Repeat("b", 100)) {
		t.Fatalf("tail wrong: len=%d suffix=%q", len(out), out[len(out)-20:])
	}
	// 小文件原样返回
	os.WriteFile(f, []byte("short"), 0644)
	out, _ = tailFileText(f, 4096)
	if out != "short" {
		t.Fatalf("small file = %q", out)
	}
	// 不存在的文件报错
	if _, err := tailFileText(filepath.Join(dir, "nope"), 100); err == nil {
		t.Error("missing file should error")
	}
}

func TestSdkEnvNilSafe(t *testing.T) {
	m := testManager(t) // sdk=nil
	// 无 SDK 引用 → nil
	if env := m.sdkEnv(Project{Type: "python"}); env != nil {
		t.Error("no sdk ref should give nil env")
	}
	// 有 SDK 引用但 sdk.Manager 为 nil → nil
	if env := m.sdkEnv(Project{Type: "python", SDK: "python/3.12"}); env != nil {
		t.Error("nil sdk manager should give nil env")
	}
}
