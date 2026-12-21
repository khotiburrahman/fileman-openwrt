package fs

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/sec"
)

type Item struct {
	Name       string `json:"name"`
	Rel        string `json:"rel"`
	IsDir      bool   `json:"is_dir"`
	IsLink     bool   `json:"is_link"`
	LinkTarget string `json:"link_target,omitempty"`
	Size       int64  `json:"size"`
	SizeText   string `json:"size_text"`
	ModUnix    int64  `json:"mod_unix"`
	ModShort   string `json:"mod_short"`
	Perms      string `json:"perms"`
	Owner      string `json:"owner"`
	Ext        string `json:"ext"`
	Category   string `json:"category"`
}

type ListResult struct {
	Path         string `json:"path"`
	Parent       string `json:"parent"`
	HasParent    bool   `json:"has_parent"`
	Items        []Item `json:"items"`
	Offset       int    `json:"offset"`
	Limit        int    `json:"limit"`
	Total        int    `json:"total"`
	TotalFiles   int    `json:"total_files"`
	TotalFolders int    `json:"total_folders"`
	FullSize     int64  `json:"full_size"`
	FullSizeText string `json:"full_size_text"`
	HasMore      bool   `json:"has_more"`
	ETag         string `json:"-"`
}

type sizeEntry struct {
	modNano int64
	size    int64
}

type Service struct {
	cfg       *config.Store
	owners    *OwnerCache
	sizeMu    sync.Mutex
	sizeCache map[string]sizeEntry
}

func New(cfg *config.Store) *Service {
	return &Service{
		cfg:       cfg,
		owners:    NewOwnerCache(),
		sizeCache: map[string]sizeEntry{},
	}
}

func (s *Service) Invalidate(absDir string) {
	s.sizeMu.Lock()
	delete(s.sizeCache, filepath.Clean(absDir))
	s.sizeMu.Unlock()
}

