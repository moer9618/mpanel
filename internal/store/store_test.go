package store

import (
	"path/filepath"
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if db, err := st.DB(); err == nil {
			db.Close()
		}
	})
	return st
}

func TestSettings(t *testing.T) {
	st := openTest(t)

	// 不存在的 key
	if _, ok, err := st.GetSettingOK("nope"); err != nil || ok {
		t.Fatalf("missing key should return ok=false, got ok=%v err=%v", ok, err)
	}
	// GetSetting 对缺失 key 返回空串不报错；存在性判断用 GetSettingOK
	if v, err := st.GetSetting("nope"); err != nil || v != "" {
		t.Fatalf("GetSetting missing = %q %v", v, err)
	}

	if err := st.SetSetting("k1", "v1"); err != nil {
		t.Fatal(err)
	}
	v, ok, err := st.GetSettingOK("k1")
	if err != nil || !ok || v != "v1" {
		t.Fatalf("get failed: %q %v %v", v, ok, err)
	}
	// 覆盖
	st.SetSetting("k1", "v2")
	if v, _, _ := st.GetSettingOK("k1"); v != "v2" {
		t.Fatalf("overwrite failed: %q", v)
	}
	// loginfails 场景：JSON 大字段往返
	big := `{"1.2.3.4":{"f":3,"l":1700000000}}`
	st.SetSetting("loginfails", big)
	if v, _, _ := st.GetSettingOK("loginfails"); v != big {
		t.Fatal("json roundtrip failed")
	}
}

func TestUsers(t *testing.T) {
	st := openTest(t)

	if err := st.UpsertUserPassword("admin", "hash1"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertUserPassword("admin", "hash2"); err != nil {
		t.Fatal(err)
	} // upsert 覆盖
	u, err := st.UserByName("admin")
	if err != nil || u.PasswordHash != "hash2" {
		t.Fatalf("upsert/lookup failed: %+v %v", u, err)
	}
	if n, _ := st.UserCount(); n != 1 {
		t.Fatalf("user count = %d, want 1", n)
	}
	if _, err := st.UserByName("ghost"); err == nil {
		t.Fatal("unknown user should error")
	}

	if err := st.RenameUser("admin", "root"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UserByName("admin"); err == nil {
		t.Fatal("old name should be gone")
	}
	if u, err := st.UserByName("root"); err != nil || u.PasswordHash != "hash2" {
		t.Fatalf("rename lost data: %+v %v", u, err)
	}

	users, err := st.ListUsernames()
	if err != nil || len(users) != 1 || users[0] != "root" {
		t.Fatalf("ListUsernames = %v err=%v", users, err)
	}
}

func TestAuditAndExec(t *testing.T) {
	st := openTest(t)

	st.AddAudit(Audit{Time: 100, User: "admin", Action: "login", Detail: "d", IP: "1.1.1.1"})
	st.AddAudit(Audit{Time: 200, User: "admin", Action: "file.write", Detail: "x"})
	list, err := st.AuditList(10)
	if err != nil || len(list) != 2 {
		t.Fatalf("audit list: %v %d", err, len(list))
	}
	// 应按时间倒序（新在前）
	if list[0].Time != 200 {
		t.Fatalf("audit order wrong: %+v", list[0])
	}
	if got, _ := st.AuditList(1); len(got) != 1 {
		t.Fatal("limit not respected")
	}

	st.AddExecRecord(ExecRecord{Command: "ls", Stdout: "out", ExitCode: 0, CreatedAtMs: 1})
	hist, err := st.ExecHistory(10)
	if err != nil || len(hist) != 1 || hist[0].Command != "ls" {
		t.Fatalf("exec history: %v %+v", err, hist)
	}
}
