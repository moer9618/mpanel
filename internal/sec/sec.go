// Package sec implements firewall (ufw/firewalld) and SSH management.
package sec

import (
	"fmt"
	"net"
	"os"
	"os/exec"

	"panel/internal/cmdutil"
	"panel/internal/util"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	gnet "github.com/shirou/gopsutil/v4/net"
)

// ---------- firewall ----------

type FWRule struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Action    string `json:"action"` // allow | deny | reject | limit
	Kind      string `json:"kind"`   // port | service
	Target    string `json:"target"` // port number/range or service name
	Proto     string `json:"proto"`  // tcp | udp | "" for service
	CreatedAt int64  `json:"created_at,omitempty"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
}

type FWStatus struct {
	Type   string   `json:"type"` // ufw | firewalld | none
	Active bool     `json:"active"`
	Rules  []FWRule `json:"rules"`
}

func hasBin(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// runCmd/runOut 委托给 internal/cmdutil 统一实现
func runCmd(name string, args ...string) error           { return cmdutil.Run(name, args...) }
func runOut(name string, args ...string) (string, error) { return cmdutil.Output(name, args...) }

// Firewall detects the host firewall and returns its status + rules.
func Firewall() (*FWStatus, error) {
	if hasBin("ufw") {
		return ufwStatus()
	}
	if hasBin("firewall-cmd") {
		return firewalldStatus()
	}
	return &FWStatus{Type: "none", Rules: []FWRule{}}, nil
}

var ufwRuleRe = regexp.MustCompile(`^\s*\[\s*(\d+)\]\s+(\S+)\s+(ALLOW|DENY|REJECT|LIMIT)(?:\s+IN)?\s+(.*)$`)

func ufwStatus() (*FWStatus, error) {
	out, err := runOut("ufw", "status", "numbered")
	if err != nil {
		return nil, fmt.Errorf("ufw status 失败: %w", err)
	}
	st := &FWStatus{Type: "ufw", Rules: []FWRule{}}
	st.Active = strings.Contains(out, "Status: active")
	for _, line := range strings.Split(out, "\n") {
		if m := ufwRuleRe.FindStringSubmatch(line); m != nil {
			r := FWRule{
				ID: m[1], Text: strings.TrimSpace(m[2] + " " + m[4]),
				Action: strings.ToLower(m[3]),
			}
			parseFWTarget(m[2], &r)
			st.Rules = append(st.Rules, r)
		}
	}
	return st, nil
}

// parseFWTarget splits a ufw/firewalld rule target like "22/tcp",
// "8000:9000/tcp" or a service name ("ssh") into Kind/Target/Proto.
func parseFWTarget(target string, r *FWRule) {
	if i := strings.Index(target, "/"); i > 0 {
		r.Kind = "port"
		r.Target = target[:i]
		r.Proto = target[i+1:]
	} else {
		r.Kind = "service"
		r.Target = target
	}
}

func ufwAction(action string, p map[string]string) error {
	switch action {
	case "enable":
		_, err := runOut("ufw", "--force", "enable")
		return err
	case "disable":
		_, err := runOut("ufw", "disable")
		return err
	case "allow", "deny", "reject", "limit":
		target := fwTarget(p)
		if target == "" {
			return fmt.Errorf("缺少端口或服务")
		}
		_, err := runOut("ufw", action, target)
		return err
	case "delete":
		id := p["id"]
		if id == "" {
			return fmt.Errorf("缺少规则编号")
		}
		_, err := runOut("ufw", "--force", "delete", id)
		return err
	case "reload":
		return fmt.Errorf("ufw 无需 reload")
	}
	return fmt.Errorf("未知操作 %q", action)
}

var fwdPortRe = regexp.MustCompile(`^ports:\s*(.*)$`)
var fwdSvcRe = regexp.MustCompile(`^\s*services:\s*(.*)$`)

func firewalldStatus() (*FWStatus, error) {
	st := &FWStatus{Type: "firewalld", Rules: []FWRule{}}
	out, err := runOut("firewall-cmd", "--state")
	if err == nil && strings.Contains(out, "running") {
		st.Active = true
	}
	if !st.Active {
		return st, nil
	}
	all, err := runOut("firewall-cmd", "--list-all")
	if err != nil {
		return st, nil
	}
	for _, line := range strings.Split(all, "\n") {
		if m := fwdPortRe.FindStringSubmatch(line); m != nil {
			for _, p := range strings.Fields(m[1]) {
				r := FWRule{ID: "port:" + p, Text: p + " (端口)", Action: "allow"}
				parseFWTarget(p, &r)
				st.Rules = append(st.Rules, r)
			}
		}
		if m := fwdSvcRe.FindStringSubmatch(line); m != nil {
			for _, s := range strings.Fields(m[1]) {
				r := FWRule{ID: "svc:" + s, Text: s + " (服务)", Action: "allow"}
				parseFWTarget(s, &r)
				st.Rules = append(st.Rules, r)
			}
		}
	}
	return st, nil
}

func firewalldAction(action string, p map[string]string) error {
	switch action {
	case "enable":
		_, err := runOut("systemctl", "enable", "--now", "firewalld")
		return err
	case "disable":
		_, err := runOut("systemctl", "disable", "--now", "firewalld")
		return err
	case "reload":
		_, err := runOut("firewall-cmd", "--reload")
		return err
	case "allow", "deny":
		// firewalld only supports allow semantics for ports/services
		if action == "deny" {
			return fmt.Errorf("firewalld 仅支持放行规则；拒绝请用富规则或直接移除")
		}
		return fwRuleAdd(p, true)
	case "delete":
		return fwRuleDel(p["id"])
	}
	return fmt.Errorf("未知操作 %q", action)
}

func fwRuleAdd(p map[string]string, permanent bool) error {
	var args []string
	if permanent {
		args = append(args, "--permanent")
	}
	if kind, v := p["kind"], p["value"]; kind == "service" && v != "" {
		args = append(args, "--add-service="+v)
	} else if port := p["port"]; port != "" {
		proto := p["proto"]
		if proto == "" {
			proto = "tcp"
		}
		args = append(args, "--add-port="+port+"/"+proto)
	} else {
		return fmt.Errorf("缺少端口或服务")
	}
	if _, err := runOut("firewall-cmd", args...); err != nil {
		return err
	}
	_, err := runOut("firewall-cmd", "--reload")
	return err
}

func fwRuleDel(id string) error {
	var args []string
	switch {
	case strings.HasPrefix(id, "port:"):
		args = []string{"--permanent", "--remove-port=" + strings.TrimPrefix(id, "port:")}
	case strings.HasPrefix(id, "svc:"):
		args = []string{"--permanent", "--remove-service=" + strings.TrimPrefix(id, "svc:")}
	default:
		return fmt.Errorf("无法识别的规则 %q", id)
	}
	if _, err := runOut("firewall-cmd", args...); err != nil {
		return err
	}
	_, err := runOut("firewall-cmd", "--reload")
	return err
}

// fwTarget builds a ufw target like "80/tcp" or a service name.
func fwTarget(p map[string]string) string {
	if p["kind"] == "service" && p["value"] != "" {
		return p["value"]
	}
	if p["port"] != "" {
		proto := p["proto"]
		if proto == "" {
			proto = "tcp"
		}
		return p["port"] + "/" + proto
	}
	return ""
}

// FWAction dispatches a firewall action to the detected backend.
func FWAction(action string, p map[string]string) error {
	st, err := Firewall()
	if err != nil {
		return err
	}
	switch st.Type {
	case "ufw":
		return ufwAction(action, p)
	case "firewalld":
		return firewalldAction(action, p)
	}
	return fmt.Errorf("未检测到防火墙（ufw/firewalld），请先在软件商店安装")
}

// ListenPorts returns sorted unique TCP ports in LISTEN state.
func ListenPorts() ([]int, error) {
	conns, err := gnet.Connections("tcp")
	if err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	var ports []int
	for _, c := range conns {
		if c.Status != "LISTEN" {
			continue
		}
		p := int(c.Laddr.Port)
		if p > 0 && !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	sort.Ints(ports)
	return ports, nil
}

// ---------- ssh ----------

type SSHInfo struct {
	Installed  bool              `json:"installed"`
	Active     bool              `json:"active"`
	ConfigPath string            `json:"config_path"`
	Config     map[string]string `json:"config"`
	Supported  bool              `json:"supported"` // false on non-Linux
}

var sshdConfigKeys = []string{
	"Port", "ListenAddress", "PasswordAuthentication", "PermitRootLogin",
	"PubkeyAuthentication", "PermitEmptyPasswords", "MaxAuthTries",
	"X11Forwarding", "AllowUsers", "AllowGroups", "ClientAliveInterval",
	"ClientAliveCountMax", "LoginGraceTime", "MaxStartups",
}

func sshdConfigPath() string {
	for _, p := range []string{"/etc/ssh/sshd_config", "/etc/ssh/sshd_config.d/99-panel.conf"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func parseSSHDConfig(path string) (map[string]string, error) {
	cfg := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			key := fields[0]
			for _, k := range sshdConfigKeys {
				if strings.EqualFold(key, k) {
					cfg[k] = strings.Join(fields[1:], " ")
					break
				}
			}
		}
	}
	return cfg, nil
}

func sshUnit() string {
	for _, u := range []string{"ssh", "sshd"} {
		if out, err := runOut("systemctl", "list-unit-files", u+".service", "--no-legend"); err == nil && strings.Contains(out, u+".service") {
			return u
		}
	}
	return "ssh"
}

// SSHStatus returns sshd service state and parsed config.
func SSHStatus() (*SSHInfo, error) {
	info := &SSHInfo{Config: map[string]string{}, Supported: true}
	info.ConfigPath = sshdConfigPath()
	info.Installed = info.ConfigPath != "" || hasBin("sshd")
	if info.Installed && info.ConfigPath != "" {
		if cfg, err := parseSSHDConfig(info.ConfigPath); err == nil {
			info.Config = cfg
		}
	}
	unit := sshUnit()
	if out, err := runOut("systemctl", "is-active", unit); err == nil {
		info.Active = strings.TrimSpace(out) == "active"
	} else if out2, err2 := runOut("service", unit, "status"); err2 == nil {
		info.Active = strings.Contains(out2, "running") || strings.Contains(out2, "start")
	}
	return info, nil
}

// SSHSetConfig writes sshd config changes with backup + validation.
func SSHSetConfig(updates map[string]string) error {
	path := sshdConfigPath()
	if path == "" {
		return fmt.Errorf("未找到 sshd_config")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// backup
	bak := path + ".bak-panel-" + time.Now().Format("20060102-150405")
	if err := os.WriteFile(bak, data, 0o600); err != nil {
		return fmt.Errorf("备份失败: %w", err)
	}
	// 值含换行会向 sshd_config 注入任意指令（绕过 API 层 key 白名单），一律拒绝
	for k, v := range updates {
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("配置值 %s 含非法字符", k)
		}
	}
	lines := strings.Split(string(data), "\n")
	remaining := map[string]bool{}
	for k := range updates {
		remaining[strings.ToLower(k)] = true
	}
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		fields := strings.Fields(trim)
		if len(fields) < 2 {
			continue
		}
		lk := strings.ToLower(fields[0])
		if remaining[lk] {
			// preserve canonical key casing from sshdConfigKeys
			canon := fields[0]
			for _, k := range sshdConfigKeys {
				if strings.EqualFold(k, fields[0]) {
					canon = k
					break
				}
			}
			lines[i] = canon + " " + updates[canon]
			delete(remaining, lk)
		}
	}
	// append keys not present
	for _, k := range sshdConfigKeys {
		lk := strings.ToLower(k)
		if remaining[lk] {
			lines = append(lines, k+" "+updates[k])
		}
	}
	newData := strings.Join(lines, "\n")
	if err := os.WriteFile(path, []byte(newData), 0o600); err != nil {
		return err
	}
	// validate before touching the service
	sshdBin := "sshd"
	if p := filepath.Join("/usr/sbin", "sshd"); util.FileExists(p) {
		sshdBin = p
	}
	if out, err := runOut(sshdBin, "-t"); err != nil {
		_ = os.WriteFile(path, data, 0o600) // restore
		return fmt.Errorf("sshd 配置校验失败: %s %s", err, strings.TrimSpace(out))
	}
	return nil
}

// SSHReload restarts/reloads sshd (restart required when Port changes).
func SSHReload(portChanged bool) error {
	unit := sshUnit()
	if portChanged {
		if _, err := runOut("systemctl", "restart", unit); err != nil {
			_, err2 := runOut("service", unit, "restart")
			return err2
		}
		return nil
	}
	if _, err := runOut("systemctl", "reload", unit); err != nil {
		_, err2 := runOut("service", unit, "reload")
		if err2 != nil {
			_, err3 := runOut("service", unit, "restart")
			return err3
		}
	}
	return nil
}

// SSHService performs start/stop/restart on the ssh unit.
func SSHService(action string) error {
	if action != "start" && action != "stop" && action != "restart" {
		return fmt.Errorf("未知操作 %q", action)
	}
	unit := sshUnit()
	if _, err := runOut("systemctl", action, unit); err != nil {
		_, err2 := runOut("service", unit, action)
		return err2
	}
	return nil
}

// SSHCheckPort reports whether the configured ssh port accepts TCP.
func SSHCheckPort(port int) bool {
	if port <= 0 {
		port = 22
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
	if conn != nil {
		conn.Close()
	}
	return err == nil
}

// ---------- Fail2Ban ----------

type F2BJail struct {
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	Banned  []string `json:"banned"`
}

type F2BStatus struct {
	Installed bool      `json:"installed"`
	Active    bool      `json:"active"`
	Jails     []F2BJail `json:"jails"`
}

func Fail2BanStatus() (*F2BStatus, error) {
	st := &F2BStatus{}
	if _, err := exec.LookPath("fail2ban-client"); err != nil {
		return st, nil
	}
	st.Installed = true
	if out, err := runOut("systemctl", "is-active", "fail2ban"); err == nil &&
		strings.TrimSpace(out) == "active" {
		st.Active = true
	}
	out, err := runOut("fail2ban-client", "status")
	if err != nil {
		return st, nil
	}
	var jails []string
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "Jail list"); i >= 0 {
			for _, j := range strings.Split(line[i+len("Jail list"):], ",") {
				if j = strings.TrimSpace(strings.TrimPrefix(j, ":")); j != "" {
					jails = append(jails, j)
				}
			}
		}
	}
	en := f2bJailEnabled()
	for _, j := range jails {
		jail := F2BJail{Name: j, Enabled: true}
		if v, ok := en[j]; ok {
			jail.Enabled = v
		}
		if jo, err := runOut("fail2ban-client", "status", j); err == nil {
			for _, line := range strings.Split(jo, "\n") {
				if i := strings.Index(line, "Banned IP list"); i >= 0 {
					rest := line[i+len("Banned IP list"):]
					if c := strings.Index(rest, ":"); c >= 0 {
						rest = rest[c+1:]
					}
					jail.Banned = append(jail.Banned, strings.Fields(rest)...)
				}
			}
		}
		st.Jails = append(st.Jails, jail)
	}
	// jail.local 中定义但未在 fail2ban-client 列表里的（通常是已禁用）也展示
	seen := map[string]bool{}
	for _, j := range st.Jails {
		seen[j.Name] = true
	}
	for _, name := range f2bJailSections() {
		if name == "DEFAULT" || seen[name] {
			continue
		}
		jail := F2BJail{Name: name, Enabled: true}
		if v, ok := en[name]; ok {
			jail.Enabled = v
		}
		st.Jails = append(st.Jails, jail)
	}
	return st, nil
}

func Fail2BanAction(action string) error {
	if action != "start" && action != "stop" && action != "restart" {
		return fmt.Errorf("unsupported action %q", action)
	}
	return runCmd("systemctl", action, "fail2ban")
}

func Fail2BanUnban(jail, ip string) error {
	if jail == "" || ip == "" {
		return fmt.Errorf("jail and ip required")
	}
	// jail 名会拼进 jail.local 段头 / fail2ban-client 参数，ip 会作 unbanip 参数，
	// 都必须过字符校验防注入
	if !f2bNameRe.MatchString(jail) {
		return fmt.Errorf("非法 jail 名 %q", jail)
	}
	if net.ParseIP(ip) == nil {
		return fmt.Errorf("非法 IP %q", ip)
	}
	return runCmd("fail2ban-client", "set", jail, "unbanip", ip)
}

var f2bNameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

const f2bJailLocal = "/etc/fail2ban/jail.local"

const f2bJailTemplate = `# Fail2Ban jail.local — 本文件覆盖 jail.conf 默认配置
# 常用 jail: sshd / recidive；enabled = true 启用

