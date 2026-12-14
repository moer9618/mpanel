// Package proj manages user-registered web projects: static sites and
// long-running processes (Python/Node/Go/Java/etc.) with start/stop/
// restart and log capture.
package proj

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"panel/internal/cmdutil"
	"panel/internal/sdk"
	"panel/internal/util"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"

	"sort"
	"strings"
	"sync"
	"time"
)

// Project is a registered runnable project.
type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"` // html|python|node|go|java|custom
	WorkDir     string `json:"work_dir"`
	Port        int    `json:"port"`
	Command     string `json:"command"`
	SDK         string `json:"sdk"` // "type/version", e.g. "python/3.12.7"
	DepsDone    bool   `json:"deps_done"`
	DepsStatus  string `json:"deps_status"` // "" | running | ok | error
	DepsLog     string `json:"deps_log"`
	CreatedAt   int64  `json:"created_at"`
	ProxyDomain string `json:"proxy_domain"`  // 反向代理绑定的域名
	ForceSSL    bool   `json:"force_ssl"`     // 强制 HTTPS：80 跳转 443
	AutoRestart bool   `json:"auto_restart"`  // 崩溃自动重启
	WAFBlock    string `json:"waf_block"`     // IP 黑名单，逗号分隔
	WAFAllow    string `json:"waf_allow"`     // IP 白名单，逗号分隔
	WAFCustom   string `json:"waf_custom"`    // 自定义 nginx 指令（server 块内）
	WAFRegion   string `json:"waf_region"`    // 地区国家码，逗号分隔
	WAFRegionMd string `json:"waf_region_md"` // 地区模式 block=禁止名单 allow=仅允许名单
	WAFBlockAct string `json:"waf_block_act"` // 拦截动作 deny=403 | 503=返回503
	WAFBanTime  int    `json:"waf_bantime"`   // 超阈值自动封禁时长(秒)，0=不封禁
	ProxyTarget string `json:"proxy_target"`  // 反向代理目标地址（type=proxy 时使用，如 http://127.0.0.1:8080）
}

// ValidTypes lists supported project types.
var ValidTypes = []string{"html", "python", "node", "go", "java", "custom", "proxy"}

// DefaultCommands returns the suggested start command for a type.
// {port} is replaced with the configured port at launch.
func DefaultCommands() map[string]string {
	return map[string]string{
		"html":   "nginx",
		"python": "python3 app.py",
		"node":   "npm start",
		"go":     "go run .",
		"java":   "java -jar app.jar",
		"custom": "",
	}
}

// minimal mime.types so `nginx -c` serves correct Content-Type without
// depending on distro paths
const nginxMimeTypes = `types {
  text/html html htm;
  text/css css;
  application/javascript js mjs;
  application/json json map;
  application/wasm wasm;
  image/svg+xml svg;
  image/png png;
  image/jpeg jpg jpeg;
  image/gif gif;
  image/x-icon ico;
  image/webp webp;
  font/woff2 woff2;
  font/woff woff;
  text/plain txt;
}
default_type application/octet-stream;
`

func writeNginxConf(workDir string, port int) (string, error) {
	return writeNginxConfEx(workDir, port, "", "", "", "", "", "")
}

// writeNginxConf generates a minimal nginx config serving workDir on the
// given port, returning the conf path. pid/error_log/mime.types live inside
// workDir so the config is self-contained.
func writeNginxConfEx(workDir string, port int, block, allow, custom, region, regionMd, blockAct string) (string, error) {
	confPath := filepath.Join(workDir, ".panel-nginx.conf")
	mimePath := filepath.Join(workDir, ".panel-nginx.mime.types")
	q := util.ShQuote
	if err := os.WriteFile(mimePath, []byte(nginxMimeTypes), 0o644); err != nil {
		return "", err
	}
	// fail2ban 按站点封禁名单：不存在时创建空文件，nginx include 才能通过
	bansPath := wafBansPath(workDir)
	if _, err := os.Stat(bansPath); err != nil {
		_ = os.WriteFile(bansPath, []byte("# panel-waf auto bans\n"), 0o644)
	}
	waf := ""
	geoPath := filepath.Join(geoipDir(), "geoip-country.conf")
	geoBlock := ""
	if region != "" {
		if _, err := os.Stat(geoPath); err == nil {
			geoBlock = fmt.Sprintf("  geo $waf_country {\n    default ZZ;\n    include %s;\n  }\n", q(geoPath))
		}
	}
	serverWaf := ""
	if custom != "" {
		serverWaf += "    " + strings.ReplaceAll(custom, "\n", "\n    ") + "\n"
	}
	act := wafStatus(blockAct)
	// IP 黑白名单：全部为合法 IP/CIDR 时用 geo + if return（返回自定义拦截状态码）；
	// 否则退回 allow/deny 指令（固定 403）
	if allow != "" {
		if ents, ok := aclGeoEntries(allow); ok {
			waf += fmt.Sprintf("  geo $waf_allow { default 0; %s } # panel-waf-allow\n", ents)
			serverWaf += fmt.Sprintf("    if ($waf_allow = 0) { return %d; }\n", act)
		} else {
			for _, ip := range strings.Split(allow, ",") {
				if ip = strings.TrimSpace(ip); ip != "" {
					serverWaf += fmt.Sprintf("    allow %s;\n", ip)
				}
			}
			serverWaf += "    deny all;\n"
		}
	}
	if block != "" {
		if ents, ok := aclGeoEntries(block); ok {
			waf += fmt.Sprintf("  geo $waf_block { default 0; %s } # panel-waf-block\n", ents)
			serverWaf += fmt.Sprintf("    if ($waf_block) { return %d; }\n", act)
		} else {
			for _, ip := range strings.Split(block, ",") {
				if ip = strings.TrimSpace(ip); ip != "" {
					serverWaf += fmt.Sprintf("    deny %s;\n", ip)
				}
			}
		}
	}
	serverRegion := ""
	if region != "" && geoBlock != "" {
		codes := []string{}
		for _, c2 := range strings.Split(region, ",") {
			if c2 = strings.ToUpper(strings.TrimSpace(c2)); c2 != "" {
				codes = append(codes, c2)
			}
		}
		if len(codes) > 0 {
			op := "~*"
			if regionMd == "allow" {
				op = "!~*" // 仅允许名单内地区
			}
			serverRegion = fmt.Sprintf("    if ($waf_country %s \"^(%s)$\") { return %d; }\n", op, strings.Join(codes, "|"), act)
		}
	}
	conf := fmt.Sprintf(`pid %s;
error_log %s;
events { worker_connections 256; }
http {
%s%s  access_log %s;
  include %s;
  server {
    listen %d;
    # 站点可能经全局 nginx 反代（X-Real-IP），还原真实客户端地址，
    # 使 deny / geo 等按真实 IP 生效
    set_real_ip_from 127.0.0.1;
    set_real_ip_from ::1;
    real_ip_header X-Real-IP;
    real_ip_recursive on;
%s%s    include %s;
    root %s;
    index index.html;
    location / { try_files $uri $uri/ =404; }
  }
}
`, q(filepath.Join(workDir, ".panel-nginx.pid")),
		q(filepath.Join(workDir, ".panel-nginx-error.log")),
		geoBlock, waf, q(filepath.Join(workDir, "logs", "access.log")),
		q(mimePath), port, serverWaf, serverRegion, q(bansPath), q(workDir))
	return confPath, os.WriteFile(confPath, []byte(conf), 0o644)
}

// logBuf is a capped in-memory log (keeps the last 64 KiB).
type logBuf struct {
	mu  sync.Mutex
	buf []byte
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	if len(l.buf) > 64*1024 {
		l.buf = append([]byte(nil), l.buf[len(l.buf)-64*1024:]...)
	}
	return len(p), nil
}

func (l *logBuf) tail() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.buf)
}

type runState struct {
	cmd      *exec.Cmd
	log      *logBuf
	started  time.Time
	exited   bool
	exitErr  string
	exitCode int
	pid      int  // 进程 PID（adopted 时 cmd 为 nil，靠 pid 管理）
	adopted  bool // 面板重启后认领的孤儿进程
}

