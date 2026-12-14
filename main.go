// Command panel is a lightweight Linux server management panel.
// Backend: Go + net/http + SQLite(GORM). Frontend: vanilla HTML/CSS/JS embedded via go:embed.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"panel/internal/api"
	"panel/internal/auth"
	"panel/internal/config"
	"panel/internal/store"
)

//go:embed all:web
var webFS embed.FS

func main() {
	addr := flag.String("addr", "", "listen address (overrides config)")
	fileRoot := flag.String("file-root", "", "file manager root directory")
	mode := flag.String("mode", "", "dev|prod (overrides config)")
	flag.Parse()

	// Only the installed `panel` binary opens the interactive console when run
	// bare on a TTY. `go run main.go` (temp exe name) and `panel -addr ...`
	// keep serving the HTTP server.
	if len(flag.Args()) > 0 {
		runCLI(flag.Args())
		return
	}
	if filepath.Base(os.Args[0]) == "panel" &&
		!cliFlagSet("addr") && !cliFlagSet("file-root") && !cliFlagSet("mode") && stdinIsTTY() {
		runInteractive()
		return
	}

	// The panel may be launched with a minimal PATH (IDE run config, service
	// unit, restricted shell). Ensure standard bin/sbin dirs are searchable so
	// LookPath and child processes can find ufw, sshd, systemctl, etc.
	var pathDirs []string
	seenDir := map[string]bool{}
	for _, d := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		if d != "" && !seenDir[d] {
			seenDir[d] = true
			pathDirs = append(pathDirs, d)
		}
	}
	for _, d := range []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin", "/snap/bin"} {
		if !seenDir[d] {
			seenDir[d] = true
			pathDirs = append(pathDirs, d)
		}
	}
	os.Setenv("PATH", strings.Join(pathDirs, string(os.PathListSeparator)))

	cfgPath, err := config.Path()
	if err != nil {
		log.Fatalf("resolve config path: %v", err)
	}
	config.MigrateLegacy(filepath.Dir(cfgPath))
	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	listenEmpty := cfg.Listen == ""
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:8080"
	}
	if cfg.Mode == "" {
		cfg.Mode = config.ModeProd
	}
	if *mode != "" {
		cfg.Mode = *mode
	}
	if cfg.FileRoot == "" {
		cfg.FileRoot = "/"
	}
	if cfg.DBPath == "" {
		cfg.DBPath = filepath.Join(cfg.Dir(), "panel.db")
	}
	cfg.FixLegacyPaths()
	if *addr != "" {
		cfg.Listen = *addr
	}
	if *fileRoot != "" {
		cfg.FileRoot = *fileRoot
	}
	if cfg.FileRoot != "" {
		if abs, err := filepath.Abs(cfg.FileRoot); err == nil {
			cfg.FileRoot = abs
		}
	}
	if cfg.DBPath != "" {
		if abs, err := filepath.Abs(cfg.DBPath); err == nil {
			cfg.DBPath = abs
		}
	}
	if err := cfg.Save(); err != nil {
		log.Fatalf("save config: %v", err)
	}

	// ---- database ----
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open database %s: %v", cfg.DBPath, err)
	}
	defer func() {
		if sqlDB, err := st.DB(); err == nil {
			sqlDB.Close()
		}
	}()

	// JWT secret persisted in settings table
	jwtSecret, err := st.GetSetting("jwt_secret")
	if err != nil {
		log.Fatalf("read jwt_secret: %v", err)
	}
	if jwtSecret == "" {
		jwtSecret, err = config.GenerateSecret()
		if err != nil {
			log.Fatalf("generate jwt secret: %v", err)
		}
		if err := st.SetSetting("jwt_secret", jwtSecret); err != nil {
			log.Fatalf("save jwt_secret: %v", err)
		}
	}

	// 首次部署随机生成安全入口（sec_path 存数据库 cfg.sec_path；已设置过则不再生成）
	if cfg.SecPath == "" {
		if _, ok, err := st.GetSettingOK("cfg.sec_path"); err == nil && !ok {
			if sec, err := config.GeneratePassword(); err == nil && sec != "" {
				_ = st.SetSetting("cfg.sec_path", sec)
				cfg.SecPath = sec
				fmt.Printf("==============================================\n")
				fmt.Printf("  安全入口已随机生成: /%s\n", sec)
				fmt.Printf("  (访问面板需带此前缀，已保存到数据库)\n")
				fmt.Printf("==============================================\n")
			}
		}
	}

	// ---- first-run account ----
	mgr := auth.New(st, jwtSecret)
	userCount, err := st.UserCount()
	if err != nil {
		log.Fatalf("count users: %v", err)
	}
	if cfg.Mode == config.ModeDev {
		// dev mode: keep admin/admin in sync, but don't resurrect it
		// after the user renamed the account
		users := mgr.Users()
		hasAdmin := false
		for _, u := range users {
			if u == "admin" {
				hasAdmin = true
			}
		}
		if len(users) == 0 || hasAdmin {
			if err := mgr.SetPassword("admin", "admin"); err != nil {
				log.Fatalf("sync dev admin: %v", err)
			}
		}
		if userCount == 0 {
			fmt.Println("==============================================")
			fmt.Println("  Dev mode: admin / admin")
			fmt.Println("==============================================")
		}
	} else if userCount == 0 {
		// 首次部署：随机监听端口（仅当 listen 未配置）、随机用户名/密码。
		// 默认只绑 127.0.0.1：面板全程 HTTP，公网暴露前应由反代终结 TLS
		// 或在 config.json 显式配置 listen。
		if listenEmpty {
			port := 20000 + rand.Intn(40000)
			cfg.Listen = fmt.Sprintf("127.0.0.1:%d", port)
			if err := cfg.Save(); err != nil {
				log.Printf("save listen: %v", err)
			}
		}
		user, err := config.GeneratePassword()
		if err != nil {
			log.Fatalf("generate username: %v", err)
		}
		pwd, err := config.GeneratePassword()
		if err != nil {
			log.Fatalf("generate password: %v", err)
		}
		if err := mgr.SetPassword(user, pwd); err != nil {
			log.Fatalf("create account: %v", err)
		}
		writeInitCreds(cfg, user, pwd)
		fmt.Printf("==============================================\n")
		fmt.Printf("  First run! Account created.\n")
		fmt.Printf("  username: %s\n", user)
		fmt.Printf("  password: %s\n", pwd)
		fmt.Printf("  (credentials also saved to %s)\n", filepath.Join(cfg.Dir(), "init.txt"))
		fmt.Printf("==============================================\n")
	}

	// 首次启动创建默认站点/备份目录（aaPanel 风格 /www 结构）
	for _, d := range []string{"/www/wwwroot", "/www/wwwbackup"} {
		if err := os.MkdirAll(d, 0755); err != nil {
			log.Printf("创建目录 %s 失败: %v", d, err)
		}
	}

	srv := api.NewServer(cfg, mgr, webFS, st)
	httpSrv := &http.Server{
		Addr:    cfg.Listen,
		Handler: srv.Handler(),
		// ReadHeaderTimeout bounds header reads and mitigates Slowloris.
		// Read/Write timeouts stay unset: WebSocket sessions are hijacked
		// long-lived connections and file transfers can be large.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Printf("panel listening on http://%s  (config: %s, db: %s, mode: %s, file root: %s)",
		cfg.Listen, cfgPath, cfg.DBPath, cfg.Mode, cfg.FileRoot)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server: %v", err)
		}
	case <-ctx.Done():
		log.Println("收到退出信号，正在优雅关闭…")
		shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shCtx); err != nil {
			log.Printf("graceful shutdown: %v", err)
		}
	}
}
