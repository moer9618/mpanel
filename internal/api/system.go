package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/shirou/gopsutil/v4/process"
	"net/http"
	"os"
	"strings"
	"time"

	"panel/internal/procs"
	"panel/internal/sysinfo"
)

func (s *Server) handleLang(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"lang":    s.effectiveLang(),
		"captcha": s.cfg.Captcha,
	})
}

// handleCaptcha proxies the upstream captcha service (kind=mixed, 4 chars).

func (s *Server) handleCaptcha(w http.ResponseWriter, r *http.Request) {
	up, err := http.Get("https://api.roun.cn/api/captcha?kind=mixed&length=4")
	if err != nil {
		writeErr(w, http.StatusBadGateway, "captcha service unavailable")
		return
	}
	defer up.Body.Close()
	var resp struct {
		Code int `json:"code"`
		Data struct {
			CaptchaID   string `json:"captcha_id"`
			ImageBase64 string `json:"image_base64"`
		} `json:"data"`
	}
	if err := json.NewDecoder(up.Body).Decode(&resp); err != nil || resp.Code != 0 {
		writeErr(w, http.StatusBadGateway, "captcha service error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"captcha_id":   resp.Data.CaptchaID,
		"image_base64": resp.Data.ImageBase64,
	})
}

// verifyCaptcha checks a captcha answer against the upstream service.

func verifyCaptcha(id, code string) bool {
	body, _ := json.Marshal(map[string]string{"captcha_id": id, "code": code})
	resp, err := http.Post("https://api.roun.cn/api/captcha/verify",
		"application/json", bytes.NewReader(body))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var r struct {
		Code int `json:"code"`
	}
	return json.NewDecoder(resp.Body).Decode(&r) == nil && r.Code == 0
}

// l10n picks the message matching the effective UI language.

func (s *Server) l10n(zh, en string) string {
	if s.effectiveLang() == "zh" {
		return zh
	}
	return en
}

// effectiveLang: config override, else system locale (LANG/LC_ALL).

func (s *Server) effectiveLang() string {
	if s.cfg.Lang == "en" || s.cfg.Lang == "zh" {
		return s.cfg.Lang
	}
	for _, v := range []string{os.Getenv("LC_ALL"), os.Getenv("LANG")} {
		if strings.Contains(strings.ToLower(v), "zh") {
			return "zh"
		}
	}
	return "en"
}

func (s *Server) handleSysInfo(w http.ResponseWriter, r *http.Request) {
	if s.info == nil {
		writeErr(w, http.StatusInternalServerError, "system info unavailable")
		return
	}
	writeJSON(w, http.StatusOK, s.info)
}

func (s *Server) handleSysStats(w http.ResponseWriter, r *http.Request) {
	stats, err := sysinfo.LiveStats()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if pids, err := process.Pids(); err == nil {
		stats.Processes = len(pids)
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleListProcesses(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("names") == "1" {
		names, err := procs.ListProcessNames()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"names": names})
		return
	}
	list, err := procs.ListProcesses()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleKillProcess(w http.ResponseWriter, r *http.Request) {
	pidStr := r.PathValue("pid")
	var pid int
	if _, err := fmt.Sscanf(pidStr, "%d", &pid); err != nil || pid <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid pid")
		return
	}
	var req struct {
		Signal string `json:"signal"`
	}
	// body optional
	_ = readJSON(r, &req)
	if req.Signal == "" {
		req.Signal = "TERM"
	}
	if err := procs.Kill(pid, req.Signal); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListServices(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	svcs, err := procs.ListServices(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, svcs)
}

func (s *Server) handleServiceAction(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	out, err := procs.ServiceAction(ctx, name, req.Action)
	resp := map[string]interface{}{"status": "ok", "output": out}
	if err != nil {
		resp["status"] = "error"
		resp["error"] = err.Error()
		writeJSON(w, http.StatusInternalServerError, resp)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
