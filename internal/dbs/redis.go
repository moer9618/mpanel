package dbs

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// Minimal RESP (REdis Serialization Protocol) client — no external deps.
// Supports the subset of commands the panel UI needs.

type redisConn struct {
	c net.Conn
	r *bufio.Reader
}

func dialRedis(ctx context.Context, addr, pass string, db int) (*redisConn, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("连接 Redis 失败: %w", err)
	}
	rc := &redisConn{c: c, r: bufio.NewReader(c)}
	if pass != "" {
		if _, err := rc.cmd("AUTH", pass); err != nil {
			// 服务器未配置密码时 AUTH 报错属正常，忽略继续
			if !strings.Contains(err.Error(), "without any password configured") &&
				!strings.Contains(err.Error(), "ERR Client sent AUTH") {
				c.Close()
				return nil, fmt.Errorf("AUTH 失败: %w", err)
			}
		}
	}
	if db > 0 {
		if _, err := rc.cmd("SELECT", strconv.Itoa(db)); err != nil {
			c.Close()
			return nil, fmt.Errorf("SELECT %d 失败: %w", db, err)
		}
	}
	return rc, nil
}

func (rc *redisConn) close() { rc.c.Close() }

// cmd sends a command and returns the parsed reply: string64 for :int,
// string for bulk/simple strings, []interface{} for arrays.
func (rc *redisConn) cmd(args ...string) (interface{}, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
	}
	rc.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := rc.c.Write([]byte(b.String())); err != nil {
		return nil, err
	}
	rc.c.SetReadDeadline(time.Now().Add(10 * time.Second))
	return rc.readReply()
}

func (rc *redisConn) readReply() (interface{}, error) {
	line, err := rc.r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return nil, fmt.Errorf("empty reply")
	}
	switch line[0] {
	case '+':
		return line[1:], nil
	case '-':
		return nil, fmt.Errorf("%s", line[1:])
	case ':':
		n, _ := strconv.ParseInt(line[1:], 10, 64)
		return n, nil
	case '$':
		n, _ := strconv.Atoi(line[1:])
		if n < 0 {
			return nil, nil // nil bulk
		}
		buf := make([]byte, n+2)
		if _, err := readFull(rc.r, buf); err != nil {
			return nil, err
		}
		return string(buf[:n]), nil
	case '*':
		n, _ := strconv.Atoi(line[1:])
		if n < 0 {
			return nil, nil
		}
		arr := make([]interface{}, 0, n)
		for i := 0; i < n; i++ {
			v, err := rc.readReply()
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		return arr, nil
	}
	return nil, fmt.Errorf("bad reply: %q", line)
}

func readFull(r *bufio.Reader, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func toString(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case int64:
		return strconv.FormatInt(t, 10)
	case nil:
		return ""
	case []interface{}, map[interface{}]interface{}, map[string]interface{}:
		if b, err := json.Marshal(t); err == nil {
			return string(b)
		}
		return fmt.Sprintf("%v", t)
	default:
		return fmt.Sprintf("%v", t)
	}
}

