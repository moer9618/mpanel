// Package files implements a jailed file manager rooted at a configured directory.
package files

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	maxReadSize    = 2 << 20  // 2 MiB for text preview
	maxWriteSize   = 8 << 20  // 8 MiB for text writes
	maxUploadSize  = 4 << 30  // 4 GiB for uploads
	maxFormMemory  = 32 << 20 // multipart parts kept in memory; rest spills to temp files
	recycleDirName = ".panel-recycle"
	recycleMaxAge  = 30 * 24 * time.Hour
)

// Entry describes one directory entry.
type Entry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir"`
	Size      int64  `json:"size"`
	Mode      string `json:"mode"`
	Perm      string `json:"perm"`  // octal, e.g. "0644"
	Owner     string `json:"owner"` // user name
	Group     string `json:"group"` // group name
	Uid       int    `json:"uid"`
	Gid       int    `json:"gid"`
	Abs       string `json:"abs"` // absolute filesystem path (Stat only)
	ModTime   string `json:"mod_time"`
	IsSymlink bool   `json:"is_symlink"`
}

// Manager performs file operations confined to Root.
// root 是以 Root 为根的 *os.Root：所有文件操作经由它进行，
// 内核层面（openat2 RESOLVE_BENEATH）阻止 symlink 越狱，
// 消除 resolve() 词法检查与实际打开之间的 TOCTOU 窗口。
type Manager struct {
	Root string
	root *os.Root
	mu   sync.Mutex
}

// Resolve 返回 rel 在根目录内解析后的绝对路径（含 symlink 越狱校验），
// 供需要绕过 Manager 方法直接操作文件的调用方使用。
func (m *Manager) Resolve(rel string) (string, error) { return m.resolve(rel) }

func NewManager(root string) *Manager {
	if root == "" {
		root = "/"
	}
	abs, err := filepath.Abs(root)
	if err == nil {
		root = abs
	}
	root = filepath.Clean(root)
	// 配置的根目录不存在（如目录被移动）时回退到 /，避免整个文件模块不可用
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		root = "/"
	}
	rt, err := os.OpenRoot(root)
	if err != nil {
		// OpenRoot 理论上不会失败（root 已确认是目录），兜底用 /
		rt, _ = os.OpenRoot("/")
		root = "/"
	}
	return &Manager{Root: root, root: rt}
}

// mkdirAllRel 等价 os.MkdirAll：os.Root(Mkdir) 逐级创建，已存在则跳过。
func (m *Manager) mkdirAllRel(rel string) error {
	if rel == "" || rel == "." {
		return nil
	}
	cur := ""
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		if err := m.root.Mkdir(cur, 0o755); err != nil && !os.IsExist(err) {
			return err
		}
	}
	return nil
}

// renameRel 等价 rename：os.Root(Rename) 在 go1.24 尚不可用，
// 回退 resolve()+os.Rename——rename 本身的 TOCTOU 残余窗口很小
// （需在两次系统调用间完成 symlink 交换），可接受。
func (m *Manager) renameRel(src, dst string) error {
	sa, err := m.resolve(filepath.Join(m.Root, src))
	if err != nil {
		return err
	}
	da, err := m.resolve(filepath.Join(m.Root, dst))
	if err != nil {
		return err
	}
	return os.Rename(sa, da)
}

// relPath 把用户路径转成 jail 内的相对路径（仅词法检查）。
// 绝对路径必须落在 Root 内；返回 "." 表示根目录本身。
// symlink 安全由 os.Root 在打开时保证，这里不需要 EvalSymlinks。
func (m *Manager) relPath(p string) (string, error) {
	if p == "" {
		p = "."
	}
	var rel string
	if filepath.IsAbs(p) {
		r, err := filepath.Rel(m.Root, filepath.Clean(p))
		if err != nil {
			return "", err
		}
		rel = r
	} else {
		rel = filepath.Clean(p)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes root")
	}
	return rel, nil
}