// Manager owns the project registry and running processes.
// WAFGlobals 全局 WAF 策略，由 api 层从 settings 注入
type WAFGlobals struct {
	Enabled   bool   // WAF 总开关，false 时所有站点不下发 WAF 指令
	Action    string // 拦截动作 deny|503|444，空=沿用站点配置
	BanTime   int    // 默认自动封禁时长(秒)，-1=永久，0=不封禁
	BanPerMin int    // 自动封禁触发阈值：同一 IP 每分钟请求次数（不含静态资源），0=默认300
}

type Manager struct {
	mu       sync.Mutex
	path     string
	projects []Project
	running  map[string]*runState
	sdk      *sdk.Manager
	defSDK   func(projType string) string // type-level default runtime ("type/version"), may be nil
	globals  func() WAFGlobals
	// AccessLogPath 返回站点 WAF 统计/封禁匹配的 access.log 路径；
	// 反代项目（ProxyDomain）返回空则回退 workDir 日志
	AccessLogPath func(*Project) string
	// BanReload 返回封禁名单变更后需要执行的 nginx reload shell 命令；
	// 仅对无独立 nginx 的反代项目返回非空（指向全局 nginx reload）
	BanReload func(*Project) string
}

// SetGlobals 注入全局 WAF 策略读取函数
func (m *Manager) SetGlobals(fn func() WAFGlobals) { m.globals = fn }

// Globals 返回当前全局策略（未注入时返回默认值）
func (m *Manager) Globals() WAFGlobals {
	if m.globals != nil {
		return m.globals()
	}
	return WAFGlobals{Enabled: true}
}

// SetAccessLogPath 注入站点 access.log 路径解析（反代项目指向全局 access 日志）
func (m *Manager) SetAccessLogPath(fn func(*Project) string) { m.AccessLogPath = fn }

// SetBanReload 注入反代项目封禁后的 nginx reload 命令解析
func (m *Manager) SetBanReload(fn func(*Project) string) { m.BanReload = fn }

// accessLogPath 返回站点实际 access.log 路径（反代项目优先用注入路径）
func (m *Manager) accessLogPath(p *Project) string {
	if m.AccessLogPath != nil {
		if lp := m.AccessLogPath(p); lp != "" {
			return lp
		}
	}
	return filepath.Join(p.WorkDir, "logs", "access.log")
}

// reloadSite 在封禁名单变更后重载对应 nginx：反代项目走全局 nginx，其余 HUP 站点进程
func (m *Manager) reloadSite(p *Project) {
	if p.ProxyDomain != "" && m.BanReload != nil {
		if cmd := m.BanReload(p); cmd != "" {
			_ = cmdutil.Run("sh", "-c", cmd+" || true")
			return
		}
	}
	hupSiteNginx(p.WorkDir)
}

// New loads (or creates) the project registry at path. sdkMgr/defSDK may be nil.
func New(path string, sdkMgr *sdk.Manager, defSDK func(string) string) *Manager {
	m := &Manager{path: path, running: map[string]*runState{}, sdk: sdkMgr, defSDK: defSDK}
	data, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(data, &m.projects)
	}
	// 先认领上次运行遗留的存活进程，再错峰自启动（避免重复拉起）
	m.recover()
	// 面板启动时自动拉起所有项目（后台错峰启动）
	for i, proj := range m.projects {
		go func(p Project, delay time.Duration) {
			time.Sleep(delay)
			if err := m.start(p); err != nil {
				// 启动失败写入项目日志便于排查
				if rs := m.running[p.ID]; rs != nil {
					rs.log.Write([]byte("自启动失败: " + err.Error() + "\n"))
				}
			}
		}(proj, time.Duration(i)*500*time.Millisecond)
	}
	go m.watchdog()
	return m
}

func (m *Manager) save() {
	data, _ := json.MarshalIndent(m.projects, "", "  ")
	_ = os.WriteFile(m.path, data, 0o600)
}

func validType(t string) bool {
	for _, v := range ValidTypes {
		if v == t {
			return true
		}
	}
	return false
}

// List returns all projects with runtime status.
func (m *Manager) List() []map[string]interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]map[string]interface{}, 0, len(m.projects))
	for _, p := range m.projects {
		item := map[string]interface{}{
			"id": p.ID, "name": p.Name, "type": p.Type,
			"work_dir": p.WorkDir, "port": p.Port, "command": p.Command,
			"proxy_domain": p.ProxyDomain, "force_ssl": p.ForceSSL, "auto_restart": p.AutoRestart,
			"proxy_target": p.ProxyTarget,
			"waf_block":    p.WAFBlock, "waf_allow": p.WAFAllow, "waf_custom": p.WAFCustom,
			"waf_region": p.WAFRegion, "waf_region_md": p.WAFRegionMd, "waf_bantime": p.WAFBanTime, "waf_block_act": p.WAFBlockAct,
			"created_at": p.CreatedAt, "status": "stopped",
			"deps_done": p.DepsDone, "deps_status": p.DepsStatus,
			"deps_log": p.DepsLog,
		}
		// 纯反代项目没有本地进程：配置了域名即视为运行中（nginx server 块生效）
		if p.Type == "proxy" {
			item["port"] = 0 // 端口无意义，避免旧数据残留的默认端口被展示
			if p.ProxyDomain != "" {
				item["status"] = "running"
				// 无本地进程可计时，显示自创建以来的时长（稳定值，不随刷新归零）
				item["uptime_sec"] = int(time.Since(time.Unix(p.CreatedAt, 0)).Seconds())
			}
		}
		// proxy 类型无本地进程，忽略 running 表中的残留状态
		if p.Type != "proxy" {
			if rs := m.running[p.ID]; rs != nil {
				if rs.exited {
					item["status"] = "exited"
					item["exit_error"] = rs.exitErr
					item["exit_code"] = rs.exitCode
				} else {
					item["status"] = "running"
					pid := rs.pid
					if pid == 0 && rs.cmd != nil && rs.cmd.Process != nil {
						pid = rs.cmd.Process.Pid
					}
					item["pid"] = pid
					item["uptime_sec"] = int(time.Since(rs.started).Seconds())
				}
			}
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["created_at"].(int64) < out[j]["created_at"].(int64) })
	return out
}

// watchdog 定期检查崩溃的项目并按 auto_restart 配置重启
var portFails = map[string]int{}

func (m *Manager) watchdog() {
	tk := time.NewTicker(15 * time.Second)
	defer tk.Stop()
	for range tk.C {
		m.mu.Lock()
		type item struct{ id string }
		var todo []item
		for id, rs := range m.running {
			for _, pr := range m.projects {
				if pr.ID != id || !pr.AutoRestart {
					continue
				}
				if rs.exited {
					todo = append(todo, item{id})
					continue
				}
				// 进程活着但端口不通（worker 崩溃/假死）也算宕机：连续 2 次探测失败才重启
				if pr.Type == "html" && pr.Port > 0 {
					conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", pr.Port), time.Second)
					if err != nil {
						portFails[id]++
						if portFails[id] >= 2 {
							todo = append(todo, item{id})
						}
					} else {
						conn.Close()
						portFails[id] = 0
					}
				}
			}
		}
		m.mu.Unlock()
		for _, t := range todo {
			portFails[t.id] = 0
			_ = m.Action(t.id, "restart")
		}
	}
}

