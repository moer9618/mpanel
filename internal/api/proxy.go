package api

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"panel/internal/util"
)

func (s *Server) handleProjProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Domain   string `json:"domain"`
		ForceSSL bool   `json:"force_ssl"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	domain := strings.TrimSpace(req.Domain)
	var port int
	isProxyType := false
	for _, p := range s.proj.List() {
		if p["id"] == id {
			port, _ = p["port"].(int)
			t, _ := p["type"].(string)
			isProxyType = t == "proxy"
			break
		}
	}
	if port == 0 && !isProxyType {
		writeErr(w, http.StatusBadRequest, "项目未设置端口")
		return
	}
	if domain != "" && !validProxyDomain(domain) {
		writeErr(w, http.StatusBadRequest, "域名格式不正确（支持 域名 / IP / 域名:端口 / IP:端口）")
		return
	}
	_ = s.proj.SetForceSSL(id, req.ForceSSL)
	if err := s.writeProxyConf(id, domain, port, "", "", req.ForceSSL); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "domain": domain})
}

// writeProxyConf 把域名反代/SSL server 块写入全局 nginx.conf（接管 80/443），
// certPath/keyPath 非空时附加 443 ssl 块。domain 为空表示移除该项目代理。

func (s *Server) writeProxyConf(id, domain string, port int, certPath, keyPath string, forceSSL bool) error {
	// 未显式传入证书时，自动探测项目 ssl/ 目录已有证书（强制 HTTPS/重存反代都需要）
	if certPath == "" || keyPath == "" {
		if p := s.projByID(id); p != nil {
			wd, _ := p["work_dir"].(string)
			c, k := sslFilePaths(wd)
			if util.FileExists(c) && util.FileExists(k) {
				certPath, keyPath = c, k
			}
		}
	}
	confPath := s.nginxConfPath()
	conf, err := os.ReadFile(confPath)
	if err != nil {
		return fmt.Errorf("全局 nginx.conf 不存在: %s", confPath)
	}
	text := string(conf)
	marker := "# panel-proxy-" + id
	// 移除旧代理块：每个 server 块前都有 marker 注释，逐个删除（80/443 都覆盖）
	for {
		i := strings.Index(text, marker)
		if i < 0 {
			break
		}
		rel := strings.Index(text[i:], "server {")
		if rel < 0 {
			break
		}
		sIdx := i + rel
		var end int
		if e := strings.Index(text[sIdx:], "\n}\n"); e >= 0 {
			end = sIdx + e + 3
		} else if e := strings.Index(text[sIdx:], "\n}"); e >= 0 {
			end = sIdx + e + 3
		} else {
			end = len(text)
		}
		start := i
		if nl := strings.LastIndex(text[:i], "\n"); nl >= 0 {
			start = nl + 1
		}
		text = text[:start] + text[end:]
	}
	// 清理该站点旧的 WAF http 级指令（zone/geo 带 marker 注释逐行删除）
	{
		kept := make([]string, 0, len(strings.Split(text, "\n")))
		for _, ln := range strings.Split(text, "\n") {
			if strings.Contains(ln, "# panel-waf-zone-"+id) || strings.Contains(ln, "# panel-waf-geo") ||
				strings.Contains(ln, "# panel-waf-al-"+id) || strings.Contains(ln, "# panel-waf-bl-"+id) {
				continue
			}
			kept = append(kept, ln)
		}
		text = strings.Join(kept, "\n")
	}
	// 每站点独立访问日志，供访问统计/WAF 使用
	accessDir := s.wwwPath("access")
	_ = os.MkdirAll(accessDir, 0o755)
	accessLog := filepath.Join(accessDir, id+".log")
	// 站点 WAF 配置 → nginx 指令（与 html 项目 writeNginxConfEx 同语义）
	var srvWaf, httpWaf string
	if p := s.projByID(id); p != nil {
		g := s.proj.Globals()
		block, _ := p["waf_block"].(string)
		allow, _ := p["waf_allow"].(string)
		custom, _ := p["waf_custom"].(string)
		region, _ := p["waf_region"].(string)
		regionMd, _ := p["waf_region_md"].(string)
		blockAct, _ := p["waf_block_act"].(string)
		workDir, _ := p["work_dir"].(string)
		if !g.Enabled {
			block, allow, custom, region, regionMd, blockAct = "", "", "", "", "", ""
		} else {
			if g.Action != "" {
				blockAct = g.Action
			}
		}
		// http 上下文：geo 变量全局共享（任一站点需要即保留），限流 zone 按站点
		needGeo := false
		for _, q := range s.proj.List() {
			if qr, _ := q["waf_region"].(string); qr != "" && g.Enabled {
				needGeo = true
				break
			}
		}
		if needGeo {
			if _, err := os.Stat("/www/geoip/geoip-country.conf"); err == nil {
				httpWaf += "geo $waf_country { default ZZ; include /www/geoip/geoip-country.conf; } # panel-waf-geo\n"
			}
		}
		sfx := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
				return r
			}
			return '_'
		}, id)
		act := wafActStatus(blockAct)
		// server 块指令
		if custom != "" {
			srvWaf = "    " + strings.ReplaceAll(custom, "\n", "\n    ") + "\n" + srvWaf
		}
		// IP 黑白名单：全部为合法 IP/CIDR 时用 geo + if return（返回自定义拦截状态码）；
		// 否则退回 allow/deny 指令（固定 403）
		if allow != "" {
			if ents, ok := aclGeoEntries(allow); ok {
				httpWaf += fmt.Sprintf("geo $wafal_%s { default 0; %s } # panel-waf-al-%s\n", sfx, ents, id)
				srvWaf += fmt.Sprintf("    if ($wafal_%s = 0) { return %d; }\n", sfx, act)
			} else {
				for _, ip := range strings.Split(allow, ",") {
					if ip = strings.TrimSpace(ip); ip != "" {
						srvWaf += fmt.Sprintf("    allow %s;\n", ip)
					}
				}
				srvWaf += "    deny all;\n"
			}
		}
		if block != "" {
			if ents, ok := aclGeoEntries(block); ok {
				httpWaf += fmt.Sprintf("geo $wafbl_%s { default 0; %s } # panel-waf-bl-%s\n", sfx, ents, id)
				srvWaf += fmt.Sprintf("    if ($wafbl_%s) { return %d; }\n", sfx, act)
			} else {
				for _, ip := range strings.Split(block, ",") {
					if ip = strings.TrimSpace(ip); ip != "" {
						srvWaf += fmt.Sprintf("    deny %s;\n", ip)
					}
				}
			}
		}
		if region != "" {
			codes := []string{}
			for _, c2 := range strings.Split(region, ",") {
				if c2 = strings.ToUpper(strings.TrimSpace(c2)); c2 != "" {
					codes = append(codes, c2)
				}
			}
			if len(codes) > 0 {
				op := "~*"
				if regionMd == "allow" {
					op = "!~*"
				}
				srvWaf += fmt.Sprintf("    if ($waf_country %s \"^(%s)$\") { return %d; }\n", op, strings.Join(codes, "|"), act)
			}
		}
		// fail2ban 自动封禁名单 include（文件不存在则创建，避免 nginx -t 失败）
		if workDir != "" {
			bansPath := filepath.Join(workDir, ".panel-nginx-bans.conf")
			if _, err := os.Stat(bansPath); err != nil {
				_ = os.WriteFile(bansPath, []byte("# panel-waf auto bans\n"), 0o644)
			}
			srvWaf += "    include " + bansPath + ";\n"
		}
		// server 级 access_log：deny/region 拦截发生在 location 之前，
		// 需 server 级日志才能记录被拦截请求（正常请求仍由 location 级写同一文件）
		srvWaf += "    access_log " + accessLog + ";\n"
	}
	// 绑定地址支持 host:port：server_name 用 host，listen 用指定端口（默认 80）
	host, listenPort := domain, 0
	if i := strings.LastIndex(domain, ":"); i > 0 && !strings.Contains(domain[:i], ":") {
		if pn, err := strconv.Atoi(domain[i+1:]); err == nil && pn > 0 && pn < 65536 {
			host, listenPort = domain[:i], pn
		}
	}
	listen := "80"
	if listenPort > 0 {
		listen = strconv.Itoa(listenPort)
	}
	if domain != "" {
		// 上游地址：默认本地端口；type=proxy 项目使用 proxy_target
		upstream := fmt.Sprintf("http://127.0.0.1:%d", port)
		if p := s.projByID(id); p != nil {
			if pt, _ := p["type"].(string); pt == "proxy" {
				if tgt, _ := p["proxy_target"].(string); tgt != "" {
					upstream = normalizeProxyTarget(tgt)
				}
			}
		}
		proxyLoc := `    location / {
        proxy_pass ` + upstream + `;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }`
		// 强制 HTTPS：80 端口直接 301 跳转 443（需已签发证书）
		httpBlock := fmt.Sprintf(`
