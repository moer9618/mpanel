package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"panel/internal/store"
)

// ---------- 系统设置 ----------

func putConfig(t *testing.T, s *Server, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("PUT", "/api/config", bytes.NewReader(b))
	w := httptest.NewRecorder()
	s.handlePutConfig(w, r)
	return w
}

func TestSiteFolderName(t *testing.T) {
	cases := map[string]string{
		"my site":     "my-site",
		"a/b\\c":      "a-b-c",
		"  spaced  ":  "spaced",
		"..dots..":    "dots",
		"---":         "",
		"normal_name": "normal_name",
		"a  b\tc":     "a-b-c",
	}
	for in, want := range cases {
		if got := siteFolderName(in); got != want {
			t.Errorf("siteFolderName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPutConfigValidation(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer func() {
		if db, err := st.DB(); err == nil {
			db.Close()
		}
	}()
	s := testServer(t, st)

	// sec_path 校验：4-64 位字母/数字/_-
	for _, bad := range []string{"abc", strings.Repeat("x", 65), "has space!!", "中文路径", "a/b"} {
		if w := putConfig(t, s, map[string]interface{}{"sec_path": bad}); w.Code != http.StatusBadRequest {
			t.Errorf("sec_path %q: want 400, got %d", bad, w.Code)
		}
	}
	// sec_err_code：400-599 或 444
	for _, bad := range []int{200, 399, 600, 0, -1} {
		if w := putConfig(t, s, map[string]interface{}{"sec_err_code": bad}); w.Code != http.StatusBadRequest {
			t.Errorf("sec_err_code %d: want 400, got %d", bad, w.Code)
		}
	}
	// lang 只允许 zh/en/空
	if w := putConfig(t, s, map[string]interface{}{"lang": "fr"}); w.Code != http.StatusBadRequest {
		t.Error("lang=fr should fail")
	}
	// 合法值应通过
	for _, body := range []map[string]interface{}{
		{"sec_path": "K3my8gS2e3rdSBEX"},
		{"sec_err_code": 444},
		{"sec_err_code": 503},
		{"lang": "zh"},
		{"lang": "en"},
		{"lang": ""},
		{"captcha": true},
	} {
		if w := putConfig(t, s, body); w.Code != http.StatusOK {
			t.Errorf("valid config %v: want 200, got %d %s", body, w.Code, w.Body.String())
		}
	}
	// 生效检查
	if s.cfg.SecPath != "" && len(s.cfg.SecPath) < 4 {
		t.Error("sec_path not applied")
	}
}

func TestBoolStr(t *testing.T) {
	if boolStr(true) != "true" || boolStr(false) != "false" {
		t.Error("boolStr mismatch")
	}
}

// ---------- Docker Compose ----------

func TestComposeFile(t *testing.T) {
	dir := t.TempDir()
	// 空目录 → 未找到
	if _, err := composeFile(dir); err == nil {
		t.Error("empty dir should fail")
	}
	// 相对路径 → 拒绝
	if _, err := composeFile("relative/path"); err == nil {
		t.Error("relative path should fail")
	}
	// 不存在目录 → 拒绝
	if _, err := composeFile(filepath.Join(dir, "nope")); err == nil {
		t.Error("missing dir should fail")
	}
	// compose.yaml 优先
	os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("v: 3"), 0644)
	os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("v: 2"), 0644)
	p, err := composeFile(dir)
	if err != nil || filepath.Base(p) != "compose.yaml" {
		t.Errorf("compose.yaml should win, got %q err=%v", p, err)
	}
	// 只有 docker-compose.yml 时能找到
	dir2 := t.TempDir()
	os.WriteFile(filepath.Join(dir2, "docker-compose.yml"), []byte("v: 2"), 0644)
	if p, err := composeFile(dir2); err != nil || filepath.Base(p) != "docker-compose.yml" {
		t.Errorf("docker-compose.yml not found: %q %v", p, err)
	}
	// compose.yml 也支持
	dir3 := t.TempDir()
	os.WriteFile(filepath.Join(dir3, "compose.yml"), []byte("v: 3"), 0644)
	if _, err := composeFile(dir3); err != nil {
		t.Error("compose.yml should be found")
	}
}

func TestComposeFileForEdit(t *testing.T) {
	dir := t.TempDir()
	// 无 compose 文件 → 返回默认 compose.yaml 路径（供新建）
	p, err := composeFileForEdit(dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p) != "compose.yaml" {
		t.Errorf("default edit path = %q", p)
	}
	// 已有文件 → 返回实际文件
	os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("x"), 0644)
	p, _ = composeFileForEdit(dir)
	if filepath.Base(p) != "docker-compose.yml" {
		t.Errorf("existing file should win, got %q", p)
	}
}

