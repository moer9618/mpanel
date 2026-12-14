package api

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/x509"
	"encoding/pem"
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

	"panel/internal/proj"
)

func (s *Server) handleProjList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"projects": s.proj.List(),
		"types":    proj.ValidTypes,
		"defaults": proj.DefaultCommands(),
	})
}

func (s *Server) handleProjCreate(w http.ResponseWriter, r *http.Request) {
	var p proj.Project
	if err := readJSON(r, &p); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if p.WorkDir == "" {
		// 每个网站在 wwwroot 下独立子目录：优先域名，其次项目名，最后时间戳兜底；重名加序号
		folder := siteFolderName(p.ProxyDomain)
		if folder == "" {
			folder = siteFolderName(p.Name)
		}
		if folder == "" {
			folder = fmt.Sprintf("site-%d", time.Now().Unix())
		}
		dir := filepath.Join(s.siteDir(), folder)
		for i := 2; ; i++ {
			if _, err := os.Stat(dir); os.IsNotExist(err) {
				break
			}
			dir = filepath.Join(s.siteDir(), fmt.Sprintf("%s-%d", folder, i))
		}
		p.WorkDir = dir
	}
	created, err := s.proj.Create(p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, created)
}

func (s *Server) handleProjUpdate(w http.ResponseWriter, r *http.Request) {
	var p proj.Project
	if err := readJSON(r, &p); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	p.ID = r.PathValue("id")
	if err := s.proj.Update(p); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleProjDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.proj.Delete(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleProjAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.proj.Action(r.PathValue("id"), req.Action); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleProjLog(w http.ResponseWriter, r *http.Request) {
	log, err := s.proj.Log(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"output": log})
}

func (s *Server) handleProjStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.proj.SiteStats(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// ===== 项目备份 =====

func (s *Server) projByID(id string) map[string]interface{} {
	for _, p := range s.proj.List() {
		if p["id"] == id {
			return p
		}
	}
	return nil
}

func backupDirFor(srv *Server, id string) string {
	d := filepath.Join(srv.backupDir(), "projects", id)
	_ = os.MkdirAll(d, 0755)
	return d
}

func (s *Server) handleProjBackup(w http.ResponseWriter, r *http.Request) {
	p := s.projByID(r.PathValue("id"))
	if p == nil {
		writeErr(w, http.StatusNotFound, "项目不存在")
		return
	}
	workDir, _ := p["work_dir"].(string)
	if workDir == "" {
		writeErr(w, http.StatusBadRequest, "项目无工作目录")
		return
	}
	name := fmt.Sprintf("%s-%s.tar.gz", r.PathValue("id"), time.Now().Format("20060102-150405"))
	dst := filepath.Join(backupDirFor(s, r.PathValue("id")), name)
	if err := tarGzDir(workDir, dst); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	fi, _ := os.Stat(dst)
	writeJSON(w, http.StatusOK, map[string]interface{}{"name": name, "size": fi.Size()})
}

func (s *Server) handleProjBackups(w http.ResponseWriter, r *http.Request) {
	d := filepath.Join(s.backupDir(), "projects", r.PathValue("id"))
	ents, _ := os.ReadDir(d)
	list := []map[string]interface{}{}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tar.gz") {
			continue
		}
		fi, _ := e.Info()
		list = append(list, map[string]interface{}{
			"name": e.Name(), "size": fi.Size(), "time": fi.ModTime().Format("2006-01-02 15:04:05"),
		})
	}
	sort.Slice(list, func(i, j int) bool { return list[i]["time"].(string) > list[j]["time"].(string) })
	writeJSON(w, http.StatusOK, map[string]interface{}{"backups": list})
}

func (s *Server) backupPath(id, name string) string {
	// 防路径穿越
	if strings.Contains(name, "/") || strings.Contains(name, "..") {
		return ""
	}
	p := filepath.Join(s.backupDir(), "projects", id, name)
	if !strings.HasPrefix(p, filepath.Join(s.backupDir(), "projects", id)) {
		return ""
	}
	return p
}

