package api

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"panel/internal/cron"
	"panel/internal/store"
	"panel/internal/util"
)

func (s *Server) cronLoop() {
	if s.store == nil {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		s.cronTick()
	}
}

func (s *Server) cronTick() {
	tasks, err := s.store.CronDue(time.Now())
	if err != nil {
		return
	}
	for _, t := range tasks {
		go s.runCronTask(t)
	}
}

// tailBuf keeps only the last n bytes written (bounded cron output).
type tailBuf struct {
	buf []byte
	max int
}

func (b *tailBuf) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (s *Server) runCronTask(t store.CronTask) {
	args := []string{"sh", "-c", t.Command}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	out := &tailBuf{max: 16 * 1024}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()

	status := "ok"
	if err != nil {
		status = "error"
	}
	var next *time.Time
	if spec, perr := cron.Parse(t.Schedule); perr == nil {
		if n := spec.Next(time.Now()); !n.IsZero() {
			next = &n
		}
	}
	_ = s.store.CronMarkRun(t.ID, status, string(out.buf), next)
	if s.store != nil {
		tail := strings.TrimSpace(string(out.buf))
		if len(tail) > 300 {
			tail = tail[len(tail)-300:]
		}
		_ = s.store.AddAudit(store.Audit{
			Time: time.Now().Unix(), User: "cron", Action: "cron",
			Detail: fmt.Sprintf("%s | %s | %s | %s", t.Name, t.Command, status, tail), IP: "local",
		})
	}
}

func (s *Server) handleCronList(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeJSON(w, http.StatusOK, []interface{}{})
		return
	}
	tasks, err := s.store.CronList()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range tasks {
		tasks[i].Desc = cron.Describe(tasks[i].Schedule)
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) handleCronCreate(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErr(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	var req struct {
		Name     string `json:"name"`
		Command  string `json:"command"`
		Schedule string `json:"schedule"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	spec, err := cron.Parse(req.Schedule)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "cron 表达式无效: "+err.Error())
		return
	}
	if req.Command == "" {
		writeErr(w, http.StatusBadRequest, "命令不能为空")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	next := spec.Next(time.Now())
	var nextPtr *time.Time
	if !next.IsZero() {
		nextPtr = &next
	}
	t := &store.CronTask{
		Name: req.Name, Command: req.Command, Schedule: req.Schedule,
		Enabled: enabled, NextRun: nextPtr,
	}
	if err := s.store.CronCreate(t); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleCronUpdate(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErr(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	t, err := s.store.CronGet(uint(id))
	if err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	var req struct {
		Name     *string `json:"name"`
		Command  *string `json:"command"`
		Schedule *string `json:"schedule"`
		Enabled  *bool   `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name != nil {
		t.Name = *req.Name
	}
	if req.Command != nil {
		t.Command = *req.Command
	}
	if req.Schedule != nil {
		spec, err := cron.Parse(*req.Schedule)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "cron 表达式无效: "+err.Error())
			return
		}
		t.Schedule = *req.Schedule
		if n := spec.Next(time.Now()); !n.IsZero() {
			t.NextRun = &n
		}
	}
	if req.Enabled != nil {
		t.Enabled = *req.Enabled
		if t.Enabled && t.NextRun == nil {
			if spec, err := cron.Parse(t.Schedule); err == nil {
				if n := spec.Next(time.Now()); !n.IsZero() {
					t.NextRun = &n
				}
			}
		}
	}
	if err := s.store.CronUpdate(t); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleCronDelete(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErr(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.store.CronDelete(uint(id)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleCronRun(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErr(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	t, err := s.store.CronGet(uint(id))
	if err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	go s.runCronTask(*t)
	writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}

// handleCronRuns 返回任务最近 20 条执行历史

func (s *Server) handleCronRuns(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErr(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	runs, err := s.store.CronRuns(uint(id), 20)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

// handleCronDBBackup creates a scheduled mysqldump backup task for a MySQL database.

func (s *Server) handleCronDBBackup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DB       string `json:"db"`
		Schedule string `json:"schedule"`
		Name     string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	db := strings.TrimSpace(req.DB)
	valid := db != ""
	for i := 0; i < len(db); i++ {
		c := db[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			valid = false
		}
	}
	if !valid {
		writeErr(w, http.StatusBadRequest, "数据库名无效")
		return
	}
	cred := s.cfg.DBCreds["mysql"]
	if cred.User == "" {
		writeErr(w, http.StatusBadRequest, "未配置 MySQL 凭据（数据库管理-凭据）")
		return
	}
	spec, err := cron.Parse(req.Schedule)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "cron 表达式无效: "+err.Error())
		return
	}
	sub := filepath.Join(s.cfg.BackupDir, "dbbackups")
	if s.cfg.BackupDir == "" {
		sub = "/www/wwwbackup/dbbackups"
	}
	q := util.ShQuote
	// 库名/目录/账号/密码均经单引号包裹，且用 shell 变量引用避免元字符二次解析
	cmd := fmt.Sprintf("TS=$(date +%%Y%%m%%d-%%H%%M%%S); DB=%s; DIR=%s; "+
		"echo \"[backup] start $DB\"; mkdir -p \"$DIR\"; "+
		"MYSQL_PWD=%s mysqldump -u %s --single-transaction --quick \"$DB\" | gzip > \"$DIR/$DB-$TS.sql.gz\" && echo '[backup] done'",
		q(db), q(sub), q(cred.Pass), q(cred.User))
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "备份 " + db
	}
	next := spec.Next(time.Now())
	var np *time.Time
	if !next.IsZero() {
		np = &next
	}
	t := &store.CronTask{Name: name, Command: cmd, Schedule: req.Schedule, Enabled: true, NextRun: np}
	if err := s.store.CronCreate(t); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"status": "ok", "task": t})
}
