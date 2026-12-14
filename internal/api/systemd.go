package api

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"panel/internal/store"
)

func panelUnitPath() string { return "/etc/systemd/system/panel.service" }

func panelUnitContent() string {
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	return fmt.Sprintf(`[Unit]
Description=Panel Server Management
After=network.target

[Service]
Type=simple
ExecStart=%s
Restart=always
RestartSec=3
TimeoutStopSec=15
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
`, exe)
}

func (s *Server) handleSystemdStatus(w http.ResponseWriter, r *http.Request) {
	_, err := os.Stat(panelUnitPath())
	active := false
	if err == nil {
		out, _ := exec.Command("systemctl", "is-active", "panel").Output()
		active = strings.TrimSpace(string(out)) == "active"
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"installed": err == nil, "active": active})
}

func (s *Server) handleSystemdInstall(w http.ResponseWriter, r *http.Request) {
	if os.Geteuid() != 0 {
		writeErr(w, http.StatusForbidden, "需要 root 权限")
		return
	}
	if err := os.WriteFile(panelUnitPath(), []byte(panelUnitContent()), 0644); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = exec.Command("systemctl", "daemon-reload").Run()
	_ = exec.Command("systemctl", "enable", "--now", "panel").Run()
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleSystemdRemove(w http.ResponseWriter, r *http.Request) {
	if os.Geteuid() != 0 {
		writeErr(w, http.StatusForbidden, "需要 root 权限")
		return
	}
	_ = exec.Command("systemctl", "disable", "--now", "panel").Run()
	_ = os.Remove(panelUnitPath())
	_ = exec.Command("systemctl", "daemon-reload").Run()
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handlePanelRestart 重启面板自身：先返回响应，再由脱离进程执行 systemctl restart

func (s *Server) handlePanelRestart(w http.ResponseWriter, r *http.Request) {
	if os.Geteuid() != 0 {
		writeErr(w, http.StatusForbidden, "需要 root 权限")
		return
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		writeErr(w, http.StatusBadRequest, "系统无 systemctl，无法重启面板")
		return
	}
	// 用 systemd-run 建独立 transient timer 延迟重启：不能用子进程 sleep，
	// 否则 systemd 停止服务时会把辅助进程一起杀掉，导致面板起不来
	if _, err := exec.LookPath("systemd-run"); err == nil {
		_ = exec.Command("systemd-run", "--on-active=2", "--unit=panel-self-restart",
			"--description=panel self restart", "/bin/systemctl", "restart", "panel").Run()
	} else {
		// 无 systemd-run 时退化为 at/cron 之外的最佳努力：setsid 脱离会话
		_ = exec.Command("sh", "-c", "setsid sh -c 'sleep 2; systemctl restart panel' >/dev/null 2>&1 < /dev/null &").Start()
	}
	if s.store != nil {
		_ = s.store.AddAudit(store.Audit{Time: time.Now().Unix(), User: "", Action: "panel restart", Detail: "重启面板服务", IP: clientIP(r)})
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "note": "面板将在 1 秒后重启"})
}
