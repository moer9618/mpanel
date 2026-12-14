package api

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"panel/internal/proj"
	"panel/internal/util"
)

func (s *Server) handleGeoIPStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, proj.GeoIPStatus())
}

func (s *Server) handleGeoIPDownload(w http.ResponseWriter, r *http.Request) {
	if err := proj.GeoIPDownload(r.Context()); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, proj.GeoIPStatus())
}

// wafGlobals 从 settings 读取全局 WAF 策略（键前缀 wafg.*）

func (s *Server) wafGlobals() proj.WAFGlobals {
	g := proj.WAFGlobals{Enabled: true}
	get := func(k string) string {
		v, err := s.store.GetSetting("wafg." + k)
		if err != nil {
			return ""
		}
		return v
	}
	if v := get("enabled"); v != "" {
		g.Enabled = v == "1" || v == "true"
	}
	g.Action = get("action")
	if v, err := strconv.Atoi(get("ban_time")); err == nil {
		g.BanTime = v
	}
	// 封禁触发阈值：同一 IP 每分钟请求次数（不含静态资源）；兼容旧版 maxretry/findtime 配置
	if v := get("ban_per_min"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			g.BanPerMin = n
		}
	} else if v := get("maxretry"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			ft := 60
			if f, err := strconv.Atoi(get("findtime")); err == nil && f > 0 {
				ft = f
			}
			g.BanPerMin = n * 60 / ft
			if g.BanPerMin < 1 {
				g.BanPerMin = 1
			}
		}
	}
	return g
}

// handleWAFGlobalGet 返回全局 WAF 策略

func (s *Server) handleWAFGlobalGet(w http.ResponseWriter, r *http.Request) {
	g := s.wafGlobals()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"enabled": g.Enabled, "action": g.Action,
		"ban_time": g.BanTime, "ban_per_min": g.BanPerMin,
	})
}

// handleWAFGlobalPut 保存全局 WAF 策略；变更后后台重启所有 html 站点使配置生效

