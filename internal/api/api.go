// Package api wires HTTP handlers, auth middleware, and static assets.
package api

import (
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"panel/internal/auth"
	"panel/internal/config"
	"panel/internal/files"
	"panel/internal/proj"
	"panel/internal/sdk"
	"panel/internal/soft"
	"panel/internal/store"
	"panel/internal/sysinfo"
	"panel/internal/util"
)

type ctxKey string

const ctxUser ctxKey = "user"

type Server struct {
	cfg   *config.Config
	auth  *auth.Manager
	fm    *files.Manager
	info  *sysinfo.Info
	soft  *soft.Manager
	proj  *proj.Manager
	sdk   *sdk.Manager
	web   fs.FS
	store *store.Store
	mux   *http.ServeMux

	loginMu     sync.Mutex
	loginFails  map[string]*loginAttempt
	loginLoaded bool // loginFails 是否已从 DB 恢复

	// recentLogins 让登录幂等：同一 user+IP 在窗口期内的重复登录
	// （网络重试/双击）返回同一 token，而不是签发新会话把上一个踢掉。
	recentMu     sync.Mutex
	recentLogins map[string]recentLogin
}

type loginAttempt struct {
	fails       int
	lockedUntil time.Time
}

// recentLogin 记录一次成功登录的 token，供窗口期内的重试复用。
type recentLogin struct {
	token string
	exp   time.Time
	at    time.Time
}

const (
	maxLoginFails = 8
	loginLockDur  = 60 * time.Second
	// loginIdemWindow 是登录幂等窗口：同 user+IP 在此期间重复登录
	// 视为同一次登录的重试，复用已签发的 token。
	loginIdemWindow = 60 * time.Second
)

// NewServer builds the HTTP server. webFS must contain the frontend
// assets at its root (index.html, css/, js/, ...).
func NewServer(cfg *config.Config, mgr *auth.Manager, webFS fs.FS, st *store.Store) *Server {
	s := &Server{
		cfg:          cfg,
		auth:         mgr,
		fm:           files.NewManager(cfg.FileRoot),
		store:        st,
		loginFails:   map[string]*loginAttempt{},
		recentLogins: map[string]recentLogin{},
	}
	if webFS != nil {
		if sub, err := fs.Sub(webFS, "web"); err == nil {
			s.web = sub
		} else {
			s.web = webFS
		}
	}
	if info, err := sysinfo.HostInfo(); err == nil {
		s.info = info
	}
	s.soft = soft.New()
	dataDir, _ := config.Dir()
	if dataDir == "" {
		dataDir = "."
	}
	sdkRoot := cfg.SDKRoot
	if sdkRoot == "" {
		sdkRoot = filepath.Join(dataDir, "sdks")
	}
	s.sdk = sdk.New(sdkRoot)
	// 软件商店联动 SDK 运行时：项目级安装的 node/python/go/nginx 等不在
	// 系统 PATH，商店需感知否则会误报"未安装"诱导重复安装
	s.soft.SetSDKVersions(s.sdk.Installed)
	s.proj = proj.New(filepath.Join(dataDir, "projects.json"), s.sdk, s.defaultSDK)
	s.proj.SetGlobals(s.wafGlobals)
	// 反代项目（ProxyDomain）的 WAF 日志在全局 nginx access 目录，封禁后 reload 全局 nginx
	s.proj.SetAccessLogPath(func(p *proj.Project) string {
		if p.ProxyDomain != "" {
			return s.wwwPath("access") + "/" + p.ID + ".log"
		}
		return ""
	})
	s.proj.SetBanReload(func(p *proj.Project) string {
		if p.ProxyDomain == "" {
			return ""
		}
		conf := s.nginxConfPath()
		bin := s.nginxBin(conf)
		root := filepath.Dir(filepath.Dir(conf))
		return util.ShQuote(bin) + " -p " + util.ShQuote(root+"/") + " -c " + util.ShQuote(conf) + " -s reload"
	})
	s.loadDBSettings()
	_ = s.saveFileConfig()
	s.routes()
	log.Printf("file_root = %s", s.fm.Root)
	return s
}

func (s *Server) Handler() http.Handler {
	return s.recoverMW(s.entrance(securityHeaders(s.mux)))
}

