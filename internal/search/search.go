package search

import (
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/sec"
)

type Hit struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Dir   string `json:"dir"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size"`
}

func Find(cfg config.Config, startRel, query string, limit, maxDepth int) ([]Hit, bool, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return []Hit{}, false, nil
	}
	absRoot, cleanStart, err := sec.ResolvePath(cfg.RootPath, startRel)
	if err != nil {
		return nil, false, err
	}
	if limit <= 0 || limit > 300 {
		limit = 100
	}
	if maxDepth <= 0 || maxDepth > 12 {
		maxDepth = 6
	}

	var hits []Hit
	truncated := false
	stopErr := errors.New("stop")

	err = filepath.WalkDir(absRoot, func(cur string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if cur == absRoot {
			return nil
		}
		relToStart, err := filepath.Rel(absRoot, cur)
		if err != nil {
			return nil
		}
		depth := strings.Count(filepath.ToSlash(relToStart), "/") + 1
		name := d.Name()
		if !cfg.ShowHidden && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if sec.IsExcluded(name, cfg.ExcludeItems) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && (cur == "/proc" || cur == "/sys" || cur == "/dev") {
			return filepath.SkipDir
		}
		if strings.Contains(strings.ToLower(name), q) {
			itemRel := filepath.ToSlash(relToStart)
			if cleanStart != "" {
				itemRel = path.Join(cleanStart, itemRel)
			}
			dirRel := path.Dir(itemRel)
			if dirRel == "." {
				dirRel = ""
			}
			var sz int64
			if !d.IsDir() {
				if info, ie := d.Info(); ie == nil {
					sz = info.Size()
				}
			}
			hits = append(hits, Hit{
				Name:  name,
				Path:  itemRel,
				Dir:   dirRel,
				IsDir: d.IsDir(),
				Size:  sz,
			})
			if len(hits) >= limit {
				truncated = true
				return stopErr
			}
		}
		if d.IsDir() && depth >= maxDepth {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil && !errors.Is(err, stopErr) {
		return nil, truncated, err
	}
	if hits == nil {
		hits = []Hit{}
	}
	return hits, truncated, nil
}