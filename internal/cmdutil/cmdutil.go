// Package cmdutil provides unified external command execution with
// timeout and output truncation.
package cmdutil

import (
	"context"
	"os/exec"
	"time"
)

// DefaultTimeout is the default command execution timeout.
const DefaultTimeout = 20 * time.Second

// MaxOutput caps captured output (tail kept).
const MaxOutput = 64 * 1024

// Run executes a command fire-and-forget style with timeout.
func Run(name string, args ...string) error {
	return RunTimeout(name, DefaultTimeout, args...)
}

// RunTimeout executes with a custom timeout.
func RunTimeout(name string, d time.Duration, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Run()
}

// Output executes and returns combined output (tail-truncated to MaxOutput).
func Output(name string, args ...string) (string, error) {
	return OutputTimeout(name, DefaultTimeout, args...)
}

// OutputTimeout executes with custom timeout.
func OutputTimeout(name string, d time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if len(out) > MaxOutput {
		out = out[len(out)-MaxOutput:]
	}
	return string(out), err
}