// entrance gates every request behind cfg.SecPath when set: /<path>/ serves
// the SPA and /<path>/api/* the backend; anything else returns the configured
// error status. Requests from an already-signed-in browser (panel_auth
// cookie) are accepted without the prefix so the SPA can hide it via
// replaceState after login. Unauthenticated traffic — including the login
// endpoint itself — must know the prefix, which keeps the credential
// brute-force surface undiscoverable.
func (s *Server) entrance(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.Trim(s.cfg.SecPath, "/")
		if p == "" {
			next.ServeHTTP(w, r)
			return
		}
		path := r.URL.Path
		prefix := "/" + p
		if path == prefix {
			// ensure trailing slash so relative asset URLs resolve under the prefix
			http.Redirect(w, r, prefix+"/", http.StatusMovedPermanently)
			return
		}
		if strings.HasPrefix(path, prefix+"/") {
			r2 := r.Clone(r.Context())
			r2.URL.Path = path[len(prefix):]
			next.ServeHTTP(w, r2)
			return
		}
		// 已登录浏览器（登录时下发的 panel_auth cookie）允许不带前缀访问，
		// 使前端可以在登录后用 replaceState 隐藏安全入口前缀
		if s.hasAuthCookie(r) {
			next.ServeHTTP(w, r)
			return
		}
		s.serveErrorPage(w, s.secErrCode())
	})
}

// secErrCode returns the configured HTTP status for rejected entrance
// requests, defaulting to 404.
func (s *Server) secErrCode() int {
	c := s.cfg.SecErrCode
	if (c >= 400 && c <= 599) || c == 444 {
		return c
	}
	return http.StatusNotFound
}

// hasAuthCookie reports whether the request carries a valid panel_auth
// cookie (the JWT issued at login).
func (s *Server) hasAuthCookie(r *http.Request) bool {
	c, err := r.Cookie("panel_auth")
	if err != nil || c.Value == "" {
		return false
	}
	_, err = s.auth.Validate(c.Value)
	return err == nil
}

