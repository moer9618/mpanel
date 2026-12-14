// Package util holds small helpers shared across packages.
package util

import (
	"os"
	"strconv"
	"strings"
)

// FileExists reports whether path exists (file or directory).
func FileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// IsFile reports whether path is an existing non-directory entry.
func IsFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// IsPrivateIP reports whether ip is a loopback/private/reserved address.
// IPv6, malformed and multicast/reserved (>=224) addresses count as private
// so callers skip geo lookups and external probes for them.
func IsPrivateIP(ip string) bool {
	if strings.Contains(ip, ":") {
		return true
	}
	p := strings.Split(ip, ".")
	if len(p) != 4 {
		return true
	}
	a, _ := strconv.Atoi(p[0])
	b, _ := strconv.Atoi(p[1])
	return a == 10 || a == 127 || (a == 172 && b >= 16 && b <= 31) ||
		(a == 192 && b == 168) || (a == 169 && b == 254) || a >= 224
}

// ShQuote single-quotes s for safe use inside a POSIX shell command.
func ShQuote(s string) string {
	return `'` + strings.ReplaceAll(s, `'`, `'\''`) + `'`
}
