package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (s *Server) handleFileList(w http.ResponseWriter, r *http.Request) {
	entries, parent, err := s.fm.List(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"path":    r.URL.Query().Get("path"),
		"parent":  parent,
		"entries": entries,
		"root":    s.fm.Root,
	})
}

func (s *Server) handleFileSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]interface{}{"entries": []interface{}{}})
		return
	}
	entries, err := s.fm.Search(r.URL.Query().Get("path"), q, 500)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"entries": entries})
}

func (s *Server) handleFileStat(w http.ResponseWriter, r *http.Request) {
	e, err := s.fm.Stat(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) handleFileRead(w http.ResponseWriter, r *http.Request) {
	content, size, truncated, err := s.fm.ReadFile(r.URL.Query().Get("path"))
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "binary") {
			code = http.StatusUnsupportedMediaType
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"content":   content,
		"size":      size,
		"truncated": truncated,
	})
}

func (s *Server) handleFileWrite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Path == "" {
		writeErr(w, http.StatusBadRequest, "path required")
		return
	}
	if err := s.fm.WriteFile(req.Path, req.Content); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleFileMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.fm.Mkdir(req.Path); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleFileRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.fm.Rename(req.From, req.To); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleFileChmod(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
		Mode string `json:"mode"` // octal, e.g. "755"
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Path == "" || req.Mode == "" {
		writeErr(w, http.StatusBadRequest, "path and mode required")
		return
	}
	if err := s.fm.Chmod(req.Path, req.Mode); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleFileCopy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From string `json:"from"`
		Dir  string `json:"dir"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dst, err := s.fm.CopyInto(req.From, req.Dir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": dst})
}

func (s *Server) handleFileDelete(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"
	if p == "" {
		writeErr(w, http.StatusBadRequest, "path required")
		return
	}
	id, err := s.fm.Trash(p, force)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "id": id})
}

func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	if err := s.fm.Download(w, r, r.URL.Query().Get("path")); err != nil {
		// headers may already be partially written; best effort
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
}

func (s *Server) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	dst, n, err := s.fm.Upload(r, r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status": "ok",
		"path":   dst,
		"size":   n,
	})
}

func (s *Server) handleFileCompress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path     string `json:"path"`
		Format   string `json:"format"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	out, err := s.fm.Compress(req.Path, req.Format, req.Password)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "path": out})
}

func (s *Server) handleFileExtract(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path      string `json:"path"`
		Password  string `json:"password"`
		Mode      string `json:"mode"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	dest, err := s.fm.Extract(req.Path, req.Password, req.Mode, req.Overwrite)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "path": dest})
}

func (s *Server) handleRecycleList(w http.ResponseWriter, r *http.Request) {
	items, err := s.fm.RecycleList()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"items": items})
}

func (s *Server) handleRecycleRestore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	path, err := s.fm.Restore(req.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "path": path})
}

func (s *Server) handleRecycleDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := s.fm.DeleteForever(req.ID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleRecycleEmpty(w http.ResponseWriter, r *http.Request) {
	if err := s.fm.EmptyRecycle(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type fileShare struct {
	Token   string `json:"token"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	IsDir   bool   `json:"is_dir"`
	Expires int64  `json:"expires_at"`
}

const shareSettingKey = "file_shares"

func (s *Server) loadShares() map[string]fileShare {
	out := map[string]fileShare{}
	if s.store == nil {
		return out
	}
	v, err := s.store.GetSetting(shareSettingKey)
	if err != nil || v == "" {
		return out
	}
	_ = json.Unmarshal([]byte(v), &out)
	now := time.Now().Unix()
	for k, it := range out {
		if it.Expires > 0 && it.Expires <= now {
			delete(out, k)
		}
	}
	return out
}

func (s *Server) saveShares(m map[string]fileShare) {
	if s.store == nil {
		return
	}
	b, _ := json.Marshal(m)
	_ = s.store.SetSetting(shareSettingKey, string(b))
}