// resolve converts a user-supplied path into an absolute path inside Root.
// Relative paths are interpreted relative to Root.
func (m *Manager) resolve(p string) (string, error) {
	if p == "" {
		p = "."
	}
	var abs string
	if filepath.IsAbs(p) {
		abs = filepath.Clean(p)
	} else {
		abs = filepath.Join(m.Root, p)
	}
	// lexical jail check（Root="/" 时所有绝对路径都在 jail 内）
	rootSep := m.Root
	if rootSep != "/" {
		rootSep += string(os.PathSeparator)
	}
	if abs != m.Root && !strings.HasPrefix(abs, rootSep) {
		return "", fmt.Errorf("path escapes root")
	}
	// symlink-aware check: resolve the deepest existing ancestor so that
	// writes through symlinked directories cannot escape the jail either.
	real := m.resolveExisting(abs)
	if real != "" {
		rootReal, err := filepath.EvalSymlinks(m.Root)
		if err == nil {
			rootSep := rootReal
			if rootSep != "/" {
				rootSep += string(os.PathSeparator)
			}
			if real != rootReal && !strings.HasPrefix(real, rootSep) {
				return "", fmt.Errorf("path escapes root via symlink")
			}
		}
		// use the resolved path when the target itself exists
		if _, err := os.Lstat(abs); err == nil {
			abs = real
		}
	}
	return abs, nil
}