func (s *Server) routes() {
	m := http.NewServeMux()

	// auth
	m.HandleFunc("GET /api/lang", s.handleLang)
	m.HandleFunc("GET /api/captcha", s.handleCaptcha)
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/logout", s.handleLogout)
	m.Handle("GET /api/auth/me", s.authMW(http.HandlerFunc(s.handleMe)))
	m.Handle("POST /api/auth/password", s.authMW(http.HandlerFunc(s.handleChangePassword)))
	m.Handle("POST /api/auth/username", s.authMW(http.HandlerFunc(s.handleChangeUsername)))

	// system
	m.Handle("GET /api/system/info", s.authMW(http.HandlerFunc(s.handleSysInfo)))
	m.Handle("GET /api/system/stats", s.authMW(http.HandlerFunc(s.handleSysStats)))

	// processes
	m.Handle("GET /api/processes", s.authMW(http.HandlerFunc(s.handleListProcesses)))
	m.Handle("POST /api/processes/{pid}/kill", s.authMW(http.HandlerFunc(s.handleKillProcess)))

	// software store
	m.Handle("GET /api/softwares", s.authMW(http.HandlerFunc(s.handleSoftList)))
	m.Handle("POST /api/softwares/{id}/action", s.authMW(http.HandlerFunc(s.handleSoftAction)))
	m.Handle("GET /api/softwares/{id}/log", s.authMW(http.HandlerFunc(s.handleSoftLog)))
	m.Handle("GET /api/softwares/nginx/conf", s.authMW(http.HandlerFunc(s.handleNginxConfGet)))
	m.Handle("PUT /api/softwares/nginx/conf", s.authMW(http.HandlerFunc(s.handleNginxConfPut)))
	m.Handle("GET /api/softwares/nginx/service", s.authMW(http.HandlerFunc(s.handleNginxServiceGet)))
	m.Handle("POST /api/softwares/nginx/service", s.authMW(http.HandlerFunc(s.handleNginxServiceAction)))
	m.Handle("GET /api/softwares/{id}/versions", s.authMW(http.HandlerFunc(s.handleSoftVersions)))
	m.Handle("GET /api/mirror", s.authMW(http.HandlerFunc(s.handleMirrorInfo)))
	m.Handle("POST /api/mirror", s.authMW(http.HandlerFunc(s.handleMirrorSwitch)))

	// databases
	m.Handle("GET /api/dbs", s.authMW(http.HandlerFunc(s.handleDBList)))
	m.Handle("POST /api/dbs/{id}/service", s.authMW(http.HandlerFunc(s.handleDBService)))
	m.Handle("POST /api/dbs/mysql/query", s.authMW(http.HandlerFunc(s.handleMySQLQuery)))
	m.Handle("POST /api/dbs/mysql/export", s.authMW(http.HandlerFunc(s.handleMySQLExport)))
	m.Handle("POST /api/dbs/mysql/import", s.authMW(http.HandlerFunc(s.handleMySQLImport)))
	m.Handle("POST /api/dbs/redis", s.authMW(http.HandlerFunc(s.handleRedisOp)))
	m.Handle("GET /api/dbs/creds", s.authMW(http.HandlerFunc(s.handleDBCreds)))
	m.Handle("PUT /api/dbs/creds", s.authMW(http.HandlerFunc(s.handleDBCreds)))

	// projects
	m.Handle("GET /api/projects", s.authMW(http.HandlerFunc(s.handleProjList)))
	m.Handle("POST /api/projects", s.authMW(http.HandlerFunc(s.handleProjCreate)))
	m.Handle("PUT /api/projects/{id}", s.authMW(http.HandlerFunc(s.handleProjUpdate)))
	m.Handle("DELETE /api/projects/{id}", s.authMW(http.HandlerFunc(s.handleProjDelete)))
	m.Handle("POST /api/projects/{id}/action", s.authMW(http.HandlerFunc(s.handleProjAction)))
	m.Handle("GET /api/projects/{id}/waf", s.authMW(http.HandlerFunc(s.handleProjWAFGet)))
	m.Handle("PUT /api/projects/{id}/waf", s.authMW(http.HandlerFunc(s.handleProjWAFPut)))
	m.Handle("GET /api/projects/{id}/waf/bans", s.authMW(http.HandlerFunc(s.handleProjWAFBans)))
	m.Handle("POST /api/projects/{id}/waf/ban", s.authMW(http.HandlerFunc(s.handleProjWAFBan)))
	m.Handle("POST /api/projects/{id}/waf/unban", s.authMW(http.HandlerFunc(s.handleProjWAFUnban)))
	m.Handle("POST /api/systemd/install", s.authMW(http.HandlerFunc(s.handleSystemdInstall)))
	m.Handle("POST /api/systemd/remove", s.authMW(http.HandlerFunc(s.handleSystemdRemove)))
	m.Handle("GET /api/docker/containers", s.authMW(http.HandlerFunc(s.handleDockerContainers)))
	m.Handle("POST /api/docker/{id}/action", s.authMW(http.HandlerFunc(s.handleDockerAction)))
	m.Handle("GET /api/docker/mirror", s.authMW(http.HandlerFunc(s.handleDockerMirror)))
	m.Handle("POST /api/docker/mirror", s.authMW(http.HandlerFunc(s.handleDockerMirrorSet)))
	m.Handle("GET /api/docker/overview", s.authMW(http.HandlerFunc(s.handleDockerOverview)))
	m.Handle("POST /api/docker/install", s.authMW(http.HandlerFunc(s.handleDockerInstall)))
	m.Handle("GET /api/docker/install/status", s.authMW(http.HandlerFunc(s.handleDockerInstallStatus)))
	m.Handle("GET /api/docker/images", s.authMW(http.HandlerFunc(s.handleDockerImages)))
	m.Handle("GET /api/docker/networks", s.authMW(http.HandlerFunc(s.handleDockerNetworks)))
	m.Handle("GET /api/docker/volumes", s.authMW(http.HandlerFunc(s.handleDockerVolumes)))
	m.Handle("GET /api/docker/search", s.authMW(http.HandlerFunc(s.handleDockerSearch)))
	m.Handle("GET /api/docker/images/pulls", s.authMW(http.HandlerFunc(s.handleDockerPulls)))
	m.Handle("POST /api/docker/images/pull", s.authMW(http.HandlerFunc(s.handleDockerPull)))
	m.Handle("DELETE /api/docker/{kind}/{name...}", s.authMW(http.HandlerFunc(s.handleDockerDel)))
	m.Handle("GET /api/docker/{id}/logs", s.authMW(http.HandlerFunc(s.handleDockerLogs)))
	m.Handle("GET /api/docker/compose/ps", s.authMW(http.HandlerFunc(s.handleDockerComposePS)))
	m.Handle("GET /api/docker/compose/logs", s.authMW(http.HandlerFunc(s.handleDockerComposeLogs)))
	m.Handle("GET /api/docker/compose/tasks", s.authMW(http.HandlerFunc(s.handleDockerComposeTasks)))
	m.Handle("POST /api/docker/compose/action", s.authMW(http.HandlerFunc(s.handleDockerComposeAction)))
	m.Handle("GET /api/docker/compose/file", s.authMW(http.HandlerFunc(s.handleDockerComposeFileGet)))
	m.Handle("PUT /api/docker/compose/file", s.authMW(http.HandlerFunc(s.handleDockerComposeFilePut)))
	m.Handle("GET /api/docker/compose/browse", s.authMW(http.HandlerFunc(s.handleDockerComposeBrowse)))
	m.Handle("GET /api/systemd/status", s.authMW(http.HandlerFunc(s.handleSystemdStatus)))
	m.Handle("GET /api/waf/global", s.authMW(http.HandlerFunc(s.handleWAFGlobalGet)))
	m.Handle("PUT /api/waf/global", s.authMW(http.HandlerFunc(s.handleWAFGlobalPut)))
	m.Handle("POST /api/waf/ipinfo", s.authMW(http.HandlerFunc(s.handleWAFIPInfo)))
	m.Handle("GET /api/server-geo", s.authMW(http.HandlerFunc(s.handleServerGeo)))
	m.Handle("GET /api/geoip", s.authMW(http.HandlerFunc(s.handleGeoIPStatus)))
	m.Handle("POST /api/geoip/download", s.authMW(http.HandlerFunc(s.handleGeoIPDownload)))
	m.Handle("POST /api/projects/{id}/backup", s.authMW(http.HandlerFunc(s.handleProjBackup)))
	m.Handle("GET /api/projects/{id}/backups", s.authMW(http.HandlerFunc(s.handleProjBackups)))
	m.Handle("GET /api/projects/{id}/backup/{name}", s.authMW(http.HandlerFunc(s.handleProjBackupDownload)))
	m.Handle("DELETE /api/projects/{id}/backup/{name}", s.authMW(http.HandlerFunc(s.handleProjBackupDelete)))
	m.Handle("GET /api/projects/{id}/stats", s.authMW(http.HandlerFunc(s.handleProjStats)))
	m.Handle("GET /api/projects/{id}/waf/stats", s.authMW(http.HandlerFunc(s.handleProjWAFStats)))
	m.Handle("POST /api/projects/{id}/proxy", s.authMW(http.HandlerFunc(s.handleProjProxy)))
	m.Handle("GET /api/projects/{id}/ssl-expiry", s.authMW(http.HandlerFunc(s.handleProjSSLExpiry)))
	m.Handle("GET /api/projects/{id}/access-stats", s.authMW(http.HandlerFunc(s.handleProjAccessStats)))
	m.Handle("GET /api/projects/{id}/ssl-files", s.authMW(http.HandlerFunc(s.handleProjSSLFilesGet)))
	m.Handle("PUT /api/projects/{id}/ssl-files", s.authMW(http.HandlerFunc(s.handleProjSSLFilesPut)))
	m.Handle("POST /api/projects/{id}/ssl", s.authMW(http.HandlerFunc(s.handleProjSSL)))
	m.Handle("GET /api/projects/{id}/nginx-conf", s.authMW(http.HandlerFunc(s.handleProjNginxConfGet)))
	m.Handle("PUT /api/projects/{id}/nginx-conf", s.authMW(http.HandlerFunc(s.handleProjNginxConfPut)))
	m.Handle("GET /api/projects/{id}/log", s.authMW(http.HandlerFunc(s.handleProjLog)))

	// sdk runtimes
	m.Handle("GET /api/sdk", s.authMW(http.HandlerFunc(s.handleSDKList)))
	m.Handle("POST /api/sdk/download", s.authMW(http.HandlerFunc(s.handleSDKDownload)))
	m.Handle("POST /api/sdk/delete", s.authMW(http.HandlerFunc(s.handleSDKDelete)))
	m.Handle("GET /api/sdk/log", s.authMW(http.HandlerFunc(s.handleSDKLog)))
	m.Handle("GET /api/sdk/default", s.authMW(http.HandlerFunc(s.handleSDKDefaultGet)))
	m.Handle("PUT /api/sdk/default", s.authMW(http.HandlerFunc(s.handleSDKDefaultPut)))

	// cron tasks
	m.Handle("GET /api/cron", s.authMW(http.HandlerFunc(s.handleCronList)))
	m.Handle("POST /api/cron", s.authMW(http.HandlerFunc(s.handleCronCreate)))
	m.Handle("PUT /api/cron/{id}", s.authMW(http.HandlerFunc(s.handleCronUpdate)))
	m.Handle("DELETE /api/cron/{id}", s.authMW(http.HandlerFunc(s.handleCronDelete)))
	m.Handle("POST /api/cron/{id}/run", s.authMW(http.HandlerFunc(s.handleCronRun)))
	m.Handle("GET /api/cron/{id}/runs", s.authMW(http.HandlerFunc(s.handleCronRuns)))
	m.Handle("POST /api/cron/dbbackup", s.authMW(http.HandlerFunc(s.handleCronDBBackup)))

	// security: firewall + ssh
	m.Handle("GET /api/sec/firewall", s.authMW(http.HandlerFunc(s.handleFWGet)))
	m.Handle("POST /api/sec/firewall", s.authMW(http.HandlerFunc(s.handleFWAction)))
	m.Handle("GET /api/sec/ports", s.authMW(http.HandlerFunc(s.handleFWPorts)))
	m.Handle("GET /api/sec/ssh", s.authMW(http.HandlerFunc(s.handleSSHGet)))
	m.Handle("GET /api/sec/ssh/logins", s.authMW(http.HandlerFunc(s.handleSSHLogins)))
	m.Handle("PUT /api/sec/ssh", s.authMW(http.HandlerFunc(s.handleSSHPut)))
	m.Handle("POST /api/sec/ssh/service", s.authMW(http.HandlerFunc(s.handleSSHService)))
	m.Handle("GET /api/sec/fail2ban", s.authMW(http.HandlerFunc(s.handleF2BGet)))
	m.Handle("POST /api/sec/fail2ban/action", s.authMW(http.HandlerFunc(s.handleF2BAction)))
	m.Handle("POST /api/sec/fail2ban/unban", s.authMW(http.HandlerFunc(s.handleF2BUnban)))
	m.Handle("GET /api/sec/fail2ban/config", s.authMW(http.HandlerFunc(s.handleF2BCfgGet)))
	m.Handle("PUT /api/sec/fail2ban/config", s.authMW(http.HandlerFunc(s.handleF2BCfgPut)))
	m.Handle("POST /api/sec/fail2ban/jail", s.authMW(http.HandlerFunc(s.handleF2BJail)))
	m.Handle("GET /api/timezone", s.authMW(http.HandlerFunc(s.handleTZGet)))
	m.HandleFunc("GET /success", s.handleSuccessPage)
	m.Handle("POST /api/timezone", s.authMW(http.HandlerFunc(s.handleTZSet)))

	// services
	m.Handle("GET /api/services", s.authMW(http.HandlerFunc(s.handleListServices)))
	m.Handle("POST /api/services/{name}/action", s.authMW(http.HandlerFunc(s.handleServiceAction)))

	// files
	m.Handle("GET /api/files/list", s.authMW(http.HandlerFunc(s.handleFileList)))
	m.Handle("GET /api/files/search", s.authMW(http.HandlerFunc(s.handleFileSearch)))
	m.Handle("GET /api/files/stat", s.authMW(http.HandlerFunc(s.handleFileStat)))
	m.Handle("GET /api/files/read", s.authMW(http.HandlerFunc(s.handleFileRead)))
	m.Handle("PUT /api/files/write", s.authMW(http.HandlerFunc(s.handleFileWrite)))
	m.Handle("POST /api/files/mkdir", s.authMW(http.HandlerFunc(s.handleFileMkdir)))
	m.Handle("POST /api/files/rename", s.authMW(http.HandlerFunc(s.handleFileRename)))
	m.Handle("POST /api/files/copy", s.authMW(http.HandlerFunc(s.handleFileCopy)))
	m.Handle("DELETE /api/files/delete", s.authMW(http.HandlerFunc(s.handleFileDelete)))
	m.Handle("POST /api/files/chmod", s.authMW(http.HandlerFunc(s.handleFileChmod)))
	m.Handle("GET /api/files/download", s.authMW(http.HandlerFunc(s.handleFileDownload)))
	m.Handle("POST /api/files/upload", s.authMW(http.HandlerFunc(s.handleFileUpload)))
	m.Handle("POST /api/files/compress", s.authMW(http.HandlerFunc(s.handleFileCompress)))
	m.Handle("POST /api/files/extract", s.authMW(http.HandlerFunc(s.handleFileExtract)))
	m.Handle("GET /api/files/recycle", s.authMW(http.HandlerFunc(s.handleRecycleList)))
	m.Handle("POST /api/files/recycle/restore", s.authMW(http.HandlerFunc(s.handleRecycleRestore)))
	m.Handle("POST /api/files/recycle/delete", s.authMW(http.HandlerFunc(s.handleRecycleDelete)))
	m.Handle("POST /api/files/recycle/empty", s.authMW(http.HandlerFunc(s.handleRecycleEmpty)))
	m.Handle("GET /api/files/share/{token}", http.HandlerFunc(s.handleShareDownload))
	m.Handle("POST /api/files/share", s.authMW(http.HandlerFunc(s.handleShareCreate)))
	m.Handle("GET /api/files/shares", s.authMW(http.HandlerFunc(s.handleShares)))
	m.Handle("DELETE /api/files/share/{token}", s.authMW(http.HandlerFunc(s.handleShareRevoke)))

	// exec
	m.Handle("POST /api/exec", s.authMW(http.HandlerFunc(s.handleExec)))
	m.Handle("GET /api/exec/history", s.authMW(http.HandlerFunc(s.handleExecHistory)))
	m.Handle("GET /api/logs", s.authMW(http.HandlerFunc(s.handleLogs)))

	// config
	m.Handle("GET /api/config", s.authMW(http.HandlerFunc(s.handleGetConfig)))
	m.Handle("PUT /api/config", s.authMW(http.HandlerFunc(s.handlePutConfig)))
	m.Handle("POST /api/system/restart", s.authMW(http.HandlerFunc(s.handlePanelRestart)))
	m.Handle("GET /api/system/update/check", s.authMW(http.HandlerFunc(s.handleUpdateCheck)))
	m.Handle("POST /api/system/update/apply", s.authMW(http.HandlerFunc(s.handleUpdateApply)))

	// terminal websocket (token via query param)
	m.Handle("GET /api/ws/terminal", http.HandlerFunc(s.handleTerminal))

	// static SPA
	m.Handle("GET /", http.HandlerFunc(s.handleSPA))

	s.mux = m
	go s.cronLoop()
	// 面板启动后自动确保全局 nginx（80/443 入口）在运行，并同步 SSL 续期任务
	go func() {
		time.Sleep(3 * time.Second)
		s.ensureNginxRunning(s.nginxConfPath())
		s.syncSSLRenewCrons()
	}()
}

