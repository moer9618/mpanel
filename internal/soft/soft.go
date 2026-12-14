// Package soft implements the software store: detects the system package
// manager (apt/dnf/yum/apk) and installs/uninstalls catalog software
// asynchronously with captured output.
package soft

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"panel/internal/util"
)

// validVersionRe 允许 Debian/dnf 包版本的常见字符（数字、字母、. + - _ ~ :）。
// 用于阻断拼进 `sh -c` 命令串的版本号参数注入。
var validVersionRe = regexp.MustCompile(`^[A-Za-z0-9._+~:-]+$`)

// seriesRe 限定 MariaDB 仓库系列号（如 11.4）：版本要写入仓库 URL 与
// sources.list 文件名，因此比 validVersionRe 更严格。
var seriesRe = regexp.MustCompile(`^[0-9]+$|^[0-9]+\.[0-9]+$`)

// Software is one catalog entry. Pkg maps package-manager keys to package
// names; Bins are binaries probed for install status.
type Software struct {
	ID   string            `json:"id"`
	Name string            `json:"name"`
	Desc string            `json:"desc"`
	Icon string            `json:"icon"`
	Pkg  map[string]string `json:"-"`
	Bins []string          `json:"-"`
}

var Catalog = []Software{
	// ===== Web 服务器 / 运行时 =====
	{ID: "nginx", Name: "Nginx", Desc: "高性能 HTTP 服务器与反向代理", Icon: "sw-nginx",
		Bins: []string{"nginx"},
		Pkg:  map[string]string{"apt": "nginx", "dnf": "nginx", "yum": "nginx", "apk": "nginx"}},
	{ID: "apache", Name: "Apache", Desc: "经典 HTTP 服务器（httpd）", Icon: "sw-apache",
		Bins: []string{"httpd", "apache2", "apachectl"},
		Pkg:  map[string]string{"apt": "apache2", "dnf": "httpd", "yum": "httpd", "apk": "apache2"}},
	{ID: "caddy", Name: "Caddy", Desc: "自动 HTTPS 的现代 Web 服务器", Icon: "sw-caddy",
		Bins: []string{"caddy"},
		Pkg:  map[string]string{"apt": "caddy", "dnf": "caddy", "yum": "caddy", "apk": "caddy"}},
	{ID: "haproxy", Name: "HAProxy", Desc: "高性能负载均衡与代理", Icon: "sw-haproxy",
		Bins: []string{"haproxy"},
		Pkg:  map[string]string{"apt": "haproxy", "dnf": "haproxy", "yum": "haproxy", "apk": "haproxy"}},
	{ID: "php", Name: "PHP", Desc: "PHP 运行时与 FPM", Icon: "sw-php",
		Bins: []string{"php", "php-fpm"},
		Pkg:  map[string]string{"apt": "php-fpm php-cli", "dnf": "php-fpm", "yum": "php-fpm", "apk": "php php-fpm"}},
	{ID: "python3", Name: "Python 3", Desc: "Python 运行时与 pip", Icon: "sw-python3",
		Bins: []string{"python3", "pip3"},
		Pkg:  map[string]string{"apt": "python3 python3-pip", "dnf": "python3 python3-pip", "yum": "python3 python3-pip", "apk": "python3 py3-pip"}},
	{ID: "nodejs", Name: "Node.js", Desc: "JavaScript 运行时环境", Icon: "sw-nodejs",
		Bins: []string{"node", "nodejs"},
		Pkg:  map[string]string{"apt": "nodejs npm", "dnf": "nodejs npm", "yum": "nodejs npm", "apk": "nodejs npm"}},
	{ID: "golang", Name: "Go", Desc: "Go 编程语言工具链", Icon: "sw-golang",
		Bins: []string{"go"},
		Pkg:  map[string]string{"apt": "golang-go", "dnf": "golang", "yum": "golang", "apk": "go"}},
	{ID: "rust", Name: "Rust", Desc: "Rust 工具链（rustc + cargo）", Icon: "sw-rust",
		Bins: []string{"rustc", "cargo"},
		Pkg:  map[string]string{"apt": "rustc cargo", "dnf": "rust cargo", "yum": "rust cargo", "apk": "rust cargo"}},
	{ID: "openjdk", Name: "OpenJDK", Desc: "Java 开发运行环境（JDK 17）", Icon: "sw-openjdk",
		Bins: []string{"java", "javac"},
		Pkg:  map[string]string{"apt": "openjdk-17-jdk-headless", "dnf": "java-17-openjdk-devel", "yum": "java-17-openjdk-devel", "apk": "openjdk17"}},
	{ID: "maven", Name: "Maven", Desc: "Java 项目构建工具", Icon: "sw-maven",
		Bins: []string{"mvn"},
		Pkg:  map[string]string{"apt": "maven", "dnf": "maven", "yum": "maven", "apk": "maven"}},
	{ID: "gradle", Name: "Gradle", Desc: "Java/Kotlin 构建工具", Icon: "sw-gradle",
		Bins: []string{"gradle"},
		Pkg:  map[string]string{"apt": "gradle", "dnf": "gradle", "yum": "gradle", "apk": "gradle"}},
	{ID: "composer", Name: "Composer", Desc: "PHP 依赖管理工具", Icon: "sw-composer",
		Bins: []string{"composer"},
		Pkg:  map[string]string{"apt": "composer", "dnf": "composer", "yum": "composer", "apk": "composer"}},
	{ID: "ruby", Name: "Ruby", Desc: "Ruby 运行时与 gem", Icon: "sw-ruby",
		Bins: []string{"ruby", "gem"},
		Pkg:  map[string]string{"apt": "ruby ruby-dev", "dnf": "ruby", "yum": "ruby", "apk": "ruby"}},
	{ID: "tomcat", Name: "Tomcat", Desc: "Java Web 应用服务器", Icon: "sw-tomcat",
		Bins: []string{"tomcat9", "tomcat"},
		Pkg:  map[string]string{"apt": "tomcat9", "dnf": "tomcat", "yum": "tomcat", "apk": "tomcat9"}},
	{ID: "supervisor", Name: "Supervisor", Desc: "进程管理与守护工具", Icon: "sw-supervisor",
		Bins: []string{"supervisord", "supervisorctl"},
		Pkg:  map[string]string{"apt": "supervisor", "dnf": "supervisor", "yum": "supervisor", "apk": "supervisor"}},
	// ===== 数据库 =====
	{ID: "mysql", Name: "MySQL", Desc: "关系型数据库服务器（Debian 系安装 MariaDB）", Icon: "sw-mysql",
		Bins: []string{"mysql", "mariadb"},
		Pkg:  map[string]string{"apt": "mysql-community-server", "dnf": "mysql-server", "yum": "mysql-server", "apk": "mysql"}},
	{ID: "mariadb", Name: "MariaDB", Desc: "MySQL 兼容的关系型数据库", Icon: "sw-mariadb",
		Bins: []string{"mariadb", "mysql"},
		Pkg:  map[string]string{"apt": "mariadb-server", "dnf": "mariadb-server", "yum": "mariadb-server", "apk": "mariadb"}},
	{ID: "postgresql", Name: "PostgreSQL", Desc: "功能强大的开源关系型数据库", Icon: "sw-postgresql",
		Bins: []string{"postgres", "psql"},
		Pkg:  map[string]string{"apt": "postgresql", "dnf": "postgresql-server", "yum": "postgresql-server", "apk": "postgresql"}},
	{ID: "mongodb", Name: "MongoDB", Desc: "文档型 NoSQL 数据库", Icon: "sw-mongodb",
		Bins: []string{"mongod", "mongosh", "mongo"},
		Pkg:  map[string]string{"apt": "mongodb", "dnf": "mongodb", "yum": "mongodb", "apk": "mongodb"}},
	{ID: "redis", Name: "Redis", Desc: "内存键值数据库", Icon: "sw-redis",
		Bins: []string{"redis-server", "redis-cli"},
		Pkg:  map[string]string{"apt": "redis-server", "dnf": "redis", "yum": "redis", "apk": "redis"}},
	{ID: "memcached", Name: "Memcached", Desc: "分布式内存缓存", Icon: "sw-memcached",
		Bins: []string{"memcached"},
		Pkg:  map[string]string{"apt": "memcached", "dnf": "memcached", "yum": "memcached", "apk": "memcached"}},
	{ID: "rabbitmq", Name: "RabbitMQ", Desc: "消息队列中间件（Erlang）", Icon: "sw-rabbitmq",
		Bins: []string{"rabbitmq-server", "rabbitmqctl"},
		Pkg:  map[string]string{"apt": "rabbitmq-server", "dnf": "rabbitmq-server", "yum": "rabbitmq", "apk": "rabbitmq"}},
	{ID: "influxdb", Name: "InfluxDB", Desc: "时序数据库", Icon: "sw-influxdb",
		Bins: []string{"influxd"},
		Pkg:  map[string]string{"apt": "influxdb", "dnf": "influxdb", "yum": "influxdb", "apk": "influxdb"}},
	{ID: "etcd", Name: "etcd", Desc: "分布式键值存储", Icon: "sw-etcd",
		Bins: []string{"etcd"},
		Pkg:  map[string]string{"apt": "etcd", "dnf": "etcd", "yum": "etcd", "apk": "etcd"}},
	{ID: "pgbouncer", Name: "PgBouncer", Desc: "PostgreSQL 连接池", Icon: "sw-pgbouncer",
		Bins: []string{"pgbouncer"},
		Pkg:  map[string]string{"apt": "pgbouncer", "dnf": "pgbouncer", "yum": "pgbouncer", "apk": "pgbouncer"}},
	{ID: "zookeeper", Name: "ZooKeeper", Desc: "分布式协调服务", Icon: "sw-zookeeper",
		Bins: []string{"zookeeper", "zkServer.sh"},
		Pkg:  map[string]string{"apt": "zookeeper", "dnf": "zookeeper", "yum": "zookeeper", "apk": "zookeeper"}},
	{ID: "mosquitto", Name: "Mosquitto", Desc: "MQTT 消息代理（IoT）", Icon: "sw-mosquitto",
		Bins: []string{"mosquitto", "mosquitto_pub"},
		Pkg:  map[string]string{"apt": "mosquitto mosquitto-clients", "dnf": "mosquitto", "yum": "mosquitto", "apk": "mosquitto"}},
	// ===== 容器 / 虚拟化 =====
	{ID: "docker", Name: "Docker", Desc: "容器平台", Icon: "sw-docker",
		Bins: []string{"docker"},
		Pkg:  map[string]string{"apt": "docker.io", "dnf": "docker", "yum": "docker", "apk": "docker"}},
	{ID: "docker-compose", Name: "Docker Compose", Desc: "多容器编排工具", Icon: "sw-docker-compose",
		Bins: []string{"docker-compose"},
		Pkg:  map[string]string{"apt": "docker-compose-v2", "dnf": "docker-compose", "yum": "docker-compose", "apk": "docker-cli-compose"}},
	{ID: "podman", Name: "Podman", Desc: "无守护进程的容器引擎", Icon: "sw-podman",
		Bins: []string{"podman"},
		Pkg:  map[string]string{"apt": "podman", "dnf": "podman", "yum": "podman", "apk": "podman"}},
	{ID: "nerdctl", Name: "nerdctl", Desc: "Docker 兼容的 containerd CLI", Icon: "sw-nerdctl",
		Bins: []string{"nerdctl"},
		Pkg:  map[string]string{"apt": "nerdctl", "dnf": "nerdctl", "yum": "nerdctl", "apk": "nerdctl"}},
	// ===== 开发工具 =====
	{ID: "git", Name: "Git", Desc: "分布式版本控制系统", Icon: "sw-git",
		Bins: []string{"git"},
		Pkg:  map[string]string{"apt": "git", "dnf": "git", "yum": "git", "apk": "git"}},
	{ID: "gcc", Name: "GCC", Desc: "C/C++ 编译器", Icon: "sw-gcc",
		Bins: []string{"gcc", "g++", "cc"},
		Pkg:  map[string]string{"apt": "gcc g++", "dnf": "gcc gcc-c++", "yum": "gcc gcc-c++", "apk": "gcc g++"}},
	{ID: "vim", Name: "Vim", Desc: "终端文本编辑器", Icon: "sw-vim",
		Bins: []string{"vim"},
		Pkg:  map[string]string{"apt": "vim", "dnf": "vim", "yum": "vim", "apk": "vim"}},
	{ID: "zsh", Name: "Zsh", Desc: "增强型 Unix Shell", Icon: "sw-zsh",
		Bins: []string{"zsh"},
		Pkg:  map[string]string{"apt": "zsh", "dnf": "zsh", "yum": "zsh", "apk": "zsh"}},
	{ID: "fish", Name: "Fish", Desc: "用户友好的 Shell", Icon: "sw-fish",
		Bins: []string{"fish"},
		Pkg:  map[string]string{"apt": "fish", "dnf": "fish", "yum": "fish", "apk": "fish"}},
	{ID: "tmux", Name: "tmux", Desc: "终端复用器（会话管理）", Icon: "sw-tmux",
		Bins: []string{"tmux"},
		Pkg:  map[string]string{"apt": "tmux", "dnf": "tmux", "yum": "tmux", "apk": "tmux"}},
	{ID: "screen", Name: "GNU Screen", Desc: "终端会话保持工具", Icon: "sw-screen",
		Bins: []string{"screen"},
		Pkg:  map[string]string{"apt": "screen", "dnf": "screen", "yum": "screen", "apk": "screen"}},
	{ID: "htop", Name: "htop", Desc: "交互式进程查看器", Icon: "sw-htop",
		Bins: []string{"htop"},
		Pkg:  map[string]string{"apt": "htop", "dnf": "htop", "yum": "htop", "apk": "htop"}},
	{ID: "ncdu", Name: "ncdu", Desc: "磁盘占用分析工具", Icon: "sw-ncdu",
		Bins: []string{"ncdu"},
		Pkg:  map[string]string{"apt": "ncdu", "dnf": "ncdu", "yum": "ncdu", "apk": "ncdu"}},
	{ID: "jq", Name: "jq", Desc: "JSON 命令行处理器", Icon: "sw-jq",
		Bins: []string{"jq"},
		Pkg:  map[string]string{"apt": "jq", "dnf": "jq", "yum": "jq", "apk": "jq"}},
	{ID: "sqlite3", Name: "SQLite3", Desc: "轻量级嵌入式数据库 CLI", Icon: "sw-sqlite3",
		Bins: []string{"sqlite3"},
		Pkg:  map[string]string{"apt": "sqlite3", "dnf": "sqlite", "yum": "sqlite", "apk": "sqlite"}},
	{ID: "p7zip", Name: "p7zip", Desc: "7z 压缩解压工具", Icon: "sw-p7zip",
		Bins: []string{"7z", "7za", "7zr"},
		Pkg:  map[string]string{"apt": "p7zip-full", "dnf": "p7zip", "yum": "p7zip", "apk": "p7zip"}},
	{ID: "gnupg", Name: "GnuPG", Desc: "加密与签名工具", Icon: "sw-gnupg",
		Bins: []string{"gpg", "gpg2"},
		Pkg:  map[string]string{"apt": "gnupg", "dnf": "gnupg2", "yum": "gnupg2", "apk": "gnupg"}},
	{ID: "ffmpeg", Name: "FFmpeg", Desc: "音视频转码与处理", Icon: "sw-ffmpeg",
		Bins: []string{"ffmpeg", "ffprobe"},
		Pkg:  map[string]string{"apt": "ffmpeg", "dnf": "ffmpeg", "yum": "ffmpeg", "apk": "ffmpeg"}},
	{ID: "imagemagick", Name: "ImageMagick", Desc: "图像处理命令行工具", Icon: "sw-imagemagick",
		Bins: []string{"convert", "magick"},
		Pkg:  map[string]string{"apt": "imagemagick", "dnf": "ImageMagick", "yum": "ImageMagick", "apk": "imagemagick"}},
	{ID: "rsync", Name: "rsync", Desc: "高效文件同步与备份", Icon: "sw-rsync",
		Bins: []string{"rsync"},
		Pkg:  map[string]string{"apt": "rsync", "dnf": "rsync", "yum": "rsync", "apk": "rsync"}},
	{ID: "rclone", Name: "rclone", Desc: "多云存储同步客户端", Icon: "sw-rclone",
		Bins: []string{"rclone"},
		Pkg:  map[string]string{"apt": "rclone", "dnf": "rclone", "yum": "rclone", "apk": "rclone"}},
	{ID: "restic", Name: "restic", Desc: "加密去重备份工具", Icon: "sw-restic",
		Bins: []string{"restic"},
		Pkg:  map[string]string{"apt": "restic", "dnf": "restic", "yum": "restic", "apk": "restic"}},
	{ID: "syncthing", Name: "Syncthing", Desc: "去中心化文件同步", Icon: "sw-syncthing",
		Bins: []string{"syncthing"},
		Pkg:  map[string]string{"apt": "syncthing", "dnf": "syncthing", "yum": "syncthing", "apk": "syncthing"}},
	{ID: "aria2", Name: "aria2", Desc: "多线程下载工具", Icon: "sw-aria2",
		Bins: []string{"aria2c"},
		Pkg:  map[string]string{"apt": "aria2", "dnf": "aria2", "yum": "aria2", "apk": "aria2"}},
	{ID: "qbittorrent-nox", Name: "qBittorrent-nox", Desc: "无头 BT 下载服务", Icon: "sw-qbittorrent-nox",
		Bins: []string{"qbittorrent-nox"},
		Pkg:  map[string]string{"apt": "qbittorrent-nox", "dnf": "qbittorrent-nox", "yum": "qbittorrent-nox", "apk": "qbittorrent-nox"}},
	// ===== 监控 / 网络 =====
	{ID: "netdata", Name: "Netdata", Desc: "实时性能监控面板", Icon: "sw-netdata",
		Bins: []string{"netdata"},
		Pkg:  map[string]string{"apt": "netdata", "dnf": "netdata", "yum": "netdata", "apk": "netdata"}},
	{ID: "prometheus", Name: "Prometheus", Desc: "监控告警与时序数据库", Icon: "sw-prometheus",
		Bins: []string{"prometheus"},
		Pkg:  map[string]string{"apt": "prometheus", "dnf": "prometheus", "yum": "prometheus", "apk": "prometheus"}},
	{ID: "vnstat", Name: "vnStat", Desc: "网络流量统计", Icon: "sw-vnstat",
		Bins: []string{"vnstat"},
		Pkg:  map[string]string{"apt": "vnstat", "dnf": "vnstat", "yum": "vnstat", "apk": "vnstat"}},
	{ID: "iftop", Name: "iftop", Desc: "实时网络连接监控", Icon: "sw-iftop",
		Bins: []string{"iftop"},
		Pkg:  map[string]string{"apt": "iftop", "dnf": "iftop", "yum": "iftop", "apk": "iftop"}},
	{ID: "tcpdump", Name: "tcpdump", Desc: "网络数据包抓取分析", Icon: "sw-tcpdump",
		Bins: []string{"tcpdump"},
		Pkg:  map[string]string{"apt": "tcpdump", "dnf": "tcpdump", "yum": "tcpdump", "apk": "tcpdump"}},
	{ID: "nmap", Name: "Nmap", Desc: "网络扫描与端口探测", Icon: "sw-nmap",
		Bins: []string{"nmap"},
		Pkg:  map[string]string{"apt": "nmap", "dnf": "nmap", "yum": "nmap", "apk": "nmap"}},
	{ID: "mtr", Name: "MTR", Desc: "网络路由诊断工具", Icon: "sw-mtr",
		Bins: []string{"mtr"},
		Pkg:  map[string]string{"apt": "mtr-tiny", "dnf": "mtr", "yum": "mtr", "apk": "mtr"}},
	{ID: "iperf3", Name: "iperf3", Desc: "网络带宽测试工具", Icon: "sw-iperf3",
		Bins: []string{"iperf3"},
		Pkg:  map[string]string{"apt": "iperf3", "dnf": "iperf3", "yum": "iperf3", "apk": "iperf3"}},
	{ID: "dnsutils", Name: "DNS 工具", Desc: "dig/host/nslookup 域名查询", Icon: "sw-dnsutils",
		Bins: []string{"dig", "host"},
		Pkg:  map[string]string{"apt": "dnsutils", "dnf": "bind-utils", "yum": "bind-utils", "apk": "bind-tools"}},
	{ID: "sshpass", Name: "sshpass", Desc: "非交互式 SSH 密码登录", Icon: "sw-sshpass",
		Bins: []string{"sshpass"},
		Pkg:  map[string]string{"apt": "sshpass", "dnf": "sshpass", "yum": "sshpass", "apk": "sshpass"}},
	// ===== 安全 / 系统服务 =====
	{ID: "fail2ban", Name: "Fail2ban", Desc: "SSH 等服务暴力破解防护", Icon: "sw-fail2ban",
		Bins: []string{"fail2ban-client", "fail2ban-server"},
		Pkg:  map[string]string{"apt": "fail2ban", "dnf": "fail2ban", "yum": "fail2ban", "apk": "fail2ban"}},
	{ID: "ufw", Name: "UFW / Firewalld", Desc: "主机防火墙管理", Icon: "sw-ufw",
		Bins: []string{"ufw", "firewall-cmd"},
		Pkg:  map[string]string{"apt": "ufw", "dnf": "firewalld", "yum": "firewalld", "apk": "ufw"}},
	{ID: "openssh-server", Name: "OpenSSH Server", Desc: "SSH 远程登录服务", Icon: "sw-sshpass",
		Bins: []string{"sshd"},
		Pkg:  map[string]string{"apt": "openssh-server", "dnf": "openssh-server", "yum": "openssh-server", "apk": "openssh"}},
	{ID: "certbot", Name: "Certbot", Desc: "Let's Encrypt SSL 证书签发", Icon: "sw-certbot",
		Bins: []string{"certbot"},
		Pkg:  map[string]string{"apt": "certbot", "dnf": "certbot", "yum": "certbot", "apk": "certbot"}},
	{ID: "chrony", Name: "Chrony", Desc: "NTP 网络时间同步", Icon: "sw-chrony",
		Bins: []string{"chronyd", "chronyc"},
		Pkg:  map[string]string{"apt": "chrony", "dnf": "chrony", "yum": "chrony", "apk": "chrony"}},
	{ID: "wireguard", Name: "WireGuard", Desc: "现代 VPN 协议", Icon: "sw-wireguard",
		Bins: []string{"wg", "wg-quick"},
		Pkg:  map[string]string{"apt": "wireguard", "dnf": "wireguard-tools", "yum": "wireguard-tools", "apk": "wireguard-tools"}},
	{ID: "openvpn", Name: "OpenVPN", Desc: "经典 VPN 服务端", Icon: "sw-openvpn",
		Bins: []string{"openvpn"},
		Pkg:  map[string]string{"apt": "openvpn", "dnf": "openvpn", "yum": "openvpn", "apk": "openvpn"}},
	{ID: "strongswan", Name: "StrongSwan/IPsec", Desc: "IPsec VPN（Libreswan）", Icon: "sw-strongswan",
		Bins: []string{"ipsec", "pluto"},
		Pkg:  map[string]string{"apt": "strongswan", "dnf": "libreswan", "yum": "libreswan", "apk": "strongswan"}},
	{ID: "zerotier-one", Name: "ZeroTier", Desc: "虚拟局域网组网", Icon: "sw-zerotier-one",
		Bins: []string{"zerotier-one"},
		Pkg:  map[string]string{"apt": "zerotier-one", "dnf": "zerotier", "yum": "zerotier", "apk": "zerotier-one"}},
	{ID: "xray", Name: "Xray", Desc: "代理内核（VLESS/VMess 等）", Icon: "sw-xray",
		Bins: []string{"xray"},
		Pkg:  map[string]string{"apt": "xray", "dnf": "xray", "yum": "xray", "apk": "xray"}},
	{ID: "v2ray", Name: "V2Ray", Desc: "代理工具箱", Icon: "sw-v2ray",
		Bins: []string{"v2ray"},
		Pkg:  map[string]string{"apt": "v2ray", "dnf": "v2ray", "yum": "v2ray", "apk": "v2ray"}},
	{ID: "sing-box", Name: "sing-box", Desc: "通用代理平台", Icon: "sw-sing-box",
		Bins: []string{"sing-box"},
		Pkg:  map[string]string{"apt": "sing-box", "dnf": "sing-box", "yum": "sing-box", "apk": "sing-box"}},
	{ID: "shadowsocks", Name: "Shadowsocks-libev", Desc: "轻量加密代理", Icon: "sw-shadowsocks",
		Bins: []string{"ss-server", "ss-local", "ssserver"},
		Pkg:  map[string]string{"apt": "shadowsocks-libev", "dnf": "shadowsocks-libev", "yum": "shadowsocks-libev", "apk": "shadowsocks-libev"}},
	{ID: "cloudflared", Name: "cloudflared", Desc: "Cloudflare Tunnel 客户端", Icon: "sw-cloudflared",
		Bins: []string{"cloudflared"},
		Pkg:  map[string]string{"apt": "cloudflared", "dnf": "cloudflared", "yum": "cloudflared", "apk": "cloudflared"}},
	// ===== 文件 / 邮件 / 远程 =====
	{ID: "vsftpd", Name: "vsftpd", Desc: "FTP 文件服务器", Icon: "sw-vsftpd",
		Bins: []string{"vsftpd"},
		Pkg:  map[string]string{"apt": "vsftpd", "dnf": "vsftpd", "yum": "vsftpd", "apk": "vsftpd"}},
	{ID: "samba", Name: "Samba", Desc: "SMB/CIFS 文件与打印共享", Icon: "sw-samba",
		Bins: []string{"smbd", "nmbd"},
		Pkg:  map[string]string{"apt": "samba", "dnf": "samba", "yum": "samba", "apk": "samba"}},
	{ID: "postfix", Name: "Postfix", Desc: "邮件传输代理（MTA）", Icon: "sw-postfix",
		Bins: []string{"postfix", "sendmail"},
		Pkg:  map[string]string{"apt": "postfix", "dnf": "postfix", "yum": "postfix", "apk": "postfix"}},
	{ID: "dovecot", Name: "Dovecot", Desc: "IMAP/POP3 邮件服务器", Icon: "sw-dovecot",
		Bins: []string{"dovecot"},
		Pkg:  map[string]string{"apt": "dovecot-imapd dovecot-pop3d", "dnf": "dovecot", "yum": "dovecot", "apk": "dovecot"}},
	{ID: "xrdp", Name: "xrdp", Desc: "RDP 远程桌面服务", Icon: "sw-xrdp",
		Bins: []string{"xrdp"},
		Pkg:  map[string]string{"apt": "xrdp", "dnf": "xrdp", "yum": "xrdp", "apk": "xrdp"}},
	{ID: "tigervnc", Name: "TigerVNC", Desc: "VNC 远程桌面服务", Icon: "sw-tigervnc",
		Bins: []string{"vncserver", "Xvnc"},
		Pkg:  map[string]string{"apt": "tigervnc-standalone-server", "dnf": "tigervnc-server", "yum": "tigervnc-server", "apk": "tigervnc"}},
	{ID: "cockpit", Name: "Cockpit", Desc: "Web 系统管理控制台", Icon: "sw-cockpit",
		Bins: []string{"cockpit-bridge", "cockpit-ws"},
		Pkg:  map[string]string{"apt": "cockpit", "dnf": "cockpit", "yum": "cockpit", "apk": "cockpit"}},
}