// resolveExisting returns the symlink-resolved form of p: it follows
// symlinks (including broken ones, via Readlink) and resolves the deepest
// existing ancestor, re-appending the non-existent tail. Returns "" when
// the path cannot be resolved at all.
func (m *Manager) resolveExisting(p string) string {
	tail := []string{}
	cur := p
	for i := 0; i < 40; i++ {
		fi, err := os.Lstat(cur)
		if err == nil {
			if fi.Mode()&os.ModeSymlink == 0 {
				break // existing non-symlink: ancestors resolved by EvalSymlinks below
			}
			tgt, err := os.Readlink(cur)
			if err != nil {
				return ""
			}
			if !filepath.IsAbs(tgt) {
				tgt = filepath.Join(filepath.Dir(cur), tgt)
			}
			cur = filepath.Clean(tgt)
			continue
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
	real, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return ""
	}
	for _, seg := range tail {
		real = filepath.Join(real, seg)
	}
	return real
}

// List returns the entries of a directory, sorted directories-first then by name.
func (m *Manager) List(dir string) ([]Entry, string, error) {
	rel, err := m.relPath(dir)
	if err != nil {
		return nil, "", err
	}
	df, err := m.root.Open(rel)
	if err != nil {
		return nil, "", err
	}
	fis, err := df.ReadDir(-1)
	df.Close()
	if err != nil {
		return nil, "", err
	}
	entries := make([]Entry, 0, len(fis))
	for _, fi := range fis {
		if rel == "." && fi.Name() == recycleDirName {
			continue
		}
		info, err := fi.Info()
		if err != nil {
			continue
		}
		isLink := fi.Type()&os.ModeSymlink != 0
		size := info.Size()
		isDir := info.IsDir()
		if isLink {
			if tgt, err := m.root.Stat(filepath.Join(rel, fi.Name())); err == nil {
				isDir = tgt.IsDir()
				size = tgt.Size()
			}
		}
		owner, group, uid, gid := fileOwnerGroup(info)
		entries = append(entries, Entry{
			Name:      fi.Name(),
			Path:      fi.Name(),
			IsDir:     isDir,
			Size:      size,
			Mode:      info.Mode().String(),
			Perm:      fmt.Sprintf("%04o", info.Mode().Perm()),
			Owner:     owner,
			Group:     group,
			Uid:       uid,
			Gid:       gid,
			ModTime:   info.ModTime().Format(time.RFC3339),
			IsSymlink: isLink,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	// parent path for UI breadcrumb/back
	parent := ""
	if rel != "." {
		if d := filepath.Dir(rel); d != "." {
			parent = d
		}
	}
	return entries, parent, nil
}

// Search walks dir recursively and returns entries whose name contains
// keyword (case-insensitive), up to maxResults. Symlinked directories are
// not traversed and unreadable subtrees are skipped.
func (m *Manager) Search(dir, keyword string, maxResults int) ([]Entry, error) {
	relDir, err := m.relPath(dir)
	if err != nil {
		return nil, err
	}
	if info, err := m.root.Stat(relDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("not a directory")
	}
	if maxResults <= 0 {
		maxResults = 500
	}
	kw := strings.ToLower(keyword)
	out := []Entry{}
	m.searchWalk(relDir, kw, &out, maxResults)
	if len(out) >= maxResults {
		out = out[:maxResults]
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Path) < strings.ToLower(out[j].Path)
	})
	return out, nil
}

// searchWalk 深度优先遍历 rel 目录（相对 root），收集文件名包含 kw 的条目。
// symlink 目录不递归；回收站目录跳过；单个条目出错跳过不中断。
func (m *Manager) searchWalk(rel, kw string, out *[]Entry, maxResults int) {
	df, err := m.root.Open(rel)
	if err != nil {
		return
	}
	fis, err := df.ReadDir(-1)
	df.Close()
	if err != nil {
		return
	}
	for _, fi := range fis {
		if len(*out) >= maxResults {
			return
		}
		name := fi.Name()
		childRel := filepath.Join(rel, name)
		isLink := fi.Type()&os.ModeSymlink != 0
		info, err := fi.Info()
		if err != nil {
			continue
		}
		isDir := info.IsDir()
		size := info.Size()
		if isLink {
			if tgt, err := m.root.Stat(childRel); err == nil {
				isDir = tgt.IsDir()
				size = tgt.Size()
			}
		}
		// 只递归真实目录（symlink 目录不跟随，防越狱/死循环）
		if isDir && !isLink {
			if childRel == recycleDirName {
				continue // 跳过根级回收站
			}
			m.searchWalk(childRel, kw, out, maxResults)
			continue
		}
		if !strings.Contains(strings.ToLower(name), kw) {
			continue
		}
		owner, group, uid, gid := fileOwnerGroup(info)
		*out = append(*out, Entry{
			Name:      name,
			Path:      filepath.ToSlash(childRel),
			IsDir:     isDir,
			Size:      size,
			Mode:      info.Mode().String(),
			Perm:      fmt.Sprintf("%04o", info.Mode().Perm()),
			Owner:     owner,
			Group:     group,
			Uid:       uid,
			Gid:       gid,
			ModTime:   info.ModTime().Format(time.RFC3339),
			IsSymlink: isLink,
		})
	}
}

// ReadFile returns file content as text if it looks like text.
func (m *Manager) ReadFile(path string) (content string, size int64, truncated bool, err error) {
	rel, err := m.relPath(path)
	if err != nil {
		return "", 0, false, err
	}
	info, err := m.root.Stat(rel)
	if err != nil {
		return "", 0, false, err
	}
	if info.IsDir() {
		return "", 0, false, fmt.Errorf("is a directory")
	}
	f, err := m.root.Open(rel)
	if err != nil {
		return "", 0, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxReadSize+1))
	if err != nil {
		return "", 0, false, err
	}
	size = info.Size()
	truncated = int64(len(data)) > maxReadSize
	if truncated {
		data = data[:maxReadSize]
	}
	if isBinary(data) {
		return "", size, truncated, fmt.Errorf("binary file")
	}
	return string(data), size, truncated, nil
}

// WriteFile writes content to path, creating parent dirs is NOT done.
func (m *Manager) WriteFile(path, content string) error {
	if len(content) > maxWriteSize {
		return fmt.Errorf("content too large (max %d bytes)", maxWriteSize)
	}
	rel, err := m.relPath(path)
	if err != nil {
		return err
	}
	if info, err := m.root.Stat(rel); err == nil && info.IsDir() {
		return fmt.Errorf("is a directory")
	}
	f, err := m.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Mkdir creates a directory (and parents).
func (m *Manager) Mkdir(path string) error {
	rel, err := m.relPath(path)
	if err != nil {
		return err
	}
	return m.mkdirAllRel(rel)
}

// Rename moves/renames a file or directory.
func (m *Manager) Rename(from, to string) error {
	src, err := m.relPath(from)
	if err != nil {
		return err
	}
	dst, err := m.relPath(to)
	if err != nil {
		return err
	}
	if _, err := m.root.Stat(src); err != nil {
		return err
	}
	return m.renameRel(src, dst)
}

// CopyInto copies a file or directory into dir, auto-renaming on conflict.
// Returns the destination absolute path.
func (m *Manager) CopyInto(from, dir string) (string, error) {
	src, err := m.relPath(from)
	if err != nil {
		return "", err
	}
	dstDir, err := m.relPath(dir)
	if err != nil {
		return "", err
	}
	info, err := m.root.Stat(src)
	if err != nil {
		return "", err
	}
	base := filepath.Base(src)
	dst := filepath.Join(dstDir, base)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; ; i++ {
		if _, err := m.root.Stat(dst); os.IsNotExist(err) {
			break
		} else if err != nil {
			return "", err
		}
		if i > 999 {
			return "", fmt.Errorf("同名文件过多")
		}
		dst = filepath.Join(dstDir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
	}
	if info.IsDir() {
		err = m.copyDirRel(src, dst)
	} else {
		err = m.copyFileRel(src, dst, info.Mode().Perm())
	}
	if err != nil {
		return "", err
	}
	return filepath.Join(m.Root, dst), nil
}

func (m *Manager) copyFileRel(src, dst string, mode os.FileMode) error {
	in, err := m.root.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := m.mkdirAllRel(filepath.Dir(dst)); err != nil {
		return err
	}
	out, err := m.root.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	// os.Root 无 Chmod：resolve 后操作（残余 TOCTOU 仅影响权限位，风险可接受）
	abs, err := m.resolve(filepath.Join(m.Root, dst))
	if err != nil {
		return err
	}
	return os.Chmod(abs, mode)
}

func (m *Manager) copyDirRel(src, dst string) error {
	if err := m.mkdirAllRel(dst); err != nil {
		return err
	}
	df, err := m.root.Open(src)
	if err != nil {
		return err
	}
	fis, err := df.ReadDir(-1)
	df.Close()
	if err != nil {
		return err
	}
	for _, fi := range fis {
		childSrc := filepath.Join(src, fi.Name())
		childDst := filepath.Join(dst, fi.Name())
		info, err := fi.Info()
		if err != nil {
			continue
		}
		if info.IsDir() {
			if err := m.copyDirRel(childSrc, childDst); err != nil {
				return err
			}
			continue
		}
		// symlink 按普通文件复制目标内容（os.Root 内 Stat 会跟随）
		if err := m.copyFileRel(childSrc, childDst, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

type recycleItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	OrigPath  string `json:"orig_path"`
	IsDir     bool   `json:"is_dir"`
	Size      int64  `json:"size"`
	DeletedAt int64  `json:"deleted_at"`
}

func (m *Manager) recycleDir() string   { return filepath.Join(m.Root, recycleDirName) }
func (m *Manager) recycleIndex() string { return filepath.Join(m.recycleDir(), "index.json") }

func (m *Manager) loadRecycleLocked() []recycleItem {
	data, err := os.ReadFile(m.recycleIndex())
	if err != nil {
		return nil
	}
	var items []recycleItem
	_ = json.Unmarshal(data, &items)
	return items
}

func (m *Manager) saveRecycleLocked(items []recycleItem) error {
	if err := os.MkdirAll(m.recycleDir(), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.recycleIndex(), data, 0o644)
}

func (m *Manager) purgeRecycleLocked() {
	items := m.loadRecycleLocked()
	if len(items) == 0 {
		return
	}
	cut := time.Now().Add(-recycleMaxAge).Unix()
	kept := items[:0]
	for _, it := range items {
		if it.DeletedAt > 0 && it.DeletedAt < cut {
			_ = os.RemoveAll(filepath.Join(m.recycleDir(), it.ID))
			continue
		}
		kept = append(kept, it)
	}
	if len(kept) != len(items) {
		_ = m.saveRecycleLocked(kept)
	}
}

func (m *Manager) dirSizeRel(rel string) int64 {
	var total int64
	var walk func(r string)
	walk = func(r string) {
		df, err := m.root.Open(r)
		if err != nil {
			return
		}
		fis, err := df.ReadDir(-1)
		df.Close()
		if err != nil {
			return
		}
		for _, fi := range fis {
			if fi.IsDir() {
				walk(filepath.Join(r, fi.Name()))
				continue
			}
			if info, err := fi.Info(); err == nil {
				total += info.Size()
			}
		}
	}
	walk(rel)
	return total
}

// Trash moves path into the recycle bin instead of deleting it permanently.
func (m *Manager) Trash(path string, force bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeRecycleLocked()
	rel, err := m.relPath(path)
	if err != nil {
		return "", err
	}
	rec := recycleDirName
	if rel == "." || rel == rec || strings.HasPrefix(rel, rec+"/") {
		return "", fmt.Errorf("不能删除根目录或回收站")
	}
	info, err := m.root.Stat(rel)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		if df, err := m.root.Open(rel); err == nil {
			entries, err := df.ReadDir(-1)
			df.Close()
			if err != nil {
				return "", err
			}
			if len(entries) > 0 && !force {
				return "", fmt.Errorf("directory not empty; pass force=true to delete recursively")
			}
		}
	}
	size := info.Size()
	if info.IsDir() {
		size = m.dirSizeRel(rel)
	}
	if err := m.mkdirAllRel(rec); err != nil {
		return "", err
	}
	id := fmt.Sprintf("%d", time.Now().UnixNano())
	if err := m.renameRel(rel, filepath.Join(rec, id)); err != nil {
		return "", err
	}
	items := m.loadRecycleLocked()
	items = append(items, recycleItem{
		ID: id, Name: info.Name(), OrigPath: filepath.ToSlash(rel),
		IsDir: info.IsDir(), Size: size, DeletedAt: time.Now().Unix(),
	})
	if err := m.saveRecycleLocked(items); err != nil {
		return "", err
	}
	return id, nil
}

// RecycleList returns recycle-bin entries, purging expired ones first.
func (m *Manager) RecycleList() ([]recycleItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgeRecycleLocked()
	items := m.loadRecycleLocked()
	sort.Slice(items, func(i, j int) bool { return items[i].DeletedAt > items[j].DeletedAt })
	return items, nil
}

func (m *Manager) findRecycleLocked(id string) (int, recycleItem, error) {
	if strings.ContainsAny(id, "/\\") || id == "" || id == "." || id == ".." {
		return -1, recycleItem{}, fmt.Errorf("invalid recycle id")
	}
	items := m.loadRecycleLocked()
	for i, it := range items {
		if it.ID == id {
			return i, it, nil
		}
	}
	return -1, recycleItem{}, fmt.Errorf("回收站项目不存在")
}

// Restore moves a recycle-bin item back to its original path.
func (m *Manager) Restore(id string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx, it, err := m.findRecycleLocked(id)
	if err != nil {
		return "", err
	}
	srcRel := filepath.Join(recycleDirName, it.ID)
	dstRel, err := m.relPath(it.OrigPath)
	if err != nil {
		return "", err
	}
	if _, err := m.root.Stat(dstRel); err == nil {
		return "", fmt.Errorf("目标已存在: %s", it.OrigPath)
	}
	if err := m.mkdirAllRel(filepath.Dir(dstRel)); err != nil {
		return "", err
	}
	if err := m.renameRel(srcRel, dstRel); err != nil {
		return "", err
	}
	items := m.loadRecycleLocked()
	items = append(items[:idx], items[idx+1:]...)
	if err := m.saveRecycleLocked(items); err != nil {
		return "", err
	}
	return it.OrigPath, nil
}

// DeleteForever permanently removes a recycle-bin item.
func (m *Manager) DeleteForever(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx, it, err := m.findRecycleLocked(id)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(m.recycleDir(), it.ID)); err != nil {
		return err
	}
	items := m.loadRecycleLocked()
	items = append(items[:idx], items[idx+1:]...)
	return m.saveRecycleLocked(items)
}

// EmptyRecycle permanently removes every recycle-bin item.
func (m *Manager) EmptyRecycle() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.RemoveAll(m.recycleDir()); err != nil {
		return err
	}
	return m.saveRecycleLocked([]recycleItem{})
}

// Download streams a file to w.
func (m *Manager) Download(w http.ResponseWriter, r *http.Request, path string) error {
	rel, err := m.relPath(path)
	if err != nil {
		return err
	}
	info, err := m.root.Stat(rel)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("is a directory")
	}
	f, err := m.root.Open(rel)
	if err != nil {
		return err
	}
	defer f.Close()
	name := filepath.Base(rel)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	_, err = io.Copy(w, f)
	return err
}

// Upload stores an uploaded file inside dir. The filename is sanitized.
func (m *Manager) Upload(r *http.Request, dir string) (string, int64, error) {
	dirRel, err := m.relPath(dir)
	if err != nil {
		return "", 0, err
	}
	info, err := m.root.Stat(dirRel)
	if err != nil || !info.IsDir() {
		return "", 0, fmt.Errorf("upload target is not a directory")
	}
	if err := r.ParseMultipartForm(maxFormMemory); err != nil {
		return "", 0, fmt.Errorf("parse multipart: %w", err)
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return "", 0, fmt.Errorf("missing file field: %w", err)
	}
	defer file.Close()
	name := filepath.Base(header.Filename)
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "", 0, fmt.Errorf("invalid filename")
	}
	// name contains no path separators，dst 恒在 dirRel 直接子级
	dstRel := filepath.Join(dirRel, name)
	// 同名文件默认拒绝覆盖（防止误传毁数据），前端确认后带 overwrite=1 重试
	if _, err := m.root.Lstat(dstRel); err == nil && r.URL.Query().Get("overwrite") != "1" {
		return "", 0, fmt.Errorf("file already exists: %s", name)
	}
	// 先写同目录临时文件再原子 rename：可覆盖正在运行的二进制（避免 ETXTBSY），
	// 也不会留下半截文件
	tmpRel := dstRel + ".panel-uploading"
	out, err := m.root.OpenFile(tmpRel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", 0, err
	}
	defer func() {
		out.Close()
		if err != nil {
			_ = m.root.Remove(tmpRel)
		}
	}()
	n, err := io.Copy(out, io.LimitReader(file, maxUploadSize+1))
	if err != nil {
		return "", 0, err
	}
	if n > maxUploadSize {
		return "", 0, fmt.Errorf("file too large (max %d bytes)", maxUploadSize)
	}
	if err := out.Close(); err != nil {
		return "", 0, err
	}
	if err := m.renameRel(tmpRel, dstRel); err != nil {
		return "", 0, err
	}
	return filepath.Join(m.Root, dstRel), n, nil
}