// cronLoop ticks every 30s and runs due scheduled tasks.
func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v interface{}) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	return dec.Decode(v)
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ---------- auth ----------

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if s.web == nil {
		http.NotFound(w, r)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	clean := strings.TrimPrefix(path, "./")
	if strings.Contains(clean, "..") {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.web, clean)
	if err != nil {
		// SPA fallback
		data, err = fs.ReadFile(s.web, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		clean = "index.html"
	}
	// SPA 入口页注入安全入口前缀，供前端路由识别 /<sec>/<page> 形式的 URL
	if clean == "index.html" {
		data = []byte(strings.ReplaceAll(string(data), "__SEC_PATH__", secPathAttr(s.cfg.SecPath)))
	}
	ct := http.DetectContentType(data)
	// better content types for known assets
	switch {
	case strings.HasSuffix(clean, ".html"):
		ct = "text/html; charset=utf-8"
	case strings.HasSuffix(clean, ".css"):
		ct = "text/css; charset=utf-8"
	case strings.HasSuffix(clean, ".js"):
		ct = "text/javascript; charset=utf-8"
	case strings.HasSuffix(clean, ".svg"):
		ct = "image/svg+xml"
	case strings.HasSuffix(clean, ".woff2"):
		ct = "font/woff2"
	case strings.HasSuffix(clean, ".png"):
		ct = "image/png"
	case strings.HasSuffix(clean, ".ico"):
		ct = "image/x-icon"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

// ---------- middleware ----------

// recoverMW 捕获 handler panic，返回统一 500 页面
func (s *Server) recoverMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.serveErrorPage(w, http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; font-src 'self'")
		next.ServeHTTP(w, r)
	})
}
