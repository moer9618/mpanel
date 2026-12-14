package dbs

import (
	"context"
	"strings"
	"testing"
)

// MySQLDump 的库名白名单在 exec 之前校验，无需真实 mysqldump 即可测试
func TestMySQLDumpRejectsBadNames(t *testing.T) {
	bad := []string{
		"--all-databases", // 选项注入
		"-h evil.com",
		"db;drop table x",
		"db name", // 含空格
		"db'name",
		"../etc",
		"",
	}
	for _, db := range bad {
		_, err := MySQLDump(context.Background(), "root", "x", db)
		if err == nil || !strings.Contains(err.Error(), "非法数据库名") {
			t.Errorf("db %q: want 非法数据库名, got %v", db, err)
		}
	}
}

func TestMySQLDumpAcceptsValidNames(t *testing.T) {
	// 合法库名会越过白名单，失败点应在 mysqldump 缺失或连接——
	// 只要不是"非法数据库名"即可
	for _, db := range []string{"mydb", "db_1", "a-b", "db$1", "A9"} {
		_, err := MySQLDump(context.Background(), "root", "x", db)
		if err != nil && strings.Contains(err.Error(), "非法数据库名") {
			t.Errorf("db %q wrongly rejected", db)
		}
	}
}

func TestFriendlyMySQLErr(t *testing.T) {
	cases := map[string]string{
		"ERROR 1045 (28000): Access denied":                      "用户名或密码错误",
		"ERROR 1007: Can't create database 'x'; database exists": "数据库已存在",
		"ERROR 2003: Can't connect":                              "无法连接 MySQL 服务",
		"ERROR 1146: Table doesn't exist":                        "表不存在",
		"some random error":                                      "some random error",
	}
	for in, want := range cases {
		if got := friendlyMySQLErr(in); got != want {
			t.Errorf("friendlyMySQLErr(%q) = %q, want %q", in, got, want)
		}
	}
}
