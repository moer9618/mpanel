// Package dbs implements database engine management: status detection,
// service control, MySQL queries via the mysql CLI, and Redis commands
// via a minimal RESP client.
package dbs

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Engine describes a manageable database.
type Engine struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Desc     string      `json:"desc"`
	Icon     string      `json:"icon"`
	Port     int         `json:"port"`
	SoftID   string      `json:"soft_id"` // software-store id used for install
	Bins     []string    `json:"-"`       // binaries probed for install status
	Services []string    `json:"-"`       // systemd unit candidates
	Probe    func() bool `json:"-"`       // optional precise installed check
}

var Engines = []Engine{
	{
		ID: "mysql", Name: "MySQL",
		Desc: "Oracle MySQL 关系型数据库", Icon: "db", Port: 3306,
		SoftID: "mysql", Bins: []string{"mysql", "mysqld"},
		Services: []string{"mysql", "mysqld"}, Probe: isOracleMySQL,
	},
	{
		ID: "mariadb", Name: "MariaDB",
		Desc: "MySQL 兼容的关系型数据库", Icon: "db", Port: 3306,
		SoftID: "mariadb", Bins: []string{"mariadb", "mysql", "mariadbd"},
		Services: []string{"mariadb", "mariadbd", "mysql"}, Probe: isMariaDB,
	},
	{
		ID: "redis", Name: "Redis",
		Desc: "内存键值数据库，支持键浏览与读写", Icon: "db", Port: 6379,
		SoftID: "redis", Bins: []string{"redis-server", "redis-cli"},
		Services: []string{"redis-server", "redis", "valkey"},
	},
}

func find(id string) *Engine {
	for i := range Engines {
		if Engines[i].ID == id {
			return &Engines[i]
		}
	}
	return nil
}

// mysqldVersion returns `mysqld --version` / `mariadbd --version` output.
// Debian's mariadb-server ships mysqld as an /etc/alternatives symlink, so
// LookPath alone cannot tell MySQL and MariaDB apart — the version string can.
func mysqldVersion() string {
	for _, b := range []string{"mysqld", "mariadbd"} {
		if out, err := exec.Command(b, "--version").CombinedOutput(); err == nil {
			return string(out)
		}
	}
	return ""
}

func isOracleMySQL() bool {
	v := strings.ToLower(mysqldVersion())
	return v != "" && !strings.Contains(v, "mariadb")
}

func isMariaDB() bool {
	return strings.Contains(strings.ToLower(mysqldVersion()), "mariadb")
}

func portOpen(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 800*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// procRunning reports whether a process with the exact comm name exists.
func procRunning(name string) bool {
	return exec.Command("pgrep", "-x", name).Run() == nil
}

// List returns every engine with installed/running status. installed is
// probed via binaries (cheap); running via TCP port check.
func List() []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(Engines))
	for _, e := range Engines {
		installed := false
		if e.Probe != nil {
			installed = e.Probe()
		} else {
			for _, b := range e.Bins {
				if _, err := exec.LookPath(b); err == nil {
					installed = true
					break
				}
			}
		}
		running := portOpen(e.Port)
		// mysql/mariadb 共用 3306：按守护进程名精确区分
		if e.ID == "mysql" {
			running = procRunning("mysqld")
		} else if e.ID == "mariadb" {
			running = procRunning("mariadbd")
		}
		out = append(out, map[string]interface{}{
			"id": e.ID, "name": e.Name, "desc": e.Desc, "icon": e.Icon,
			"port": e.Port, "soft_id": e.SoftID,
			"installed": installed, "running": running,
		})
	}
	return out
}

// ServiceUnits returns candidate systemd units for an engine.
func ServiceUnits(id string) ([]string, error) {
	e := find(id)
	if e == nil {
		return nil, fmt.Errorf("未知数据库 %q", id)
	}
	return e.Services, nil
}

// ---------- MySQL via CLI ----------

