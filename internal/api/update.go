package api

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// PanelVersion is the running panel version, injected at build time:
//
//	go build -ldflags "-X panel/internal/api.PanelVersion=1.2.3" .
var PanelVersion = "dev"

// effectiveVersion 返回用于更新比较的版本号：正式构建用 PanelVersion；
// dev 构建（未注入版本号）回退到上次成功更新记录的版本，
// 避免 dev 版本永远被判定为"有更新"。
func (s *Server) effectiveVersion() string {
	if PanelVersion != "" && PanelVersion != "dev" {
		return PanelVersion
	}
	if s.store != nil {
		if v, ok, err := s.store.GetSettingOK("panel.installed_version"); err == nil && ok && v != "" {
			return v
		}
	}
	return PanelVersion
}

// updateManifest is the self-hosted release descriptor (JSON).
type updateManifest struct {
	Version string `json:"version"`
	URL     string `json:"url"`    // binary download URL
	SHA256  string `json:"sha256"` // optional hex digest of the binary
	Notes   string `json:"notes"`  // optional release notes
}

// versionLess reports whether a < b, comparing dotted numeric segments.
func versionLess(a, b string) bool {
	as, bs := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// defaultUpdateURL 是内置的更新清单地址；cfg.UpdateURL 为空时使用。
const defaultUpdateURL = "https://api.roun.cn/panel/update"

func (s *Server) updateManifestURL() string {
	if s.cfg.UpdateURL != "" {
		return s.cfg.UpdateURL
	}
	return defaultUpdateURL
}

func (s *Server) fetchUpdateManifest() (*updateManifest, error) {
	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Get(s.updateManifestURL())
	if err != nil {
		return nil, fmt.Errorf("获取更新清单失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("更新清单返回 HTTP %d", resp.StatusCode)
	}
	var m updateManifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return nil, fmt.Errorf("更新清单解析失败: %w", err)
	}
	if m.Version == "" || m.URL == "" {
		return nil, fmt.Errorf("更新清单缺少 version/url 字段")
	}
	return &m, nil
}

// handleUpdateCheck 返回当前版本与最新版本的对比信息。
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	cur := s.effectiveVersion()
	m, err := s.fetchUpdateManifest()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"current": cur, "update_url": s.updateManifestURL(), "error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"current":    cur,
		"latest":     m.Version,
		"has_update": versionLess(cur, m.Version),
		"url":        m.URL,
		"notes":      m.Notes,
		"update_url": s.updateManifestURL(),
	})
}