func (s *Server) handleShareCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path  string  `json:"path"`
		Hours float64 `json:"hours"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	rel := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(req.Path)), "/")
	if rel == "" || rel == "." {
		writeErr(w, http.StatusBadRequest, "不能分享根目录")
		return
	}
	if req.Hours < 0 {
		writeErr(w, http.StatusBadRequest, "分享时长不能为负")
		return
	}
	if req.Hours == 0 {
		req.Hours = 0 // 永久
	} else if req.Hours > 24*365 {
		writeErr(w, http.StatusBadRequest, "分享时长最长 1 年")
		return
	}
	st, err := s.fm.Stat(rel)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var tb [16]byte
	if _, err := rand.Read(tb[:]); err != nil {
		writeErr(w, http.StatusInternalServerError, "token failed")
		return
	}
	token := fmt.Sprintf("%x", tb)
	var exp int64
	if req.Hours > 0 {
		exp = time.Now().Add(time.Duration(req.Hours*3600) * time.Second).Unix()
	}
	shares := s.loadShares()
	name := st.Name
	if name == "" {
		name = filepath.Base(rel)
	}
	shares[token] = fileShare{Token: token, Path: rel, Name: name, IsDir: st.IsDir, Expires: exp}
	s.saveShares(shares)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"token": token, "url": "/api/files/share/" + token, "expires_at": exp,
	})
}

func (s *Server) handleShares(w http.ResponseWriter, r *http.Request) {
	shares := s.loadShares()
	items := make([]fileShare, 0, len(shares))
	for _, it := range shares {
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Expires > items[j].Expires })
	writeJSON(w, http.StatusOK, map[string]interface{}{"items": items})
}

func (s *Server) handleShareRevoke(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	shares := s.loadShares()
	if _, ok := shares[token]; !ok {
		writeErr(w, http.StatusNotFound, "share not found")
		return
	}
	delete(shares, token)
	s.saveShares(shares)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) shareAbs(rel string) (string, error) {
	rel = strings.TrimPrefix(filepath.ToSlash(rel), "/")
	// 走 fm.resolve：词法越狱检查 + 已存在路径的 symlink 解析，
	// 防止共享目录被替换为指向根目录外的 symlink 后被打包下载
	return s.fm.Resolve(rel)
}

func (s *Server) handleShareDownload(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	it, ok := s.loadShares()[token]
	if !ok {
		writeErr(w, http.StatusNotFound, "share not found or expired")
		return
	}
	if it.IsDir {
		s.serveShareDir(w, r, it)
		return
	}
	if err := s.fm.Download(w, r, it.Path); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) serveShareDir(w http.ResponseWriter, r *http.Request, it fileShare) {
	abs, err := s.shareAbs(it.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	base := filepath.Base(abs)
	if base == "" || base == "." || base == "/" {
		base = "share"
	}
	tmp, err := os.MkdirTemp("", "panel-share-")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer os.RemoveAll(tmp)
	// 打包前估算大小：分享链接是未认证接口，超大目录会塞爆临时目录
	var total int64
	_ = filepath.WalkDir(abs, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil // 不跟随 symlink，仅统计实体文件
		}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			total += fi.Size()
		}
		return nil
	})
	if total > 2<<30 {
		writeErr(w, http.StatusRequestEntityTooLarge, "目录内容超过 2GB，请压缩后再分享")
		return
	}
	out := filepath.Join(tmp, base+".zip")
	// -snl：symlink 存为链接而不跟随，防止打包内容越出共享目录
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "7z", "a", "-tzip", "-snl", "-y", out, base)
	cmd.Dir = filepath.Dir(abs)
	if ob, err := cmd.CombinedOutput(); err != nil {
		writeErr(w, http.StatusInternalServerError, "zip failed: "+string(ob))
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", base+".zip"))
	http.ServeFile(w, r, out)
}

// ---------- logs ----------

type logItem struct {
	Time     string `json:"time"`
	Level    string `json:"level"`
	Operator string `json:"operator"`
	IP       string `json:"ip"`
	Kind     string `json:"kind"`
	Message  string `json:"message"`
	Detail   string `json:"detail"`
	Sub      string `json:"sub"`
}
