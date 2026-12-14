// Package cron implements a minimal 5-field cron parser (min hour dom mon dow)
// supporting *, */n, a, a-b, a-b/n and comma lists.
package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Spec is a parsed cron expression.
type Spec struct {
	min    [60]bool
	hour   [24]bool
	dom    [32]bool
	month  [13]bool
	dow    [7]bool // 0=Sunday
	domAny bool    // dom field was "*"
	dowAny bool    // dow field was "*"
}

// Parse parses "m h dom mon dow".
func Parse(expr string) (*Spec, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron 表达式需要 5 个字段，收到 %d", len(fields))
	}
	s := &Spec{}
	var err error
	if err = parseField(fields[0], 0, 59, func(v int) { s.min[v] = true }); err != nil {
		return nil, fmt.Errorf("分钟: %w", err)
	}
	if err = parseField(fields[1], 0, 23, func(v int) { s.hour[v] = true }); err != nil {
		return nil, fmt.Errorf("小时: %w", err)
	}
	if err = parseField(fields[2], 1, 31, func(v int) { s.dom[v] = true }); err != nil {
		return nil, fmt.Errorf("日: %w", err)
	}
	if err = parseField(fields[3], 1, 12, func(v int) { s.month[v] = true }); err != nil {
		return nil, fmt.Errorf("月: %w", err)
	}
	s.domAny = fields[2] == "*"
	// dow: 0-7, 7 == Sunday
	if err = parseField(fields[4], 0, 7, func(v int) {
		if v == 7 {
			v = 0
		}
		s.dow[v] = true
	}); err != nil {
		return nil, fmt.Errorf("星期: %w", err)
	}
	s.dowAny = fields[4] == "*"
	return s, nil
}

func parseField(f string, lo, hi int, set func(int)) error {
	for _, part := range strings.Split(f, ",") {
		if part == "" {
			return fmt.Errorf("空字段项")
		}
		step := 1
		rng := part
		if i := strings.Index(part, "/"); i >= 0 {
			rng = part[:i]
			var err error
			step, err = strconv.Atoi(part[i+1:])
			if err != nil || step < 1 {
				return fmt.Errorf("无效步长 %q", part[i+1:])
			}
		}
		var a, b int
		switch {
		case rng == "*" || rng == "":
			a, b = lo, hi
		case strings.Contains(rng, "-"):
			ps := strings.SplitN(rng, "-", 2)
			var err error
			if a, err = strconv.Atoi(ps[0]); err != nil {
				return fmt.Errorf("无效范围 %q", rng)
			}
			if b, err = strconv.Atoi(ps[1]); err != nil {
				return fmt.Errorf("无效范围 %q", rng)
			}
		default:
			v, err := strconv.Atoi(rng)
			if err != nil {
				return fmt.Errorf("无效值 %q", rng)
			}
			a, b = v, v
		}
		if a < lo || b > hi || a > b {
			return fmt.Errorf("超出范围 %d-%d", a, b)
		}
		for v := a; v <= b; v += step {
			set(v)
		}
	}
	return nil
}

// Next returns the first matching time strictly after t (minute resolution).
func (s *Spec) Next(t time.Time) time.Time {
	c := t.Truncate(time.Minute).Add(time.Minute)
	// bounded search: ~1 year of minutes is enough for any sane schedule
	for i := 0; i < 366*24*60; i++ {
		if s.match(c) {
			return c
		}
		c = c.Add(time.Minute)
	}
	return time.Time{}
}

func (s *Spec) match(t time.Time) bool {
	if !s.min[t.Minute()] || !s.hour[t.Hour()] || !s.month[int(t.Month())] {
		return false
	}
	domOK := s.dom[t.Day()]
	dowOK := s.dow[int(t.Weekday())]
	// cron semantics: if both dom and dow are restricted, either may match
	if !s.domAny && !s.dowAny {
		return domOK || dowOK
	}
	return domOK && dowOK
}

// Describe renders a short human-readable hint for common patterns.
func Describe(expr string) string {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return ""
	}
	m, h, dom, mon, dow := fields[0], fields[1], fields[2], fields[3], fields[4]
	if m == "*" && h == "*" && dom == "*" && mon == "*" && dow == "*" {
		return "每分钟"
	}
	if strings.HasPrefix(m, "*/") && h == "*" && dom == "*" && mon == "*" && dow == "*" {
		return "每 " + m[2:] + " 分钟"
	}
	if h == "*" && dom == "*" && mon == "*" && dow == "*" && !strings.Contains(m, ",") {
		return "每小时 " + m + " 分"
	}
	if dom == "*" && mon == "*" && dow == "*" {
		return "每天 " + h + ":" + pad2(m)
	}
	return ""
}

func pad2(s string) string {
	if len(s) == 1 {
		return "0" + s
	}
	return s
}
