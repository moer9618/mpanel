// Package sdk manages downloadable language runtimes (Python/Node/Go/JDK)
// stored under <data>/sdks/<type>/<version>/. Projects reference a runtime
// via their SDK field ("type/version") and get its bin dir prepended to PATH.
package sdk

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SDKDef is one downloadable runtime version.
type SDKDef struct {
	Version string `json:"version"`
	Name    string `json:"name"`
	URL     string `json:"-"` // empty => resolved dynamically
}

var httpClient = &http.Client{Timeout: 10 * time.Minute}

// catalog returns available versions per type. python is resolved lazily
// from the python-build-standalone latest release.
func catalog(ctx context.Context, typ string) ([]SDKDef, error) {
	switch typ {
	case "node":
		return []SDKDef{
			{Version: "v26.13.1", Name: "Node.js 26 LTS"},
			{Version: "v24.22.3", Name: "Node.js 24 LTS"},
			{Version: "v22.14.0", Name: "Node.js 22 LTS"},
			{Version: "v20.18.1", Name: "Node.js 20 LTS"},
			{Version: "v18.20.5", Name: "Node.js 18 LTS"},
		}, nil
	case "go":
		return []SDKDef{
			{Version: "1.23.4", Name: "Go 1.23"},
			{Version: "1.22.10", Name: "Go 1.22"},
			{Version: "1.21.13", Name: "Go 1.21"},
		}, nil
	case "python":
		return pythonVersions(ctx)
	case "java":
		return []SDKDef{
			{Version: "21", Name: "JDK 21 (Temurin)"},
			{Version: "17", Name: "JDK 17 (Temurin)"},
			{Version: "11", Name: "JDK 11 (Temurin)"},
		}, nil
	case "html":
		return nginxVersions(ctx)
	}
	return nil, fmt.Errorf("类型 %q 暂无可下载 SDK", typ)
}

// nginxVersions scrapes nginx.org download page for released versions.
// nginx ships no static binaries — installs compile from source tarball.
func nginxVersions(ctx context.Context) ([]SDKDef, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://nginx.org/en/download.html", nil)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("获取 Nginx 版本失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("nginx.org 返回 %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	re := regexp.MustCompile(`nginx-([0-9]+\.[0-9]+\.[0-9]+)\.tar\.gz`)
	seen := map[string]bool{}
	var out []SDKDef
	for _, m := range re.FindAllStringSubmatch(string(body), -1) {
		v := m[1]
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, SDKDef{Version: v, Name: "Nginx " + v + "（源码编译）"})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("未找到可用版本")
	}
	if len(out) > 5 {
		out = out[:5] // 只保留最近 5 个版本
	}
	return out, nil
}

// pythonVersions queries the latest python-build-standalone release for
// install_only tarballs (x86_64 linux gnu).
func pythonVersions(ctx context.Context) ([]SDKDef, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET",
		"https://api.github.com/repos/astral-sh/python-build-standalone/releases/latest", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("获取 Python 版本列表失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub API 返回 %d", resp.StatusCode)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&rel); err != nil {
		return nil, err
	}
	var out []SDKDef
	seen := map[string]bool{}
	for _, a := range rel.Assets {
		// cpython-3.12.7+20241016-x86_64-unknown-linux-gnu-install_only.tar.gz
		if !strings.Contains(a.Name, "x86_64-unknown-linux-gnu-install_only.tar.gz") {
			continue
		}
		// extract version like 3.12.7
		parts := strings.Split(a.Name, "-")
		if len(parts) < 2 {
			continue
		}
		ver := strings.TrimPrefix(parts[1], "cpython-")
		ver = strings.SplitN(ver, "+", 2)[0]
		if seen[ver] {
			continue
		}
		seen[ver] = true
		out = append(out, SDKDef{
			Version: ver, Name: "Python " + ver,
			URL: a.BrowserDownloadURL,
		})
	}
	sort.Slice(out, func(i, j int) bool { return versionLess(out[i].Version, out[j].Version) })
	return out, nil
}

func versionLess(a, b string) bool {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		var na, nb int
		fmt.Sscanf(pa[i], "%d", &na)
		fmt.Sscanf(pb[i], "%d", &nb)
		if na != nb {
			return na < nb
		}
	}
	return len(pa) < len(pb)
}