func (s *Server) handleProjBackupDownload(w http.ResponseWriter, r *http.Request) {
	fp := s.backupPath(r.PathValue("id"), r.PathValue("name"))
	if fp == "" {
		writeErr(w, http.StatusBadRequest, "非法文件名")
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename="+r.PathValue("name"))
	http.ServeFile(w, r, fp)
}

func (s *Server) handleProjBackupDelete(w http.ResponseWriter, r *http.Request) {
	fp := s.backupPath(r.PathValue("id"), r.PathValue("name"))
	if fp == "" {
		writeErr(w, http.StatusBadRequest, "非法文件名")
		return
	}
	if err := os.Remove(fp); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// tarGzDir 将目录打包为 tar.gz

func tarGzDir(src, dst string) error {
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	gz := gzip.NewWriter(out)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	base := filepath.Base(src)
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(filepath.Dir(src), path)
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.Join(base, rel)
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
}

// handleProjSSLExpiry 返回证书剩余有效天数

func (s *Server) handleProjSSLExpiry(w http.ResponseWriter, r *http.Request) {
	p := s.projByID(r.PathValue("id"))
	if p == nil {
		writeErr(w, http.StatusNotFound, "项目不存在")
		return
	}
	wd, _ := p["work_dir"].(string)
	certPath := filepath.Join(wd, "ssl", "fullchain.pem")
	data, err := os.ReadFile(certPath)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"installed": false})
		return
	}
	block, _ := pem.Decode(data)
	if block == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"installed": false})
		return
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"installed": false})
		return
	}
	days := int(time.Until(cert.NotAfter).Hours() / 24)
	domain := ""
	if len(cert.DNSNames) > 0 {
		domain = cert.DNSNames[0]
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"installed": true, "days_left": days,
		"domain": domain, "issuer": cert.Issuer.CommonName,
		"not_before": cert.NotBefore.Format("2006-01-02"),
		"not_after":  cert.NotAfter.Format("2006-01-02"),
		"cert_path":  certPath,
		"expired":    days < 0,
	})
}

// sslFilePaths 返回项目证书/私钥路径

func sslFilePaths(wd string) (cert, key string) {
	d := filepath.Join(wd, "ssl")
	return filepath.Join(d, "fullchain.pem"), filepath.Join(d, "key.pem")
}

func (s *Server) handleProjSSLFilesGet(w http.ResponseWriter, r *http.Request) {
	p := s.projByID(r.PathValue("id"))
	if p == nil {
		writeErr(w, http.StatusNotFound, "项目不存在")
		return
	}
	wd, _ := p["work_dir"].(string)
	certPath, keyPath := sslFilePaths(wd)
	cert, _ := os.ReadFile(certPath)
	key, _ := os.ReadFile(keyPath)
	if len(cert) == 0 && len(key) == 0 {
		writeErr(w, http.StatusNotFound, "尚无证书文件")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"cert": string(cert), "key": string(key),
		"cert_path": certPath, "key_path": keyPath,
	})
}

func (s *Server) handleProjSSLFilesPut(w http.ResponseWriter, r *http.Request) {
	p := s.projByID(r.PathValue("id"))
	if p == nil {
		writeErr(w, http.StatusNotFound, "项目不存在")
		return
	}
	var req struct {
		Cert string `json:"cert"`
		Key  string `json:"key"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	wd, _ := p["work_dir"].(string)
	certPath, keyPath := sslFilePaths(wd)
	if err := os.MkdirAll(filepath.Dir(certPath), 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	oldCert, _ := os.ReadFile(certPath)
	oldKey, _ := os.ReadFile(keyPath)
	if err := os.WriteFile(certPath, []byte(req.Cert), 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(keyPath, []byte(req.Key), 0o600); err != nil {
		_ = os.WriteFile(certPath, oldCert, 0o644)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 校验 nginx 配置（证书路径已在全局 nginx 引用），失败回滚
	confPath := s.nginxConfPath()
	if bin := s.nginxBin(confPath); bin != "" {
		root := filepath.Dir(filepath.Dir(confPath))
		if out, err := exec.Command(bin, "-p", root+"/", "-t", "-c", confPath).CombinedOutput(); err != nil {
			_ = os.WriteFile(certPath, oldCert, 0o644)
			_ = os.WriteFile(keyPath, oldKey, 0o600)
			writeErr(w, http.StatusBadRequest, "证书/私钥校验失败已回滚: "+strings.TrimSpace(string(out)))
			return
		}
		s.reloadNginx(bin, root, confPath)
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleProjAccessStats 统计项目独立 access_log：PV/UV/今日 PV/4xx 数

func (s *Server) handleProjAccessStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	res := map[string]interface{}{"pv": 0, "uv": 0, "today_pv": 0, "err_4xx": 0}
	ips := map[string]bool{}
	today := time.Now().Format("02/Jan/2006")
	// 聚合两个来源：反代日志（域名访问）+ 站点 nginx 日志（直连端口访问）
	paths := []string{s.wwwPath("access") + "/" + id + ".log"}
	if p := s.projByID(id); p != nil {
		if wd, _ := p["work_dir"].(string); wd != "" {
			paths = append(paths, filepath.Join(wd, "logs", "access.log"))
		}
	}
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) < 9 {
				continue
			}
			res["pv"] = res["pv"].(int) + 1
			ips[fs[0]] = true
			if strings.HasPrefix(fs[3], "["+today) {
				res["today_pv"] = res["today_pv"].(int) + 1
			}
			if code, err := strconv.Atoi(fs[8]); err == nil && code >= 400 && code < 500 {
				res["err_4xx"] = res["err_4xx"].(int) + 1
			}
		}
		f.Close()
	}
	res["uv"] = len(ips)
	writeJSON(w, http.StatusOK, res)
}

// ===== Docker 容器管理 =====
// ---------- docker 一键安装 ----------

var dockerInstall = struct {
	sync.Mutex
	running bool
	done    bool
	stage   string // 当前安装步骤描述，供前端进度提示
	output  string
	err     string
}{}
