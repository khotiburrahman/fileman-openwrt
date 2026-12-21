package sec

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

func CleanRel(p string) string {
	p = strings.ReplaceAll(p, "\x00", "")
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimSpace(p)
	p = strings.Trim(p, "/")
	if p == "" {
		return ""
	}
	c := path.Clean("/" + p)
	c = strings.TrimPrefix(c, "/")
	if c == "." || c == ".." {
		return ""
	}
	return c
}

func Resolve(root, rel string) (string, string, error) {
	absRoot := filepath.Clean(root)
	clean := CleanRel(rel)
	target := filepath.Join(absRoot, filepath.FromSlash(clean))
	sep := string(filepath.Separator)
	if absRoot != sep && target != absRoot && !strings.HasPrefix(target, absRoot+sep) {
		return "", "", errors.New("path outside root")
	}
	return target, clean, nil
}

func ParentRel(rel string) (string, bool) {
	c := CleanRel(rel)
	if c == "" {
		return "", false
	}
	d := path.Dir(c)
	if d == "." || d == "/" {
		return "", true
	}
	return d, true
}

func ValidName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, "/\\\x00")
}

func AllowedExt(filename string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
	for _, a := range allowed {
		a = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a), "."))
		if a != "" && ext == a {
			return true
		}
	}
	return false
}

func IsExcluded(name string, excludes []string) bool {
	if len(excludes) == 0 {
		return false
	}
	low := strings.ToLower(name)
	for _, pat := range excludes {
		pat = strings.ToLower(strings.TrimSpace(pat))
		if pat == "" {
			continue
		}
		if low == pat {
			return true
		}
		if ok, _ := filepath.Match(pat, low); ok {
			return true
		}
	}
	return false
}

var blockedPorts = map[int]bool{
	22:   true,
	23:   true,
	25:   true,
	3306: true,
}

func ValidateFetchURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.New("invalid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("only http/https URLs allowed")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return nil, errors.New("missing host")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil, errors.New("URL host is not allowed")
	}
	if portStr := u.Port(); portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil || blockedPorts[p] {
			return nil, fmt.Errorf("port %s is not allowed", portStr)
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return nil, errors.New("loopback address is not allowed")
		}
		return u, nil
	}
	if ips, err := net.LookupIP(host); err == nil {
		for _, ip := range ips {
			if ip.IsLoopback() || ip.IsUnspecified() {
				return nil, errors.New("host resolves to loopback address")
			}
		}
	}
	return u, nil
}

func CheckArchiveEntry(destDir, entryName string) (string, error) {
	clean := CleanRel(entryName)
	if clean == "" {
		return "", errors.New("empty archive entry")
	}
	absDest := filepath.Clean(destDir)
	target := filepath.Join(absDest, filepath.FromSlash(clean))
	sep := string(filepath.Separator)
	if absDest != sep && target != absDest && !strings.HasPrefix(target, absDest+sep) {
		return "", fmt.Errorf("unsafe archive path: %s", entryName)
	}
	return target, nil
}
