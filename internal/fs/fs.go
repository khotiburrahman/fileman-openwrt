package fsops

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/sec"
)

type Entry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir"`
	IsSymlink bool   `json:"is_symlink"`
	LinkTo    string `json:"link_to,omitempty"`
	Size      int64  `json:"size"`
	ModUnix   int64  `json:"mod_unix"`
	ModText   string `json:"mod_text"`
	Perms     string `json:"perms"`
	Owner     string `json:"owner"`
	Ext       string `json:"ext"`
}

type ListResult struct {
	Path        string  `json:"path"`
	Parent      *string `json:"parent"`
	Offset      int     `json:"offset"`
	Limit       int     `json:"limit"`
	Total       int     `json:"total"`
	HasMore     bool    `json:"has_more"`
	NextOffset  int     `json:"next_offset"`
	FullSize    int64   `json:"full_size"`
	FileCount   int     `json:"file_count"`
	FolderCount int     `json:"folder_count"`
	Items       []Entry `json:"items"`
	ETag        string  `json:"-"`
}

func List(cfg config.Config, rel string, offset, limit int, sortBy, dir, query string) (ListResult, error) {
	absDir, cleanRel, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return ListResult{}, err
	}
	dirStat, err := os.Stat(absDir)
	if err != nil {
		return ListResult{}, err
	}
	if !dirStat.IsDir() {
		return ListResult{}, errors.New("target bukan direktori")
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := strings.ToLower(strings.TrimSpace(query))

	des, err := os.ReadDir(absDir)
	if err != nil {
		return ListResult{}, err
	}

	var entries []Entry
	var fullSize int64
	var fileCount, folderCount int
	h := sha1.New()
	_, _ = fmt.Fprintf(h, "%s|%d|%d|%s|%s|%s|%t", cleanRel, dirStat.ModTime().UnixNano(), len(des), sortBy, dir, q, cfg.ShowHidden)

	for _, de := range des {
		name := de.Name()
		if !cfg.ShowHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if sec.IsExcluded(name, cfg.ExcludeItems) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}

		fullPath := filepath.Join(absDir, name)
		linfo, err := os.Lstat(fullPath)
		if err != nil {
			continue
		}
		isSym := linfo.Mode()&os.ModeSymlink != 0
		isDir := linfo.IsDir()
		size := linfo.Size()
		linkTo := ""
		if isSym {
			if target, terr := os.Readlink(fullPath); terr == nil {
				linkTo = target
			}
			if sinfo, serr := os.Stat(fullPath); serr == nil {
				isDir = sinfo.IsDir()
				if !isDir {
					size = sinfo.Size()
				}
			}
		}
		if isDir {
			folderCount++
			size = 0
		} else {
			fileCount++
			fullSize += size
		}

		itemRel := name
		if cleanRel != "" {
			itemRel = path.Join(cleanRel, name)
		}
		ext := ""
		if !isDir {
			ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		}
		mod := linfo.ModTime()
		entries = append(entries, Entry{
			Name:      name,
			Path:      itemRel,
			IsDir:     isDir,
			IsSymlink: isSym,
			LinkTo:    linkTo,
			Size:      size,
			ModUnix:   mod.Unix(),
			ModText:   mod.Format("01/02/06 15:04"),
			Perms:     fmt.Sprintf("%04o", linfo.Mode().Perm()),
			Owner:     ownerOf(linfo),
			Ext:       ext,
		})
		_, _ = fmt.Fprintf(h, "|%s:%d:%d:%04o", name, size, mod.Unix(), linfo.Mode().Perm())
	}

	desc := strings.EqualFold(dir, "desc")
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		var less bool
		switch strings.ToLower(sortBy) {
		case "size":
			if entries[i].Size == entries[j].Size {
				less = strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
			} else {
				less = entries[i].Size < entries[j].Size
			}
		case "mtime":
			if entries[i].ModUnix == entries[j].ModUnix {
				less = strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
			} else {
				less = entries[i].ModUnix < entries[j].ModUnix
			}
		case "perms":
			if entries[i].Perms == entries[j].Perms {
				less = strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
			} else {
				less = entries[i].Perms < entries[j].Perms
			}
		case "owner":
			if entries[i].Owner == entries[j].Owner {
				less = strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
			} else {
				less = entries[i].Owner < entries[j].Owner
			}
		default:
			less = strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
		}
		if desc {
			return !less
		}
		return less
	})

	total := len(entries)
	end := offset + limit
	if offset > total {
		offset = total
	}
	if end > total {
		end = total
	}
	slice := entries[offset:end]
	if slice == nil {
		slice = []Entry{}
	}

	var parent *string
	if cleanRel != "" {
		p := path.Dir(cleanRel)
		if p == "." {
			p = ""
		}
		parent = &p
	}

	etag := `"` + hex.EncodeToString(h.Sum(nil))[:16] + `"`
	return ListResult{
		Path:        cleanRel,
		Parent:      parent,
		Offset:      offset,
		Limit:       limit,
		Total:       total,
		HasMore:     end < total,
		NextOffset:  end,
		FullSize:    fullSize,
		FileCount:   fileCount,
		FolderCount: folderCount,
		Items:       slice,
		ETag:        etag,
	}, nil
}

