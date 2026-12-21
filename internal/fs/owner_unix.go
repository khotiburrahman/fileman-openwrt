//go:build !windows

package fsops

import (
	"os"
	"os/user"
	"strconv"
	"sync"
	"syscall"
)

var (
	uidCache sync.Map
	gidCache sync.Map
)

func ownerOf(info os.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "-:-"
	}
	uStr := strconv.FormatUint(uint64(st.Uid), 10)
	gStr := strconv.FormatUint(uint64(st.Gid), 10)
	uName := uStr
	if cached, found := uidCache.Load(uStr); found {
		uName = cached.(string)
	} else {
		if u, err := user.LookupId(uStr); err == nil && u.Username != "" {
			uName = u.Username
		}
		uidCache.Store(uStr, uName)
	}
	gName := gStr
	if cached, found := gidCache.Load(gStr); found {
		gName = cached.(string)
	} else {
		if g, err := user.LookupGroupId(gStr); err == nil && g.Name != "" {
			gName = g.Name
		}
		gidCache.Store(gStr, gName)
	}
	return uName + ":" + gName
}