// Stat returns metadata for a single path.
func (m *Manager) Stat(path string) (*Entry, error) {
	rel, err := m.relPath(path)
	if err != nil {
		return nil, err
	}
	info, err := m.root.Stat(rel)
	if err != nil {
		return nil, err
	}
	abs := filepath.Join(m.Root, rel)
	owner, group, uid, gid := fileOwnerGroup(info)
	return &Entry{
		Name:    filepath.Base(rel),
		Path:    rel,
		IsDir:   info.IsDir(),
		Size:    info.Size(),
		Mode:    info.Mode().String(),
		Perm:    fmt.Sprintf("%04o", info.Mode().Perm()),
		Owner:   owner,
		Group:   group,
		Uid:     uid,
		Gid:     gid,
		Abs:     abs,
		ModTime: info.ModTime().Format(time.RFC3339),
	}, nil
}

// Chmod changes permission bits of a file or directory.
func (m *Manager) Chmod(path, perm string) error {
	abs, err := m.resolve(path)
	if err != nil {
		return err
	}
	mode, err := strconv.ParseUint(perm, 8, 32)
	if err != nil {
		return fmt.Errorf("invalid permission %q (expect octal like 755)", perm)
	}
	return os.Chmod(abs, os.FileMode(mode))
}

// Compress packs path into an archive next to it. zip/7z support password via 7z;
// tar/tar.gz do not support encryption.
// Compress/Extract 通过 tar/7z 子进程操作 abs 路径：入口已经过 resolve 校验，
// 但子进程不在 os.Root 沙箱内，打包过程中目录内容被替换（symlink 交换）
// 仍存在理论上的 TOCTOU 残留——需本地写权限配合，风险可控，如需彻底隔离
// 只能放弃外部工具改用纯 Go 实现。
func (m *Manager) Compress(path, format, password string) (string, error) {
	abs, err := m.resolve(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(abs); err != nil {
		return "", err
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "zip"
	}
	parent := filepath.Dir(abs)
	base := filepath.Base(abs)
	var out string
	switch format {
	case "zip":
		out = filepath.Join(parent, base+".zip")
	case "7z":
		out = filepath.Join(parent, base+".7z")
	case "tar":
		out = filepath.Join(parent, base+".tar")
	case "targz", "tar.gz", "tgz":
		out = filepath.Join(parent, base+".tar.gz")
	default:
		return "", fmt.Errorf("不支持的压缩格式 %q", format)
	}
	switch format {
	case "zip", "7z":
		t := "zip"
		if format == "7z" {
			t = "7z"
		}
		args := []string{"a", "-t" + t, "-y"}
		if password != "" {
			args = append(args, "-p"+password)
		}
		args = append(args, out, base)
		cmd := exec.Command("7z", args...)
		cmd.Dir = parent
		if b, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("压缩失败: %s", strings.TrimSpace(string(b)))
		}
	default:
		if password != "" {
			return "", fmt.Errorf("tar 压缩不支持密码，请使用 zip/7z")
		}
		flag := "-cf"
		if format != "tar" {
			flag = "-czf"
		}
		cmd := exec.Command("tar", flag, out, base)
		cmd.Dir = parent
		if b, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("压缩失败: %s", strings.TrimSpace(string(b)))
		}
	}
	return out, nil
}