// Create registers a new project.
func (m *Manager) Create(p Project) (*Project, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Type = strings.TrimSpace(p.Type)
	p.WorkDir = strings.TrimSpace(p.WorkDir)
	p.Command = strings.TrimSpace(p.Command)
	if p.Name == "" {
		return nil, fmt.Errorf("名称不能为空")
	}
	if !validType(p.Type) {
		return nil, fmt.Errorf("不支持的类型 %q", p.Type)
	}
	// proxy 类型无本地进程：工作目录缺省时自动生成（供封禁名单等落盘）
	if p.Type == "proxy" && p.WorkDir == "" {
		p.WorkDir = filepath.Join("/www", "panel-proxy", strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
				return r
			}
			return '-'
		}, p.Name))
	}
	if p.WorkDir == "" {
		return nil, fmt.Errorf("工作目录不能为空")
	}
	// 目录不存在时自动创建（含多级）
	if err := os.MkdirAll(p.WorkDir, 0755); err != nil {
		return nil, fmt.Errorf("创建工作目录失败: %v", err)
	}
	// HTML 站点自动生成默认 index.html
	if p.Type == "html" {
		idx := filepath.Join(p.WorkDir, "index.html")
		if _, err := os.Stat(idx); os.IsNotExist(err) {
			page := `<!DOCTYPE html>
<html lang="zh">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + p.Name + `</title>
<style>body{font-family:-apple-system,sans-serif;display:flex;align-items:center;justify-content:center;min-height:100vh;margin:0;background:#f5f7fa;color:#334155}main{text-align:center;background:#fff;padding:48px 64px;border-radius:12px;box-shadow:0 4px 20px rgba(0,0,0,.06)}h1{font-size:24px;margin:0 0 8px}p{color:#94a3b8;margin:0}</style>
</head>
<body><main><h1>` + p.Name + `</h1><p>站点创建成功</p></main></body>
</html>
`
			_ = os.WriteFile(idx, []byte(page), 0644)
		}
	}
	if p.Port < 0 || p.Port > 65535 {
		return nil, fmt.Errorf("端口无效")
	}
	if p.Command == "" {
		p.Command = DefaultCommands()[p.Type]
	}
	if p.Command == "" && p.Type != "proxy" {
		return nil, fmt.Errorf("启动命令不能为空")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p.ID = fmt.Sprintf("p%d", time.Now().UnixNano())
	p.CreatedAt = time.Now().Unix()
	m.projects = append(m.projects, p)
	m.save()
	return &p, nil
}

// Update edits an existing project. 运行中也允许保存——新配置在下次启动时生效。
func (m *Manager) Update(p Project) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.projects {
		if m.projects[i].ID == p.ID {
			p.Name = strings.TrimSpace(p.Name)
			p.Command = strings.TrimSpace(p.Command)
			p.WorkDir = strings.TrimSpace(p.WorkDir)
			p.ProxyTarget = strings.TrimSpace(p.ProxyTarget)
			// 命令留空保留原值（HTML 项目无命令字段）
			if p.Command == "" {
				p.Command = m.projects[i].Command
			}
			// 反代目标留空保留原值
			if p.ProxyTarget == "" {
				p.ProxyTarget = m.projects[i].ProxyTarget
			}
			if p.Name == "" || p.WorkDir == "" || (p.Command == "" && p.Type != "proxy") {
				return fmt.Errorf("名称、目录、命令不能为空")
			}
			if err := os.MkdirAll(p.WorkDir, 0755); err != nil {
				return fmt.Errorf("创建工作目录失败: %v", err)
			}
			if p.Port < 0 || p.Port > 65535 {
				return fmt.Errorf("端口无效")
			}
			p.CreatedAt = m.projects[i].CreatedAt
			// dependency state is managed by the deps action, not editable here
			p.DepsDone = m.projects[i].DepsDone
			p.DepsStatus = m.projects[i].DepsStatus
			p.DepsLog = m.projects[i].DepsLog
			// 其余不可在此编辑的字段保留原值，避免保存设置时被清空
			old := m.projects[i]
			p.SDK = old.SDK
			p.ProxyDomain = old.ProxyDomain
			p.ForceSSL = old.ForceSSL
			p.WAFBlock = old.WAFBlock
			p.WAFAllow = old.WAFAllow
			p.WAFCustom = old.WAFCustom
			p.WAFRegion = old.WAFRegion
			p.WAFRegionMd = old.WAFRegionMd
			p.WAFBlockAct = old.WAFBlockAct
			p.WAFBanTime = old.WAFBanTime
			m.projects[i] = p
			m.save()
			return nil
		}
	}
	return fmt.Errorf("项目不存在")
}

// Delete removes a project (stopped only).
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rs := m.running[id]; rs != nil && !rs.exited {
		return fmt.Errorf("项目运行中，请先停止")
	}
	for i := range m.projects {
		if m.projects[i].ID == id {
			m.projects = append(m.projects[:i], m.projects[i+1:]...)
			m.save()
			return nil
		}
	}
	return fmt.Errorf("项目不存在")
}

// find locates a project by id (caller must hold m.mu or accept race —
// reads are short; we re-lock inside Action paths).
func (m *Manager) find(id string) *Project {
	for i := range m.projects {
		if m.projects[i].ID == id {
			return &m.projects[i]
		}
	}
	return nil
}

// Action performs start|stop|restart on a project.
func (m *Manager) Action(id, action string) error {
	m.mu.Lock()
	p := m.find(id)
	if p == nil {
		m.mu.Unlock()
		return fmt.Errorf("项目不存在")
	}
	proj := *p
	m.mu.Unlock()

	// 纯反代项目无本地进程，启停操作为空操作
	if proj.Type == "proxy" {
		return nil
	}

	switch action {
	case "start":
		return m.start(proj)
	case "stop":
		return m.stop(id)
	case "restart":
		_ = m.stop(id)
		time.Sleep(300 * time.Millisecond)
		return m.start(proj)
	case "deps":
		// manual (re)install of project dependencies, async
		m.resetDeps(proj)
		go func() { _ = m.runDeps(proj) }()
		return nil
	}
	return fmt.Errorf("未知操作 %q", action)
}

// resetDeps clears dependency state and persists it.
func (m *Manager) resetDeps(p Project) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.projects {
		if m.projects[i].ID == p.ID {
			m.projects[i].DepsDone = false
			m.projects[i].DepsStatus = ""
			m.projects[i].DepsLog = ""
			m.save()
			return
		}
	}
}

// setDeps updates dependency state fields and persists.
func (m *Manager) setDeps(id, status, log string, done bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.projects {
		if m.projects[i].ID == id {
			m.projects[i].DepsStatus = status
			m.projects[i].DepsLog = log
			m.projects[i].DepsDone = done
			m.save()
			return
		}
	}
}

// depCommand returns the dependency-install command for a project type,
// or "" when the project has no managed dependencies.
func (m *Manager) depCommand(p Project) string {
	dir := p.WorkDir
	switch p.Type {
	case "python":
		if util.IsFile(filepath.Join(dir, "requirements.txt")) {
			return "python3 -m pip install -r requirements.txt"
		}
		if util.IsFile(filepath.Join(dir, "pyproject.toml")) {
			return "python3 -m pip install -e ."
		}
	case "node":
		if !util.IsFile(filepath.Join(dir, "package.json")) {
			return ""
		}
		switch {
		case util.IsFile(filepath.Join(dir, "pnpm-lock.yaml")):
			return "pnpm install"
		case util.IsFile(filepath.Join(dir, "yarn.lock")):
			return "yarn install --frozen-lockfile || yarn install || npm install"
		default:
			return "npm install"
		}
	case "go":
		if util.IsFile(filepath.Join(dir, "go.mod")) {
			return "go mod download"
		}
	case "java":
		if util.IsFile(filepath.Join(dir, "pom.xml")) {
			if util.IsFile(filepath.Join(dir, "mvnw")) {
				return "./mvnw -q -DskipTests dependency:resolve"
			}
			return "mvn -q -DskipTests dependency:resolve"
		}
		if util.IsFile(filepath.Join(dir, "build.gradle")) || util.IsFile(filepath.Join(dir, "build.gradle.kts")) {
			if util.IsFile(filepath.Join(dir, "gradlew")) {
				return "./gradlew -q dependencies"
			}
			return "gradle -q dependencies"
		}
	}
	return ""
}

// sdkEnv returns extra environment entries for the project's SDK runtime.
func (m *Manager) sdkEnv(p Project) []string {
	sdkRef := p.SDK
	if sdkRef == "" && m.defSDK != nil {
		sdkRef = m.defSDK(p.Type)
	}
	if sdkRef == "" || m.sdk == nil {
		return nil
	}
	bin := m.sdk.BinDir(sdkRef)
	if bin == "" {
		return nil
	}
	env := []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
	if strings.HasPrefix(sdkRef, "go/") {
		env = append(env, "GOROOT="+filepath.Dir(bin))
	}
	return env
}

// runDeps installs project dependencies, capturing output into DepsLog.
// On success DepsDone is set; on failure DepsStatus becomes "error".
func (m *Manager) runDeps(p Project) error {
	cmdline := m.depCommand(p)
	if cmdline == "" {
		m.setDeps(p.ID, "ok", "", true)
		return nil
	}
	m.setDeps(p.ID, "running", "", false)

	args := []string{"sh", "-c", cmdline}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = p.WorkDir
	cmd.Env = append(os.Environ(), m.sdkEnv(p)...)
	out := &logBuf{}
	cmd.Stdout = out
	cmd.Stderr = out

	err := cmd.Run()
	status := "ok"
	if err != nil {
		status = "error"
		if ctx.Err() == context.DeadlineExceeded {
			out.Write([]byte("\n[超时：超过 10 分钟]"))
		}
	}
	m.setDeps(p.ID, status, out.tail(), status == "ok")
	return err
}

func (m *Manager) start(p Project) error {
	m.mu.Lock()
	if rs := m.running[p.ID]; rs != nil && !rs.exited {
		m.mu.Unlock()
		return fmt.Errorf("项目已在运行")
	}
	m.mu.Unlock()

	// first run: auto-install project dependencies (requirements.txt /
	// package.json / go.mod / pom.xml ...); failure aborts the start
	if !p.DepsDone {
		if err := m.runDeps(p); err != nil {
			lb := &logBuf{}
			lb.Write([]byte("依赖安装失败: " + err.Error() + "\n"))
			if p.DepsLog != "" {
				lb.Write([]byte("\n[依赖安装日志]\n" + p.DepsLog))
			}
			rs := &runState{log: lb, started: time.Now(), exited: true, exitErr: err.Error()}
			m.mu.Lock()
			m.running[p.ID] = rs
			m.mu.Unlock()
			return fmt.Errorf("依赖安装失败: %w", err)
		}
	}

	// html projects default to the system nginx serving static files;
	// a minimal config is generated into the work dir at launch
	command := p.Command
	legacyHTML := "python3 -m http.server {port} --directory ."
	if p.Type == "html" && (command == "" || command == "nginx" ||
		command == DefaultCommands()["html"] || command == legacyHTML) {
		// 全局 WAF 策略：总开关关闭时不下发任何 WAF 指令；拦截动作全局优先
		g := m.Globals()
		wBlock, wAllow, wCustom, wRegion, wRegionMd, wAct :=
			p.WAFBlock, p.WAFAllow, p.WAFCustom, p.WAFRegion, p.WAFRegionMd, p.WAFBlockAct
		if !g.Enabled {
			wBlock, wAllow, wCustom, wRegion, wRegionMd, wAct = "", "", "", "", "", ""
		} else {
			if g.Action != "" {
				wAct = g.Action
			}
		}
		if conf, err := writeNginxConfEx(p.WorkDir, p.Port, wBlock, wAllow, wCustom, wRegion, wRegionMd, wAct); err == nil {
			// nginx 启动早期会打开 <prefix>/logs/error.log，-p 前缀指到工作目录并预建 logs
			_ = os.MkdirAll(filepath.Join(p.WorkDir, "logs"), 0o755)
			command = fmt.Sprintf("nginx -p '%s/' -c '%s' -g 'daemon off;'",
				strings.ReplaceAll(p.WorkDir, "'", `'\''`),
				strings.ReplaceAll(conf, "'", `'\''`))
		}
	}
	cmdline := strings.ReplaceAll(command, "{port}", fmt.Sprintf("%d", p.Port))
	// 重启场景：等旧进程释放端口，避免 bind() Address already in use 死循环
	if p.Port > 0 {
		waitPortFree(p.Port, 8*time.Second)
	}
	cmd := exec.Command("sh", "-c", cmdline)
	setpgid(cmd)
	cmd.Dir = p.WorkDir
	cmd.Env = append(os.Environ(), fmt.Sprintf("PORT=%d", p.Port), "PANEL_PROJECT="+p.Name)
	// prepend the runtime's bin dir to PATH (last wins on dedup)
	cmd.Env = append(cmd.Env, m.sdkEnv(p)...)

	lb := &logBuf{}
	cmd.Stdout = lb
	cmd.Stderr = lb

	if err := cmd.Start(); err != nil {
		lb.Write([]byte("启动失败: " + err.Error() + "\n"))
		rs := &runState{log: lb, started: time.Now(), exited: true, exitErr: err.Error()}
		m.mu.Lock()
		m.running[p.ID] = rs
		m.mu.Unlock()
		return err
	}

	rs := &runState{cmd: cmd, log: lb, started: time.Now(), pid: cmd.Process.Pid}
	// 持久化 PID：面板重启后可恢复运行状态
	_ = os.WriteFile(pidFile(p.WorkDir), []byte(strconv.Itoa(rs.pid)), 0o644)
	m.mu.Lock()
	m.running[p.ID] = rs
	m.mu.Unlock()

	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		rs.exited = true
		if err != nil {
			rs.exitErr = err.Error()
			if ee, ok := err.(*exec.ExitError); ok {
				rs.exitCode = ee.ExitCode()
			}
		}
		m.mu.Unlock()
	}()
	return nil
}

// pidFile 项目进程 PID 文件（面板重启后恢复运行状态用）
func pidFile(workDir string) string {
	return filepath.Join(workDir, ".panel-project.pid")
}

// isPanelProjectProc 校验 pid 是否为带 PANEL_PROJECT=<name> 环境变量的进程，
// 防止 PID 复用后误认领无关进程
func isPanelProjectProc(pid int, name string) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil {
		return false
	}
	for _, kv := range strings.Split(string(b), "\x00") {
		if kv == "PANEL_PROJECT="+name {
			return true
		}
	}
	return false
}

// scanPanelProcs 扫描 /proc 找出所有带 PANEL_PROJECT=<name> 环境变量的进程，
// 返回 name→pid 映射（兼容旧版本无 pid 文件的孤儿进程）
func scanPanelProcs() map[string]int {
	out := map[string]int{}
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return out
	}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/environ")
		if err != nil {
			continue
		}
		for _, kv := range strings.Split(string(b), "\x00") {
			if strings.HasPrefix(kv, "PANEL_PROJECT=") {
				out[strings.TrimPrefix(kv, "PANEL_PROJECT=")] = pid
			}
		}
	}
	return out
}

// recover 启动时恢复运行状态：先认 pid 文件，再兜底扫 /proc 环境变量
// （覆盖旧版本启动、无 pid 文件的孤儿进程）
func (m *Manager) recover() {
	orphans := scanPanelProcs()
	for _, p := range m.projects {
		if p.Type == "proxy" {
			continue // 纯反代无本地进程
		}
		if _, ok := m.running[p.ID]; ok {
			continue
		}
		pid := 0
		if b, err := os.ReadFile(pidFile(p.WorkDir)); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n > 0 &&
				syscall.Kill(n, 0) == nil && isPanelProjectProc(n, p.Name) {
				pid = n
			} else {
				_ = os.Remove(pidFile(p.WorkDir))
			}
		}
		if pid == 0 {
			// 兜底：旧版本遗留的孤儿进程（无 pid 文件），按环境变量匹配
			if n, ok := orphans[p.Name]; ok {
				pid = n
				_ = os.WriteFile(pidFile(p.WorkDir), []byte(strconv.Itoa(pid)), 0o644)
			}
		}
		if pid == 0 {
			continue
		}
		m.running[p.ID] = &runState{pid: pid, adopted: true, log: &logBuf{}, started: time.Now()}
	}
}

func (m *Manager) stop(id string) error {
	m.mu.Lock()
	rs := m.running[id]
	var p Project
	for _, pr := range m.projects {
		if pr.ID == id {
			p = pr
		}
	}
	m.mu.Unlock()
	if rs == nil || rs.exited {
		// 状态显示已退出但端口仍被占用 = 孤儿进程残留，按端口清理
		if p.Port > 0 {
			killPort(p.Port)
		}
		return fmt.Errorf("项目未在运行")
	}
	if rs.adopted || rs.cmd == nil {
		// 孤儿进程：无 cmd 句柄，按 PID 发 TERM，端口清理逻辑兜底残留子进程
		if rs.pid > 0 {
			_ = syscall.Kill(rs.pid, syscall.SIGTERM)
		}
	} else if err := killProc(rs.cmd); err != nil {
		return err
	}
	_ = os.Remove(pidFile(p.WorkDir))
	// 等端口释放；仍被占则按端口强杀残留（孤儿 nginx 等）
	if p.Port > 0 {
		waitPortFree(p.Port, 3*time.Second)
		killPort(p.Port)
	}
	return nil
}

// killPort 结束占用指定端口的进程（fuser 优先，lsof 兜底）
func killPort(port int) {
	addr := fmt.Sprintf("%d/tcp", port)
	if _, err := exec.Command("fuser", "-k", addr).CombinedOutput(); err == nil {
		return
	}
	out, err := exec.Command("ss", "-tlnp", fmt.Sprintf("sport = :%d", port)).Output()
	if err != nil {
		return
	}
	for _, f := range strings.Fields(string(out)) {
		if strings.HasPrefix(f, "pid=") {
			var pid int
			if n, _ := fmt.Sscanf(strings.TrimPrefix(f, "pid="), "%d", &pid); n == 1 && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	}
}

// Log returns the captured output tail for a project.
func tailFileText(path string, max int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	off := int64(0)
	if st.Size() > max {
		off = st.Size() - max
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return "", err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Log returns captured runtime output plus persistent nginx logs when available.
func (m *Manager) Log(id string) (string, error) {
	m.mu.Lock()
	p := m.find(id)
	var rs *runState
	if p != nil {
		rs = m.running[id]
	}
	m.mu.Unlock()
	if p == nil {
		return "", fmt.Errorf("项目不存在")
	}
	var parts []string
	if rs != nil {
		if out := strings.TrimSpace(rs.log.tail()); out != "" {
			parts = append(parts, "[运行输出]\n"+out)
		}
	}
	if p.Type == "html" {
		if b, err := tailFileText(filepath.Join(p.WorkDir, ".panel-nginx-error.log"), 128*1024); err == nil && strings.TrimSpace(b) != "" {
			parts = append(parts, "[nginx error.log]\n"+strings.TrimSpace(b))
		}
		if b, err := tailFileText(filepath.Join(p.WorkDir, "logs", "access.log"), 128*1024); err == nil && strings.TrimSpace(b) != "" {
			parts = append(parts, "[access.log]\n"+strings.TrimSpace(b))
		}
	}
	// 纯反代项目无运行输出，展示全局 nginx 写出的访问日志
	if p.Type == "proxy" {
		if b, err := tailFileText(m.accessLogPath(p), 128*1024); err == nil && strings.TrimSpace(b) != "" {
			parts = append(parts, "[access.log]\n"+strings.TrimSpace(b))
		}
	}
	if len(parts) == 0 {
		return "暂无日志：项目未运行，且没有可用的 nginx 日志", nil
	}
	return strings.Join(parts, "\n\n"), nil
}

// ---------- per-site nginx config ----------

func (m *Manager) nginxConfFile(id string) (string, error) {
	p := m.find(id)
	if p == nil {
		return "", fmt.Errorf("项目不存在")
	}
	return filepath.Join(p.WorkDir, ".panel-nginx.conf"), nil
}

// ReadNginxConf 返回站点 nginx 配置路径与内容（不存在时生成默认配置）
func (m *Manager) ReadNginxConf(id string) (string, string, error) {
	conf, err := m.nginxConfFile(id)
	if err != nil {
		return "", "", err
	}
	b, err := os.ReadFile(conf)
	if err != nil {
		// 还没启动过：生成默认配置
		p := m.find(id)
		if _, werr := writeNginxConf(p.WorkDir, p.Port); werr != nil {
			return "", "", werr
		}
		b, err = os.ReadFile(conf)
	}
	if err != nil {
		return "", "", err
	}
	return conf, string(b), nil
}

// WriteNginxConf 保存站点 nginx 配置：备份 + nginx -t 校验，失败回滚
func (m *Manager) WriteNginxConf(id, content string) error {
	conf, err := m.nginxConfFile(id)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(conf)
	if err != nil {
		return fmt.Errorf("配置文件不存在，请先启动项目生成: %w", err)
	}
	_ = os.WriteFile(conf+".bak", old, 0o644)
	if err := os.WriteFile(conf, []byte(content), 0o644); err != nil {
		return err
	}
	if _, err := exec.LookPath("nginx"); err == nil {
		if out, err := cmdutil.Output("nginx", "-t", "-c", conf); err != nil {
			_ = os.WriteFile(conf, old, 0o644)
			return fmt.Errorf("nginx 配置校验失败，已回滚: %s", strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// SetProxyDomain 设置/清除项目的反向代理域名
func (m *Manager) SetProxyDomain(id, domain string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.projects {
		if m.projects[i].ID == id {
			m.projects[i].ProxyDomain = domain
			m.save()
			return nil
		}
	}
	return fmt.Errorf("项目不存在")
}

// SetForceSSL 设置/取消强制 HTTPS（80 跳转 443）
func (m *Manager) SetForceSSL(id string, on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.projects {
		if m.projects[i].ID == id {
			m.projects[i].ForceSSL = on
			m.save()
			return nil
		}
	}
	return fmt.Errorf("项目不存在")
}

// SyncWAFJails 全局策略变更后重建所有站点的 fail2ban jail（ban_time/ban_per_min 生效）
func (m *Manager) SyncWAFJails() {
	m.mu.Lock()
	projs := make([]Project, len(m.projects))
	copy(projs, m.projects)
	m.mu.Unlock()
	for i := range projs {
		m.syncWAFBan(&projs[i])
	}
	reloadFail2ban() // 全部 jail 写完后统一 reload 一次
}

// SetWAF 更新项目 WAF 配置
// validRegionCode 校验地区码（ISO 3166-1 alpha-2），防止进入 nginx ~* 正则
var regionCodeRe = regexp.MustCompile(`^[A-Za-z]{2}$`)

// checkACLList 校验逗号分隔的 IP/CIDR 白名单/黑名单：nginx allow/deny 只接受
// IP/CIDR，非法条目会让生成的配置语法错误或被注入指令，直接拒绝
func checkACLList(list string) error {
	for _, e := range strings.Split(list, ",") {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if !validDenyAddr(e) {
			return fmt.Errorf("非法 IP/网段 %q", e)
		}
	}
	return nil
}

func (m *Manager) SetWAF(id string, banTime int, block, allow, custom, region, regionMd, blockAct string) error {
	if err := checkACLList(block); err != nil {
		return fmt.Errorf("block: %w", err)
	}
	if err := checkACLList(allow); err != nil {
		return fmt.Errorf("allow: %w", err)
	}
	for _, c := range strings.Split(region, ",") {
		if c = strings.TrimSpace(c); c != "" && !regionCodeRe.MatchString(c) {
			return fmt.Errorf("非法地区码 %q", c)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.projects {
		if m.projects[i].ID == id {
			m.projects[i].WAFBlock, m.projects[i].WAFAllow = block, allow
			m.projects[i].WAFCustom = custom
			m.projects[i].WAFRegion = region
			m.projects[i].WAFRegionMd = regionMd
			m.projects[i].WAFBlockAct = blockAct
			m.projects[i].WAFBanTime = banTime
			m.save()
			go func(p *Project) {
				m.syncWAFBan(p)
				reloadFail2ban()
			}(&m.projects[i])
			return nil
		}
	}
	return fmt.Errorf("项目不存在")
}

// WAFAccessStats 解析站点 access.log 返回访问 IP 统计；
// 反代项目额外聚合全局 nginx 写出的 per-site 访问日志
func (m *Manager) WAFAccessStats(id string, limit int) (map[string]interface{}, error) {
	p := m.find(id)
	if p == nil {
		return nil, fmt.Errorf("项目不存在")
	}
	ipCount := map[string]int{}
	statusCount := map[string]int{}
	urlCount := map[string]int{}
	blocked := []map[string]interface{}{}
	scanFile := func(path string) {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		fi, _ := f.Stat()
		size := fi.Size()
		if size > 512*1024 {
			f.Seek(size-512*1024, 0)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			m.scanAccessLine(sc.Text(), ipCount, urlCount, statusCount, &blocked)
		}
	}
	scanFile(filepath.Join(p.WorkDir, "logs", "access.log"))
	if m.AccessLogPath != nil {
		if lp := m.AccessLogPath(p); lp != "" {
			scanFile(lp)
		}
	}
	top := func(m map[string]int, n int) []map[string]interface{} {
		return topCounts(m, n)
	}
	if len(blocked) > 500 {
		blocked = blocked[len(blocked)-500:]
	}
	for i, j := 0, len(blocked)-1; i < j; i, j = i+1, j-1 {
		blocked[i], blocked[j] = blocked[j], blocked[i]
	}
	return map[string]interface{}{
		"ips":     top(ipCount, 500),
		"urls":    top(urlCount, 300),
		"status":  top(statusCount, 50),
		"blocked": blocked,
	}, nil
}

// scanAccessLine 解析单行 nginx access.log 并累计 IP/URL/状态码/被拦截记录
func (m *Manager) scanAccessLine(line string, ipCount, urlCount, statusCount map[string]int, blocked *[]map[string]interface{}) {
	sp := strings.Index(line, " ")
	if sp <= 0 {
		return
	}
	ip := line[:sp]
	ipCount[ip]++
	rest := line[sp+1:]
	reqTime := ""
	if ti := strings.Index(rest, "["); ti >= 0 {
		if tj := strings.Index(rest[ti:], "]"); tj > 0 {
			reqTime = rest[ti+1 : ti+tj]
		}
	}
	// "METHOD URL HTTP/x" status size "referer" "user-agent"
	q1 := strings.Index(rest, `"`)
	if q1 < 0 {
		return
	}
	q2 := strings.Index(rest[q1+1:], `"`)
	if q2 <= 0 {
		return
	}
	req := rest[q1+1 : q1+1+q2]
	parts := strings.SplitN(req, " ", 3)
	method, url := "", ""
	if len(parts) >= 2 {
		method, url = parts[0], parts[1]
		urlCount[url]++
	}
	after := rest[q1+1+q2+1:]
	st := strings.Fields(after)
	if len(st) > 0 {
		statusCount[st[0]]++
		if st[0] == "403" || st[0] == "503" || st[0] == "444" || st[0] == "429" {
			referer, agent := twoQuotedStrings(after)
			*blocked = append(*blocked, map[string]interface{}{
				"ip": ip, "url": url, "status": st[0], "time": reqTime,
				"method": method, "referer": referer, "user_agent": agent,
			})
		}
	}
}

// topCounts returns the n most frequent keys of m as {name,count} rows.
func topCounts(m map[string]int, n int) []map[string]interface{} {
	type kv struct {
		k string
		c int
	}
	l := make([]kv, 0, len(m))
	for k, c := range m {
		l = append(l, kv{k, c})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].c > l[j].c })
	if n > len(l) {
		n = len(l)
	}
	out := make([]map[string]interface{}, 0, n)
	for _, e := range l[:n] {
		out = append(out, map[string]interface{}{"name": e.k, "count": e.c})
	}
	return out
}

