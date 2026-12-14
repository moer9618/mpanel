package files

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) *Manager {
	t.Helper()
	root := t.TempDir()
	// 预置：普通文件、子目录、越狱 symlink、目录内 symlink
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0644)
	os.MkdirAll(filepath.Join(root, "sub", "deep"), 0755)
	os.WriteFile(filepath.Join(root, "sub", "b.txt"), []byte("world"), 0644)
	os.Symlink("/etc", filepath.Join(root, "evil-link"))
	os.Symlink("../a.txt", filepath.Join(root, "sub", "inner-link"))
	return NewManager(root)
}

func TestResolveBlocksTraversal(t *testing.T) {
	m := setup(t)
	for _, p := range []string{"../x", "../../etc/passwd", "a/../../b", "sub/../../.."} {
		if _, err := m.Resolve(p); err == nil {
			t.Fatalf("path %q should be rejected", p)
		}
	}
	// 词法合法但穿越 symlink 的路径：evil-link 指向 /etc
	if _, err := m.Resolve("evil-link/passwd"); err == nil {
		t.Fatal("symlink escape should be rejected")
	}
	// 目录内 symlink 指向 jail 内文件应解析成功
	if _, err := m.Resolve("sub/inner-link"); err != nil {
		t.Fatalf("in-jail symlink should resolve: %v", err)
	}
}

func TestListReadWrite(t *testing.T) {
	m := setup(t)
	ents, _, err := m.List(".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name)
	}
	joined := strings.Join(names, ",")
	for _, want := range []string{"a.txt", "sub"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("list missing %s: %v", want, names)
		}
	}

	if err := m.WriteFile("new.txt", "data"); err != nil {
		t.Fatal(err)
	}
	content, _, _, err := m.ReadFile("new.txt")
	if err != nil || content != "data" {
		t.Fatalf("readback failed: %v %q", err, content)
	}
	if _, err := m.Stat("a.txt"); err != nil {
		t.Fatal(err)
	}
}

func TestWriteRejectsTraversal(t *testing.T) {
	m := setup(t)
	if err := m.WriteFile("../escape.txt", "x"); err == nil {
		t.Fatal("write outside jail should fail")
	}
	if err := m.Mkdir("../escape-dir"); err == nil {
		t.Fatal("mkdir outside jail should fail")
	}
}

func TestRenameTrashRestore(t *testing.T) {
	m := setup(t)
	if err := m.Rename("a.txt", "sub/renamed.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Stat("a.txt"); err == nil {
		t.Fatal("old path should be gone")
	}
	id, err := m.Trash("sub/renamed.txt", false)
	if err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatal("trash should return an id")
	}
	restored, err := m.Restore(id)
	if err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	if _, err := m.Stat(restored); err != nil {
		t.Fatalf("restored file missing at %q: %v", restored, err)
	}
}

func TestSearch(t *testing.T) {
	m := setup(t)
	res, err := m.Search(".", "b.txt", 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range res {
		if strings.HasSuffix(r.Path, "b.txt") {
			found = true
		}
	}
	if !found {
		t.Fatalf("search did not find b.txt: %+v", res)
	}
}