func Names(cfg config.Config, rel, query string) ([]string, error) {
	absDir, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return nil, err
	}
	des, err := os.ReadDir(absDir)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]string, 0, len(des))
	for _, de := range des {
		name := de.Name()
		if !cfg.ShowHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if sec.IsExcluded(name, cfg.ExcludeItems) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		out = append(out, name)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i]) < strings.ToLower(out[j])
	})
	return out, nil
}

type DirItem struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func ListDirs(cfg config.Config, rel string) (string, *string, []DirItem, error) {
	absDir, cleanRel, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return "", nil, nil, err
	}
	des, err := os.ReadDir(absDir)
	if err != nil {
		return "", nil, nil, err
	}
	var out []DirItem
	for _, de := range des {
		name := de.Name()
		if !cfg.ShowHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if sec.IsExcluded(name, cfg.ExcludeItems) {
			continue
		}
		full := filepath.Join(absDir, name)
		info, err := os.Stat(full)
		if err != nil || !info.IsDir() {
			continue
		}
		itemRel := name
		if cleanRel != "" {
			itemRel = path.Join(cleanRel, name)
		}
		out = append(out, DirItem{Name: name, Path: itemRel})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	if out == nil {
		out = []DirItem{}
	}
	var parent *string
	if cleanRel != "" {
		p := path.Dir(cleanRel)
		if p == "." {
			p = ""
		}
		parent = &p
	}
	return cleanRel, parent, out, nil
}

func Create(cfg config.Config, parentRel, name, kind string) (string, error) {
	validName, err := sec.ValidateName(name)
	if err != nil {
		return "", err
	}
	parentAbs, cleanParent, err := sec.ResolvePath(cfg.RootPath, parentRel)
	if err != nil {
		return "", err
	}
	target := filepath.Join(parentAbs, validName)
	if _, err := os.Lstat(target); err == nil {
		return "", errors.New("nama sudah ada")
	}
	mode, err := config.ParseOctalMode(cfg.DefaultChmod)
	if err != nil {
		mode = 0755
	}
	if kind == "dir" || kind == "folder" {
		if err := os.Mkdir(target, mode); err != nil {
			return "", err
		}
		_ = os.Chmod(target, mode|0755)
	} else {
		if !sec.ExtAllowed(validName, cfg.AllowedFileExt) {
			return "", errors.New("ekstensi file tidak diizinkan")
		}
		fileMode := mode | 0111
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
		if err != nil {
			return "", err
		}
		if err := f.Close(); err != nil {
			return "", err
		}
		_ = os.Chmod(target, fileMode)
	}
	if cleanParent == "" {
		return validName, nil
	}
	return path.Join(cleanParent, validName), nil
}