func twoQuotedStrings(s string) (string, string) {
	i := strings.IndexByte(s, '"')
	if i < 0 {
		return "", ""
	}
	j := strings.IndexByte(s[i+1:], '"')
	if j < 0 {
		return "", ""
	}
	first := s[i+1 : i+1+j]
	rest := s[i+1+j+1:]
	k := strings.IndexByte(rest, '"')
	if k < 0 {
		return first, ""
	}
	l := strings.IndexByte(rest[k+1:], '"')
	if l < 0 {
		return first, ""
	}
	return first, rest[k+1 : k+1+l]
}

// geoipDir GeoIP 数据目录
func geoipDir() string {
	return filepath.Join("/www", "geoip")
}

// GeoIPStatus 返回 GeoIP 数据库状态
func GeoIPStatus() map[string]interface{} {
	p := filepath.Join(geoipDir(), "geoip-country.conf")
	fi, err := os.Stat(p)
	if err != nil {
		return map[string]interface{}{"installed": false}
	}
	return map[string]interface{}{"installed": true, "size": fi.Size(), "path": p}
}

// GeoIPDownload 下载 db-ip 免费国家库并转换为 nginx geo 格式
func GeoIPDownload(ctx context.Context) error {
	dir := geoipDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	now := time.Now()
	url := fmt.Sprintf("https://download.db-ip.com/free/dbip-country-lite-%d-%02d.csv.gz",
		now.Year(), int(now.Month()))
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("下载失败 HTTP %d", resp.StatusCode)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return err
	}
	defer gz.Close()
	tmp := filepath.Join(dir, "geoip-country.conf.tmp")
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer out.Close()
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 256*1024), 1024*1024)
	w := bufio.NewWriter(out)
	defer w.Flush()
	for sc.Scan() {
		line := sc.Text()
		parts := strings.Split(line, ",")
		if len(parts) < 3 {
			continue
		}
		cc := strings.Trim(parts[2], "\"")
		if cc == "" || cc == "ZZ" {
			continue
		}
		fmt.Fprintf(w, "%s-%s %s;\n", parts[0], parts[1], cc)
	}
	return os.Rename(tmp, filepath.Join(dir, "geoip-country.conf"))
}

