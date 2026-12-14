package sysinfo

import (
	"runtime"
	"testing"
	"time"
)

func TestHostInfo(t *testing.T) {
	info, err := HostInfo()
	if err != nil {
		t.Fatalf("HostInfo failed: %v", err)
	}
	if info.Hostname == "" {
		t.Error("hostname empty")
	}
	if info.Arch != runtime.GOARCH {
		t.Errorf("arch = %q, want %q", info.Arch, runtime.GOARCH)
	}
	if info.CPUCores < 1 {
		t.Error("cpu cores should be >= 1")
	}
	if info.MemTotal == 0 {
		t.Error("mem total should be > 0")
	}
	if info.Kernel == "" {
		t.Error("kernel version empty")
	}
}

func TestLiveStats(t *testing.T) {
	stats, err := LiveStats()
	if err != nil {
		t.Fatalf("LiveStats failed: %v", err)
	}
	// LiveStats 内部有 ~400ms CPU 采样 + 300ms 网络采样
	if stats.CPUPercent < 0 || stats.CPUPercent > 100 {
		t.Errorf("cpu%% out of range: %v", stats.CPUPercent)
	}
	if stats.MemTotal == 0 || stats.MemUsed > stats.MemTotal {
		t.Errorf("mem inconsistent: used=%d total=%d", stats.MemUsed, stats.MemTotal)
	}
	if stats.MemAvail > stats.MemTotal {
		t.Errorf("mem avail > total: %d > %d", stats.MemAvail, stats.MemTotal)
	}
	if stats.SwapUsed > stats.SwapTotal {
		t.Errorf("swap used > total")
	}
	// 负载非负
	if stats.Load1 < 0 || stats.Load5 < 0 || stats.Load15 < 0 {
		t.Error("load should be >= 0")
	}
	// 磁盘统计：百分比在合理范围，无伪文件系统
	for _, d := range stats.Disk {
		if d.UsedPct < 0 || d.UsedPct > 100.1 {
			t.Errorf("disk %s pct out of range: %v", d.Mountpoint, d.UsedPct)
		}
		if d.Total == 0 {
			t.Errorf("disk %s total=0", d.Mountpoint)
		}
	}
	// 网络速率非负；接口列表与总速率一致
	if stats.NetRxSec < 0 || stats.NetTxSec < 0 {
		t.Error("net rates should be >= 0")
	}
	var sumRx, sumTx float64
	for _, n := range stats.NetIfaces {
		if n.RxSec < 0 || n.TxSec < 0 {
			t.Errorf("iface %s negative rate", n.Name)
		}
		sumRx += n.RxSec
		sumTx += n.TxSec
	}
	// 浮点累加误差容忍
	if stats.NetIfaces != nil && (sumRx-stats.NetRxSec > 1 || stats.NetRxSec-sumRx > 1) {
		t.Errorf("rx total mismatch: ifaces=%v total=%v", sumRx, stats.NetRxSec)
	}
}

func TestNetRatesTwice(t *testing.T) {
	// 两次采样间隔应产生非负速率（无流量时为 0）
	rx, tx, ifaces, ok := netRates()
	if !ok {
		t.Skip("net counters unavailable")
	}
	if rx < 0 || tx < 0 {
		t.Error("rates should be >= 0")
	}
	if len(ifaces) == 0 {
		t.Log("no non-loopback interfaces")
	}
	// 排序验证：按总流量降序
	for i := 1; i < len(ifaces); i++ {
		if ifaces[i-1].RxSec+ifaces[i-1].TxSec < ifaces[i].RxSec+ifaces[i].TxSec {
			t.Errorf("ifaces not sorted desc at %d", i)
		}
	}
}

func TestLiveStatsDuration(t *testing.T) {
	// LiveStats 应在合理时间内返回（CPU 400ms + net 300ms 采样）
	start := time.Now()
	_, err := LiveStats()
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("LiveStats took too long: %v", d)
	}
}
