package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mattn/go-isatty"
	"panel/internal/auth"
	"panel/internal/config"
	"panel/internal/store"
)

// cliFlagSet reports whether a flag was explicitly provided.
func cliFlagSet(name string) bool {
	found := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func stdinIsTTY() bool {
	// /dev/null is also a character device; use a real isatty check so
	// systemd (StandardInput=null) does not drop into the interactive console.
	return isatty.IsTerminal(os.Stdin.Fd())
}

// findConfigPath locates config.json: cwd first (manual runs), then the
// systemd data dir, then the legacy user config dir.
func findConfigPath() string {
	candidates := []string{
		filepath.Join(".", "config.json"),
		"/www/panel/data/config.json",
		"/var/lib/panel/config.json",
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".config", "panel", "config.json"))
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			if abs, err := filepath.Abs(p); err == nil {
				return abs
			}
			return p
		}
	}
	if p, err := config.Path(); err == nil {
		return p
	}
	return "config.json"
}

func loadCLIConfig() (*config.Config, string, error) {
	path := findConfigPath()
	cfg, err := config.Load(path)
	if err != nil {
		return nil, path, err
	}
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:8080"
	}
	if cfg.Mode == "" {
		cfg.Mode = config.ModeProd
	}
	if cfg.FileRoot == "" {
		cfg.FileRoot = "/"
	}
	if cfg.DBPath == "" {
		cfg.DBPath = filepath.Join(cfg.Dir(), "panel.db")
	}
	cfg.FixLegacyPaths()
	return cfg, path, nil
}

func openCLIStore(cfg *config.Config) (*store.Store, error) {
	return store.Open(cfg.DBPath)
}