// downloadURL resolves the fetch URL for a type+version.
func downloadURL(ctx context.Context, typ, version string) (string, error) {
	defs, err := catalog(ctx, typ)
	if err != nil {
		return "", err
	}
	for _, d := range defs {
		key := d.Version
		if typ == "node" && !strings.HasPrefix(version, "v") {
			key = "v" + version
		}
		if key == version || d.Version == version {
			if d.URL != "" {
				return d.URL, nil
			}
			switch typ {
			case "node":
				v := strings.TrimPrefix(version, "v")
				return fmt.Sprintf("https://nodejs.org/dist/v%s/node-v%s-linux-x64.tar.gz", v, v), nil
			case "go":
				return fmt.Sprintf("https://go.dev/dl/go%s.linux-amd64.tar.gz", version), nil
			case "java":
				return fmt.Sprintf("https://api.adoptium.net/v3/binary/latest/%s/ga/linux/x64/jdk/hotspot/normal/eclipse", version), nil
			case "html":
				return fmt.Sprintf("https://nginx.org/download/nginx-%s.tar.gz", version), nil
			}
		}
	}
	return "", fmt.Errorf("版本 %s 不可用", version)
}

// ---------- manager ----------

type task struct {
	status string // running|done|error
	output []byte
}

// Manager handles SDK install state and downloads.
type Manager struct {
	root  atomic.Value // string: <root>/<type>/<version>
	mu    sync.Mutex
	tasks map[string]*task
}

func New(root string) *Manager {
	m := &Manager{tasks: map[string]*task{}}
	m.root.Store(root)
	return m
}

// SetRoot changes the install root at runtime (e.g. after config update).
func (m *Manager) SetRoot(root string) { m.root.Store(root) }

// Root returns the current install root.
func (m *Manager) Root() string { return m.root.Load().(string) }

func (m *Manager) dir(typ, ver string) string {
	return filepath.Join(m.Root(), typ, ver)
}

// Installed returns versions present on disk for a type.
func (m *Manager) Installed(typ string) []string {
	entries, err := os.ReadDir(filepath.Join(m.Root(), typ))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}

// systemProbes maps sdk type to {binary, args...} used to detect a
// system-installed runtime on PATH (apt/dnf installs etc.).
var systemProbes = map[string][]string{
	"node":   {"node", "--version"},
	"go":     {"go", "version"},
	"python": {"python3", "--version"},
	"java":   {"java", "-version"},
	"html":   {"nginx", "-v"},
}

// SystemVersion returns the version of a runtime installed on the system
// PATH, or "" if absent. Used for display only — projects keep using the
// implicit "系统默认" (PATH) resolution.
func SystemVersion(typ string) string {
	probe, ok := systemProbes[typ]
	if !ok || len(probe) == 0 {
		return ""
	}
	bin := probe[0]
	if _, err := exec.LookPath(bin); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// java -version prints to stderr; CombinedOutput covers both
	out, err := exec.CommandContext(ctx, bin, probe[1:]...).CombinedOutput()
	if err != nil && len(out) == 0 {
		return ""
	}
	return parseSysVersion(typ, string(out))
}

func parseSysVersion(typ, out string) string {
	f := strings.Fields(out)
	switch typ {
	case "node": // "v22.14.0"
		if len(f) > 0 {
			return f[0]
		}
	case "html": // nginx -v: "nginx version: nginx/1.24.0 (...)" on stderr
		for _, tok := range f {
			if v := strings.TrimPrefix(tok, "nginx/"); v != tok {
				return v
			}
		}
	case "go": // "go version go1.24.5 linux/amd64"
		if len(f) >= 3 {
			return f[2]
		}
	case "python": // "Python 3.13.5"
		if len(f) >= 2 {
			return f[1]
		}
	case "java": // openjdk version "21.0.8" 2025-...
		if i := strings.Index(out, `"`); i >= 0 {
			if j := strings.Index(out[i+1:], `"`); j > 0 {
				return out[i+1 : i+1+j]
			}
		}
	}
	return ""
}

// List returns catalog + installed + running task info for a type.
func (m *Manager) List(ctx context.Context, typ string) (map[string]interface{}, error) {
	avail, err := catalog(ctx, typ)
	if err != nil {
		return nil, err
	}
	installed := m.Installed(typ)
	instSet := map[string]bool{}
	for _, v := range installed {
		instSet[v] = true
	}
	var available []map[string]interface{}
	for _, d := range avail {
		key := d.Version
		if typ == "node" && !strings.HasPrefix(key, "v") {
			key = "v" + key
		}
		available = append(available, map[string]interface{}{
			"version": d.Version, "name": d.Name, "installed": instSet[key] || instSet[d.Version],
		})
	}
	m.mu.Lock()
	var running []string
	for k, t := range m.tasks {
		if strings.HasPrefix(k, typ+"/") && t.status == "running" {
			running = append(running, k)
		}
	}
	m.mu.Unlock()
	return map[string]interface{}{
		"type": typ, "available": available, "installed": installed,
		"downloading": running, "system": SystemVersion(typ),
	}, nil
}