func (s *Server) handleWAFGlobalPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled   *bool  `json:"enabled"`
		Action    string `json:"action"`
		BanTime   int    `json:"ban_time"`
		BanPerMin int    `json:"ban_per_min"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	set := func(k, v string) { _ = s.store.SetSetting("wafg."+k, v) }
	if req.Enabled != nil {
		if *req.Enabled {
			set("enabled", "1")
		} else {
			set("enabled", "0")
		}
	}
	if req.Action == "deny" || req.Action == "503" || req.Action == "444" || req.Action == "" {
		set("action", req.Action)
	} else {
		writeErr(w, http.StatusBadRequest, "非法拦截动作")
		return
	}
	if req.BanPerMin < 0 || req.BanTime < -1 {
		writeErr(w, http.StatusBadRequest, "参数不能为负数")
		return
	}
	set("ban_time", strconv.Itoa(req.BanTime))
	set("ban_per_min", strconv.Itoa(req.BanPerMin))
	// 后台使全局策略生效：重启 html 站点、重写 proxy server 块、重建所有 fail2ban jail
	go func() {
		s.proj.SyncWAFJails()
		for _, p := range s.proj.List() {
			id, _ := p["id"].(string)
			t, _ := p["type"].(string)
			if t == "html" {
				_ = s.proj.Action(id, "restart")
				time.Sleep(500 * time.Millisecond)
			} else if t == "proxy" {
				// 反代项目重写 server 块使全局策略生效（writeProxyConf 自带校验+reload）
				if dom, _ := p["proxy_domain"].(string); dom != "" {
					port, _ := p["port"].(int)
					fs, _ := p["force_ssl"].(bool)
					_ = s.writeProxyConf(id, dom, port, "", "", fs)
					time.Sleep(300 * time.Millisecond)
				}
			}
		}
	}()
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleWAFIPInfo 通过本地 GeoIP 数据库查询 IP 归属地（国家级）

func (s *Server) handleWAFIPInfo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IPs []string `json:"ips"`
	}
	if err := readJSON(r, &req); err != nil || len(req.IPs) == 0 {
		writeErr(w, http.StatusBadRequest, "invalid request")
		return
	}
	if len(req.IPs) > 200 {
		req.IPs = req.IPs[:200]
	}
	info := map[string]string{}
	geo := map[string]map[string]interface{}{}
	for _, ip := range req.IPs {
		if util.IsPrivateIP(ip) {
			info[ip] = "内网/本机"
			continue
		}
		cc := geoIPCountry(ip)
		if cc == "" {
			continue
		}
		info[ip] = geoIPCountryName(cc)
		g := map[string]interface{}{"cc": cc, "name": info[ip]}
		if lat, lon, ok := countryLatLon(cc); ok {
			g["lat"], g["lon"] = lat, lon
		}
		geo[ip] = g
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"info": info, "geo": geo})
}

// serverGeoCache 服务器位置缓存（公网 IP 探测 + GeoIP 解析）
var serverGeoCache struct {
	sync.Once
	data map[string]interface{}
}

// publicIP 通过常见 IP 回显服务探测服务器公网 IP（短超时，依次尝试）

func publicIP() string {
	for _, u := range []string{"https://api.ipify.org", "https://ifconfig.me/ip", "https://ipinfo.io/ip"} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err == nil {
			if resp, err := http.DefaultClient.Do(req); err == nil {
				b := make([]byte, 64)
				n, _ := resp.Body.Read(b)
				resp.Body.Close()
				ip := strings.TrimSpace(string(b[:n]))
				cancel()
				if net.ParseIP(ip) != nil && !util.IsPrivateIP(ip) {
					return ip
				}
				continue
			}
		}
		cancel()
	}
	return ""
}

// handleServerGeo 返回服务器大致地理位置（供攻击来源图标注绿色汇聚点）

func (s *Server) handleServerGeo(w http.ResponseWriter, r *http.Request) {
	serverGeoCache.Do(func() {
		out := map[string]interface{}{"ok": false}
		if ip := publicIP(); ip != "" {
			if cc := geoIPCountry(ip); cc != "" {
				out["ok"] = true
				out["cc"] = cc
				out["name"] = geoIPCountryName(cc)
				if lat, lon, ok2 := countryLatLon(cc); ok2 {
					out["lat"], out["lon"] = lat, lon
				}
			}
		}
		serverGeoCache.data = out
	})
	writeJSON(w, http.StatusOK, serverGeoCache.data)
}

// geoipRanges 懒加载的 IP 段→国家码表（按起始 IP 排序，二分查找）
var (
	geoipOnce   sync.Once
	geoipRanges []geoipRange
)

type geoipRange struct {
	start, end uint32
	cc         string
}

func loadGeoIPRanges() {
	geoipOnce.Do(func() {
		f, err := os.Open("/www/geoip/geoip-country.conf")
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			// 格式: startIP-endIP CC;
			parts := strings.Fields(line)
			if len(parts) < 2 {
				continue
			}
			se := strings.SplitN(parts[0], "-", 2)
			if len(se) != 2 {
				continue
			}
			s, e1 := ipv4ToUint32(se[0]), ipv4ToUint32(se[1])
			if s == 0 && e1 == 0 {
				continue
			}
			cc := strings.TrimSuffix(parts[1], ";")
			geoipRanges = append(geoipRanges, geoipRange{s, e1, cc})
		}
		sort.Slice(geoipRanges, func(i, j int) bool { return geoipRanges[i].start < geoipRanges[j].start })
	})
}

func ipv4ToUint32(ip string) uint32 {
	var a, b, c, d int
	if n, _ := fmt.Sscanf(ip, "%d.%d.%d.%d", &a, &b, &c, &d); n == 4 {
		return uint32(a)<<24 | uint32(b)<<16 | uint32(c)<<8 | uint32(d)
	}
	return 0
}

// geoIPCountry 查询 IP 所属国家码（IPv4）

func geoIPCountry(ip string) string {
	loadGeoIPRanges()
	if len(geoipRanges) == 0 {
		return ""
	}
	v := ipv4ToUint32(ip)
	if v == 0 {
		return ""
	}
	// 二分查找最后一个 start <= v 的段
	lo, hi := 0, len(geoipRanges)-1
	ans := -1
	for lo <= hi {
		mid := (lo + hi) / 2
		if geoipRanges[mid].start <= v {
			ans = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if ans >= 0 && v <= geoipRanges[ans].end {
		return geoipRanges[ans].cc
	}
	return ""
}

// geoIPCountryName 常用国家码→中文名

func geoIPCountryName(cc string) string {
	names := map[string]string{
		"CN": "中国", "US": "美国", "JP": "日本", "KR": "韩国", "GB": "英国", "DE": "德国",
		"FR": "法国", "RU": "俄罗斯", "IN": "印度", "SG": "新加坡", "HK": "中国香港",
		"TW": "中国台湾", "MO": "中国澳门", "CA": "加拿大", "AU": "澳大利亚", "NL": "荷兰",
		"IT": "意大利", "ES": "西班牙", "CH": "瑞士", "SE": "瑞典", "NO": "挪威",
		"TR": "土耳其", "AE": "阿联酋", "TH": "泰国", "VN": "越南", "MY": "马来西亚",
		"ID": "印度尼西亚", "PH": "菲律宾", "BR": "巴西", "MX": "墨西哥", "UA": "乌克兰",
	}
	if n, ok := names[cc]; ok {
		return n
	}
	return cc
}

// countryGeo 常用国家码→[纬度,经度]（国家中心/首都近似，用于攻击来源分布展示）
var countryGeo = map[string][2]float64{
	"US": {39.8, -98.6}, "CN": {35.9, 104.2}, "JP": {36.2, 138.3}, "KR": {36.5, 127.9},
	"GB": {54.0, -2.0}, "DE": {51.2, 10.4}, "FR": {46.6, 2.3}, "RU": {61.5, 105.3},
	"IN": {21.0, 78.0}, "SG": {1.35, 103.8}, "HK": {22.3, 114.2}, "TW": {23.7, 121.0},
	"MO": {22.2, 113.5}, "CA": {56.1, -106.3}, "AU": {-25.3, 133.8}, "NL": {52.1, 5.3},
	"IT": {41.9, 12.6}, "ES": {40.5, -3.7}, "PT": {39.6, -8.0}, "CH": {46.8, 8.2},
	"SE": {60.1, 18.6}, "NO": {60.5, 8.8}, "DK": {56.3, 9.5}, "FI": {61.9, 25.7},
	"PL": {52.0, 19.4}, "CZ": {49.8, 15.5}, "AT": {47.6, 14.1}, "BE": {50.6, 4.7},
	"IE": {53.4, -8.2}, "GR": {39.1, 21.8}, "TR": {39.0, 35.2}, "IL": {31.0, 34.8},
	"AE": {23.4, 53.8}, "SA": {23.9, 45.1}, "QA": {25.3, 51.2}, "TH": {15.9, 101.0},
	"VN": {14.1, 108.3}, "MY": {4.2, 101.9}, "ID": {-2.5, 118.0}, "PH": {12.9, 121.8},
	"PK": {30.4, 69.3}, "BD": {23.7, 90.4}, "LK": {7.9, 80.8}, "NZ": {-40.9, 174.9},
	"MX": {23.6, -102.6}, "BR": {-14.2, -51.9}, "AR": {-38.4, -63.6}, "CL": {-35.7, -71.5},
	"CO": {4.6, -74.1}, "ZA": {-30.6, 22.9}, "EG": {26.8, 30.8}, "NG": {9.1, 8.7},
	"KE": {-1.3, 36.8}, "UA": {49.0, 31.2}, "RO": {45.9, 25.0}, "HU": {47.2, 19.5},
	"BG": {42.7, 25.5}, "HR": {45.1, 15.2}, "SK": {48.7, 19.7}, "SI": {46.2, 14.9},
	"EE": {58.6, 25.0}, "LV": {56.9, 24.6}, "LT": {55.2, 23.9}, "IS": {64.9, -19.0},
	"LU": {49.8, 6.1}, "MT": {35.9, 14.4}, "IR": {32.4, 53.7}, "IQ": {33.2, 43.7},
	"AF": {33.9, 67.7}, "MM": {21.9, 96.0}, "KZ": {48.0, 66.9}, "UZ": {41.4, 64.6},
	"JO": {30.6, 36.2}, "LB": {33.9, 35.9}, "DZ": {28.0, 1.7}, "MA": {31.8, -7.1},
	"TN": {33.9, 9.5}, "LY": {27.0, 17.0}, "SD": {15.5, 32.5}, "ET": {9.1, 40.5},
	"GH": {7.9, -1.0}, "CI": {7.5, -5.5}, "CM": {7.4, 12.7}, "AO": {-11.2, 17.9},
	"MZ": {-18.7, 35.5}, "ZW": {-19.0, 29.2}, "ZM": {-13.1, 27.8}, "BW": {-22.3, 24.7},
	"NA": {-22.6, 17.1}, "MU": {-20.3, 57.6}, "SC": {-4.7, 55.5}, "EC": {-1.8, -78.2},
	"PE": {-9.2, -75.0}, "VE": {6.4, -66.6}, "UY": {-32.5, -55.8}, "PY": {-23.4, -58.4},
	"BO": {-16.5, -64.7}, "PA": {8.5, -80.8}, "CR": {9.7, -83.8}, "NI": {12.9, -85.2},
	"HN": {15.2, -86.2}, "SV": {13.8, -88.9}, "GT": {15.8, -90.2}, "BZ": {17.2, -88.5},
	"GY": {4.9, -58.9}, "SR": {3.9, -56.0}, "CU": {21.5, -79.0}, "DO": {18.7, -70.2},
	"HT": {-18.9, -72.3}, "JM": {18.1, -77.3}, "FJ": {-18.1, 178.4}, "PG": {-6.3, 143.9},
	"SB": {-9.4, 159.9}, "VU": {-17.7, 168.3}, "WS": {-13.8, -172.1}, "TO": {-21.2, -175.2},
	"MH": {7.1, 171.4}, "PW": {7.5, 134.6}, "KI": {-3.4, 168.7}, "NR": {-0.5, 166.9},
	"TV": {8.6, 179.1}, "NF": {-29.0, 167.9}, "AS": {-14.3, -170.7}, "GU": {13.4, 144.8},
	"MP": {15.2, 145.7}, "VI": {18.3, -64.9}, "PR": {18.2, -66.5},
}

func countryLatLon(cc string) (float64, float64, bool) {
	g, ok := countryGeo[cc]
	if !ok {
		return 0, 0, false
	}
	return g[0], g[1], true
}

// ===== 面板 systemd 守护 =====