func svc(name string, args ...string) error {
	cmd := exec.Command("systemctl", append([]string{name}, args...)...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func cliInfo(cfg *config.Config) {
	fmt.Println("========== 面板信息 ==========")
	fmt.Printf("监听地址: %s\n", cfg.Listen)
	fmt.Printf("运行模式: %s\n", cfg.Mode)
	fmt.Printf("文件根目录: %s\n", cfg.FileRoot)
	fmt.Printf("配置文件: %s\n", findConfigPath())
	fmt.Printf("数据库: %s\n", cfg.DBPath)
	if out, err := exec.Command("systemctl", "is-active", "panel.service").Output(); err == nil {
		fmt.Printf("服务状态: %s\n", strings.TrimSpace(string(out)))
	}
	fmt.Println("=============================")
}

func cliSetAddr(cfg *config.Config, addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return fmt.Errorf("地址不能为空")
	}
	cfg.Listen = addr
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Printf("已写入 listen=%s\n", addr)
	if err := svc("restart", "panel.service"); err != nil {
		fmt.Println("已保存，但 systemctl restart 失败，请手动重启服务")
	} else {
		fmt.Println("服务已重启")
	}
	return nil
}

func cliSetPass(user, pass string) error {
	if len([]rune(user)) < 5 {
		return fmt.Errorf("用户名长度不能少于 5 位")
	}
	cfg, _, err := loadCLIConfig()
	if err != nil {
		return err
	}
	st, err := openCLIStore(cfg)
	if err != nil {
		return err
	}
	defer func() {
		if sqlDB, err := st.DB(); err == nil {
			sqlDB.Close()
		}
	}()
	mgr := auth.New(st, "cli")
	if err := mgr.SetPassword(user, pass); err != nil {
		return err
	}
	fmt.Printf("账号 %s 密码已更新\n", user)
	return nil
}

func cliSetSecPath(cfg *config.Config, reader *bufio.Reader) {
	st, err := openCLIStore(cfg)
	if err != nil {
		fmt.Println("失败:", err)
		return
	}
	defer func() {
		if sqlDB, err := st.DB(); err == nil {
			sqlDB.Close()
		}
	}()
	cur, _ := st.GetSetting("cfg.sec_path")
	p := strings.Trim(prompt(reader, "安全入口路径（留空=关闭）", cur), "/")
	if err := st.SetSetting("cfg.sec_path", p); err != nil {
		fmt.Println("失败:", err)
		return
	}
	back, _ := st.GetSetting("cfg.sec_path")
	fmt.Printf("已写入 cfg.sec_path=%q（回读=%q）\n", p, back)
	if p == "" {
		fmt.Println("已关闭安全入口")
	} else {
		fmt.Printf("已设置安全入口: /%s/\n", p)
	}
	if err := svc("restart", "panel.service"); err != nil {
		fmt.Println("已保存，请手动重启服务")
	} else {
		fmt.Println("服务已重启")
	}
}

func cliSetFileRoot(cfg *config.Config, reader *bufio.Reader) {
	p := prompt(reader, "文件管理根目录", cfg.FileRoot)
	if p == "" {
		fmt.Println("不能为空")
		return
	}
	if st, err := os.Stat(p); err != nil || !st.IsDir() {
		fmt.Println("目录不存在:", p)
		return
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	cfg.FileRoot = p
	if err := cfg.Save(); err != nil {
		fmt.Println("失败:", err)
		return
	}
	fmt.Println("已设置 file_root =", p)
	if err := svc("restart", "panel.service"); err != nil {
		fmt.Println("已保存，请手动重启服务")
	} else {
		fmt.Println("服务已重启")
	}
}

func cliSetMode(cfg *config.Config, reader *bufio.Reader) {
	m := prompt(reader, "运行模式 (dev/prod)", cfg.Mode)
	if m != "dev" && m != "prod" {
		fmt.Println("仅支持 dev 或 prod")
		return
	}
	cfg.Mode = m
	if err := cfg.Save(); err != nil {
		fmt.Println("失败:", err)
		return
	}
	fmt.Println("已设置 mode =", m)
	if err := svc("restart", "panel.service"); err != nil {
		fmt.Println("已保存，请手动重启服务")
	} else {
		fmt.Println("服务已重启")
	}
}

func cliToggleCaptcha(cfg *config.Config, reader *bufio.Reader) {
	st, err := openCLIStore(cfg)
	if err != nil {
		fmt.Println("失败:", err)
		return
	}
	defer func() {
		if sqlDB, err := st.DB(); err == nil {
			sqlDB.Close()
		}
	}()
	cur, _ := st.GetSetting("cfg.captcha")
	on := cur == "true" || cur == "1"
	def := "off"
	if on {
		def = "on"
	}
	v := prompt(reader, "登录验证码 (on/off)", def)
	val := "false"
	if v == "on" || v == "true" || v == "1" || v == "开" {
		val = "true"
	}
	if err := st.SetSetting("cfg.captcha", val); err != nil {
		fmt.Println("失败:", err)
		return
	}
	fmt.Println("验证码已", map[bool]string{true: "开启", false: "关闭"}[val == "true"])
	if err := svc("restart", "panel.service"); err != nil {
		fmt.Println("已保存，请手动重启服务")
	} else {
		fmt.Println("服务已重启")
	}
}

func cliSetLang(cfg *config.Config, reader *bufio.Reader) {
	st, err := openCLIStore(cfg)
	if err != nil {
		fmt.Println("失败:", err)
		return
	}
	defer func() {
		if sqlDB, err := st.DB(); err == nil {
			sqlDB.Close()
		}
	}()
	cur, _ := st.GetSetting("cfg.lang")
	l := prompt(reader, "语言 (zh/en/auto)", map[string]string{"": "auto", "zh": "zh", "en": "en"}[cur])
	if l != "zh" && l != "en" {
		l = ""
	}
	if err := st.SetSetting("cfg.lang", l); err != nil {
		fmt.Println("失败:", err)
		return
	}
	fmt.Println("语言已设置:", map[string]string{"": "自动", "zh": "中文", "en": "English"}[l])
	if err := svc("restart", "panel.service"); err != nil {
		fmt.Println("已保存，请手动重启服务")
	} else {
		fmt.Println("服务已重启")
	}
}

func cliOpenFirewall(cfg *config.Config) {
	port := cfg.Listen[strings.LastIndex(cfg.Listen, ":")+1:]
	if port == "" || port == cfg.Listen {
		fmt.Println("无法解析端口")
		return
	}
	if out, err := exec.Command("ufw", "status").Output(); err == nil && strings.Contains(string(out), "Status: active") {
		if err := exec.Command("ufw", "allow", port+"/tcp").Run(); err != nil {
			fmt.Println("ufw 放行失败:", err)
		} else {
			fmt.Printf("ufw 已放行 %s/tcp\n", port)
		}
	} else {
		fmt.Println("ufw 未启用或未安装，请手动放行端口", port)
	}
}

func prompt(reader *bufio.Reader, label, def string) string {
	if def != "" {
		fmt.Printf("%s [%s]: ", label, def)
	} else {
		fmt.Printf("%s: ", label)
	}
	line, _ := reader.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	return line
}

func cliServiceAction(action string) {
	switch action {
	case "restart":
		_ = svc("restart", "panel.service")
	case "stop":
		_ = svc("stop", "panel.service")
	case "start":
		_ = svc("start", "panel.service")
	}
}

// runInteractive is the `panel` console menu (aaPanel/宝塔 style).
func runInteractive() {
	cfg, _, err := loadCLIConfig()
	if err != nil {
		fmt.Println("加载配置失败:", err)
		return
	}
	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Println("\n========== Panel 控制台 ==========")
		fmt.Println("1. 查看面板信息")
		fmt.Println("2. 修改监听地址/端口")
		fmt.Println("3. 修改登录信息")
		fmt.Println("4. 重启服务")
		fmt.Println("5. 停止服务")
		fmt.Println("6. 启动服务")
		fmt.Println("7. 防火墙放行端口")
		fmt.Println("8. 修改安全入口")
		fmt.Println("9. 修改文件根目录")
		fmt.Println("10. 切换运行模式")
		fmt.Println("11. 开关登录验证码")
		fmt.Println("12. 修改语言")
		fmt.Println("13. 退出")
		fmt.Print("请选择 [1-13]: ")
		line, _ := reader.ReadString('\n')
		switch strings.TrimSpace(line) {
		case "1":
			cliInfo(cfg)
		case "2":
			addr := prompt(reader, "监听地址", cfg.Listen)
			if err := cliSetAddr(cfg, addr); err != nil {
				fmt.Println("失败:", err)
			}
		case "3":
			user := prompt(reader, "用户名", "admin")
			pass := prompt(reader, "新密码", "")
			pass2 := prompt(reader, "确认新密码", "")
			if pass == "" || pass != pass2 {
				fmt.Println("两次输入的密码不一致或为空")
			} else if err := cliSetPass(user, pass); err != nil {
				fmt.Println("失败:", err)
			}
		case "4":
			cliServiceAction("restart")
		case "5":
			cliServiceAction("stop")
		case "6":
			cliServiceAction("start")
		case "7":
			cliOpenFirewall(cfg)
		case "8":
			cliSetSecPath(cfg, reader)
		case "9":
			cliSetFileRoot(cfg, reader)
		case "10":
			cliSetMode(cfg, reader)
		case "11":
			cliToggleCaptcha(cfg, reader)
		case "12":
			cliSetLang(cfg, reader)
		case "13":
			return
		default:
			fmt.Println("无效选择")
		}
	}
}

// runCLI handles non-interactive subcommands: panel <cmd> [args]
func runCLI(args []string) {
	cfg, _, err := loadCLIConfig()
	if err != nil {
		fmt.Println("加载配置失败:", err)
		os.Exit(1)
	}
	switch args[0] {
	case "menu", "ctl", "-i":
		runInteractive()
	case "info":
		cliInfo(cfg)
	case "setaddr":
		if len(args) < 2 {
			fmt.Println("用法: panel setaddr <addr>")
			os.Exit(1)
		}
		if err := cliSetAddr(cfg, args[1]); err != nil {
			fmt.Println("失败:", err)
			os.Exit(1)
		}
	case "setpass":
		if len(args) < 3 {
			fmt.Println("用法: panel setpass <user> <pass>")
			os.Exit(1)
		}
		if err := cliSetPass(args[1], args[2]); err != nil {
			fmt.Println("失败:", err)
			os.Exit(1)
		}
	case "getsec":
		st, err := openCLIStore(cfg)
		if err != nil {
			fmt.Println("失败:", err)
			os.Exit(1)
		}
		v, _ := st.GetSetting("cfg.sec_path")
		if sqlDB, err := st.DB(); err == nil {
			sqlDB.Close()
		}
		fmt.Print(v)
	case "setsec":
		p := ""
		if len(args) > 1 {
			p = strings.Trim(args[1], "/")
		}
		st, err := openCLIStore(cfg)
		if err != nil {
			fmt.Println("失败:", err)
			os.Exit(1)
		}
		if err := st.SetSetting("cfg.sec_path", p); err != nil {
			fmt.Println("失败:", err)
			os.Exit(1)
		}
		if sqlDB, err := st.DB(); err == nil {
			sqlDB.Close()
		}
		fmt.Printf("sec_path=%s\n", p)
	case "restart", "stop", "start":
		cliServiceAction(args[0])
	case "fw":
		cliOpenFirewall(cfg)
	default:
		fmt.Println("未知命令:", args[0])
		fmt.Println("用法: panel [menu|info|setaddr|setpass|getsec|setsec|restart|stop|start|fw]")
		os.Exit(1)
	}
}

// allowFirewallPort opens the port in ufw when the firewall is active.
func allowFirewallPort(port string) {
	if out, err := exec.Command("ufw", "status").Output(); err == nil && strings.Contains(string(out), "Status: active") {
		_ = exec.Command("ufw", "allow", port+"/tcp").Run()
	}
}

// writeInitCreds saves first-run login info to <data>/init.txt (0600).
func writeInitCreds(cfg *config.Config, user, pass string) {
	port := cfg.Listen
	if i := strings.LastIndex(port, ":"); i >= 0 {
		port = port[i+1:]
	}
	sec := ""
	if cfg.SecPath != "" {
		sec = "/" + cfg.SecPath
	}
	content := fmt.Sprintf("panel_url=http://<服务器IP>:%s%s\nusername=%s\npassword=%s\n", port, sec, user, pass)
	_ = os.WriteFile(filepath.Join(cfg.Dir(), "init.txt"), []byte(content), 0o600)
}