func toStrings(v interface{}) []string {
	arr, ok := v.([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		out = append(out, toString(it))
	}
	return out
}

// Ops dispatches a Redis operation. addr like "127.0.0.1:6379".
func Ops(ctx context.Context, addr, pass string, db int, op string, args map[string]interface{}) (interface{}, error) {
	rc, err := dialRedis(ctx, addr, pass, db)
	if err != nil {
		return nil, err
	}
	defer rc.close()

	str := func(k string) string { return toString(args[k]) }
	num := func(k string) int {
		if v, ok := args[k].(float64); ok {
			return int(v)
		}
		return 0
	}

	switch op {
	case "info":
		v, err := rc.cmd("INFO")
		return v, err
	case "dbsize":
		return rc.cmd("DBSIZE")
	case "scan":
		pattern := str("pattern")
		if pattern == "" {
			pattern = "*"
		}
		cursor := "0"
		keys := []string{}
		for i := 0; i < 50 && len(keys) < 1000; i++ { // cap ~50 SCAN iterations / 1000 keys
			v, err := rc.cmd("SCAN", cursor, "MATCH", pattern, "COUNT", "200")
			if err != nil {
				return nil, err
			}
			// SCAN 返回 [cursor, [key1,key2,...]]——第二元素是嵌套数组，需逐个提取
			if pair, ok := v.([]interface{}); ok && len(pair) >= 2 {
				cursor = toString(pair[0])
				if karr, ok := pair[1].([]interface{}); ok {
					for _, kv := range karr {
						keys = append(keys, toString(kv))
					}
				}
			}
			if cursor == "0" {
				break
			}
		}
		// fetch type + ttl for each key
		type keyInfo struct {
			Key string `json:"key"`
			Typ string `json:"type"`
			TTL int64  `json:"ttl"`
		}
		infos := make([]keyInfo, 0, len(keys))
		for _, k := range keys {
			t, _ := rc.cmd("TYPE", k)
			ttl, _ := rc.cmd("TTL", k)
			infos = append(infos, keyInfo{Key: k, Typ: toString(t), TTL: toInt64(ttl)})
		}
		return map[string]interface{}{"keys": infos, "count": len(keys)}, nil
	case "get":
		k := str("key")
		t, err := rc.cmd("TYPE", k)
		if err != nil {
			return nil, err
		}
		typ := toString(t)
		switch typ {
		case "string", "none":
			v, err := rc.cmd("GET", k)
			if err != nil {
				return nil, err
			}
			return map[string]interface{}{"type": typ, "value": toString(v)}, nil
		case "hash":
			v, err := rc.cmd("HGETALL", k)
			if err != nil {
				return nil, err
			}
			return map[string]interface{}{"type": typ, "value": pairsToMap(v)}, nil
		case "list":
			v, err := rc.cmd("LRANGE", k, "0", "-1")
			if err != nil {
				return nil, err
			}
			return map[string]interface{}{"type": typ, "value": toStrings(v)}, nil
		case "set":
			v, err := rc.cmd("SMEMBERS", k)
			if err != nil {
				return nil, err
			}
			return map[string]interface{}{"type": typ, "value": toStrings(v)}, nil
		case "zset":
			v, err := rc.cmd("ZRANGE", k, "0", "-1", "WITHSCORES")
			if err != nil {
				return nil, err
			}
			return map[string]interface{}{"type": typ, "value": zsetPairs(v)}, nil
		}
		return map[string]interface{}{"type": typ, "value": nil}, nil
	case "set":
		args2 := []string{"SET", str("key"), str("value")}
		if ttl := num("ttl"); ttl > 0 {
			args2 = append(args2, "EX", strconv.Itoa(ttl))
		}
		return rc.cmd(args2...)
	case "del":
		return rc.cmd("DEL", str("key"))
	case "expire":
		return rc.cmd("EXPIRE", str("key"), strconv.Itoa(num("ttl")))
	case "flushdb":
		return rc.cmd("FLUSHDB")
	case "flushall":
		return rc.cmd("FLUSHALL")
	default:
		return nil, fmt.Errorf("不支持的操作 %q", op)
	}
}

func toInt64(v interface{}) int64 {
	if n, ok := v.(int64); ok {
		return n
	}
	return -2
}

func pairsToMap(v interface{}) map[string]string {
	arr, ok := v.([]interface{})
	if !ok {
		return nil
	}
	m := map[string]string{}
	for i := 0; i+1 < len(arr); i += 2 {
		m[toString(arr[i])] = toString(arr[i+1])
	}
	return m
}

func zsetPairs(v interface{}) [][2]string {
	arr, ok := v.([]interface{})
	if !ok {
		return nil
	}
	out := [][2]string{}
	for i := 0; i+1 < len(arr); i += 2 {
		out = append(out, [2]string{toString(arr[i]), toString(arr[i+1])})
	}
	return out
}