// Download fetches and extracts a runtime asynchronously.
func (m *Manager) Download(ctx context.Context, typ, version string) error {
	key := typ + "/" + version
	m.mu.Lock()
	if t := m.tasks[key]; t != nil && t.status == "running" {
		m.mu.Unlock()
		return fmt.Errorf("该版本正在下载中")
	}
	t := &task{status: "running"}
	m.tasks[key] = t
	m.mu.Unlock()

	go func() {
		log := func(format string, a ...interface{}) {
			m.mu.Lock()
			defer m.mu.Unlock()
			t.output = append(t.output, []byte(fmt.Sprintf(format+"\n", a...))...)
			if len(t.output) > 64*1024 {
				t.output = append([]byte(nil), t.output[len(t.output)-64*1024:]...)
			}
		}
		if err := m.download(typ, version, log); err != nil {
			log("失败: %v", err)
			m.mu.Lock()
			t.status = "error"
			m.mu.Unlock()
			return
		}
		log("安装完成: %s/%s", typ, version)
		m.mu.Lock()
		t.status = "done"
		m.mu.Unlock()
	}()
	return nil
}

func (m *Manager) download(typ, version string, log func(string, ...interface{})) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	url, err := downloadURL(ctx, typ, version)
	if err != nil {
		return err
	}
	dest := m.dir(typ, version)
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("版本已安装")
	}
	os.RemoveAll(dest)

	tmp, err := os.CreateTemp("", "sdk-*.tar.gz")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	log("下载 %s", url)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := httpClient.Do(req)
	if err != nil {
		tmp.Close()
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		tmp.Close()
		return fmt.Errorf("下载失败 HTTP %d", resp.StatusCode)
	}
	written, err := io.Copy(tmp, resp.Body)
	tmp.Close()
	if err != nil {
		return err
	}
	log("下载完成 %.1f MB", float64(written)/1048576)

	log("解压中…")
	if err := extractTarGz(tmpPath, dest); err != nil {
		return err
	}
	// some tarballs nest everything under a single top dir (node-vX/, go/, jdk-*/);
	// hoist its contents if the dest itself has exactly one directory and nothing else.
	entries, _ := os.ReadDir(dest)
	if len(entries) == 1 && entries[0].IsDir() {
		sub := filepath.Join(dest, entries[0].Name())
		if hasBin(sub) || typ == "go" || typ == "html" {
			// move subdir contents up
			inner, _ := os.ReadDir(sub)
			for _, e := range inner {
				os.Rename(filepath.Join(sub, e.Name()), filepath.Join(dest, e.Name()))
			}
			os.Remove(sub)
		}
	}
	// nginx ships source only — compile into the version dir
	if typ == "html" {
		log("编译 nginx…")
		if err := buildNginx(dest, log); err != nil {
			return err
		}
	}
	return nil
}

// detectPM 返回系统包管理器名（apt/dnf/yum/apk），与 soft.detectPM 同逻辑。
func detectPM() string {
	for _, c := range []struct{ bin, name string }{
		{"apt-get", "apt"}, {"dnf", "dnf"}, {"yum", "yum"}, {"apk", "apk"},
	} {
		if _, err := exec.LookPath(c.bin); err == nil {
			return c.name
		}
	}
	return ""
}

// buildNginx compiles an extracted nginx source tree into dest via
// configure/make/make install (prefix=dest → sbin/nginx, conf/, html/).
func buildNginx(dest string, log func(string, ...interface{})) error {
	// best-effort build deps via system package manager (idempotent).
	// configure 需要: gcc make + pcre2/zlib/openssl 开发头文件
	switch pm := detectPM(); pm {
	case "apt":
		log("检查编译依赖…")
		exec.Command("apt-get", "install", "-y",
			"build-essential", "libpcre2-dev", "zlib1g-dev", "libssl-dev").Run()
	case "dnf", "yum":
		log("检查编译依赖…")
		exec.Command(pm, "install", "-y", "-q",
			"gcc", "make", "pcre2-devel", "zlib-devel", "openssl-devel").Run()
	case "apk":
		log("检查编译依赖…")
		exec.Command("apk", "add", "--no-cache",
			"gcc", "make", "pcre2-dev", "zlib-dev", "openssl-dev").Run()
	}
	run := func(args ...string) error {
		log("+ %s", strings.Join(args, " "))
		c := exec.Command(args[0], args[1:]...)
		c.Dir = dest
		out, err := c.CombinedOutput()
		if s := strings.TrimSpace(string(out)); s != "" {
			lines := strings.Split(s, "\n")
			if len(lines) > 15 {
				lines = append(lines[:15], "…(输出已截断)")
			}
			log("%s", strings.Join(lines, "\n"))
		}
		return err
	}
	jobs := strconv.Itoa(runtime.NumCPU())
	if err := run("./configure", "--prefix="+dest,
		"--with-http_ssl_module", "--with-http_v2_module", "--with-http_realip_module"); err != nil {
		return fmt.Errorf("configure 失败（缺少 gcc/make 或 -dev 依赖）: %w", err)
	}
	if err := run("make", "-j"+jobs); err != nil {
		return fmt.Errorf("make 失败: %w", err)
	}
	if err := run("make", "install"); err != nil {
		return fmt.Errorf("make install 失败: %w", err)
	}
	return nil
}