// Extract unpacks an archive. mode "current" extracts into the archive's own
// directory; any other mode creates a new sibling directory named after the archive.
func (m *Manager) Extract(path, password, mode string, overwrite bool) (string, error) {
	abs, err := m.resolve(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(abs); err != nil {
		return "", err
	}
	name := filepath.Base(abs)
	lower := strings.ToLower(name)
	destBase := ""
	for _, suf := range []string{".tar.gz", ".tgz", ".tar", ".zip", ".7z", ".rar"} {
		if strings.HasSuffix(lower, suf) {
			destBase = name[:len(name)-len(suf)]
			break
		}
	}
	if destBase == "" {
		return "", fmt.Errorf("不支持的压缩格式: %s", name)
	}
	baseDir := filepath.Dir(abs)
	var dest string
	if mode == "current" {
		dest = baseDir
	} else {
		dest = filepath.Join(baseDir, destBase)
		if _, err := os.Stat(dest); err == nil {
			found := false
			for i := 1; i <= 999 && !found; i++ {
				cand := filepath.Join(baseDir, fmt.Sprintf("%s-extracted-%d", destBase, i))
				if _, err := os.Stat(cand); os.IsNotExist(err) {
					dest = cand
					found = true
				}
			}
			if !found {
				dest = filepath.Join(baseDir, destBase+"-extracted")
			}
		}
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return "", err
	}
	isTar := strings.HasSuffix(lower, ".tar") || strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz")
	if isTar {
		if password != "" {
			return "", fmt.Errorf("tar 压缩包不支持密码解压")
		}
		args := []string{"-xf", abs, "-C", dest}
		if !overwrite {
			args = append(args, "--keep-old-files")
		}
		cmd := exec.Command("tar", args...)
		if b, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("解压失败: %s", strings.TrimSpace(string(b)))
		}
		return dest, nil
	}
	args := []string{"x", "-y", "-o" + dest}
	if !overwrite {
		args = append(args, "-aos")
	}
	if password != "" {
		args = append(args, "-p"+password)
	}
	args = append(args, abs)
	cmd := exec.Command("7z", args...)
	if b, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("解压失败: %s", strings.TrimSpace(string(b)))
	}
	return dest, nil
}

func isBinary(data []byte) bool {
	n := len(data)
	if n > 8000 {
		n = 8000
	}
	for i := 0; i < n; i++ {
		if data[i] == 0 {
			return true
		}
	}
	return !utf8.Valid(data[:n])
}