func Symlink(cfg config.Config, parentRel, name, target string) (string, error) {
	validName, err := sec.ValidateName(name)
	if err != nil {
		return "", err
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return "", errors.New("target symlink tidak boleh kosong")
	}
	parentAbs, cleanParent, err := sec.ResolvePath(cfg.RootPath, parentRel)
	if err != nil {
		return "", err
	}
	linkAbs := filepath.Join(parentAbs, validName)
	if _, err := os.Lstat(linkAbs); err == nil {
		return "", errors.New("nama sudah ada")
	}
	if err := os.Symlink(target, linkAbs); err != nil {
		return "", err
	}
	if cleanParent == "" {
		return validName, nil
	}
	return path.Join(cleanParent, validName), nil
}

func Checksum(cfg config.Config, rel string) (string, string, int64, error) {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return "", "", 0, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", "", 0, err
	}
	if info.IsDir() {
		return "", "", 0, errors.New("checksum hanya untuk file")
	}
	f, err := os.Open(abs)
	if err != nil {
		return "", "", 0, err
	}
	defer f.Close()

	hMD5 := md5.New()
	hSHA := sha256.New()
	if _, err := io.Copy(io.MultiWriter(hMD5, hSHA), f); err != nil {
		return "", "", 0, err
	}
	return hex.EncodeToString(hMD5.Sum(nil)), hex.EncodeToString(hSHA.Sum(nil)), info.Size(), nil
}

func DirSize(cfg config.Config, rel string) (int64, int, int, error) {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return 0, 0, 0, err
	}
	var total int64
	var files, dirs int
	err = filepath.WalkDir(abs, func(cur string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if cur != abs && d.IsDir() && (cur == "/proc" || cur == "/sys" || cur == "/dev") {
			return filepath.SkipDir
		}
		if d.IsDir() {
			dirs++
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if info, ie := d.Info(); ie == nil {
			total += info.Size()
			files++
		}
		return nil
	})
	return total, files, dirs, err
}

func BatchRename(cfg config.Config, dirRel string, names []string, prefix, suffix, find, replace string) (int, []string) {
	if len(names) == 0 {
		return 0, []string{"tidak ada item dipilih"}
	}
	dirAbs, _, err := sec.ResolvePath(cfg.RootPath, dirRel)
	if err != nil {
		return 0, []string{err.Error()}
	}
	done := 0
	var errs []string
	for _, n := range names {
		validOld, err := sec.ValidateName(n)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", n, err))
			continue
		}
		next := validOld
		if find != "" {
			next = strings.ReplaceAll(next, find, replace)
		}
		next = prefix + next + suffix
		validNew, err := sec.ValidateName(next)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s -> %s: %v", validOld, next, err))
			continue
		}
		if validNew == validOld {
			continue
		}
		src := filepath.Join(dirAbs, validOld)
		dst := filepath.Join(dirAbs, validNew)
		if _, err := os.Lstat(dst); err == nil {
			errs = append(errs, fmt.Sprintf("%s: nama tujuan %s sudah ada", validOld, validNew))
			continue
		}
		if err := os.Rename(src, dst); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", validOld, err))
			continue
		}
		done++
	}
	return done, errs
}

func Rename(cfg config.Config, rel, newName string) (string, error) {
	validName, err := sec.ValidateName(newName)
	if err != nil {
		return "", err
	}
	srcAbs, cleanRel, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return "", err
	}
	if cleanRel == "" {
		return "", errors.New("root tidak dapat diubah namanya")
	}
	dstAbs := filepath.Join(filepath.Dir(srcAbs), validName)
	if dstAbs == srcAbs {
		return cleanRel, nil
	}
	if _, err := os.Lstat(dstAbs); err == nil {
		return "", errors.New("nama tujuan sudah ada")
	}
	if err := os.Rename(srcAbs, dstAbs); err != nil {
		return "", err
	}
	dir := path.Dir(cleanRel)
	if dir == "." {
		return validName, nil
	}
	return path.Join(dir, validName), nil
}