// syncWAFBan 根据 WAFBanTime 创建/移除该站点的 fail2ban jail（匹配 access.log 中 403/503 记录）。
// 封禁动作是按站点生成的自定义 action：只把 IP 追加进该站点的
// .panel-nginx-bans.conf 并 HUP 站点 nginx，不写防火墙，因此封禁只影响
// 本站点（直连端口与全局反代均生效），不误封其他站点和面板自身。
func (m *Manager) syncWAFBan(p *Project) {
	filterPath := "/etc/fail2ban/filter.d/panel-waf.conf"
	jailPath := fmt.Sprintf("/etc/fail2ban/jail.d/panel-waf-%s.conf", p.ID)
	actionPath := fmt.Sprintf("/etc/fail2ban/action.d/panel-waf-%s.conf", p.ID)
	logPath := m.accessLogPath(p)
	bansPath := wafBansPath(p.WorkDir)
	pidPath := filepath.Join(p.WorkDir, ".panel-nginx.pid")
	ensureFilter := func() bool {
		// 统计所有请求（静态资源除外）：同一 IP 每分钟请求数超阈值即封禁
		content := "[Definition]\nfailregex = ^<HOST> - - \\[.*\\] \".*\"\nignoreregex = \"[A-Z]+ [^\"]*\\.(js|css|png|jpe?g|gif|ico|svg|webp|woff2?|ttf|eot|mp4|webm|map)(\\?[^\"]*)? HTTP\n"
		return os.WriteFile(filterPath, []byte(content), 0644) == nil
	}
	reload := fmt.Sprintf("kill -HUP $(cat %s 2>/dev/null) 2>/dev/null || true", util.ShQuote(pidPath))
	if p.ProxyDomain != "" && m.BanReload != nil {
		if rc := m.BanReload(p); rc != "" {
			reload = rc + " || true"
		}
	}
	// 全局策略：WAF 总开关关闭或站点未配置封禁时不建 jail；
	// 触发阈值为每分钟请求次数（fail2ban findtime 固定 60 秒）
	g := m.Globals()
	banTime := p.WAFBanTime
	if !g.Enabled {
		banTime = 0
	} else if banTime == 0 {
		banTime = g.BanTime // 站点未配置时继承全局默认封禁时长
	}
	maxRetry := g.BanPerMin
	if maxRetry <= 0 {
		maxRetry = 300 // 默认：同一 IP 每分钟 300 次动态请求（约 5 次/秒持续）
	}
	if banTime == 0 {
		// 0 = 不封禁：移除 jail/action，并解除该站点已有的自动封禁
		_ = os.Remove(jailPath)
		_ = os.Remove(actionPath)
		if b, err := os.ReadFile(bansPath); err == nil && strings.Contains(string(b), "deny ") {
			_ = os.WriteFile(bansPath, []byte("# panel-waf auto bans\n"), 0644)
			_ = cmdutil.Run("sh", "-c", reload)
		}
	} else if ensureFilter() {
		// >0 秒数封禁；<0（-1）为 fail2ban 永久封禁。
		// 封禁期间把 IP 加入 jail ignoreip：封禁期的请求不再计入触发统计，
		// 否则到期瞬间又因窗口内的封禁期日志被立刻重封（封禁循环）。
		jail := "panel-waf-" + p.ID
		metaPath := wafBansMetaPath(p.WorkDir)
		action := fmt.Sprintf(`[Definition]
actionban = grep -qxF 'deny <ip>;' %s 2>/dev/null || { echo 'deny <ip>;' >> %s && %s; printf '%%s\n' '{"ip":"<ip>","at":'$(date +%%s)',"dur":<bantime>,"src":"auto"}' >> %s; }; fail2ban-client set %s addignoreip <ip> >/dev/null 2>&1 || true
actionunban = sed -i '\#^deny <ip>;$#d' %s && %s; printf '%%s\n' '{"ip":"<ip>","unban":'$(date +%%s)',"ubt":"auto"}' >> %s; fail2ban-client set %s delignoreip <ip> >/dev/null 2>&1 || true
`, util.ShQuote(bansPath), util.ShQuote(bansPath), reload, util.ShQuote(metaPath), jail, util.ShQuote(bansPath), reload, util.ShQuote(metaPath), jail)
		_ = os.WriteFile(actionPath, []byte(action), 0644)
		content := fmt.Sprintf(`[panel-waf-%s]
enabled = true
filter = panel-waf
backend = polling
logpath = %s
maxretry = %d
findtime = 60
bantime = %d
bantime.increment = true
bantime.factor = 2
banaction = panel-waf-%s
ignoreself = false
ignoreip =
`, p.ID, logPath, maxRetry, banTime, p.ID)
		_ = os.WriteFile(jailPath, []byte(content), 0644)
	}
}

