package cron

import (
	"testing"
	"time"
)

func TestParseValid(t *testing.T) {
	valid := []string{
		"* * * * *",
		"*/5 * * * *",
		"0 3 * * *",
		"0 0 1 * *",
		"30 14 * * 1-5",
		"0 9 * * 1",
		"0 0 29 2 *", // 2月29日（闰年由 Next 处理）
	}
	for _, expr := range valid {
		if _, err := Parse(expr); err != nil {
			t.Errorf("Parse(%q) failed: %v", expr, err)
		}
	}
}

func TestParseInvalid(t *testing.T) {
	invalid := []string{
		"",
		"* * * *",     // 字段不够
		"* * * * * *", // 字段太多
		"61 * * * *",  // 分钟越界
		"* 25 * * *",  // 小时越界
		"* * 32 * *",  // 日越界
		"* * * 13 *",  // 月越界
		"* * * * 8",   // 周越界
		"abc * * * *", // 非数字
		"5-1 * * * *", // 区间倒置
		"*/0 * * * *", // 步长为 0
	}
	for _, expr := range invalid {
		if _, err := Parse(expr); err == nil {
			t.Errorf("Parse(%q) should fail", expr)
		}
	}
}

func TestNext(t *testing.T) {
	spec, err := Parse("0 9 * * *") // 每天 9:00
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2025, 6, 15, 10, 0, 0, 0, time.Local)
	next := spec.Next(now)
	if next.Hour() != 9 || next.Day() != 16 {
		t.Fatalf("expected next day 09:00, got %v", next)
	}

	// 每 5 分钟
	spec2, _ := Parse("*/5 * * * *")
	next2 := spec2.Next(time.Date(2025, 6, 15, 10, 7, 0, 0, time.Local))
	if next2.Minute() != 10 {
		t.Fatalf("expected minute 10, got %v", next2)
	}
}

func TestDescribe(t *testing.T) {
	d := Describe("0 3 * * *")
	if d == "" {
		t.Fatal("describe returned empty")
	}
	// 非法表达式不应 panic
	_ = Describe("not a cron")
}
