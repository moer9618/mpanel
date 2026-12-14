package soft

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MirrorOption is one selectable mirror preset.
type MirrorOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// osRelease parses /etc/os-release key=value pairs.
func osRelease() map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return out
	}
	for _, ln := range strings.Split(string(data), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if i := strings.Index(ln, "="); i > 0 {
			v := strings.Trim(strings.TrimSpace(ln[i+1:]), `"`)
			out[strings.TrimSpace(ln[:i])] = v
		}
	}
	return out
}

func distroID() string {
	return osRelease()["ID"]
}

// Mirrors returns the mirror presets available for the detected PM/distro.
func (m *Manager) Mirrors() map[string]interface{} {
	info := map[string]interface{}{
		"pm": m.PM, "distro": distroID(),
		"supported": false, "options": []MirrorOption{}, "current": "",
	}
	var opts []MirrorOption
	switch m.PM {
	case "apt":
		if id := distroID(); id == "debian" || id == "ubuntu" {
			info["supported"] = true
			opts = []MirrorOption{
				{"official", "官方镜像"}, {"aliyun", "阿里云"},
				{"tuna", "清华大学"}, {"ustc", "中科大"},
			}
			info["current"] = detectAptMirror()
			info["current_host"] = detectAptHost()
		}
	case "apk":
		if distroID() == "alpine" {
			info["supported"] = true
			opts = []MirrorOption{
				{"official", "官方镜像"}, {"aliyun", "阿里云"}, {"tuna", "清华大学"},
			}
			info["current"] = detectApkMirror()
		}
	case "dnf", "yum":
		switch distroID() {
		case "centos", "rocky", "almalinux", "fedora":
			info["supported"] = true
			opts = []MirrorOption{
				{"aliyun", "阿里云"}, {"tuna", "清华大学"}, {"ustc", "中科大"},
			}
		}
	}
	info["options"] = opts

	m.mu.Lock()
	if t := m.tasks["mirror"]; t != nil {
		info["task"] = map[string]interface{}{
			"status": t.Status, "action": t.Action,
			"output": t.Output, "started_at": t.StartedAt,
		}
	}
	m.mu.Unlock()
	return info
}

// SwitchMirror rewrites the package sources for the chosen preset, then
// refreshes package metadata asynchronously.
func (m *Manager) SwitchMirror(id string) error {
	info := m.Mirrors()
	if info["supported"] != true {
		return fmt.Errorf("当前系统不支持一键换源（%s / %s）", m.PM, distroID())
	}
	var opt *MirrorOption
	for i, o := range info["options"].([]MirrorOption) {
		if o.ID == id {
			opt = &info["options"].([]MirrorOption)[i]
			break
		}
	}
	if opt == nil {
		return fmt.Errorf("未知镜像 %q", id)
	}

	m.mu.Lock()
	if t, ok := m.tasks["mirror"]; ok && t.Status == "running" {
		m.mu.Unlock()
		return fmt.Errorf("换源正在执行中，请等待完成")
	}
	t := &Task{Status: "running", Action: "mirror:" + id, StartedAt: time.Now().Unix()}
	m.tasks["mirror"] = t
	m.mu.Unlock()

	go func() {
		var cmds [][]string
		var err error
		switch m.PM {
		case "apt":
			err = applyAptMirror(opt.ID)
			cmds = [][]string{{"apt-get", "update"}}
		case "apk":
			err = applyApkMirror(opt.ID)
			cmds = [][]string{{"apk", "update"}}
		default:
			err = applyYumMirror(opt.ID)
			if m.PM == "dnf" {
				cmds = [][]string{{"dnf", "clean", "all"}, {"dnf", "makecache"}}
			} else {
				cmds = [][]string{{"yum", "clean", "all"}, {"yum", "makecache"}}
			}
		}
		m.finishMirror(t, err, cmds)
	}()
	return nil
}

func (m *Manager) finishMirror(t *Task, applyErr error, cmds [][]string) {
	var buf bytes.Buffer
	if applyErr != nil {
		buf.WriteString("[错误] " + applyErr.Error() + "\n")
	}
	for _, c := range cmds {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		cmd := exec.CommandContext(ctx, c[0], c[1:]...)
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		err := cmd.Run()
		cancel()
		if err != nil {
			buf.WriteString("\n[错误] " + strings.Join(c, " ") + ": " + err.Error() + "\n")
		}
	}
	out := buf.String()
	if len(out) > maxOutput {
		out = out[len(out)-maxOutput:]
	}
	m.mu.Lock()
	if applyErr != nil || strings.Contains(out, "[错误]") {
		t.Status = "error"
	} else {
		t.Status = "done"
	}
	t.Output = out
	m.mu.Unlock()
}

// ---------- apt ----------

var aptMirrorHosts = map[string]string{
	"aliyun": "mirrors.aliyun.com",
	"tuna":   "mirrors.tuna.tsinghua.edu.cn",
	"ustc":   "mirrors.ustc.edu.cn",
}