// Task tracks one running/finished install or uninstall.
type Task struct {
	Status    string `json:"status"` // running | done | error
	Action    string `json:"action"`
	Output    string `json:"output"` // tail of combined output
	StartedAt int64  `json:"started_at"`
}

// sdkTypeByID maps store software to the SDK runtime type that provides an
// equivalent user-space install (project-scoped, not on system PATH).
var sdkTypeByID = map[string]string{
	"nginx":   "html",
	"python3": "python",
	"nodejs":  "node",
	"golang":  "go",
	"openjdk": "java",
}

// Manager holds package-manager state and running tasks.
type Manager struct {
	PM    string
	mu    sync.Mutex
	tasks map[string]*Task
	cache map[string]statusCache
	// sdkVers returns installed SDK versions for a runtime type ("node" →
	// ["v22.14.0", ...]). Injected by the API layer; nil = SDK unaware.
	sdkVers func(typ string) []string
}

// SetSDKVersions wires an SDK installed-version lookup (sdk.Manager.Installed)
// so the store can reflect project-scoped runtimes alongside system packages.
func (m *Manager) SetSDKVersions(fn func(typ string) []string) {
	m.sdkVers = fn
}

// SoftIDForSDKType returns the catalog ID of the store software backed by
// the given SDK runtime type (reverse of sdkTypeByID), "" if none.
func SoftIDForSDKType(typ string) string {
	for id, t := range sdkTypeByID {
		if t == typ {
			return id
		}
	}
	return ""
}

