package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"panel/internal/util"
)

// wsControl is a JSON control message on the terminal websocket.
// Binary frames carry raw PTY input; text frames carry JSON control.
type wsControl struct {
	Type string `json:"type"` // "resize"
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

// HandleTerminal upgrades the connection and bridges it to a shell PTY.
// The caller must have authenticated the request already (panel_auth cookie);
// the websocket handshake itself enforces same-origin via Origin/Host checks.
// cwd, when non-empty
// and existing, becomes the shell's working directory. stillValid, when
// non-nil, is polled periodically; once it reports false the websocket is
// closed and the shell is killed (e.g. after the session is revoked).
func HandleTerminal(w http.ResponseWriter, r *http.Request, cwd string, stillValid func() bool, extraEnv ...string) {
	// Default origin verification stays enabled: the Origin host must match
	// the request Host, blocking cross-site WebSocket hijacking. Auth is via
	// the panel_auth cookie checked by the caller (token never appears in
	// the URL, so it cannot leak into access logs).
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close(websocket.StatusNormalClosure, "bye")

	done := make(chan struct{})
	defer close(done)
	if stillValid != nil {
		go func() {
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-t.C:
					if !stillValid() {
						_ = c.Close(websocket.StatusPolicyViolation, "session expired")
						return
					}
				}
			}
		}()
	}

	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/bash"
	}
	pathEnv := ""
	for _, e := range extraEnv {
		if strings.HasPrefix(e, "PATH=") {
			pathEnv = strings.TrimPrefix(e, "PATH=")
			break
		}
	}
	isBash := filepath.Base(shell) == "bash"

	cmd := exec.Command(shell, "-l")
	if cwd != "" {
		if st, err := os.Stat(cwd); err == nil && st.IsDir() {
			cmd.Dir = cwd
		}
	}
	if cmd.Dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cmd.Dir = home
		}
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	if pathEnv != "" && isBash {
		cmd.Env = append(cmd.Env, "PROMPT_COMMAND="+bashPathOnce(pathEnv))
	}
	ptmx, err := pty.Start(cmd)
	if err != nil {
		c.Close(websocket.StatusInternalError, "failed to start shell: "+err.Error())
		return
	}
	defer func() {
		cmd.Process.Kill()
		ptmx.Close()
	}()

	// Non-bash login shells have no PROMPT_COMMAND hook; queue a hidden
	// export before the shell reads stdin. PTY echo is off for that write;
	// `stty echo` turns it back on.
	if pathEnv != "" && !isBash {
		setTermiosEcho(ptmx, false)
		_, _ = ptmx.Write([]byte("export PATH=" + util.ShQuote(pathEnv) + "; stty echo\n"))
	}

	// initial winsize 80x24; client resizes after connect
	_ = pty.Setsize(ptmx, &pty.Winsize{Rows: 24, Cols: 80})

	// NB: do NOT use c.CloseRead here — it spawns a competing reader and
	// c.Read below would race it, corrupting frame parsing.
	ctx := r.Context()

	// PTY -> websocket
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := ptmx.Read(buf)
			if err != nil {
				return
			}
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = c.Write(wctx, websocket.MessageBinary, buf[:n])
			cancel()
			if err != nil {
				return
			}
		}
	}()

	// websocket -> PTY
	for {
		msgType, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		switch msgType {
		case websocket.MessageBinary:
			if _, err := ptmx.Write(data); err != nil {
				return
			}
		case websocket.MessageText:
			var ctl wsControl
			if json.Unmarshal(data, &ctl) == nil && ctl.Type == "resize" {
				if ctl.Cols > 0 && ctl.Rows > 0 && ctl.Cols <= 500 && ctl.Rows <= 200 {
					_ = pty.Setsize(ptmx, &pty.Winsize{Rows: uint16(ctl.Rows), Cols: uint16(ctl.Cols)})
				}
			}
		}
	}
}

func bashPathOnce(pathVal string) string {
	return `if [ -z "${__panel_sdk_path_set:-}" ]; then export PATH=` + util.ShQuote(pathVal) + `; __panel_sdk_path_set=1; fi`
}

func setTermiosEcho(f *os.File, on bool) {
	fd := int(f.Fd())
	tio, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return
	}
	if on {
		tio.Lflag |= unix.ECHO
	} else {
		tio.Lflag &^= unix.ECHO
	}
	_ = unix.IoctlSetTermios(fd, unix.TCSETS, tio)
}
