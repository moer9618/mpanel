package api

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"panel/internal/cron"
	"panel/internal/store"
	"panel/internal/util"
)

func (s *Server) handleProjSSL(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Domain string `json:"domain"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	domain := strings.TrimSpace(req.Domain)
	if !validDomainName(domain) {
		writeErr(w, http.StatusBadRequest, "域名格式不正确")
		return
	}
	// 写入全局 nginx：80 反代 + 443 SSL（证书签发后调用时带证书路径）
	port := 0
	workDir := ""
	forceSSL := false
	for _, p := range s.proj.List() {
		if p["id"] == id {
			port, _ = p["port"].(int)
			workDir, _ = p["work_dir"].(string)
			forceSSL, _ = p["force_ssl"].(bool)
			break
		}
	}
	if port == 0 {
		writeErr(w, http.StatusBadRequest, "项目未设置端口")
		return
	}
	// 已有有效证书则跳过申请，直接提示剩余天数
	sslDir := filepath.Join(workDir, "ssl")
	keyPath := filepath.Join(sslDir, "key.pem")
	certPath := filepath.Join(sslDir, "fullchain.pem")
	if data, err := os.ReadFile(certPath); err == nil {
		if block, _ := pem.Decode(data); block != nil {
			if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
				days := int(time.Until(cert.NotAfter).Hours() / 24)
				if days > 7 { // 剩余超过一周才跳过；一周内允许提前续签
					// 证书仍有效：确保 nginx 443 块已写入并同步续期任务
					_ = s.writeProxyConf(id, domain, port, certPath, keyPath, forceSSL)
					if acme := findAcmeSh(); acme != "" {
						s.ensureSSLRenewCron(acme, domain, workDir, keyPath, certPath)
					}
					writeJSON(w, http.StatusOK, map[string]interface{}{
						"status": "ok", "skipped": true, "days_left": days,
						"not_after": cert.NotAfter.Format("2006-01-02"),
						"note":      fmt.Sprintf("证书仍有效，剩余 %d 天（到期 %s），已跳过申请", days, cert.NotAfter.Format("2006-01-02")),
					})
					return
				}
			}
		}
	}
	// 定位 acme.sh：未安装则自动安装（get.acme.sh 官方脚本）
	acme := findAcmeSh()
	if acme == "" {
		out, err := installAcmeSh()
		if err != nil {
			writeErr(w, http.StatusBadRequest, "acme.sh 自动安装失败: "+err.Error())
			return
		}
		acme = findAcmeSh()
		if acme == "" {
			tail := out
			if len(tail) > 800 {
				tail = tail[len(tail)-800:]
			}
			writeErr(w, http.StatusBadRequest, "acme.sh 安装完成但未找到可执行文件，安装输出:\n"+tail)
			return
		}
	}
	if err := os.MkdirAll(sslDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// webroot 验证：站点目录需能通过 80 端口被访问（域名解析到本机）
	cmd := exec.Command("sh", "-c",
		fmt.Sprintf("%s --issue -d %s --webroot %s --key-file %s --fullchain-file %s --server letsencrypt",
			util.ShQuote(acme), util.ShQuote(domain), util.ShQuote(workDir),
			util.ShQuote(keyPath), util.ShQuote(certPath)))
	out, err := cmd.CombinedOutput()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "证书申请失败: "+strings.TrimSpace(string(out)))
		return
	}
	// 接管 443：443 ssl server 块写入全局 nginx（80/443 统一入口），不再改站点 nginx
	if err := s.writeProxyConf(id, domain, port, certPath, keyPath, forceSSL); err != nil {
		writeErr(w, http.StatusBadRequest, "证书已签发但 nginx 配置失败: "+err.Error())
		return
	}
	// 自动创建证书续期定时任务（每天检查，acme.sh 到期前 30 天才真正续期）
	s.ensureSSLRenewCron(acme, domain, workDir, keyPath, certPath)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "domain": domain,
		"cert": certPath, "key": keyPath, "note": "请确保域名已解析到本机且 80 端口可访问"})
}

// installAcmeSh 通过官方脚本安装 acme.sh（约 1-2 分钟，超时 3 分钟），返回安装输出

func installAcmeSh() (string, error) {
	if _, err := exec.LookPath("curl"); err != nil {
		return "", fmt.Errorf("系统无 curl，无法下载安装 acme.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// 直接下载 acme.sh 本体执行 --install --force（get.acme.sh 包装脚本不接受参数，
	// 且无 crontab 时其内嵌安装会失败；--force 跳过 crontab 检查，续期由面板定时任务负责）
	tmp := filepath.Join(os.TempDir(), "acme.sh")
	defer os.Remove(tmp)
	var out []byte
	var err error
	if o, e := exec.CommandContext(ctx, "curl", "-fsSL", "-o", tmp,
		"https://raw.githubusercontent.com/acmesh-official/acme.sh/master/acme.sh").CombinedOutput(); e == nil {
		// --install 在当前目录找 acme.sh 源文件，必须在临时目录下执行
		c := exec.CommandContext(ctx, "sh", "./acme.sh", "--install", "--force")
		c.Dir = filepath.Dir(tmp)
		out, err = c.CombinedOutput()
	} else {
		// 回退：get.acme.sh 包装脚本（无参数）
		if _, e2 := exec.CommandContext(ctx, "curl", "-fsSL", "-o", tmp, "https://get.acme.sh").CombinedOutput(); e2 != nil {
			return string(o), fmt.Errorf("下载 acme.sh 失败: %v: %s", e, strings.TrimSpace(string(o)))
		}
		out, err = exec.CommandContext(ctx, "sh", tmp).CombinedOutput()
	}
	if err != nil {
		s := string(out)
		if len(s) > 1500 {
			s = s[len(s)-1500:]
		}
		return s, fmt.Errorf("%v\n%s", err, strings.TrimSpace(s))
	}
	return string(out), nil
}

// findAcmeSh 定位 acme.sh 可执行文件

func findAcmeSh() string {
	if p := os.Getenv("ACME_SH"); p != "" && util.FileExists(p) {
		return p
	}
	if p, err := exec.LookPath("acme.sh"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	cands := []string{
		filepath.Join(home, ".acme.sh", "acme.sh"),
		"/root/.acme.sh/acme.sh",
		"/.acme.sh/acme.sh", // HOME 为空时脚本可能装到根目录
		"/usr/local/bin/acme.sh",
		"/usr/bin/acme.sh",
	}
	// 其他用户家目录（面板非 root 运行时 acme.sh 装在各自 HOME）
	if homes, err := filepath.Glob("/home/*/.acme.sh/acme.sh"); err == nil {
		cands = append(cands, homes...)
	}
	for _, c := range cands {
		if util.FileExists(c) {
			return c
		}
	}
	// 兜底：常见根目录下按文件名搜索（acme.sh 可能装在非标准位置）
	if out, err := exec.Command("sh", "-c",
		"find /root /home /usr/local /opt /www /tmp /var -maxdepth 6 -name acme.sh -type f 2>/dev/null | head -1").Output(); err == nil {
		if p := strings.TrimSpace(string(out)); p != "" {
			return p
		}
	}
	return ""
}

// syncSSLRenewCrons 启动时扫描所有已签发证书的项目，同步/更新续期定时任务

func (s *Server) syncSSLRenewCrons() {
	acme := findAcmeSh()
	if acme == "" {
		return
	}
	for _, p := range s.proj.List() {
		wd, _ := p["work_dir"].(string)
		if wd == "" {
			continue
		}
		certPath, keyPath := sslFilePaths(wd)
		if !util.FileExists(certPath) || !util.FileExists(keyPath) {
			continue
		}
		domain, _ := p["proxy_domain"].(string)
		if domain == "" {
			// 从证书 SAN 里取第一个域名
			if data, err := os.ReadFile(certPath); err == nil {
				if block, _ := pem.Decode(data); block != nil {
					if cert, err := x509.ParseCertificate(block.Bytes); err == nil && len(cert.DNSNames) > 0 {
						domain = cert.DNSNames[0]
					}
				}
			}
		}
		if domain == "" {
			continue
		}
		s.ensureSSLRenewCron(acme, domain, wd, keyPath, certPath)
	}
}

// ensureSSLRenewCron 为已签发证书创建每日续期定时任务（同域名只建一次）

func (s *Server) ensureSSLRenewCron(acme, domain, webroot, keyPath, certPath string) {
	if s.store == nil {
		return
	}
	name := "SSL续期 " + domain
	q := util.ShQuote
	pidFile := filepath.Join(webroot, ".panel-nginx.pid")
	// 中文状态输出：acme.sh 原始日志写入文件，终端只显示中文摘要
	logFile := filepath.Join(webroot, "ssl", "renew.log")
	// 域名经变量引用，避免任何元字符被二次解析
	cmd := fmt.Sprintf("DOM=%s; mkdir -p %s; "+
		"echo \"开始检查证书续期: $DOM\" | tee -a %s; "+
		"OUT=$(%s --renew -d \"$DOM\" --webroot %s --key-file %s --fullchain-file %s --server letsencrypt 2>&1); RC=$?; "+
		"echo \"$OUT\" >> %s; "+
		"if echo \"$OUT\" | grep -q 'Next renewal time is:'; then NEXT=$(echo \"$OUT\" | grep -oE '[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]+' | head -1); echo '证书未到期，已跳过续期，下次续期时间: '$NEXT; "+
		"elif [ $RC -eq 0 ]; then echo '续期完成，明细见 ssl/renew.log'; "+
		"else echo '续期失败，退出码: '$RC; echo '--- 失败原因（末尾5行）---'; echo \"$OUT\" | tail -5; fi; "+
		"if [ $RC -eq 0 ]; then PID=$(cat %s 2>/dev/null) && [ -n \"$PID\" ] && kill -HUP $PID && echo '已通知 nginx 重载证书'; fi",
		q(domain), q(filepath.Dir(logFile)), q(logFile),
		q(acme), q(webroot), q(keyPath), q(certPath), q(logFile), q(pidFile))
	spec, err := cron.Parse("0 3 * * *")
	if err != nil {
		return
	}
	next := spec.Next(time.Now())
	newTask := &store.CronTask{
		Name: name, Command: cmd, Schedule: "0 3 * * *",
		Enabled: true, NextRun: &next,
	}
	if tasks, err := s.store.CronList(); err == nil {
		for _, t := range tasks {
			if t.Name == name {
				// 已存在：同步更新命令（旧任务可能是英文输出版本）
				if t.Command != cmd {
					t.Command = cmd
					_ = s.store.CronUpdate(&t)
				}
				return
			}
		}
	}
	_ = s.store.CronCreate(newTask)
}

// handleProjProxy 快速反向代理：把域名写入全局 nginx 转发到站点端口