type statusCache struct {
	installed bool
	version   string
	sdkVer    string
	ts        time.Time
}

const statusTTL = 15 * time.Second
const maxOutput = 64 << 10 // keep last 64 KiB of task output

// New detects the package manager and returns a Manager.
func New() *Manager {
	return &Manager{
		PM:    detectPM(),
		tasks: map[string]*Task{},
		cache: map[string]statusCache{},
	}
}

func detectPM() string {
	for _, c := range []struct{ bin, name string }{
		{"apt-get", "apt"}, {"dnf", "dnf"}, {"yum", "yum"}, {"apk", "apk"},
	} {
		if _, err := exec.LookPath(c.bin); err == nil {
			return c.name
		}
	}
	return ""
}

func find(id string) *Software {
	for i := range Catalog {
		if Catalog[i].ID == id {
			return &Catalog[i]
		}
	}
	return nil
}

// List returns every catalog software with install status and task state.
func (m *Manager) List() []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(Catalog))
	for _, sw := range Catalog {
		installed, version, sdkVer := m.status(sw)
		m.mu.Lock()
		t := m.tasks[sw.ID]
		var ts interface{}
		if t != nil {
			ts = map[string]interface{}{
				"status": t.Status, "action": t.Action,
				"output": t.Output, "started_at": t.StartedAt,
			}
		}
		m.mu.Unlock()
		sdkType := sdkTypeByID[sw.ID]
		out = append(out, map[string]interface{}{
			"id": sw.ID, "name": sw.Name, "desc": sw.Desc, "icon": sw.Icon,
			"installed": installed, "version": version, "pm": m.PM,
			"sdk_version": sdkVer, "sdk_type": sdkType,
			"task": ts,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
	return out
}

// status reports whether the software is installed (binary probe), with a
// short cache to avoid spawning --version on every poll. Also reports the
// newest SDK-managed version when the software maps to a downloadable
// runtime type — SDK installs live outside system PATH so the binary probe
// alone would report "not installed" and invite a duplicate system install.
func (m *Manager) status(sw Software) (bool, string, string) {
	m.mu.Lock()
	if c, ok := m.cache[sw.ID]; ok && time.Since(c.ts) < statusTTL {
		m.mu.Unlock()
		return c.installed, c.version, c.sdkVer
	}
	m.mu.Unlock()

	installed := false
	for _, b := range sw.Bins {
		if _, err := exec.LookPath(b); err == nil {
			installed = true
			break
		}
	}
	version := ""
	if installed {
		for _, b := range sw.Bins {
			if v := probeVersion(b); v != "" {
				version = v
				break
			}
		}
	}
	sdkVer := ""
	if m.sdkVers != nil {
		if typ, ok := sdkTypeByID[sw.ID]; ok {
			if vs := m.sdkVers(typ); len(vs) > 0 {
				sdkVer = vs[0] // Installed() returns newest-first
			}
		}
	}
	m.mu.Lock()
	m.cache[sw.ID] = statusCache{installed, version, sdkVer, time.Now()}
	m.mu.Unlock()
	return installed, version, sdkVer
}

func probeVersion(bin string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").CombinedOutput()
	if err != nil {
		out, err = exec.CommandContext(ctx, bin, "-v").CombinedOutput()
		if err != nil {
			return ""
		}
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if len(line) > 60 {
		line = line[:60]
	}
	return line
}

// Action starts an async install or uninstall. Only one task per software
// at a time; repeated calls while running are rejected. version is an
// optional package version pin (apt "pkg=ver", apk "pkg=ver", dnf "pkg-ver").
func (m *Manager) Action(id, action, version string) error {
	sw := find(id)
	if sw == nil {
		return fmt.Errorf("unknown software %q", id)
	}
	if action != "install" && action != "uninstall" {
		return fmt.Errorf("unsupported action %q", action)
	}
	// version 会拼进 `sh -c` 的包名参数（apt: pkg=ver，dnf/yum: pkg-ver），
	// 只放行包版本合法字符，杜绝引号/分号/命令替换等 shell 元字符注入
	if version != "" && !validVersionRe.MatchString(version) {
		return fmt.Errorf("版本号格式不正确: %q", version)
	}
	if m.PM == "" {
		return fmt.Errorf("未检测到支持的包管理器（apt/dnf/yum/apk）")
	}
	pkg := sw.Pkg[m.PM]
	if pkg == "" {
		return fmt.Errorf("软件 %s 不支持包管理器 %s", sw.Name, m.PM)
	}

	m.mu.Lock()
	if t, ok := m.tasks[id]; ok && t.Status == "running" {
		m.mu.Unlock()
		return fmt.Errorf("%s 正在执行 %s，请等待完成", sw.Name, t.Action)
	}
	t := &Task{Status: "running", Action: action, StartedAt: time.Now().Unix()}
	m.tasks[id] = t
	m.mu.Unlock()

	go m.run(id, action, pkg, version, t)
	return nil
}

// Versions returns installable package versions for a software entry.
// Currently only apt (via apt-cache madison) and apk are supported;
// other package managers return nil so the UI hides the picker.
func (m *Manager) Versions(id string) []string {
	sw := find(id)
	if sw == nil || m.PM == "" {
		return nil
	}
	// MariaDB 多版本在官方仓库（按系列目录区分），Debian 源只有一个版本
	if id == "mariadb" && m.PM == "apt" {
		return []string{"11.8", "11.4", "10.11"}
	}
	pkg := sw.Pkg[m.PM]
	if pkg == "" || strings.Contains(pkg, " ") {
		return nil
	}
	switch m.PM {
	case "apt":
		return aptVersions(pkg)
	case "apk":
		return apkVersions(pkg)
	default:
		return dnfVersions(m.PM, pkg)
	}
}

// aptVersions parses `apt-cache madison pkg` → deduped version list,
// newest first (only amd64 Packages entries).
func aptVersions(pkg string) []string {
	out, err := exec.Command("apt-cache", "madison", pkg).Output()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var vers []string
	for _, ln := range strings.Split(string(out), "\n") {
		f := strings.Split(ln, "|")
		if len(f) < 3 || !strings.Contains(f[2], "Packages") {
			continue
		}
		v := strings.TrimSpace(f[1])
		if v != "" && !seen[v] {
			seen[v] = true
			vers = append(vers, v)
		}
	}
	return vers
}

// apkVersions lists available versions via `apk policy pkg` (v<ver> lines).
func apkVersions(pkg string) []string {
	out, err := exec.Command("apk", "policy", pkg).Output()
	if err != nil {
		return nil
	}
	var vers []string
	for _, ln := range strings.Split(string(out), "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "v") && len(ln) > 1 {
			vers = append(vers, ln[1:])
		}
	}
	return vers
}

// dnfVersions lists versions via `dnf list --available pkg`.
func dnfVersions(pm, pkg string) []string {
	out, err := exec.Command(pm, "list", "--available", pkg).Output()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var vers []string
	for _, ln := range strings.Split(string(out), "\n") {
		f := strings.Fields(ln)
		// "pkg.x86_64  1.2.3-4.el9  repo"
		if len(f) >= 2 && f[0] == pkg+"."+runtime.GOARCH ||
			len(f) >= 2 && strings.HasPrefix(f[0], pkg+".") {
			if !seen[f[1]] {
				seen[f[1]] = true
				vers = append(vers, f[1])
			}
		}
	}
	return vers
}

func (m *Manager) run(id, action, pkg, version string, t *Task) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	var cmd *exec.Cmd
	switch action {
	case "install":
		// Oracle MySQL 不在 Debian 官方源：先装 mysql-apt-config 配置
		// Oracle APT 源，再安装 mysql-community-server
		if id == "mysql" && m.PM == "apt" {
			cmd = exec.CommandContext(ctx, "sh", "-c",
				`set -e
cd /tmp
(wget -q https://dev.mysql.com/get/mysql-apt-config_0.8.36-1_all.deb -O mysql-apt-config.deb || \
 curl -fsSL https://dev.mysql.com/get/mysql-apt-config_0.8.36-1_all.deb -o mysql-apt-config.deb)
DEBIAN_FRONTEND=noninteractive apt-get install -y ./mysql-apt-config.deb
apt-get update -qq
DEBIAN_FRONTEND=noninteractive apt-get install -y mysql-community-server`)
			break
		}
		// MariaDB 指定系列：添加官方仓库 + pin 优先级后安装
		if id == "mariadb" && m.PM == "apt" && version != "" &&
			validVersionRe.MatchString(version) && seriesRe.MatchString(version) {
			cmd = exec.CommandContext(ctx, "sh", "-c", fmt.Sprintf(`set -e
cd /tmp
curl -fsSL https://mirror.mariadb.org/mariadb_release_signing_key.pgp -o mariadb.pgp
gpg --dearmor -o /usr/share/keyrings/mariadb-keyring.gpg mariadb.pgp
echo "deb [signed-by=/usr/share/keyrings/mariadb-keyring.gpg] https://mirror.mariadb.org/repo/%[1]s/debian trixie main" > /etc/apt/sources.list.d/mariadb-%[1]s.list
printf 'Package: *\\nPin: release o=MariaDB\\nPin-Priority: 1000\\n' > /etc/apt/preferences.d/mariadb
apt-get update -qq
DEBIAN_FRONTEND=noninteractive apt-get install -y mariadb-server`, version))
			break
		}
		target := pkg
		if version != "" {
			switch m.PM {
			case "apt", "apk":
				target = pkg + "=" + version
			default: // dnf/yum accept name-version
				target = pkg + "-" + version
			}
		}
		switch m.PM {
		case "apt":
			cmd = exec.CommandContext(ctx, "sh", "-c",
				"apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y "+target)
		case "apk":
			cmd = exec.CommandContext(ctx, "apk", append([]string{"add", "--no-cache"}, strings.Fields(target)...)...)
		default: // dnf / yum
			cmd = exec.CommandContext(ctx, m.PM, append([]string{"install", "-y"}, strings.Fields(target)...)...)
		}
	default: // uninstall
		switch m.PM {
		case "apt":
			// 除目录包名外，按二进制反查实际安装的包（如 apache2-bin）一并删除
			rmPkgs := append([]string{}, strings.Fields(pkg)...)
			if sw := find(id); sw != nil {
				seen := map[string]bool{}
				for _, b := range sw.Bins {
					if path, err := exec.LookPath(b); err == nil {
						if out, err := exec.Command("dpkg", "-S", path).Output(); err == nil {
							for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
								if i := strings.Index(line, ":"); i > 0 {
									name := strings.TrimSpace(line[:i])
									if !seen[name] {
										seen[name] = true
										rmPkgs = append(rmPkgs, name)
									}
								}
							}
						}
					}
				}
			}
			quoted := make([]string, len(rmPkgs))
			for i, name := range rmPkgs {
				quoted[i] = util.ShQuote(name)
			}
			cmd = exec.CommandContext(ctx, "sh", "-c",
				"DEBIAN_FRONTEND=noninteractive apt-get remove -y "+
					strings.Join(quoted, " ")+" && apt-get autoremove -y -qq")
		case "apk":
			cmd = exec.CommandContext(ctx, "apk", append([]string{"del"}, strings.Fields(pkg)...)...)
		default:
			cmd = exec.CommandContext(ctx, m.PM, append([]string{"remove", "-y"}, strings.Fields(pkg)...)...)
		}
	}

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()

	out := buf.String()
	if len(out) > maxOutput {
		out = out[len(out)-maxOutput:]
	}
	m.mu.Lock()
	if err != nil {
		t.Status = "error"
		if ctx.Err() == context.DeadlineExceeded {
			out += "\n[超时：超过 20 分钟]"
		} else {
			out += "\n[错误] " + err.Error()
		}
	} else {
		t.Status = "done"
	}
	t.Output = out
	// invalidate status cache so UI reflects the change
	delete(m.cache, id)
	m.mu.Unlock()
}