%s
server {
    listen %s;
    server_name %s;
%s%s
}
`, marker, listen, host, srvWaf, proxyLoc)
		if certPath != "" && keyPath != "" && forceSSL {
			httpBlock = fmt.Sprintf(`
%s
server {
    listen %s;
    server_name %s;
    return 301 https://$host$request_uri;
}
`, marker, listen, host)
		}
		block := httpBlock
		if certPath != "" && keyPath != "" {
			block += fmt.Sprintf(`
%s
server {
    listen 443 ssl;
    server_name %s;
    ssl_certificate '%s';
    ssl_certificate_key '%s';
%s%s
}
`, marker, host, certPath, keyPath, srvWaf, proxyLoc)
		}
		// 插到 http 块末尾（最后一个 } 之前）；httpWaf 为 http 级 zone/geo 指令
		if idx := strings.LastIndex(text, "\n}"); idx >= 0 {
			text = text[:idx] + httpWaf + block + text[idx:]
		} else {
			text += httpWaf + block
		}
	} else if httpWaf != "" {
		// 移除反代时仍需保留其他站点依赖的 geo/zone 指令
		if idx := strings.LastIndex(text, "\n}"); idx >= 0 {
			text = text[:idx] + httpWaf + text[idx:]
		}
	}
	// 备份 + 写入
	_ = os.WriteFile(confPath+".bak", conf, 0644)
	if err := os.WriteFile(confPath, []byte(text), 0644); err != nil {
		return err
	}
	s.ensureNginxRunning(confPath)
	// 校验失败回滚
	nginxRoot := filepath.Dir(filepath.Dir(confPath))
	if bin := s.nginxBin(confPath); bin != "" {
		if out, err := exec.Command(bin, "-p", nginxRoot+"/", "-t", "-c", confPath).CombinedOutput(); err != nil {
			_ = os.WriteFile(confPath, conf, 0644)
			return fmt.Errorf("新配置校验失败已回滚: %s", strings.TrimSpace(string(out)))
		}
		s.reloadNginx(bin, nginxRoot, confPath)
	}
	_ = s.proj.SetProxyDomain(id, domain)
	return nil
}

// parsePID 解析 pid 文件内容：只接受正整数。pid 文件由被管理的进程写入，
// 内容不可信，因此绝不作为 shell 片段拼接。

func parsePID(b []byte) (int, error) {
	s := strings.TrimSpace(string(b))
	if s == "" {
		return 0, fmt.Errorf("empty pid file")
	}
	pid, err := strconv.Atoi(s)
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("invalid pid %q", s)
	}
	return pid, nil
}

// reloadNginx 重载全局 nginx：优先直接 HUP pid 文件（nginx -s reload 依赖
// 进程环境/PATH，曾静默失败导致新配置不生效），失败再回退 -s reload

func (s *Server) reloadNginx(bin, nginxRoot, confPath string) {
	pidFile := filepath.Join(nginxRoot, "logs", "nginx.pid")
	if b, err := os.ReadFile(pidFile); err == nil {
		if pid, perr := parsePID(b); perr == nil {
			if out, err := exec.Command("kill", "-HUP", strconv.Itoa(pid)).CombinedOutput(); err == nil {
				return
			} else {
				log.Printf("panel: nginx HUP %d 失败，回退 -s reload: %s", pid, strings.TrimSpace(string(out)))
			}
		}
	}
	if out, err := exec.Command(bin, "-p", nginxRoot+"/", "-c", confPath, "-s", "reload").CombinedOutput(); err != nil {
		log.Printf("panel: nginx -s reload 失败: %s", strings.TrimSpace(string(out)))
	}
}

// normalizeProxyTarget 校验并规范化反代目标地址：允许 http(s)://host:port、
// host:port（自动补 http://）或 unix socket；拒绝空格/引号等可注入字符。
// wafActStatus 将拦截动作（deny/503/444）映射为 HTTP 状态码，空值按 deny 处理
