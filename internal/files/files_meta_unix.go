package files

import (
	"os"
	"os/user"
	"strconv"
	"sync"
	"syscall"
)

var (
	uidCache sync.Map // int -> string
	gidCache sync.Map // int -> string
)

func lookupUser(uid int) string {
	key := strconv.Itoa(uid)
	if v, ok := uidCache.Load(key); ok {
		return v.(string)
	}
	name := key
	if u, err := user.LookupId(key); err == nil {
		name = u.Username
	}
	uidCache.Store(key, name)
	return name
}

func lookupGroup(gid int) string {
	key := strconv.Itoa(gid)
	if v, ok := gidCache.Load(key); ok {
		return v.(string)
	}
	name := key
	if g, err := user.LookupGroupId(key); err == nil {
		name = g.Name
	}
	gidCache.Store(key, name)
	return name
}

// fileOwnerGroup resolves owner/group names and ids for a file (Unix only).
func fileOwnerGroup(info os.FileInfo) (string, string, int, int) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		uid, gid := int(st.Uid), int(st.Gid)
		return lookupUser(uid), lookupGroup(gid), uid, gid
	}
	return "", "", -1, -1
}