// StartExternalTask registers an install task driven by an external
// installer (e.g. the docker one-click script) so its output shows up in
// the software store log like a normal package install. Returns write/finish
// funcs: write appends raw output (tail-bounded), finish marks done/error.
func (m *Manager) StartExternalTask(id, action string) (func(string), func(error), error) {
	sw := find(id)
	if sw == nil {
		return nil, nil, fmt.Errorf("unknown software %q", id)
	}
	m.mu.Lock()
	if t, ok := m.tasks[id]; ok && t.Status == "running" {
		m.mu.Unlock()
		return nil, nil, fmt.Errorf("%s 正在执行 %s，请等待完成", sw.Name, t.Action)
	}
	t := &Task{Status: "running", Action: action, StartedAt: time.Now().Unix()}
	m.tasks[id] = t
	m.mu.Unlock()

	write := func(s string) {
		if s == "" {
			return
		}
		m.mu.Lock()
		t.Output += s
		if len(t.Output) > maxOutput {
			t.Output = t.Output[len(t.Output)-maxOutput:]
		}
		m.mu.Unlock()
	}
	finish := func(err error) {
		m.mu.Lock()
		if err != nil {
			t.Status = "error"
			t.Output += "\n[错误] " + err.Error()
		} else {
			t.Status = "done"
		}
		delete(m.cache, id)
		m.mu.Unlock()
	}
	return write, finish, nil
}

// Log returns the latest task output for a software, if any.
func (m *Manager) Log(id string) (map[string]interface{}, error) {
	if find(id) == nil {
		return nil, fmt.Errorf("unknown software %q", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[id]
	if t == nil {
		return map[string]interface{}{"status": "idle"}, nil
	}
	return map[string]interface{}{
		"status": t.Status, "action": t.Action,
		"output": t.Output, "started_at": t.StartedAt,
	}, nil
}