// handleUpdateApply 下载新二进制、校验、备份并替换自身，然后重启面板。
func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if os.Geteuid() != 0 {
		writeErr(w, http.StatusForbidden, "需要 root 权限")
		return
	}
	m, err := s.fetchUpdateManifest()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !versionLess(s.effectiveVersion(), m.Version) {
		writeErr(w, http.StatusBadRequest, "当前已是最新版本")
		return
	}

	exe, err := os.Executable()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "无法定位当前二进制: "+err.Error())
		return
	}
	exe, _ = filepath.EvalSymlinks(exe)

	// 下载到二进制同目录（保证 rename 原子性），临时文件名带版本号
	tmp := filepath.Join(filepath.Dir(exe), fmt.Sprintf(".panel-update-%d", time.Now().UnixNano()))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建临时文件失败: "+err.Error())
		return
	}
	cli := &http.Client{Timeout: 10 * time.Minute}
	resp, err := cli.Get(m.URL)
	if err != nil {
		f.Close()
		os.Remove(tmp)
		writeErr(w, http.StatusBadGateway, "下载失败: "+err.Error())
		return
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		f.Close()
		os.Remove(tmp)
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("下载返回 HTTP %d", resp.StatusCode))
		return
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), resp.Body)
	resp.Body.Close()
	f.Close()
	if err != nil {
		os.Remove(tmp)
		writeErr(w, http.StatusBadGateway, "下载中断: "+err.Error())
		return
	}
	if n < 1<<20 {
		os.Remove(tmp)
		writeErr(w, http.StatusBadGateway, "下载文件过小，可能不是有效二进制")
		return
	}
	if m.SHA256 == "" {
		os.Remove(tmp)
		writeErr(w, http.StatusBadRequest, "更新清单缺少 sha256，拒绝安装未校验的二进制")
		return
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, m.SHA256) {
		os.Remove(tmp)
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("SHA256 校验失败: 期望 %s 实际 %s", m.SHA256, got))
		return
	}
	if err := verifyELF(tmp); err != nil {
		os.Remove(tmp)
		writeErr(w, http.StatusBadRequest, "下载文件不是有效的 panel 二进制: "+err.Error())
		return
	}

	// 备份旧二进制，然后原子替换
	bak := exe + ".bak-" + time.Now().Format("20060102-150405")
	if err := os.Rename(exe, bak); err != nil {
		os.Remove(tmp)
		writeErr(w, http.StatusInternalServerError, "备份旧二进制失败: "+err.Error())
		return
	}
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Rename(bak, exe) // 回滚
		writeErr(w, http.StatusInternalServerError, "替换二进制失败: "+err.Error())
		return
	}

	// 记录已安装版本：dev 构建重启后仍能正确判断是否最新
	if s.store != nil {
		_ = s.store.SetSetting("panel.installed_version", m.Version)
	}
	s.restartPanel()
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok", "from": s.effectiveVersion(), "to": m.Version,
		"note": "面板将在 2 秒后重启并加载新版本",
	})
}

// verifyELF 校验下载文件是当前架构的 ELF 可执行文件，防止清单被劫持后
// 用错误架构/非二进制文件替换面板导致无法启动。
func verifyELF(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var hdr [64]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return fmt.Errorf("文件过小")
	}
	if string(hdr[:4]) != "\x7fELF" {
		return fmt.Errorf("缺少 ELF 魔数")
	}
	var wantMachine uint16
	switch runtime.GOARCH {
	case "amd64":
		wantMachine = 62 // EM_X86_64
	case "arm64":
		wantMachine = 183 // EM_AARCH64
	default:
		return nil // 未知架构不做机器类型校验
	}
	// e_machine 位于 ELF 头偏移 18（EI_NIDENT=16 + e_type(2)）
	if got := binary.LittleEndian.Uint16(hdr[18:20]); got != wantMachine {
		return fmt.Errorf("架构不匹配: 期望 machine=%d 实际 %d", wantMachine, got)
	}
	return nil
}

// restartPanel schedules a delayed systemctl restart (same mechanism as
// handlePanelRestart, works whether or not systemd-run exists).
func (s *Server) restartPanel() {
	if _, err := exec.LookPath("systemd-run"); err == nil {
		if exec.Command("systemctl", "cat", "panel.service").Run() == nil {
			_ = exec.Command("systemd-run", "--on-active=2", "--unit=panel-self-restart",
				"--description=panel self update restart", "/bin/systemctl", "restart", "panel").Run()
			return
		}
	}
	// 非 systemd 部署（手动运行/dev 实例）：detached 脚本等旧进程退出后
	// 用相同参数重新 exec 自身，实现自重启
	exe, err := os.Executable()
	if err != nil {
		return
	}
	exe, _ = filepath.EvalSymlinks(exe)
	args := make([]string, 0, len(os.Args)-1)
	for _, a := range os.Args[1:] {
		args = append(args, "'"+strings.ReplaceAll(a, "'", `'\''`)+"'")
	}
	script := fmt.Sprintf("sleep 2; kill -TERM %d; for i in $(seq 1 100); do kill -0 %d 2>/dev/null || break; sleep 0.1; done; exec %s %s",
		os.Getpid(), os.Getpid(), exe, strings.Join(args, " "))
	_ = exec.Command("sh", "-c", "setsid sh -c "+"'"+strings.ReplaceAll(script, "'", `'\''`)+"'"+" >/dev/null 2>&1 < /dev/null &").Start()
}