// hasBin reports whether dir contains a bin/ dir (checking one level deep).
func hasBin(dir string) bool {
	if st, err := os.Stat(filepath.Join(dir, "bin")); err == nil && st.IsDir() {
		return true
	}
	// one level deeper (e.g. extracted jdk-21+35/)
	subs, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, s := range subs {
		if s.IsDir() {
			if st, err := os.Stat(filepath.Join(dir, s.Name(), "bin")); err == nil && st.IsDir() {
				return true
			}
		}
	}
	return false
}

// extractTarGz extracts a .tar.gz into dest. If every entry shares a single
// top-level directory (node-vX/, go/, jdk-*/), that component is stripped;
// archives with files at the root (caddy) are extracted as-is.
func extractTarGz(src, dest string) error {
	strip, err := commonTopDir(src)
	if err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		rel := name
		if strip != "" {
			if name == strip {
				continue
			}
			if !strings.HasPrefix(name, strip+"/") {
				continue
			}
			rel = strings.TrimPrefix(name, strip+"/")
		}
		if rel == "" || strings.Contains(rel, "..") {
			continue
		}
		out := filepath.Join(dest, rel)
		switch hdr.Typeflag {
		case tar.TypeDir:
			os.MkdirAll(out, 0o755)
		case tar.TypeReg, 0: // 0 = legacy TypeRegA ('\x00')
			os.MkdirAll(filepath.Dir(out), 0o755)
			w, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				return err
			}
			if _, err := io.Copy(w, tr); err != nil {
				w.Close()
				return err
			}
			w.Close()
		case tar.TypeSymlink:
			os.MkdirAll(filepath.Dir(out), 0o755)
			os.Remove(out)
			// link target is relative to the original top dir; rewrite to strip it too
			link := hdr.Linkname
			if strip != "" && strings.HasPrefix(link, strip+"/") {
				link = strings.TrimPrefix(link, strip+"/")
			}
			os.Symlink(link, out)
		}
	}
}

// commonTopDir scans a tar.gz and returns the shared top-level directory
// name when every entry lives under one ("node-v20/", "go/", ...), else "".
func commonTopDir(src string) (string, error) {
	f, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	tops := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		parts := strings.SplitN(name, "/", 2)
		if len(parts) < 2 {
			// a root-level file means no common wrapper dir
			return "", nil
		}
		tops[parts[0]] = true
	}
	if len(tops) == 1 {
		for k := range tops {
			return k, nil
		}
	}
	return "", nil
}

// Delete removes an installed version directory.
func (m *Manager) Delete(typ, ver string) error {
	if typ == "" || ver == "" || strings.Contains(ver, "/") || strings.Contains(ver, "..") {
		return fmt.Errorf("参数无效")
	}
	return os.RemoveAll(m.dir(typ, ver))
}

// Status returns the download task state for type/version
// ("running"|"done"|"error"), "" if no such task exists.
func (m *Manager) Status(typ, ver string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.tasks[typ+"/"+ver]; t != nil {
		return t.status
	}
	return ""
}

// Log returns the tail of a download task.
func (m *Manager) Log(typ, ver string) (string, error) {
	key := typ + "/" + ver
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[key]
	if t == nil {
		return "", fmt.Errorf("没有下载任务")
	}
	return string(t.output), nil
}

// BinDir resolves the runtime bin directory for an installed sdk ref
// ("type/version"). Returns "" if not installed.
func (m *Manager) BinDir(sdkRef string) string {
	parts := strings.SplitN(sdkRef, "/", 2)
	if len(parts) != 2 {
		return ""
	}
	root := m.dir(parts[0], parts[1])
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return ""
	}
	// find the dir that actually contains bin/ (handles nested layouts)
	var found string
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if found != "" || err != nil || !d.IsDir() {
			return nil
		}
		if d.Name() == "bin" {
			found = filepath.Dir(path)
			return io.EOF // sentinel: stop walk
		}
		// don't descend more than 2 levels
		rel, _ := filepath.Rel(root, path)
		if strings.Count(rel, string(os.PathSeparator)) > 2 {
			return filepath.SkipDir
		}
		return nil
	})
	if found != "" {
		return filepath.Join(found, "bin")
	}
	// nginx installs to sbin/ (no bin/ dir)
	if parts[0] == "html" {
		if st, err := os.Stat(filepath.Join(root, "sbin", "nginx")); err == nil && !st.IsDir() {
			return filepath.Join(root, "sbin")
		}
	}
	return ""
}
