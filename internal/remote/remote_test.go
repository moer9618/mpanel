package remote

import (
	"context"
	"strings"
	"testing"
)

func TestRunBasic(t *testing.T) {
	res := Run(context.Background(), "echo hello", 10)
	if res.ExitCode != 0 {
		t.Errorf("exit = %d, stderr=%s", res.ExitCode, res.Stderr)
	}
	if strings.TrimSpace(res.Stdout) != "hello" {
		t.Errorf("stdout = %q", res.Stdout)
	}
	if res.TimedOut {
		t.Error("should not timeout")
	}
	if res.DurationMs < 0 {
		t.Error("duration should be >= 0")
	}
	if res.CreatedAt == 0 {
		t.Error("created_at should be set")
	}
}

func TestRunEmptyCommand(t *testing.T) {
	res := Run(context.Background(), "   ", 10)
	if res.ExitCode != -1 || res.Stderr == "" {
		t.Errorf("empty command should fail fast: %+v", res)
	}
}

func TestRunExitCode(t *testing.T) {
	res := Run(context.Background(), "exit 42", 10)
	if res.ExitCode != 42 {
		t.Errorf("exit code = %d, want 42", res.ExitCode)
	}
	res = Run(context.Background(), "echo out && echo err >&2 && exit 3", 10)
	if res.ExitCode != 3 || !strings.Contains(res.Stdout, "out") || !strings.Contains(res.Stderr, "err") {
		t.Errorf("stdout/stderr/exit wrong: %+v", res)
	}
}

func TestRunTimeout(t *testing.T) {
	res := Run(context.Background(), "sleep 30", 1)
	if !res.TimedOut {
		t.Error("sleep 30 with 1s timeout should time out")
	}
	if res.ExitCode != -1 {
		t.Errorf("timeout exit = %d, want -1", res.ExitCode)
	}
	if !strings.Contains(res.Stderr, "timed out") {
		t.Errorf("stderr should mention timeout: %q", res.Stderr)
	}
	if res.DurationMs > 5000 {
		t.Errorf("timeout took too long: %dms", res.DurationMs)
	}
}

func TestRunTimeoutClamp(t *testing.T) {
	// timeoutSec<=0 → 默认 30s；>300 → 截断到 300
	// 用 sleep 0 验证不立即失败（说明参数被接受而非拒绝）
	res := Run(context.Background(), "true", 0)
	if res.ExitCode != 0 {
		t.Error("timeout=0 should use default and succeed")
	}
	res = Run(context.Background(), "true", 9999)
	if res.ExitCode != 0 {
		t.Error("timeout>300 should clamp and succeed")
	}
}

func TestRunStderrCapture(t *testing.T) {
	res := Run(context.Background(), "ls /nonexistent-dir-xyz", 10)
	if res.ExitCode == 0 {
		t.Error("should fail")
	}
	if res.Stderr == "" {
		t.Error("stderr should capture ls error")
	}
}

func TestCappedWriter(t *testing.T) {
	w := &cappedWriter{max: 10}
	// 写入超过上限 → 截断标记
	n, _ := w.Write([]byte("0123456789"))
	if n != 10 || w.truncated {
		t.Errorf("exact fit: n=%d truncated=%v", n, w.truncated)
	}
	n, _ = w.Write([]byte("more"))
	if n != 4 || !w.truncated {
		t.Errorf("overflow: n=%d truncated=%v", n, w.truncated)
	}
	if w.buf.String() != "0123456789" {
		t.Errorf("buf = %q", w.buf.String())
	}
	// 返回值应为 len(p) 让上游不阻塞
	if n != len("more") {
		t.Errorf("Write should return len(p), got %d", n)
	}
}
