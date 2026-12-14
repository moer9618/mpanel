package sec

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"panel/internal/util"
)

// ---------- ssh login records (auth.log parsing + IP geolocation) ----------

// LoginRecord aggregates sshd auth attempts for one source IP.
type LoginRecord struct {
	IP       string   `json:"ip"`
	Failed   int      `json:"failed"`
	Accepted int      `json:"accepted"`
	Users    []string `json:"users"`     // accounts tried, capped
	LastSeen string   `json:"last_seen"` // "01-02 15:04:05"
	Location string   `json:"location"`  // geoip lookup result
}

var (
	sshFailedRe  = regexp.MustCompile(`Failed password for (?:invalid user )?(\S+) from ([0-9a-fA-F.:]+) port`)
	sshInvalidRe = regexp.MustCompile(`Invalid user (\S+) from ([0-9a-fA-F.:]+) port`)
	sshAcceptRe  = regexp.MustCompile(`Accepted \w+ for (\S+) from ([0-9a-fA-F.:]+) port`)
	sshTimeRe    = regexp.MustCompile(`^(\w{3}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})`)
	sshISOTimeRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}[+-]\d{4})`)
)

func authLogPaths() []string {
	var out []string
	for _, p := range []string{"/var/log/auth.log", "/var/log/auth.log.1", "/var/log/secure"} {
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// journalSSHDLines returns recent sshd entries from journald. Needed on
// systems without rsyslog where /var/log/auth.log never exists.
func journalSSHDLines() []string {
	// 多来源合并：syslog identifier / systemd unit / 进程名，去重由调用方处理
	var out []string
	for _, args := range [][]string{
		{"-t", "sshd"},
		{"-u", "ssh", "-u", "sshd", "-u", "ssh.service"},
		{"_COMM=sshd"},
	} {
		full := append(append([]string{}, args...),
			"--since", "30 days ago", "-o", "short-iso", "-q", "--no-pager")
		if o, err := exec.Command("journalctl", full...).Output(); err == nil {
			out = append(out, strings.Split(string(o), "\n")...)
		}
	}
	return out
}

// SSHLoginRecords parses sshd auth.log entries and returns per-IP aggregates,
// sorted by failed attempts desc. limit<=0 means no cap.
func SSHLoginRecords(limit int) ([]LoginRecord, error) {
	type agg struct {
		failed, accepted int
		users            map[string]bool
		last             time.Time
	}
	m := map[string]*agg{}
	now := time.Now()

	// 收集 auth.log 文件 + journald 两个来源的行，按 sshd[pid]: 消息去重
	// （装了 rsyslog 的系统同一事件会同时出现在两边）
	seen := map[string]bool{}
	var lines []string
	addLines := func(ls []string) {
		for _, line := range ls {
			// 新版 OpenSSH 用 sshd-session[pid]，旧版用 sshd[pid]
			i := strings.Index(line, "sshd[")
			if j := strings.Index(line, "sshd-session["); j >= 0 && (i < 0 || j < i) {
				i = j
			}
			if i >= 0 {
				key := line[i:]
				if seen[key] {
					continue
				}
				seen[key] = true
			}
			lines = append(lines, line)
		}
	}
	for _, path := range authLogPaths() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue // e.g. permission denied for non-root/non-adm users
		}
		addLines(strings.Split(string(data), "\n"))
	}
	addLines(journalSSHDLines())

	for _, line := range lines {
		var user, ip string
		failed := false
		switch mm := sshFailedRe.FindStringSubmatch(line); {
		case mm != nil:
			user, ip, failed = mm[1], mm[2], true
		default:
			if mm := sshInvalidRe.FindStringSubmatch(line); mm != nil {
				user, ip, failed = mm[1], mm[2], true
			} else if mm := sshAcceptRe.FindStringSubmatch(line); mm != nil {
				user, ip = mm[1], mm[2]
			} else {
				continue
			}
		}
		tm := now
		if tm2 := sshTimeRe.FindStringSubmatch(line); tm2 != nil {
			layout := "Jan 2 15:04:05 2006"
			if t, err := time.ParseInLocation(layout, tm2[1]+" "+strconv.Itoa(now.Year()), time.Local); err == nil {
				tm = t
				if tm.After(now) { // log line from last year (Dec→Jan rollover)
					tm = tm.AddDate(-1, 0, 0)
				}
			}
		} else if tm3 := sshISOTimeRe.FindStringSubmatch(line); tm3 != nil {
			// journald short-iso: 2026-11-15T18:35:54+0800
			if t, err := time.Parse("2006-01-02T15:04:05-0700", tm3[1]); err == nil {
				tm = t
			}
		}
		a := m[ip]
		if a == nil {
			a = &agg{users: map[string]bool{}}
			m[ip] = a
		}
		if failed {
			a.failed++
		} else {
			a.accepted++
		}
		a.users[user] = true
		if tm.After(a.last) {
			a.last = tm
		}
	}

	type item struct {
		rec  LoginRecord
		last time.Time
	}
	items := make([]item, 0, len(m))
	for ip, a := range m {
		users := make([]string, 0, len(a.users))
		for u := range a.users {
			users = append(users, u)
		}
		sort.Strings(users)
		if len(users) > 5 {
			users = append(users[:5], "…")
		}
		items = append(items, item{
			rec: LoginRecord{
				IP: ip, Failed: a.failed, Accepted: a.accepted,
				Users: users, LastSeen: a.last.Format("01-02 15:04:05"),
			},
			last: a.last,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].rec.Failed != items[j].rec.Failed {
			return items[i].rec.Failed > items[j].rec.Failed
		}
		return items[i].last.After(items[j].last)
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}

	recs := make([]LoginRecord, len(items))
	for i, it := range items {
		recs[i] = it.rec
	}
	fillLocations(recs)
	return recs, nil
}

// ---------- IP geolocation (api.roun.cn, in-memory cache) ----------

var geoCache sync.Map // ip -> location string

type geoResp struct {
	Code int `json:"code"`
	Data struct {
		Location struct {
			Country  string `json:"country"`
			Province string `json:"province"`
			City     string `json:"city"`
		} `json:"location"`
	} `json:"data"`
}

// fillLocations sets rec.Location for each record (private IPs -> "内网").
// Lookups run concurrently (8 workers) since the API is single-IP per call.
func fillLocations(recs []LoginRecord) {
	var todo []string
	for _, r := range recs {
		if util.IsPrivateIP(r.IP) {
			continue
		}
		if _, ok := geoCache.Load(r.IP); !ok {
			todo = append(todo, r.IP)
		}
	}
	const workers = 8
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, ip := range todo {
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			lookupGeo(ip)
		}(ip)
	}
	wg.Wait()
	for i := range recs {
		if util.IsPrivateIP(recs[i].IP) {
			recs[i].Location = "内网"
		} else if v, ok := geoCache.Load(recs[i].IP); ok {
			recs[i].Location = v.(string)
		} else {
			recs[i].Location = "未知"
		}
	}
}

// IPLocation returns a display location for an IP: "内网IP" for private/empty,
// GeoIP "国家-省-市" style via cache (async warm on miss), "未知" fallback.
func IPLocation(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return "-"
	}
	if util.IsPrivateIP(ip) {
		return "内网IP"
	}
	if v, ok := geoCache.Load(ip); ok {
		return v.(string)
	}
	go lookupGeo(ip) // warm cache for next time
	return "未知"
}

func lookupGeo(ip string) {
	u := "https://api.roun.cn/api/ip/location?ip=" + url.QueryEscape(ip)
	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Get(u)
	if err != nil {
		geoCache.Store(ip, "未知")
		return
	}
	defer resp.Body.Close()
	var g geoResp
	if json.NewDecoder(resp.Body).Decode(&g) != nil || g.Code != 0 {
		geoCache.Store(ip, "未知")
		return
	}
	loc := strings.TrimSpace(strings.Join([]string{
		g.Data.Location.Country, g.Data.Location.Province, g.Data.Location.City,
	}, " "))
	if loc == "" {
		loc = "未知"
	}
	geoCache.Store(ip, loc)
}
