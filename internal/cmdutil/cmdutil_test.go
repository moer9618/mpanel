package cmdutil

import (
	"strings"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	if err := Run("true"); err != nil {
		t.Errorf("true should succeed: %v", err)
	}
	if err := Run("false"); err == nil {
		t.Error("false should fail")
	}
	if err := Run("nonexistent-binary-xyz"); err == nil {
		t.Error("missing binary should fail")
	}
}

func TestRunTimeout(t *testing.T) {
	if err := RunTimeout("sleep", 100*time.Millisecond, "5"); err == nil {
		t.Error("sleep 5 should timeout at 100ms")
	}
	if err := RunTimeout("echo", time.Second, "hi"); err != nil {
		t.Errorf("echo should succeed: %v", err)
	}
}

func TestOutput(t *testing.T) {
	out, err := Output("echo", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "hello" {
		t.Errorf("output = %q", out)
	}
	if _, err := Output("false"); err == nil {
		t.Error("false should fail")
	}
}

func TestOutputTimeout(t *testing.T) {
	out, err := OutputTimeout("echo", time.Second, "hi")
	if err != nil || strings.TrimSpace(out) != "hi" {
		t.Errorf("echo = %q %v", out, err)
	}
	if _, err := OutputTimeout("sleep", 50*time.Millisecond, "5"); err == nil {
		t.Error("sleep should timeout")
	}
}

func TestOutputMultiArgs(t *testing.T) {
	out, err := Output("printf", "%s-%s", "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "a-b" {
		t.Errorf("output = %q", out)
	}
}
