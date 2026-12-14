// Package sysinfo collects host information and live system statistics.
package sysinfo

import (
	"runtime"
	"sort"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
)

// Info describes static host properties.
type Info struct {
	Hostname  string `json:"hostname"`
	OS        string `json:"os"`
	Platform  string `json:"platform"`
	OSVersion string `json:"os_version"`
	Kernel    string `json:"kernel"`
	Arch      string `json:"arch"`
	CPUModel  string `json:"cpu_model"`
	CPUCores  int    `json:"cpu_cores"`
	MemTotal  uint64 `json:"mem_total"`
	UptimeSec uint64 `json:"uptime_sec"`
	BootTime  uint64 `json:"boot_time"`
}

// DiskStat describes usage of one mount point.
type DiskStat struct {
	Mountpoint string  `json:"mountpoint"`
	FSType     string  `json:"fstype"`
	Total      uint64  `json:"total"`
	Used       uint64  `json:"used"`
	Free       uint64  `json:"free"`
	UsedPct    float64 `json:"used_pct"`
}

// NetIfaceStat is the traffic rate of one network interface.
type NetIfaceStat struct {
	Name  string  `json:"name"`
	RxSec float64 `json:"rx_sec"` // bytes/sec
	TxSec float64 `json:"tx_sec"` // bytes/sec
}

// Stats is a point-in-time snapshot of dynamic metrics.
type Stats struct {
	CPUPercent float64        `json:"cpu_percent"`
	MemUsed    uint64         `json:"mem_used"`
	MemTotal   uint64         `json:"mem_total"`
	MemAvail   uint64         `json:"mem_avail"`
	SwapUsed   uint64         `json:"swap_used"`
	SwapTotal  uint64         `json:"swap_total"`
	Disk       []DiskStat     `json:"disk"`
	NetRxSec   float64        `json:"net_rx_sec"` // bytes/sec
	NetTxSec   float64        `json:"net_tx_sec"` // bytes/sec
	NetIfaces  []NetIfaceStat `json:"net_ifaces"`
	Load1      float64        `json:"load1"`
	Load5      float64        `json:"load5"`
	Load15     float64        `json:"load15"`
	Processes  int            `json:"processes"`
}

// HostInfo collects static information. Safe to call once at startup.
func HostInfo() (*Info, error) {
	hostStat, err := host.Info()
	if err != nil {
		return nil, err
	}
	info := &Info{
		Hostname:  hostStat.Hostname,
		OS:        hostStat.OS,
		Platform:  hostStat.Platform,
		OSVersion: hostStat.PlatformVersion,
		Kernel:    hostStat.KernelVersion,
		Arch:      runtime.GOARCH,
		UptimeSec: hostStat.Uptime,
		BootTime:  hostStat.BootTime,
	}
	if cpuInfos, err := cpu.Info(); err == nil && len(cpuInfos) > 0 {
		info.CPUModel = cpuInfos[0].ModelName
	}
	info.CPUCores = runtime.NumCPU()
	if vm, err := mem.VirtualMemory(); err == nil {
		info.MemTotal = vm.Total
	}
	return info, nil
}

var pseudoFS = map[string]bool{
	"devtmpfs": true, "proc": true, "sysfs": true, "cgroup": true,
	"cgroup2": true, "devpts": true, "mqueue": true, "hugetlbfs": true,
	"securityfs": true, "debugfs": true, "tracefs": true, "pstore": true,
	"bpf": true, "configfs": true, "fusectl": true, "binfmt_misc": true,
	"autofs": true, "nsfs": true, "ramfs": true,
}

// LiveStats samples counters and returns a snapshot. It blocks for
// ~400ms while computing CPU and network rates.
func LiveStats() (*Stats, error) {
	s := &Stats{}

	if p, err := cpu.Percent(400*time.Millisecond, false); err == nil && len(p) > 0 {
		s.CPUPercent = p[0]
	}
	if vm, err := mem.VirtualMemory(); err == nil {
		s.MemTotal = vm.Total
		s.MemUsed = vm.Used
		s.MemAvail = vm.Available
	}
	if sm, err := mem.SwapMemory(); err == nil {
		s.SwapTotal = sm.Total
		s.SwapUsed = sm.Used
	}
	if lc, err := load.Avg(); err == nil {
		s.Load1, s.Load5, s.Load15 = lc.Load1, lc.Load5, lc.Load15
	}
	if parts, err := disk.Partitions(false); err == nil {
		seen := map[string]bool{}
		for _, part := range parts {
			if pseudoFS[part.Fstype] || seen[part.Mountpoint] {
				continue
			}
			seen[part.Mountpoint] = true
			if u, err := disk.Usage(part.Mountpoint); err == nil {
				s.Disk = append(s.Disk, DiskStat{
					Mountpoint: part.Mountpoint,
					FSType:     part.Fstype,
					Total:      u.Total, Used: u.Used, Free: u.Free,
					UsedPct: u.UsedPercent,
				})
			}
		}
	}
	if rx, tx, ifaces, ok := netRates(); ok {
		s.NetRxSec, s.NetTxSec, s.NetIfaces = rx, tx, ifaces
	}
	return s, nil
}

// netRates samples per-interface counters twice and returns total and
// per-interface byte rates, excluding loopback. Sorted by total traffic desc.
func netRates() (totalRx, totalTx float64, ifaces []NetIfaceStat, ok bool) {
	s1, err := sampleNet()
	if err != nil {
		return 0, 0, nil, false
	}
	time.Sleep(300 * time.Millisecond)
	s2, err := sampleNet()
	if err != nil {
		return 0, 0, nil, false
	}
	elapsed := 0.3
	for name, v2 := range s2 {
		v1, exists := s1[name]
		if !exists {
			continue
		}
		var dr, dt uint64
		if v2[0] >= v1[0] {
			dr = v2[0] - v1[0]
		}
		if v2[1] >= v1[1] {
			dt = v2[1] - v1[1]
		}
		rx := float64(dr) / elapsed
		tx := float64(dt) / elapsed
		ifaces = append(ifaces, NetIfaceStat{Name: name, RxSec: rx, TxSec: tx})
		totalRx += rx
		totalTx += tx
	}
	sort.Slice(ifaces, func(i, j int) bool {
		return ifaces[i].RxSec+ifaces[i].TxSec > ifaces[j].RxSec+ifaces[j].TxSec
	})
	return totalRx, totalTx, ifaces, true
}

// sampleNet returns per-interface {rxBytes, txBytes} counters.
func sampleNet() (map[string][2]uint64, error) {
	list, err := net.IOCounters(true)
	if err != nil {
		return nil, err
	}
	m := make(map[string][2]uint64, len(list))
	for _, c := range list {
		if c.Name == "lo" || c.Name == "Loopback Pseudo-Interface 1" {
			continue
		}
		m[c.Name] = [2]uint64{c.BytesRecv, c.BytesSent}
	}
	return m, nil
}