func (s *Service) List(rel string, offset, limit int, sortBy, sortDir, query string) (ListResult, error) {
	cfg := s.cfg.Get()
	abs, clean, err := sec.Resolve(cfg.RootPath, rel)
	if err != nil {
		return ListResult{}, err
	}
	dirInfo, err := os.Stat(abs)
	if err != nil || !dirInfo.IsDir() {
		return ListResult{}, errors.New("directory not found")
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
	if sortBy == "" {
		sortBy = "name"
	}
	if sortDir != "desc" {
		sortDir = "asc"
	}

	etagRaw := fmt.Sprintf("%s|%d|%d|%d|%s|%s|%s|%v|%v", clean, dirInfo.ModTime().UnixNano(), offset, limit, sortBy, sortDir, query, cfg.ShowHidden, cfg.HideCols)
	sum := md5.Sum([]byte(etagRaw))
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`

	entries, err := os.ReadDir(abs)
	if err != nil {
		return ListResult{}, err
	}

	q := strings.ToLower(strings.TrimSpace(query))
	folders := make([]Item, 0)
	files := make([]Item, 0)
	var fullSize int64
	totalFolders := 0
	totalFiles := 0

	for _, de := range entries {
		name := de.Name()
		if !cfg.ShowHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if sec.IsExcluded(name, cfg.ExcludeItems) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		isLink := info.Mode()&os.ModeSymlink != 0
		isDir := info.IsDir()
		linkTarget := ""
		if isLink {
			if tgt, err := os.Readlink(filepath.Join(abs, name)); err == nil {
				linkTarget = tgt
			}
			if st, err := os.Stat(filepath.Join(abs, name)); err == nil && st.IsDir() {
				isDir = true
			}
		}

		if isDir {
			totalFolders++
		} else {
			totalFiles++
			fullSize += info.Size()
		}

		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}

		itemRel := name
		if clean != "" {
			itemRel = path.Join(clean, name)
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		sizeVal := info.Size()
		sizeTxt := FormatSize(sizeVal)
		if isDir {
			sizeVal = 0
			sizeTxt = "Folder"
		}
		item := Item{
			Name:       name,
			Rel:        itemRel,
			IsDir:      isDir,
			IsLink:     isLink,
			LinkTarget: linkTarget,
			Size:       sizeVal,
			SizeText:   sizeTxt,
			ModUnix:    info.ModTime().Unix(),
			ModShort:   info.ModTime().Format("02/01/06 15:04"),
			Perms:      fmt.Sprintf("%04o", info.Mode().Perm()),
			Ext:        ext,
			Category:   CategoryFor(name, isDir),
		}
		if !cfg.HideCols {
			item.Owner = s.owners.Lookup(info)
		}
		if isDir {
			folders = append(folders, item)
		} else {
			files = append(files, item)
		}
	}

	s.sizeMu.Lock()
	s.sizeCache[abs] = sizeEntry{modNano: dirInfo.ModTime().UnixNano(), size: fullSize}
	s.sizeMu.Unlock()

	sortSlice(folders, sortBy, sortDir)
	sortSlice(files, sortBy, sortDir)

	all := make([]Item, 0, len(folders)+len(files))
	all = append(all, folders...)
	all = append(all, files...)

	total := len(all)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := all[offset:end]

	parent, hasParent := sec.ParentRel(clean)
	return ListResult{
		Path:         clean,
		Parent:       parent,
		HasParent:    hasParent,
		Items:        page,
		Offset:       offset,
		Limit:        limit,
		Total:        total,
		TotalFiles:   totalFiles,
		TotalFolders: totalFolders,
		FullSize:     fullSize,
		FullSizeText: FormatSize(fullSize),
		HasMore:      end < total,
		ETag:         etag,
	}, nil
}

func sortSlice(items []Item, sortBy, sortDir string) {
	desc := sortDir == "desc"
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		var less bool
		switch sortBy {
		case "size":
			if a.Size == b.Size {
				less = natLess(a.Name, b.Name)
			} else {
				less = a.Size < b.Size
			}
		case "mod":
			if a.ModUnix == b.ModUnix {
				less = natLess(a.Name, b.Name)
			} else {
				less = a.ModUnix < b.ModUnix
			}
		case "perms":
			if a.Perms == b.Perms {
				less = natLess(a.Name, b.Name)
			} else {
				less = a.Perms < b.Perms
			}
		case "owner":
			if a.Owner == b.Owner {
				less = natLess(a.Name, b.Name)
			} else {
				less = a.Owner < b.Owner
			}
		default:
			less = natLess(a.Name, b.Name)
		}
		if desc {
			return !less
		}
		return less
	})
}

func natLess(a, b string) bool {
	al, bl := strings.ToLower(a), strings.ToLower(b)
	ia, ib := 0, 0
	for ia < len(al) && ib < len(bl) {
		da := al[ia] >= '0' && al[ia] <= '9'
		db := bl[ib] >= '0' && bl[ib] <= '9'
		if da && db {
			ea, eb := ia, ib
			for ea < len(al) && al[ea] >= '0' && al[ea] <= '9' {
				ea++
			}
			for eb < len(bl) && bl[eb] >= '0' && bl[eb] <= '9' {
				eb++
			}
			sa := strings.TrimLeft(al[ia:ea], "0")
			sb := strings.TrimLeft(bl[ib:eb], "0")
			if len(sa) != len(sb) {
				return len(sa) < len(sb)
			}
			if sa != sb {
				return sa < sb
			}
			ia, ib = ea, eb
			continue
		}
		if al[ia] != bl[ib] {
			return al[ia] < bl[ib]
		}
		ia++
		ib++
	}
	return len(al) < len(bl)
}

func (s *Service) Names(rel string) ([]string, error) {
	cfg := s.cfg.Get()
	abs, _, err := sec.Resolve(cfg.RootPath, rel)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, de := range entries {
		n := de.Name()
		if !cfg.ShowHidden && strings.HasPrefix(n, ".") {
			continue
		}
		if sec.IsExcluded(n, cfg.ExcludeItems) {
			continue
		}
		names = append(names, n)
	}
	return names, nil
}

func (s *Service) Dirs(rel string) ([]string, string, string, bool, error) {
	cfg := s.cfg.Get()
	abs, clean, err := sec.Resolve(cfg.RootPath, rel)
	if err != nil {
		return nil, "", "", false, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, "", "", false, err
	}
	dirs := make([]string, 0)
	for _, de := range entries {
		n := de.Name()
		if !cfg.ShowHidden && strings.HasPrefix(n, ".") {
			continue
		}
		if sec.IsExcluded(n, cfg.ExcludeItems) {
			continue
		}
		if de.IsDir() {
			dirs = append(dirs, n)
		} else if de.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(abs, n)); err == nil && st.IsDir() {
				dirs = append(dirs, n)
			}
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return natLess(dirs[i], dirs[j]) })
	parent, hasParent := sec.ParentRel(clean)
	return dirs, clean, parent, hasParent, nil
}

func (s *Service) Create(rel, itemType, name string) error {
	cfg := s.cfg.Get()
	name = strings.TrimSpace(name)
	if !sec.ValidName(name) {
		return errors.New("invalid item name")
	}
	absDir, _, err := sec.Resolve(cfg.RootPath, rel)
	if err != nil {
		return err
	}
	target := filepath.Join(absDir, name)
	mode := s.cfg.DefaultMode()
	if itemType == "file" {
		if !sec.AllowedExt(name, cfg.AllowedFileExt) {
			return errors.New("file extension is not allowed")
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		f.Close()
		_ = os.Chmod(target, mode)
	} else {
		if _, err := os.Stat(target); err == nil {
			return errors.New("folder already exists")
		}
		if err := os.MkdirAll(target, mode); err != nil {
			return err
		}
		_ = os.Chmod(target, mode)
	}
	s.Invalidate(absDir)
	return nil
}

func (s *Service) Rename(rel, from, to string) error {
	cfg := s.cfg.Get()
	to = strings.TrimSpace(to)
	if !sec.ValidName(from) || !sec.ValidName(to) {
		return errors.New("invalid file or folder name")
	}
	absDir, _, err := sec.Resolve(cfg.RootPath, rel)
	if err != nil {
		return err
	}
	oldPath := filepath.Join(absDir, from)
	newPath := filepath.Join(absDir, to)
	info, err := os.Lstat(oldPath)
	if err != nil {
		return err
	}
	if !info.IsDir() && !sec.AllowedExt(to, cfg.AllowedFileExt) {
		return errors.New("file extension is not allowed")
	}
	if _, err := os.Lstat(newPath); err == nil {
		return errors.New("destination name already exists")
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return err
	}
	s.Invalidate(absDir)
	return nil
}

func (s *Service) Delete(rel string, names []string) (int, error) {
	cfg := s.cfg.Get()
	absRoot := filepath.Clean(cfg.RootPath)
	absDir, _, err := sec.Resolve(cfg.RootPath, rel)
	if err != nil {
		return 0, err
	}
	deleted := 0
	var firstErr error
	for _, n := range names {
		if !sec.ValidName(n) {
			firstErr = errors.New("invalid item name")
			continue
		}
		target := filepath.Join(absDir, n)
		if filepath.Clean(target) == absRoot {
			firstErr = errors.New("cannot delete root directory")
			continue
		}
		if err := os.RemoveAll(target); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		deleted++
	}
	s.Invalidate(absDir)
	return deleted, firstErr
}

func (s *Service) CopyOrMove(srcRel string, names []string, destRel string, move bool) (int, error) {
	cfg := s.cfg.Get()
	srcDir, _, err := sec.Resolve(cfg.RootPath, srcRel)
	if err != nil {
		return 0, err
	}
	destDir, _, err := sec.Resolve(cfg.RootPath, destRel)
	if err != nil {
		return 0, err
	}
	defaultMode := s.cfg.DefaultMode()
	if err := os.MkdirAll(destDir, defaultMode); err != nil {
		return 0, err
	}
	done := 0
	var firstErr error
	for _, n := range names {
		if !sec.ValidName(n) {
			firstErr = errors.New("invalid item name")
			continue
		}
		from := filepath.Join(srcDir, n)
		to := filepath.Join(destDir, n)
		if filepath.Clean(from) == filepath.Clean(to) {
			if move {
				if firstErr == nil {
					firstErr = errors.New("source and destination are identical")
				}
				continue
			}
			to = uniqueDupPath(from)
		}
		if strings.HasPrefix(filepath.Clean(to), filepath.Clean(from)+string(filepath.Separator)) {
			if firstErr == nil {
				firstErr = errors.New("cannot copy/move folder into itself")
			}
			continue
		}
		if move {
			if err := moveEntry(from, to, defaultMode); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		} else {
			if err := copyEntry(from, to, defaultMode); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		}
		done++
	}
	s.Invalidate(srcDir)
	s.Invalidate(destDir)
	return done, firstErr
}

func uniqueDupPath(orig string) string {
	dir := filepath.Dir(orig)
	base := filepath.Base(orig)
	ext := filepath.Ext(base)
	info, err := os.Lstat(orig)
	if err == nil && info.IsDir() {
		ext = ""
	}
	stem := strings.TrimSuffix(base, ext)
	cand := filepath.Join(dir, stem+"-"+time.Now().Format("20060102150405")+ext)
	for i := 0; i < 100; i++ {
		if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
			return cand
		}
		cand = filepath.Join(dir, fmt.Sprintf("%s-copy%d%s", stem, i+1, ext))
	}
	return cand
}

func moveEntry(src, dst string, defaultMode os.FileMode) error {
	if _, err := os.Lstat(dst); err == nil {
		return errors.New("destination already exists")
	}
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if errors.Is(err, syscall.EXDEV) {
		if err := copyEntry(src, dst, defaultMode); err != nil {
			return err
		}
		return os.RemoveAll(src)
	}
	return err
}

func copyEntry(src, dst string, defaultMode os.FileMode) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		tgt, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(tgt, dst)
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, de := range entries {
			if err := copyEntry(filepath.Join(src, de.Name()), filepath.Join(dst, de.Name()), defaultMode); err != nil {
				return err
			}
		}
		_ = os.Chmod(dst, info.Mode().Perm())
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, defaultMode)
	if err != nil {
		return err
	}
	buf := make([]byte, 32*1024)
	if _, err := io.CopyBuffer(out, in, buf); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	_ = os.Chmod(dst, defaultMode)
	return nil
}

func FormatSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	val := float64(size) / 1024
	i := 0
	for val >= 1024 && i < len(units)-1 {
		val /= 1024
		i++
	}
	return fmt.Sprintf("%.2f %s", val, units[i])
}

func CategoryFor(name string, isDir bool) string {
	if isDir {
		return "folder"
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	switch ext {
	case "jpg", "jpeg", "png", "gif", "webp", "bmp", "ico", "svg", "avif":
		return "image"
	case "mp3", "wav", "ogg", "m4a", "flac", "aac":
		return "audio"
	case "mp4", "mkv", "webm", "avi", "mov", "m4v", "3gp":
		return "video"
	case "zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar":
		return "archive"
	case "go", "php", "js", "ts", "py", "sh", "c", "cpp", "rs", "json", "yaml", "yml", "xml", "html", "htm", "css", "sql", "lua":
		return "code"
	case "txt", "md", "log", "conf", "ini", "toml", "cfg", "csv":
		return "text"
	default:
		return "file"
	}
}