func TestJsonStr(t *testing.T) {
	cases := []struct {
		in   interface{}
		want string
	}{
		{"abc", "abc"},
		{float64(3.14), "3.14"},
		{float64(80), "80"},
		{true, "true"},
		{false, "false"},
		{nil, ""},
		{[]string{"a"}, "[a]"},
	}
	for _, c := range cases {
		if got := jsonStr(c.in); got != c.want {
			t.Errorf("jsonStr(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestComposeGet(t *testing.T) {
	m := map[string]interface{}{
		"Name":   "web",
		"Status": "",
		"Ports":  float64(8080),
	}
	if got := composeGet(m, "Name", "Container"); got != "web" {
		t.Errorf("first key = %q", got)
	}
	// 空字符串值应继续找下一个 key
	if got := composeGet(m, "Status", "State"); got != "" {
		t.Errorf("empty value should skip, got %q", got)
	}
	// 数字转字符串
	if got := composeGet(m, "Ports"); got != "8080" {
		t.Errorf("Ports = %q", got)
	}
	// 全缺 → 空
	if got := composeGet(m, "Nope", "Nada"); got != "" {
		t.Errorf("missing keys = %q", got)
	}
}

func TestParseComposePS(t *testing.T) {
	// JSON 数组格式（compose ps --format json）
	out := `[{"Name":"web","Service":"web","State":"running","Status":"Up 2h","Image":"nginx","Ports":"0.0.0.0:80->80/tcp","Health":"healthy","Project":"myapp","ExitCode":0}]`
	services, raw := parseComposePS([]byte(out))
	if len(services) != 1 {
		t.Fatalf("want 1 service, got %d", len(services))
	}
	s := services[0]
	for k, want := range map[string]string{"name": "web", "service": "web", "state": "running", "status": "Up 2h", "image": "nginx", "ports": "0.0.0.0:80->80/tcp", "health": "healthy", "project": "myapp"} {
		if s[k] != want {
			t.Errorf("service[%q] = %v, want %q", k, s[k], want)
		}
	}
	if raw == "" {
		t.Error("raw should be preserved")
	}

	// NDJSON 格式（每行一个 JSON）
	ndjson := "{\"Name\":\"a\",\"State\":\"running\"}\n{\"Name\":\"b\",\"State\":\"exited\"}\n"
	services, _ = parseComposePS([]byte(ndjson))
	if len(services) != 2 {
		t.Fatalf("NDJSON: want 2, got %d", len(services))
	}

	// 空输入 → nil
	if s, _ := parseComposePS([]byte("  \n")); s != nil {
		t.Error("empty input should give nil")
	}
	// 纯文本垃圾 → nil + raw 保留
	if s, raw := parseComposePS([]byte("not json at all")); s != nil || raw == "" {
		t.Error("garbage should give nil services + raw")
	}
}

func TestNormComposeServicesFallbackKeys(t *testing.T) {
	// docker compose ls --format json 的字段名不同（Container/Service/Status）
	list := []map[string]interface{}{
		{"Container": "c1", "Service": "svc", "Status": "running", "Publishers": []interface{}{map[string]interface{}{"PublishedPort": 80}}},
	}
	out := normComposeServices(list)
	if len(out) != 1 {
		t.Fatal("want 1")
	}
	if out[0]["name"] != "c1" || out[0]["service"] != "svc" {
		t.Errorf("fallback keys not mapped: %+v", out[0])
	}
	// Publishers 兜底 ports
	if out[0]["ports"] == "" {
		t.Error("Publishers should fill ports")
	}
}

func TestComposeActionArgs(t *testing.T) {
	cases := []struct {
		action, service string
		want            []string
		wantErr         bool
	}{
		{"up", "", []string{"up", "-d"}, false},
		{"up", "web", []string{"up", "-d", "web"}, false},
		{"upbuild", "", []string{"up", "-d", "--build"}, false},
		{"upbuild", "db", []string{"up", "-d", "--build", "db"}, false},
		{"update", "", []string{"up", "-d", "--pull", "always"}, false},
		{"down", "", []string{"down"}, false},
		{"down", "web", nil, true}, // down 不支持指定服务
		{"restart", "web", []string{"restart", "web"}, false},
		{"stop", "", []string{"stop"}, false},
		{"start", "", []string{"start"}, false},
		{"pull", "", []string{"pull"}, false},
		{"rm", "", nil, true}, // 未知操作
		{"", "", nil, true},   // 空 action
		{"UP", "", nil, true}, // 大小写敏感
	}
	for _, c := range cases {
		args, err := composeActionArgs(c.action, c.service)
		if c.wantErr {
			if err == nil {
				t.Errorf("%s/%s should error", c.action, c.service)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s/%s unexpected error: %v", c.action, c.service, err)
			continue
		}
		if strings.Join(args, " ") != strings.Join(c.want, " ") {
			t.Errorf("%s/%s = %v, want %v", c.action, c.service, args, c.want)
		}
	}
}