// aptSourceText concatenates /etc/apt/sources.list and every
// sources.list.d/*.list|*.sources file (deb822 format included).
func aptSourceText() string {
	var b strings.Builder
	if data, err := os.ReadFile("/etc/apt/sources.list"); err == nil {
		b.Write(data)
	}
	if entries, err := os.ReadDir("/etc/apt/sources.list.d"); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasSuffix(name, ".list") || strings.HasSuffix(name, ".sources") {
				if data, err := os.ReadFile("/etc/apt/sources.list.d/" + name); err == nil {
					b.Write(data)
				}
			}
		}
	}
	return b.String()
}

func detectAptMirror() string {
	s := aptSourceText()
	for _, h := range []string{"aliyun", "tuna", "ustc"} {
		if strings.Contains(s, aptMirrorHosts[h]) {
			return h
		}
	}
	// 只看主归档域名：security.debian.org/ubuntu.com 常作为安全更新独立源
	// 出现，自定义主镜像搭配它很正常，不能据此判官方
	for _, h := range []string{"deb.debian.org", "archive.ubuntu.com"} {
		if strings.Contains(s, h) {
			return "official"
		}
	}
	return "custom"
}

// detectAptHost returns the first repository host found in apt sources,
// used to display something meaningful for non-preset mirrors.
func detectAptHost() string {
	re := regexp.MustCompile(`https?://([^\s"'/]+)`)
	if m := re.FindStringSubmatch(aptSourceText()); len(m) > 1 {
		return m[1]
	}
	return ""
}

func applyAptMirror(id string) error {
	rel := osRelease()
	codename := rel["VERSION_CODENAME"]
	if codename == "" {
		return fmt.Errorf("无法获取系统版本代号（VERSION_CODENAME）")
	}
	var host string
	if id == "official" {
		if rel["ID"] == "ubuntu" {
			host = "archive.ubuntu.com"
		} else {
			host = "deb.debian.org"
		}
	} else {
		host = aptMirrorHosts[id]
	}
	if host == "" {
		return fmt.Errorf("未知 apt 镜像 %q", id)
	}

	var b strings.Builder
	if rel["ID"] == "ubuntu" {
		sec := host
		if id == "official" {
			sec = "security.ubuntu.com"
		}
		for _, suite := range []string{codename, codename + "-updates"} {
			fmt.Fprintf(&b, "deb http://%s/ubuntu %s main restricted universe multiverse\n", host, suite)
		}
		fmt.Fprintf(&b, "deb http://%s/ubuntu %s-security main restricted universe multiverse\n", sec, codename)
	} else {
		fw := ""
		switch codename {
		case "bookworm", "trixie", "forky", "sid":
			fw = " non-free-firmware"
		}
		comps := "main contrib non-free" + fw
		for _, suite := range []string{codename, codename + "-updates"} {
			fmt.Fprintf(&b, "deb http://%s/debian %s %s\n", host, suite, comps)
		}
		fmt.Fprintf(&b, "deb http://%s/debian-security %s-security %s\n", host, codename, comps)
	}

	// backup existing sources
	bak := fmt.Sprintf("/etc/apt/panel-mirror-backup-%d", time.Now().Unix())
	os.MkdirAll(bak, 0o755)
	if data, err := os.ReadFile("/etc/apt/sources.list"); err == nil {
		os.WriteFile(filepath.Join(bak, "sources.list"), data, 0o644)
	}
	if entries, err := os.ReadDir("/etc/apt/sources.list.d"); err == nil {
		os.MkdirAll(filepath.Join(bak, "sources.list.d"), 0o755)
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if data, err := os.ReadFile("/etc/apt/sources.list.d/" + e.Name()); err == nil {
				os.WriteFile(filepath.Join(bak, "sources.list.d", e.Name()), data, 0o644)
			}
		}
	}
	// move aside .list/.sources fragments so only our sources.list applies
	if entries, err := os.ReadDir("/etc/apt/sources.list.d"); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasSuffix(name, ".list") || strings.HasSuffix(name, ".sources") {
				os.Rename("/etc/apt/sources.list.d/"+name,
					filepath.Join(bak, "sources.list.d", name))
			}
		}
	}
	return os.WriteFile("/etc/apt/sources.list", []byte(b.String()), 0o644)
}

// ---------- apk ----------

var apkMirrorBases = map[string]string{
	"official": "https://dl-cdn.alpinelinux.org",
	"aliyun":   "https://mirrors.aliyun.com",
	"tuna":     "https://mirrors.tuna.tsinghua.edu.cn",
}

func detectApkMirror() string {
	data, err := os.ReadFile("/etc/apk/repositories")
	if err != nil {
		return ""
	}
	s := string(data)
	for _, h := range []string{"aliyun", "tuna"} {
		if strings.Contains(s, h) {
			return h
		}
	}
	if strings.Contains(s, "dl-cdn.alpinelinux.org") {
		return "official"
	}
	return "custom"
}

