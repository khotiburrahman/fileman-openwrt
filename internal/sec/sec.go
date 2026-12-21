package sec

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

var blockedPorts = map[int]bool{
	22:   true,
	23:   true,
	25:   true,
	3306: true,
}

func CleanRel(rel string) string {
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimSpace(rel)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return ""
	}
	cleaned := path.Clean("/" + rel)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "." {
		return ""
	}
	return cleaned
}

func ResolvePath(root, rel string) (absPath string, cleanRel string, err error) {
	if strings.ContainsRune(rel, 0) {
		return "", "", errors.New("path mengandung karakter null")
	}
	rootClean := filepath.Clean(root)
	cleanRel = CleanRel(rel)
	joined := rootClean
	if cleanRel != "" {
		joined = filepath.Join(rootClean, filepath.FromSlash(cleanRel))
	}
	absPath = filepath.Clean(joined)

	if !isWithin(rootClean, absPath) {
		return "", "", errors.New("akses keluar root_path ditolak")
	}
	if rootClean != string(os.PathSeparator) {
		resolved := absPath
		if r, e := filepath.EvalSymlinks(absPath); e == nil {
			resolved = r
		} else if parent := filepath.Dir(absPath); parent != absPath {
			if pr, pe := filepath.EvalSymlinks(parent); pe == nil {
				resolved = filepath.Join(pr, filepath.Base(absPath))
			}
		}
		rootResolved := rootClean
		if rr, e := filepath.EvalSymlinks(rootClean); e == nil {
			rootResolved = rr
		}
		if !isWithin(rootResolved, resolved) {
			return "", "", errors.New("symlink keluar root_path ditolak")
		}
	}
	return absPath, cleanRel, nil
}

func JoinUnder(baseDir, member string) (string, error) {
	if strings.ContainsRune(member, 0) {
		return "", errors.New("nama entri tidak valid")
	}
	m := strings.ReplaceAll(member, "\\", "/")
	m = strings.TrimPrefix(m, "/")
	cleaned := path.Clean("/" + m)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "..") {
		return "", errors.New("entri arsip tidak aman")
	}
	dst := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(cleaned)))
	if !isWithin(filepath.Clean(baseDir), dst) {
		return "", errors.New("jalur arsip keluar target")
	}
	return dst, nil
}

func ValidateName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "", errors.New("nama file/folder tidak valid")
	}
	if strings.ContainsAny(name, "/\\") || strings.ContainsRune(name, 0) {
		return "", errors.New("nama tidak boleh mengandung slash atau null")
	}
	return name, nil
}

func ExtAllowed(name string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	for _, a := range allowed {
		if strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a), ".")) == ext {
			return true
		}
	}
	return false
}

func ValidateRemoteURL(ctx context.Context, raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("URL tidak valid: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("hanya mendukung URL http:// atau https://")
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("host URL kosong")
	}
	portNum := 80
	if scheme == "https" {
		portNum = 443
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("port URL tidak valid")
		}
		portNum = n
	}
	if blockedPorts[portNum] {
		return nil, fmt.Errorf("port %d diblokir", portNum)
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
		return nil, errors.New("akses ke localhost diblokir")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedIP(ip) {
			return nil, errors.New("alamat IP tujuan diblokir")
		}
		return u, nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("gagal resolve host: %w", err)
	}
	for _, ip := range ips {
		if isBlockedIP(ip.IP) {
			return nil, errors.New("host mengarah ke IP yang diblokir")
		}
	}
	return u, nil
}

func isBlockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast()
}

func isWithin(root, target string) bool {
	if root == string(os.PathSeparator) {
		return strings.HasPrefix(target, string(os.PathSeparator))
	}
	if target == root {
		return true
	}
	return strings.HasPrefix(target, root+string(os.PathSeparator))
}

func IsExcluded(name string, excludes []string) bool {
	for _, ex := range excludes {
		if ex == name {
			return true
		}
	}
	return false
}