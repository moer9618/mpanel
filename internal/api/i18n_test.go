package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"panel/internal/config"
	"panel/internal/store"
)

func i18nServer(t *testing.T) *Server {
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
	return testServer(t, st)
}

func TestEffectiveLang(t *testing.T) {
	// config 显式指定 zh/en 优先
	for _, tc := range []struct{ cfg, want string }{
		{"zh", "zh"}, {"en", "en"},
	} {
		s := &Server{cfg: &config.Config{Lang: tc.cfg}}
		if got := s.effectiveLang(); got != tc.want {
			t.Errorf("Lang=%q → %q, want %q", tc.cfg, got, tc.want)
		}
	}
	// 非 zh/en 值 → 回退环境探测，结果必为 zh 或 en
	s := &Server{cfg: &config.Config{Lang: "fr"}}
	if got := s.effectiveLang(); got != "zh" && got != "en" {
		t.Errorf("invalid Lang fallback = %q", got)
	}
}

func TestErrMetaBilingual(t *testing.T) {
	codes := []int{400, 401, 403, 404, 405, 408, 429, 500, 502, 503, 418, 999}
	for _, code := range codes {
		_, zhTitle, zhMsg := errMeta(code, "zh")
		_, enTitle, enMsg := errMeta(code, "en")
		if zhTitle == "" || zhMsg == "" || enTitle == "" || enMsg == "" {
			t.Errorf("code %d: empty meta zh=(%q,%q) en=(%q,%q)", code, zhTitle, zhMsg, enTitle, enMsg)
		}
		// zh/en 内容应不同（同文案的代码点除外）
		if zhTitle == enTitle && zhMsg == enMsg {
			t.Logf("code %d has identical zh/en text: %q", code, zhTitle)
		}
	}
}

func TestErrPageHTML(t *testing.T) {
	for _, tc := range []struct {
		code      int
		lang      string
		wantClass string
	}{
		{404, "zh", "e4xx"}, {500, "en", "e5xx"}, {403, "zh", "e4xx"}, {502, "en", "e5xx"},
	} {
		html := errPageHTML(tc.code, tc.lang)
		if !strings.Contains(html, `class="box `+tc.wantClass+`"`) {
			t.Errorf("code %d lang %s: missing class %s", tc.code, tc.lang, tc.wantClass)
		}
		if !strings.Contains(html, `<html lang="`+tc.lang+`">`) {
			t.Errorf("code %d lang %s: html lang attr wrong", tc.code, tc.lang)
		}
	}
	// 4xx/5xx 分界
	if !strings.Contains(errPageHTML(499, "en"), "e4xx") {
		t.Error("499 should be e4xx")
	}
	if !strings.Contains(errPageHTML(500, "en"), "e5xx") {
		t.Error("500 should be e5xx")
	}
}

func TestStatusPage(t *testing.T) {
	html := statusPage("ok", 200, "ICON", "Title", "Msg", "en")
	for _, want := range []string{`<html lang="en">`, "ICON", "Title", "Msg", `class="box ok"`} {
		if !strings.Contains(html, want) {
			t.Errorf("statusPage missing %q", want)
		}
	}
}

func TestHandleLang(t *testing.T) {
	s := i18nServer(t)

	get := func() map[string]interface{} {
		w := httptest.NewRecorder()
		s.handleLang(w, httptest.NewRequest("GET", "/api/lang", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d", w.Code)
		}
		var resp map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 默认 → 合法值
	resp := get()
	lang, _ := resp["lang"].(string)
	if lang != "zh" && lang != "en" {
		t.Errorf("lang = %q, want zh or en", lang)
	}
	if _, ok := resp["captcha"]; !ok {
		t.Error("response missing captcha field")
	}

	// 配置覆盖生效
	s.cfg.Lang = "en"
	if got := get()["lang"]; got != "en" {
		t.Errorf("configured en → %v", got)
	}
	s.cfg.Lang = "zh"
	if got := get()["lang"]; got != "zh" {
		t.Errorf("configured zh → %v", got)
	}
}
