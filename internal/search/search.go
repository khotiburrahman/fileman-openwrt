package search

import (
	"bufio"
	"bytes"
	"errors"
	"io/fs"
	"os"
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

type GrepHit struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Dir     string `json:"dir"`
	Line    int    `json:"line"`
	Preview string `json:"preview"`
}

func Grep(cfg config.Config, startRel, query string, matchCase bool, limit, maxDepth int) ([]GrepHit, bool, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []GrepHit{}, false, nil
	}
	needle := q
	if !matchCase {
		needle = strings.ToLower(q)
	}
	absRoot, cleanStart, err := sec.ResolvePath(cfg.RootPath, startRel)
	if err != nil {
		return nil, false, err
	}
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	if maxDepth <= 0 || maxDepth > 10 {
		maxDepth = 5
	}

	var hits []GrepHit
	truncated := false
	stopErr := errors.New("stop")

	err = filepath.WalkDir(absRoot, func(cur string, d fs.DirEntry, werr error) error {
		if werr != nil || cur == absRoot {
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
		if d.IsDir() {
			if cur == "/proc" || cur == "/sys" || cur == "/dev" || depth >= maxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ie := d.Info()
		if ie != nil || info.Size() > 2*1024*1024 || info.Size() == 0 {
			return nil
		}
		f, oerr := os.Open(cur)
		if oerr != nil {
			return nil
		}
		probe := make([]byte, 512)
		nProbe, _ := f.Read(probe)
		if bytes.IndexByte(probe[:nProbe], 0) >= 0 {
			_ = f.Close()
			return nil
		}
		_, _ = f.Seek(0, 0)

		itemRel := filepath.ToSlash(relToStart)
		if cleanStart != "" {
			itemRel = path.Join(cleanStart, itemRel)
		}
		dirRel := path.Dir(itemRel)
		if dirRel == "." {
			dirRel = ""
		}

		br := bufio.NewReaderSize(f, 32*1024)
		lineNo := 0
		for {
			raw, rerr := br.ReadString('\n')
			if len(raw) > 0 {
				lineNo++
				line := strings.TrimRight(raw, "\r\n")
				hay := line
				if !matchCase {
					hay = strings.ToLower(line)
				}
				if strings.Contains(hay, needle) {
					preview := strings.TrimSpace(line)
					if len(preview) > 140 {
						preview = preview[:140] + "..."
					}
					hits = append(hits, GrepHit{
						Name:    name,
						Path:    itemRel,
						Dir:     dirRel,
						Line:    lineNo,
						Preview: preview,
					})
					if len(hits) >= limit {
						_ = f.Close()
						truncated = true
						return stopErr
					}
				}
			}
			if rerr != nil {
				break
			}
		}
		_ = f.Close()
		return nil
	})
	if err != nil && !errors.Is(err, stopErr) {
		return nil, truncated, err
	}
	if hits == nil {
		hits = []GrepHit{}
	}
	return hits, truncated, nil
}
