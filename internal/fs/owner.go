package fs

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type OwnerCache struct {
	mu     sync.RWMutex
	users  map[uint32]string
	groups map[uint32]string
	pwMod  time.Time
	grMod  time.Time
}

func NewOwnerCache() *OwnerCache {
	return &OwnerCache{
		users:  map[uint32]string{},
		groups: map[uint32]string{},
	}
}

func (o *OwnerCache) refresh() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if st, err := os.Stat("/etc/passwd"); err == nil && !st.ModTime().Equal(o.pwMod) {
		o.users = parseIDFile("/etc/passwd")
		o.pwMod = st.ModTime()
	}
	if st, err := os.Stat("/etc/group"); err == nil && !st.ModTime().Equal(o.grMod) {
		o.groups = parseIDFile("/etc/group")
		o.grMod = st.ModTime()
	}
}

func parseIDFile(path string) map[uint32]string {
	m := make(map[uint32]string)
	f, err := os.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 3 {
			continue
		}
		id, err := strconv.ParseUint(parts[2], 10, 32)
		if err != nil {
			continue
		}
		m[uint32(id)] = parts[0]
	}
	return m
}

func (o *OwnerCache) Lookup(info os.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "?:?"
	}
	o.mu.RLock()
	u, uok := o.users[st.Uid]
	g, gok := o.groups[st.Gid]
	o.mu.RUnlock()
	if !uok || !gok {
		o.refresh()
		o.mu.RLock()
		u, uok = o.users[st.Uid]
		g, gok = o.groups[st.Gid]
		o.mu.RUnlock()
	}
	if !uok {
		u = strconv.FormatUint(uint64(st.Uid), 10)
	}
	if !gok {
		g = strconv.FormatUint(uint64(st.Gid), 10)
	}
	return u + ":" + g
}
