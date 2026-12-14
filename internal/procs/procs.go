// Package procs lists processes, sends signals, and controls systemd services.
package procs

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

// Process is one row of the process table.
type Process struct {
	PID        int     `json:"pid"`
	PPID       int     `json:"ppid"`
	User       string  `json:"user"`
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	CPUPercent float64 `json:"cpu_percent"`
	MemPercent float64 `json:"mem_percent"`
	MemRSS     uint64  `json:"mem_rss"`
	Cmdline    string  `json:"cmdline"`
	UptimeSec  float64 `json:"uptime_sec"`
}

// Service is one systemd unit row.
type Service struct {
	Name        string `json:"name"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Enabled     string `json:"enabled"`
	Description string `json:"description"`
}

var unitNameRe = regexp.MustCompile(`^[a-zA-Z0-9_.@:-]+\.service$`)

// ListProcesses samples all processes and returns them sorted by CPU usage.
// It blocks ~300ms to compute per-process CPU percentages.
func ListProcesses() ([]Process, error) {
	pids, err := process.Pids()
	if err != nil {
		return nil, err
	}

	procs := make([]*process.Process, 0, len(pids))
	for _, pid := range pids {
		if p, err := process.NewProcess(pid); err == nil {
			procs = append(procs, p)
		}
	}

	sample := func() map[int32]float64 {
		m := make(map[int32]float64, len(procs))
		for _, p := range procs {
			if t, err := p.Times(); err == nil {
				m[p.Pid] = t.User + t.System
			}
		}
		return m
	}
	first := sample()
	time.Sleep(300 * time.Millisecond)
	second := sample()
	elapsed := 0.3
	numCPU := float64(runtime.NumCPU())

	var memTotal uint64
	if vm, err := mem.VirtualMemory(); err == nil {
		memTotal = vm.Total
	}

	out := make([]Process, 0, len(procs))
	nowMs := time.Now().UnixMilli()

	for _, p := range procs {
		var pr Process
		pr.PID = int(p.Pid)
		if pp, err := p.Ppid(); err == nil {
			pr.PPID = int(pp)
		}
		if n, err := p.Name(); err == nil {
			pr.Name = n
		}
		if u, err := p.Username(); err == nil {
			pr.User = u
		}
		if st, err := p.Status(); err == nil {
			pr.Status = strings.Join([]string(st), ",")
		}
		if mi, err := p.MemoryInfo(); err == nil && mi != nil {
			pr.MemRSS = mi.RSS
			if memTotal > 0 {
				pr.MemPercent = float64(mi.RSS) / float64(memTotal) * 100
			}
		}
		if cl, err := p.CmdlineSlice(); err == nil && len(cl) > 0 {
			pr.Cmdline = strings.Join(cl, " ")
		}
		if pr.Cmdline == "" {
			pr.Cmdline = pr.Name
		}
		if pr.Name == "" {
			// fallback: basename of first cmdline arg, else "unknown"
			if fields := strings.Fields(pr.Cmdline); len(fields) > 0 {
				pr.Name = filepath.Base(fields[0])
			}
			if pr.Name == "" || pr.Name == "." || pr.Name == "/" {
				pr.Name = "unknown"
			}
		}
		if ct, err := p.CreateTime(); err == nil {
			pr.UptimeSec = float64(nowMs-ct) / 1000
		}
		if t1, ok1 := first[p.Pid]; ok1 {
			if t2, ok2 := second[p.Pid]; ok2 {
				if d := t2 - t1; d > 0 {
					pr.CPUPercent = d / elapsed / numCPU * 100
				}
			}
		}
		out = append(out, pr)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CPUPercent > out[j].CPUPercent })
	return out, nil
}

// ListProcessNames returns just process names — cheap, no CPU sampling.
// Used by the dashboard which only needs names for service detection.
func ListProcessNames() ([]string, error) {
	pids, err := process.Pids()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(pids))
	for _, pid := range pids {
		p, err := process.NewProcess(pid)
		if err != nil {
			continue
		}
		if n, err := p.Name(); err == nil && n != "" {
			names = append(names, n)
		}
	}
	return names, nil
}

// systemctlCheck returns a friendly error when systemd is unavailable
// (e.g. non-Linux dev machines).
func systemctlCheck() error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return fmt.Errorf("systemctl 不可用：服务管理仅支持 systemd 系统（Linux）")
	}
	return nil
}

// ListServices returns all systemd service units.
func ListServices(ctx context.Context) ([]Service, error) {
	if err := systemctlCheck(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "systemctl", "list-units",
		"--type=service", "--all", "--no-legend", "--no-pager")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("systemctl list-units 失败：%w", err)
	}
	// unit enablement states in one shot (name -> state)
	enabled := map[string]string{}
	if uf, err := exec.CommandContext(ctx, "systemctl", "list-unit-files",
		"--type=service", "--no-legend", "--no-pager").Output(); err == nil {
		for _, line := range strings.Split(string(uf), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				enabled[f[0]] = f[1]
			}
		}
	}
	var svcs []Service
	for _, line := range strings.Split(out.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		svcs = append(svcs, Service{
			Name:        fields[0],
			Load:        fields[1],
			Active:      fields[2],
			Sub:         fields[3],
			Enabled:     enabled[fields[0]],
			Description: strings.Join(fields[4:], " "),
		})
	}
	return svcs, nil
}

var allowedActions = map[string]bool{
	"start": true, "stop": true, "restart": true,
	"reload": true, "enable": true, "disable": true,
}

// ServiceAction runs `systemctl <action> <unit>` and returns combined output.
func ServiceAction(ctx context.Context, name, action string) (string, error) {
	if !unitNameRe.MatchString(name) {
		return "", fmt.Errorf("invalid unit name %q", name)
	}
	if !allowedActions[action] {
		return "", fmt.Errorf("unsupported action %q", action)
	}
	if err := systemctlCheck(); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "systemctl", action, name)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("systemctl %s %s: %w", action, name, err)
	}
	return out.String(), nil
}