// MySQLQuery runs a SQL statement through the mysql/mariadb client in
// batch mode and returns column names plus rows. Authentication uses
// MYSQL_PWD (never on the command line). On Debian/Ubuntu a root client
// connecting as root typically authenticates via unix_socket without a
// password when the panel itself runs as root.
func MySQLQuery(ctx context.Context, user, pass, sql string) ([]string, [][]string, error) {
	bin := mysqlBin()
	if bin == "" {
		return nil, nil, fmt.Errorf("未找到 mysql/mariadb 客户端")
	}
	if strings.TrimSpace(sql) == "" {
		return nil, nil, fmt.Errorf("SQL 不能为空")
	}
	if len(sql) > 1<<20 {
		return nil, nil, fmt.Errorf("SQL 过长")
	}
	if user == "" {
		user = "root"
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin,
		"--batch", "--default-character-set=utf8mb4",
		"--connect-timeout=5", "-e", sql, "-u", user)
	if pass != "" {
		cmd.Env = append(os.Environ(), "MYSQL_PWD="+pass)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut // keep stderr separate: warnings would corrupt parsed rows
	if err := cmd.Run(); err != nil {
		s := strings.TrimSpace(errOut.String())
		if s == "" {
			s = strings.TrimSpace(out.String())
		}
		if s == "" {
			s = err.Error()
		}
		return nil, nil, fmt.Errorf("%s", friendlyMySQLErr(s))
	}

	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return nil, nil, nil
	}
	cols := strings.Split(lines[0], "\t")
	rows := make([][]string, 0, len(lines)-1)
	for _, ln := range lines[1:] {
		rows = append(rows, strings.Split(ln, "\t"))
	}
	if len(rows) > 5000 {
		rows = rows[:5000]
	}
	return cols, rows, nil
}

// mysqlBin resolves the mysql/mariadb client binary.
func mysqlBin() string {
	for _, b := range []string{"mysql", "mariadb"} {
		if _, err := exec.LookPath(b); err == nil {
			return b
		}
	}
	return ""
}

// 首字符必须是字母/数字/_/$：以 - 开头会被 mysqldump 当作命令行选项解析
var dbNameRe = regexp.MustCompile(`^[A-Za-z0-9_$][A-Za-z0-9_$-]*$`)

// MySQLDump exports a whole database as SQL text via mysqldump.
func MySQLDump(ctx context.Context, user, pass, db string) (string, error) {
	// db 作为位置参数传给 mysqldump：以 - 开头会被当作选项解析（如
	// --all-databases），必须先做字符白名单校验
	if !dbNameRe.MatchString(db) {
		return "", fmt.Errorf("非法数据库名")
	}
	bin := ""
	for _, b := range []string{"mysqldump", "mariadb-dump"} {
		if _, err := exec.LookPath(b); err == nil {
			bin = b
			break
		}
	}
	if bin == "" {
		return "", fmt.Errorf("未找到 mysqldump/mariadb-dump")
	}
	if user == "" {
		user = "root"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin,
		"--single-transaction", "--routines", "--triggers",
		"--default-character-set=utf8mb4", "--compact", "-u", user, db)
	if pass != "" {
		cmd.Env = append(os.Environ(), "MYSQL_PWD="+pass)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		s := strings.TrimSpace(out.String())
		if s == "" {
			s = err.Error()
		}
		return "", fmt.Errorf("%s", s)
	}
	res := out.String()
	if len(res) > 64<<20 {
		return "", fmt.Errorf("导出文件超过 64MB，请用命令行导出")
	}
	return res, nil
}

// MySQLExec runs arbitrary SQL that returns no result set (used for import).
func MySQLExec(ctx context.Context, user, pass, sql string) error {
	bin := mysqlBin()
	if bin == "" {
		return fmt.Errorf("未找到 mysql/mariadb 客户端")
	}
	if user == "" {
		user = "root"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin,
		"--default-character-set=utf8mb4", "--connect-timeout=5", "-u", user)
	if pass != "" {
		cmd.Env = append(os.Environ(), "MYSQL_PWD="+pass)
	}
	cmd.Stdin = strings.NewReader(sql)
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		s := strings.TrimSpace(errOut.String())
		if s == "" {
			s = err.Error()
		}
		return fmt.Errorf("%s", s)
	}
	return nil
}

// friendlyMySQLErr 把常见 MySQL 错误码翻译成可读提示
func friendlyMySQLErr(s string) string {
	switch {
	case strings.Contains(s, "ERROR 1007"):
		return "数据库已存在"
	case strings.Contains(s, "ERROR 1008"):
		return "无法删除数据库（不存在或非空）"
	case strings.Contains(s, "ERROR 1044"):
		return "没有该数据库的权限"
	case strings.Contains(s, "ERROR 1045"):
		return "用户名或密码错误"
	case strings.Contains(s, "ERROR 2003"):
		return "无法连接 MySQL 服务"
	case strings.Contains(s, "ERROR 1146"):
		return "表不存在"
	case strings.Contains(s, "ERROR 1050"):
		return "表已存在"
	case strings.Contains(s, "ERROR 1064"):
		return "SQL 语法错误"
	case strings.Contains(s, "ERROR 1062"):
		return "记录已存在（主键/唯一键冲突）"
	}
	return s
}
