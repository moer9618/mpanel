// Package remote implements command execution and a PTY-backed web terminal.
package remote

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ExecResult is the outcome of a one-shot command.
type ExecResult struct {
	Command    string `json:"command"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exit_code"`
	TimedOut   bool   `json:"timed_out"`
	DurationMs int64  `json:"duration_ms"`
	Truncated  bool   `json:"truncated"`
	CreatedAt  int64  `json:"created_at"`
}

const (
	maxOutput      = 1 << 20 // 1 MiB per stream
	maxTimeout     = 300     // seconds
	defaultTimeout = 30
)

// cappedWriter discards bytes beyond max, flagging truncation.
type cappedWriter struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	remain := w.max - w.buf.Len()
	if remain <= 0 {
		w.truncated = true
		return len(p), nil
	}
	if len(p) > remain {
		w.buf.Write(p[:remain])
		w.truncated = true
		return len(p), nil
	}
	return w.buf.Write(p)
}

// Run executes `bash -c <command>` with a timeout.
func Run(ctx context.Context, command string, timeoutSec int) ExecResult {
	if strings.TrimSpace(command) == "" {
		return ExecResult{Command: command, ExitCode: -1, Stderr: "empty command"}
	}
	if timeoutSec <= 0 {
		timeoutSec = defaultTimeout
	}
	if timeoutSec > maxTimeout {
		timeoutSec = maxTimeout
	}

	start := time.Now()
	res := ExecResult{Command: command, CreatedAt: start.UnixMilli()}

	cmdCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "bash", "-c", command)
	var stdout, stderr cappedWriter
	stdout.max, stderr.max = maxOutput, maxOutput
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res.DurationMs = time.Since(start).Milliseconds()
	res.Stdout = stdout.buf.String()
	res.Stderr = stderr.buf.String()
	res.Truncated = stdout.truncated || stderr.truncated

	if cmdCtx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
		res.ExitCode = -1
		if res.Stderr != "" {
			res.Stderr += "\n"
		}
		res.Stderr += fmt.Sprintf("[timed out after %ds]", timeoutSec)
	} else if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
			res.Stderr += "\n" + err.Error()
		}
	} else {
		res.ExitCode = 0
	}

	return res
}