[DEFAULT]
bantime  = 10m
findtime = 10m
maxretry = 5
backend  = auto

[sshd]
enabled  = true
port     = ssh
logpath  = %(sshd_log)s
`

func Fail2BanGetConfig() (string, error) {
	b, err := os.ReadFile(f2bJailLocal)
	if os.IsNotExist(err) {
		return f2bJailTemplate, nil
	}
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func Fail2BanSaveConfig(text string) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("config empty")
	}
	if b, err := os.ReadFile(f2bJailLocal); err == nil {
		_ = os.WriteFile(f2bJailLocal+".bak", b, 0644)
	}
	if err := os.WriteFile(f2bJailLocal, []byte(text), 0644); err != nil {
		return err
	}
	// 校验并重载；失败尝试回滚
	if out, err := runOut("fail2ban-client", "-t"); err != nil {
		if b, rerr := os.ReadFile(f2bJailLocal + ".bak"); rerr == nil {
			_ = os.WriteFile(f2bJailLocal, b, 0644)
		}
		return fmt.Errorf("fail2ban-client -t: %s: %w", strings.TrimSpace(out), err)
	}
	_ = runCmd("fail2ban-client", "reload")
	return nil
}

// parseJailEnabled 从 jail.local 文本解析各 jail 的 enabled 值（缺省视为启用）
func parseJailEnabled(text string) map[string]bool {
	m := map[string]bool{}
	cur := ""
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			cur = strings.Trim(t, "[]")
			continue
		}
		if strings.HasPrefix(strings.ToLower(t), "enabled") {
			if i := strings.Index(t, "="); i >= 0 {
				v := strings.TrimSpace(t[i+1:])
				m[cur] = v == "true" || v == "yes" || v == "1" || v == "on"
			}
		}
	}
	return m
}

// f2bJailEnabled 解析 jail.local 中各 jail 的 enabled 值（缺省视为启用）
func f2bJailEnabled() map[string]bool {
	b, err := os.ReadFile(f2bJailLocal)
	if err != nil {
		return map[string]bool{}
	}
	return parseJailEnabled(string(b))
}

// parseJailSections 返回 jail.local 文本中定义的 jail 段名（按出现顺序，去 DEFAULT）
func parseJailSections(text string) []string {
	var names []string
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			name := strings.Trim(t, "[]")
			if name != "DEFAULT" {
				names = append(names, name)
			}
		}
	}
	return names
}

// f2bJailSections 返回 jail.local 中定义的 jail 段名（按出现顺序，去 DEFAULT）
func f2bJailSections() []string {
	b, err := os.ReadFile(f2bJailLocal)
	if err != nil {
		return nil
	}
	return parseJailSections(string(b))
}

// Fail2BanSetJail 设置 jail.local 中指定 jail 的 enabled 值
func Fail2BanSetJail(name string, enabled bool) error {
	// name 会写入 jail.local 的 [name] 段头，必须过字符校验防配置注入
	if !f2bNameRe.MatchString(name) || name == "DEFAULT" {
		return fmt.Errorf("invalid jail name")
	}
	val := "false"
	if enabled {
		val = "true"
	}
	b, err := os.ReadFile(f2bJailLocal)
	if os.IsNotExist(err) {
		b = []byte(f2bJailTemplate)
	} else if err != nil {
		return err
	}
	_ = os.WriteFile(f2bJailLocal+".bak", b, 0644)
	lines := strings.Split(string(b), "\n")
	inSec, found, skipDup := false, false, false
	seen := false
	var out []string
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			if inSec && !found && !skipDup {
				out = append(out, "enabled = "+val)
				found = true
			}
			inSec = t == "["+name+"]"
			// 同名段只保留第一次出现，跳过后续重复段（fail2ban 遇重复段直接拒绝启动）
			skipDup = inSec && seen
			if inSec {
				seen = true
				found = false
			}
			if skipDup {
				continue
			}
			out = append(out, line)
			continue
		}
		if skipDup {
			continue
		}
		if inSec && !found && strings.HasPrefix(strings.ToLower(t), "enabled") && strings.Contains(t, "=") {
			indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			out = append(out, indent+"enabled = "+val)
			found = true
			continue
		}
		out = append(out, line)
	}
	if inSec && !found && !skipDup {
		out = append(out, "enabled = "+val)
	}
	if !seen {
		out = append(out, "", "["+name+"]", "enabled = "+val)
	}
	if err := os.WriteFile(f2bJailLocal, []byte(strings.Join(out, "\n")), 0644); err != nil {
		return err
	}
	_ = runCmd("fail2ban-client", "reload")
	return nil
}

// ---------- Timezone ----------

func Timezone() (string, error) {
	if out, err := runOut("timedatectl", "show", "-p", "Timezone", "--value"); err == nil {
		if tz := strings.TrimSpace(out); tz != "" {
			return tz, nil
		}
	}
	b, err := os.ReadFile("/etc/timezone")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func SetTimezone(tz string) error {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return fmt.Errorf("timezone empty")
	}
	// 只允许合法时区名（存在于 zoneinfo 中）
	if _, err := os.Stat("/usr/share/zoneinfo/" + tz); err != nil {
		return fmt.Errorf("invalid timezone %q", tz)
	}
	if err := runCmd("timedatectl", "set-timezone", tz); err != nil {
		// timedatectl 可能因权限失败，回退直接写文件
		if werr := os.WriteFile("/etc/timezone", []byte(tz+"\n"), 0644); werr != nil {
			return fmt.Errorf("timedatectl: %v; fallback: %v", err, werr)
		}
		_ = os.Remove("/etc/localtime")
		return os.Symlink("/usr/share/zoneinfo/"+tz, "/etc/localtime")
	}
	return nil
}