// reloadFail2ban 重载 fail2ban 使 jail 配置生效（尽力而为）
func reloadFail2ban() {
	_ = cmdutil.Run("fail2ban-client", "reload")
}

// wafBansPath 返回站点自动封禁名单文件路径
func wafBansPath(workDir string) string {
	return filepath.Join(workDir, ".panel-nginx-bans.conf")
}

// wafBansMetaPath 返回封禁元数据文件（JSONL：ip/at/dur/src/op）
func wafBansMetaPath(workDir string) string {
	return filepath.Join(workDir, ".panel-nginx-bans.jsonl")
}

// BanRecord 一条封禁记录（自动/手动）
type BanRecord struct {
	IP       string `json:"ip"`
	Source   string `json:"source"`   // auto=自动封禁 manual=手动
	At       int64  `json:"at"`       // 封禁时间 unix 秒
	Dur      int64  `json:"dur"`      // 封禁时长秒；<=0 表示永久/未知
	Operator string `json:"operator"` // 操作者（手动封禁/解封时为登录用户）
	Active   bool   `json:"active"`   // true=封禁中（在 nginx deny 名单内） false=已解封
	UnbanAt  int64  `json:"unban_at"` // 解封时间 unix 秒
	UnbanBy  string `json:"unban_by"` // auto=到期自动解封 manual=手动解封
}