func Delete(cfg config.Config, rels []string) (int, []string) {
	deleted := 0
	var errs []string
	for _, rel := range rels {
		abs, cleanRel, err := sec.ResolvePath(cfg.RootPath, rel)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", rel, err))
			continue
		}
		if cleanRel == "" || abs == string(os.PathSeparator) {
			errs = append(errs, "root tidak boleh dihapus")
			continue
		}
		if err := os.RemoveAll(abs); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", rel, err))
			continue
		}
		deleted++
	}
	return deleted, errs
}

func CopyOrMove(cfg config.Config, srcs []string, dstDirRel string, move bool) (int, []string) {
	dstDirAbs, _, err := sec.ResolvePath(cfg.RootPath, dstDirRel)
	if err != nil {
		return 0, []string{err.Error()}
	}
	dinfo, err := os.Stat(dstDirAbs)
	if err != nil || !dinfo.IsDir() {
		return 0, []string{"folder tujuan tidak valid"}
	}
	done := 0
	var errs []string
	for _, s := range srcs {
		srcAbs, cleanSrc, err := sec.ResolvePath(cfg.RootPath, s)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", s, err))
			continue
		}
		if cleanSrc == "" {
			errs = append(errs, "root tidak dapat disalin/dipindah")
			continue
		}
		name := filepath.Base(srcAbs)
		dstAbs := filepath.Join(dstDirAbs, name)

		if move {
			if srcAbs == dstAbs {
				continue
			}
			if strings.HasPrefix(dstDirAbs+string(os.PathSeparator), srcAbs+string(os.PathSeparator)) {
				errs = append(errs, fmt.Sprintf("%s: tidak bisa pindah ke dalam dirinya sendiri", s))
				continue
			}
			if err := os.Rename(srcAbs, dstAbs); err != nil {
				if cerr := copyEntry(srcAbs, dstAbs); cerr != nil {
					errs = append(errs, fmt.Sprintf("%s: %v", s, cerr))
					continue
				}
				if rerr := os.RemoveAll(srcAbs); rerr != nil {
					errs = append(errs, fmt.Sprintf("%s: salin ok tapi hapus sumber gagal: %v", s, rerr))
					continue
				}
			}
			done++
			continue
		}

		// Copy: jika sumber & tujuan sama, buat nama duplikat otomatis.
		if srcAbs == dstAbs || exists(dstAbs) {
			dstAbs = uniqueCopyName(dstDirAbs, name)
		}
		if strings.HasPrefix(dstDirAbs+string(os.PathSeparator), srcAbs+string(os.PathSeparator)) {
			errs = append(errs, fmt.Sprintf("%s: tidak bisa salin ke dalam dirinya sendiri", s))
			continue
		}
		if err := copyEntry(srcAbs, dstAbs); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", s, err))
			continue
		}
		done++
	}
	return done, errs
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func uniqueCopyName(dir, name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		base = name
		ext = ""
	}
	for i := 1; i < 1000; i++ {
		suffix := "_copy"
		if i > 1 {
			suffix = fmt.Sprintf("_copy%d", i)
		}
		cand := filepath.Join(dir, base+suffix+ext)
		if !exists(cand) {
			return cand
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%d%s", base, time.Now().Unix(), ext))
}

func copyEntry(src, dst string) error {
	linfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	}
	if linfo.IsDir() {
		if err := os.MkdirAll(dst, linfo.Mode().Perm()); err != nil {
			return err
		}
		des, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, de := range des {
			if err := copyEntry(filepath.Join(src, de.Name()), filepath.Join(dst, de.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, linfo.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