func applyApkMirror(id string) error {
	base := apkMirrorBases[id]
	if base == "" {
		return fmt.Errorf("未知 apk 镜像 %q", id)
	}
	verData, err := os.ReadFile("/etc/alpine-release")
	if err != nil {
		return fmt.Errorf("无法读取 /etc/alpine-release: %w", err)
	}
	ver := strings.TrimSpace(string(verData)) // e.g. v3.19
	content := fmt.Sprintf("%s/alpine/%s/main\n%s/alpine/%s/community\n", base, ver, base, ver)

	bak := fmt.Sprintf("/etc/apk/repositories.panel-bak-%d", time.Now().Unix())
	if data, err := os.ReadFile("/etc/apk/repositories"); err == nil {
		os.WriteFile(bak, data, 0o644)
	}
	return os.WriteFile("/etc/apk/repositories", []byte(content), 0o644)
}

// ---------- yum / dnf ----------

var yumMirrorBases = map[string]map[string]string{
	"aliyun": {"centos": "https://mirrors.aliyun.com/centos",
		"rocky":     "https://mirrors.aliyun.com/rocky",
		"almalinux": "https://mirrors.aliyun.com/almalinux",
		"fedora":    "https://mirrors.aliyun.com/fedora"},
	"tuna": {"centos": "https://mirrors.tuna.tsinghua.edu.cn/centos",
		"rocky":     "https://mirrors.tuna.tsinghua.edu.cn/rocky",
		"almalinux": "https://mirrors.tuna.tsinghua.edu.cn/almalinux",
		"fedora":    "https://mirrors.tuna.tsinghua.edu.cn/fedora"},
	"ustc": {"centos": "https://mirrors.ustc.edu.cn/centos",
		"rocky":     "https://mirrors.ustc.edu.cn/rockos",
		"almalinux": "https://mirrors.ustc.edu.cn/almalinux",
		"fedora":    "https://mirrors.ustc.edu.cn/fedora"},
}

// yumRepoPaths maps repo section ids to baseurl paths relative to the
// mirror root. $releasever/$basearch are expanded by yum/dnf itself.
var yumRepoPaths = map[string]string{
	"baseos":         "$releasever/BaseOS/$basearch",
	"appstream":      "$releasever/AppStream/$basearch",
	"extras":         "$releasever/extras/$basearch",
	"extras-common":  "$releasever/extras/$basearch",
	"powertools":     "$releasever/powertools/$basearch",
	"updates":        "$releasever/updates/$basearch",
	"fedora":         "releases/$releasever/Everything/$basearch",
	"fedora-updates": "updates/$releasever/Everything/$basearch",
}

func applyYumMirror(id string) error {
	bases, ok := yumMirrorBases[id]
	if !ok {
		return fmt.Errorf("未知 yum/dnf 镜像 %q", id)
	}
	base, ok := bases[distroID()]
	if !ok {
		return fmt.Errorf("镜像 %s 不支持 %s", id, distroID())
	}
	entries, err := os.ReadDir("/etc/yum.repos.d")
	if err != nil {
		return fmt.Errorf("无法读取 /etc/yum.repos.d: %w", err)
	}
	changed := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".repo") {
			continue
		}
		p := "/etc/yum.repos.d/" + name
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		out, didChange := rewriteRepoFile(string(data), base)
		if !didChange {
			continue
		}
		// one-time backup next to the file
		bak := p + ".panel-bak"
		if _, err := os.Stat(bak); os.IsNotExist(err) {
			os.WriteFile(bak, data, 0o644)
		}
		if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
			return err
		}
		changed++
	}
	if changed == 0 {
		return fmt.Errorf("没有匹配到可切换的仓库文件（/etc/yum.repos.d/*.repo）")
	}
	return nil
}

// rewriteRepoFile comments out metalink/mirrorlist/baseurl lines inside
// sections whose id is in yumRepoPaths and injects a baseurl for the mirror.
func rewriteRepoFile(content, mirrorBase string) (string, bool) {
	lines := strings.Split(content, "\n")
	var out []string
	curMapped := false
	changed := false
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			id := strings.TrimSpace(strings.Trim(trimmed, "[]"))
			_, curMapped = yumRepoPaths[id]
			out = append(out, ln)
			if curMapped {
				out = append(out, "baseurl="+mirrorBase+"/"+yumRepoPaths[id])
				changed = true
			}
			continue
		}
		if curMapped && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			if i := strings.Index(trimmed, "="); i > 0 {
				key := strings.ToLower(strings.TrimSpace(trimmed[:i]))
				if key == "metalink" || key == "mirrorlist" || key == "baseurl" {
					out = append(out, "# panel-mirror: "+ln)
					changed = true
					continue
				}
			}
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n"), changed
}