func toFloat(v interface{}) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	}
	return 0
}

// banMetaRead 读取 JSONL 元数据，返回 ip -> 记录（按行序合并：封禁行覆盖封禁字段，解封行覆盖解封字段）
func banMetaRead(path string) map[string]BanRecord {
	out := map[string]BanRecord{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var m map[string]interface{}
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		ip, _ := m["ip"].(string)
		if ip == "" {
			continue
		}
		rec := out[ip]
		rec.IP = ip
		// 封禁事件行（含 at/dur/src）
		if _, ok := m["at"]; ok {
			rec.At = int64(toFloat(m["at"]))
			rec.Dur = int64(toFloat(m["dur"]))
			rec.Source, _ = m["src"].(string)
			rec.Operator, _ = m["op"].(string)
			rec.UnbanAt, rec.UnbanBy = 0, "" // 新封禁清除旧解封记录
		}
		// 解封事件行（含 unban）
		if u, ok := m["unban"].(float64); ok {
			rec.UnbanAt = int64(u)
			rec.UnbanBy, _ = m["ubt"].(string)
			if op, _ := m["op"].(string); op != "" {
				rec.Operator = op
			}
		}
		out[ip] = rec
	}
	return out
}

// BanRecords 返回该站点当前封禁 IP 及元数据（conf 名单为准，meta 补充信息）
func (m *Manager) BanRecords(id string) ([]BanRecord, error) {
	p := m.find(id)
	if p == nil {
		return nil, fmt.Errorf("项目不存在")
	}
	path := wafBansPath(p.WorkDir)
	b, err := os.ReadFile(path)
	if err != nil {
		return []BanRecord{}, nil
	}
	meta := banMetaRead(wafBansMetaPath(p.WorkDir))
	active := map[string]bool{}
	var out []BanRecord
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "deny ") {
			if i := strings.Index(line, ";"); i > 5 {
				ip := strings.TrimSpace(line[5:i])
				active[ip] = true
				rec, ok := meta[ip]
				if !ok {
					rec = BanRecord{IP: ip, Source: "auto"}
				}
				rec.IP, rec.Active = ip, true
				out = append(out, rec)
			}
		}
	}
	// meta 中有记录但已不在封禁名单的 = 已解封（保留历史展示）
	for ip, rec := range meta {
		if !active[ip] {
			rec.IP, rec.Active = ip, false
			out = append(out, rec)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active // 封禁中在前
		}
		return out[i].At > out[j].At
	})
	return out, nil
}

// hupSiteNginx 向站点 nginx 发送 HUP 使配置重载（尽力而为）
func hupSiteNginx(workDir string) {
	if pb, err := os.ReadFile(filepath.Join(workDir, ".panel-nginx.pid")); err == nil {
		var pid int
		if n, _ := fmt.Sscanf(strings.TrimSpace(string(pb)), "%d", &pid); n == 1 && pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGHUP)
		}
	}
}

// validDenyAddr 校验可写入 nginx deny 的地址（IP 或 CIDR），防配置注入
func validDenyAddr(s string) bool {
	if s == "" || len(s) > 64 || strings.ContainsAny(s, "'\";{}\\ \t\n") {
		return false
	}
	if _, _, err := net.ParseCIDR(s); err == nil {
		return true
	}
	return net.ParseIP(s) != nil
}

