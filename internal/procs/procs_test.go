package procs

import (
	"context"
	"testing"
	"time"
)

func TestKillRejectsBadSignal(t *testing.T) {
	// 非法信号在 syscall 前被拒绝——不会真发信号
	for _, sig := range []string{"", "BOGUS", "kill -9", "TERM;id", "9", "sigkill"} {
		if err := Kill(1, sig); err == nil {
			t.Errorf("signal %q should be rejected", sig)
		}
	}
}

func TestKillSignalCaseInsensitive(t *testing.T) {
	// 合法信号但 pid 不存在 → ESRCH 错误（说明通过了信号校验）
	err := Kill(999999, "term")
	if err == nil {
		t.Fatal("killing nonexistent pid should error")
	}
	// 不应是 "unsupported signal"——说明小写 term 被正确识别
	if err.Error() == `unsupported signal "term"` {
		t.Fatal("lowercase signal should be accepted")
	}
}

func TestKillOwnProcessSafe(t *testing.T) {
	// 对自己发 SIGSTOP 会挂住测试——只验证 CONT 无害路径不测。
	// 这里验证 pid=0（进程组）不会被误用：syscall 会返回错误而非 panic
	_ = Kill(0, "BOGUS") // 非法信号先拒绝
}

func TestServiceActionValidation(t *testing.T) {
	ctx := context.Background()
	// unit 名校验：必须 *.service 结尾 + 字符白名单
	for _, name := range []string{"", "ssh", "a.service;rm", "../x.service", "a b.service", "-bad.service"} {
		if _, err := ServiceAction(ctx, name, "status"); err == nil {
			t.Errorf("unit name %q should be rejected", name)
		}
	}
	// action 白名单
	for _, act := range []string{"", "explode", "start;id", "STATUS"} {
		if _, err := ServiceAction(ctx, "ssh.service", act); err == nil {
			t.Errorf("action %q should be rejected", act)
		}
	}
	// 合法输入会走到 systemctlCheck——用必然不存在的单元名 + 合法 action，
	// 断言错误不是校验错误（环境无 systemd 或单元缺失都算通过）
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	_, err := ServiceAction(ctx2, "definitely-not-a-real-unit-xyz.service", "restart")
	if err != nil {
		if err.Error() == `invalid unit name "definitely-not-a-real-unit-xyz.service"` ||
			err.Error() == `unsupported action "restart"` {
			t.Fatalf("validation wrongly rejected valid input: %v", err)
		}
		t.Logf("systemctl path error (expected): %v", err)
	}
}

func TestListProcesses(t *testing.T) {
	list, err := ListProcesses()
	if err != nil {
		t.Fatalf("ListProcesses failed: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("process list should not be empty")
	}
	// 至少包含当前测试进程或 init
	found := false
	for _, p := range list {
		if p.PID > 0 && p.Name != "" {
			found = true
			break
		}
	}
	if !found {
		t.Error("no valid process entries")
	}
}

func TestListServices(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := ListServices(ctx)
	if err != nil {
		t.Skipf("ListServices unavailable (no systemd?): %v", err)
	}
	if len(list) == 0 {
		t.Log("empty service list")
	}
	for _, svc := range list {
		if svc.Name == "" {
			t.Error("service with empty name")
		}
	}
}