// UnbanIP 把 IP 从自动封禁名单移除并通知站点 nginx 重载
func (m *Manager) UnbanIP(id, ip, operator string) error {
	p := m.find(id)
	if p == nil {
		return fmt.Errorf("项目不存在")
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return fmt.Errorf("IP 为空")
	}
	path := wafBansPath(p.WorkDir)
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	target := "deny " + ip + ";"
	lines := strings.Split(string(b), "\n")
	kept := lines[:0]
	removed := false
	for _, line := range lines {
		// 匹配 "deny ip;" 及带行尾注释的变体（target 以 ; 结尾，不会误匹配更长 IP）
		if t := strings.TrimSpace(line); strings.HasPrefix(t, target) {
			removed = true
			continue
		}
		kept = append(kept, line)
	}
	if !removed {
		return fmt.Errorf("该 IP 不在封禁名单中")
	}
	if err := os.WriteFile(path, []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		return err
	}
	// 存量封禁可能没有 meta 记录：补一条最小封禁记录，解封后仍在列表显示"已解封"
	metaPath := wafBansMetaPath(p.WorkDir)
	if _, ok := banMetaRead(metaPath)[ip]; !ok {
		mf, err := os.OpenFile(metaPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = mf.WriteString(fmt.Sprintf(`{"ip":%q,"at":0,"dur":0,"src":"auto"}`+"\n", ip))
			_ = mf.Close()
		}
	}
	m.reloadSite(p)
	// 同步解除 fail2ban 侧状态：unbanip 触发 actionunban（幂等，写"自动"解封事件），
	// delignoreip 覆盖仅手动封禁（未经过 fail2ban）时残留的 ignoreip
	jail := "panel-waf-" + p.ID
	_ = cmdutil.Run("fail2ban-client", "set", jail, "unbanip", ip)
	_ = cmdutil.Run("fail2ban-client", "set", jail, "delignoreip", ip)
	// 手动解封事件写在最后，覆盖 actionunban 写入的"自动"记录
	op := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(operator)
	mf, err := os.OpenFile(metaPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		_, _ = mf.WriteString(fmt.Sprintf(`{"ip":%q,"unban":%d,"ubt":"manual","op":%q}`+"\n", ip, time.Now().Unix(), op))
		_ = mf.Close()
	}
	return nil
}

// BanIP 把 IP/CIDR 立即写入该站点封禁名单并通知 nginx 重载（手动封禁即时生效）
func (m *Manager) BanIP(id, ip, operator string) error {
	p := m.find(id)
	if p == nil {
		return fmt.Errorf("项目不存在")
	}
	ip = strings.TrimSpace(ip)
	if !validDenyAddr(ip) {
		return fmt.Errorf("非法 IP/CIDR 地址")
	}
	path := wafBansPath(p.WorkDir)
	var b []byte
	if rb, err := os.ReadFile(path); err == nil {
		b = rb
	} else {
		b = []byte("# panel-waf auto bans\n")
	}
	target := "deny " + ip + ";"
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == target {
			return nil // 已在名单中
		}
	}
	content := strings.TrimRight(string(b), "\n") + "\n" + target + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	// 记录手动封禁元数据（JSONL，operator 做基本转义）
	op := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(operator)
	meta := fmt.Sprintf(`{"ip":%q,"at":%d,"dur":0,"src":"manual","op":%q}`+"\n",
		ip, time.Now().Unix(), op)
	mf, err := os.OpenFile(wafBansMetaPath(p.WorkDir), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		_, _ = mf.WriteString(meta)
		_ = mf.Close()
	}
	m.reloadSite(p)
	return nil
}

// SiteStats 网站访问统计：PV/UV/流量/热门页面/来源/UA（解析 access.log 尾部 2MB）
func (m *Manager) SiteStats(id string) (map[string]interface{}, error) {
	p := m.find(id)
	if p == nil {
		return nil, fmt.Errorf("项目不存在")
	}
	out := map[string]interface{}{
		"pv": 0, "uv": 0, "bytes": int64(0),
		"urls": []map[string]interface{}{}, "refs": []map[string]interface{}{},
		"agents": []map[string]interface{}{}, "ips": []map[string]interface{}{},
	}
	f, err := os.Open(filepath.Join(p.WorkDir, "logs", "access.log"))
	if err != nil {
		return out, nil
	}
	defer f.Close()
	fi, _ := f.Stat()
	size := fi.Size()
	if size > 2*1024*1024 {
		f.Seek(size-2*1024*1024, 0)
	}
	ipSet := map[string]bool{}
	ipCount := map[string]int{}
	urlCount := map[string]int{}
	refCount := map[string]int{}
	agentCount := map[string]int{}
	var bytes int64
	now := time.Now()
	recent := 0
	recentIP := map[string]bool{}
	slowRecent := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		sp := strings.Index(line, " ")
		if sp <= 0 {
			continue
		}
		ip := line[:sp]
		ipSet[ip] = true
		ipCount[ip]++
		// 按引号分段解析 combined log：ip - - [time] "req" status bytes "ref" "ua"
		var req string
		var bts int64
		var status int
		var referer, ua string
		segs := strings.Split(line, `"`)
		if len(segs) >= 5 {
			req = segs[1]
			fields := strings.Fields(segs[2])
			if len(fields) >= 1 {
				fmt.Sscanf(fields[0], "%d", &status)
			}
			if len(fields) >= 2 {
				fmt.Sscanf(fields[1], "%d", &bts)
			}
			referer = segs[3]
			if len(segs) >= 7 {
				ua = segs[5]
			}
		}
		if req != "" {
			parts := strings.SplitN(req, " ", 3)
			if len(parts) >= 2 {
				u := parts[1]
				if i := strings.Index(u, "?"); i >= 0 {
					u = u[:i]
				}
				urlCount[u]++
			}
		}
		bytes += bts
		if i := strings.Index(line, "["); i >= 0 {
			if j := strings.Index(line[i:], "]"); j > 0 {
				if tm, err := time.Parse("02/Jan/2006:15:04:05 -0700", line[i+1:i+j]); err == nil {
					if d := now.Sub(tm); d >= -time.Minute && d <= time.Minute {
						recent++
						recentIP[ip] = true
						lastTok := strings.TrimSpace(line[strings.LastIndex(line, " ")+1:])
						var rt float64
						fmt.Sscanf(lastTok, "%f", &rt)
						if status == 408 || status == 499 || status == 504 || rt > 1 {
							slowRecent++
						}
					}
				}
			}
		}
		if referer != "" && referer != "-" {
			refCount[referer]++
		}
		if ua != "" && ua != "-" {
			// 简化 UA：取浏览器/爬虫关键词
			short := ua
			for _, k := range []string{"Mozilla/5.0", "Mozilla/4.0"} {
				if strings.Contains(ua, k) {
					if strings.Contains(ua, "Chrome") {
						short = "Chrome"
					} else if strings.Contains(ua, "Firefox") {
						short = "Firefox"
					} else if strings.Contains(ua, "Safari") {
						short = "Safari"
					} else if strings.Contains(ua, "Edg") {
						short = "Edge"
					} else {
						short = "Browser"
					}
					break
				}
			}
			if strings.Contains(ua, "bot") || strings.Contains(ua, "Bot") || strings.Contains(ua, "Spider") || strings.Contains(ua, "crawl") {
				short = "爬虫"
			}
			agentCount[short]++
		}
	}
	toList := func(m map[string]int, n int) []map[string]interface{} {
		return topCounts(m, n)
	}
	pv := 0
	for _, c := range ipCount {
		pv += c
	}
	out["pv"] = pv
	out["uv"] = len(ipSet)
	out["bytes"] = bytes
	out["urls"] = toList(urlCount, 20)
	out["refs"] = toList(refCount, 15)
	out["agents"] = toList(agentCount, 10)
	out["ips"] = toList(ipCount, 20)
	out["recent60"] = recent
	out["qps"] = float64(recent) / 60.0
	out["uv60"] = len(recentIP)
	out["slow60"] = slowRecent
	return out, nil
}

// waitPortFree 轮询等待端口可绑定（连接被拒即视为已释放）
func waitPortFree(port int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if err != nil {
			return // 连接被拒 = 端口已释放
		}
		conn.Close()
		time.Sleep(200 * time.Millisecond)
	}
}

func wafStatus(act string) int {
	switch act {
	case "503":
		return 503
	case "444":
		return 444
	default:
		return 403 // deny / 空 → 403
	}
}

// aclGeoEntries 将逗号分隔的 IP/网段 ACL 列表转成 nginx geo 条目（"ip 1;" 列表）。
// 仅当全部条目均为合法 IP 或 CIDR 时返回 ok=true；否则调用方应退回 allow/deny 指令。
func aclGeoEntries(list string) (string, bool) {
	var ents []string
	for _, e := range strings.Split(list, ",") {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if net.ParseIP(e) == nil {
			if _, _, err := net.ParseCIDR(e); err != nil {
				return "", false
			}
		}
		ents = append(ents, e+" 1;")
	}
	if len(ents) == 0 {
		return "", false
	}
	return strings.Join(ents, " "), true
}
