package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/sec"
)

type EntryInfo struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}

func Pack(cfg config.Config, dirRel string, items []string, outName, format string) (string, int64, error) {
	if len(items) == 0 {
		return "", 0, errors.New("tidak ada item dipilih")
	}
	dirAbs, cleanDir, err := sec.ResolvePath(cfg.RootPath, dirRel)
	if err != nil {
		return "", 0, err
	}
	validName, err := sec.ValidateName(outName)
	if err != nil {
		return "", 0, err
	}
	format = strings.ToLower(strings.TrimSpace(format))
	switch format {
	case "zip":
		if !strings.HasSuffix(strings.ToLower(validName), ".zip") {
			validName += ".zip"
		}
	case "tar":
		if !strings.HasSuffix(strings.ToLower(validName), ".tar") {
			validName += ".tar"
		}
	case "targz", "tgz", "tar.gz":
		format = "targz"
		low := strings.ToLower(validName)
		if !strings.HasSuffix(low, ".tar.gz") && !strings.HasSuffix(low, ".tgz") {
			validName += ".tar.gz"
		}
	default:
		return "", 0, errors.New("format arsip harus zip, tar, atau targz")
	}

	outAbs := filepath.Join(dirAbs, validName)
	tmp, err := os.CreateTemp(dirAbs, ".arch-*.tmp")
	if err != nil {
		return "", 0, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	var packErr error
	if format == "zip" {
		packErr = writeZip(tmp, cfg, items)
	} else {
		packErr = writeTar(tmp, cfg, items, format == "targz")
	}
	cerr := tmp.Close()
	if packErr != nil {
		return "", 0, packErr
	}
	if cerr != nil {
		return "", 0, cerr
	}
	_ = os.Chmod(tmpName, 0644)
	if err := os.Rename(tmpName, outAbs); err != nil {
		return "", 0, err
	}
	cleanup = false

	st, _ := os.Stat(outAbs)
	var size int64
	if st != nil {
		size = st.Size()
	}
	outRel := validName
	if cleanDir != "" {
		outRel = path.Join(cleanDir, validName)
	}
	return outRel, size, nil
}

func writeZip(w io.Writer, cfg config.Config, items []string) error {
	zw := zip.NewWriter(w)
	for _, rel := range items {
		srcAbs, _, err := sec.ResolvePath(cfg.RootPath, rel)
		if err != nil {
			_ = zw.Close()
			return err
		}
		baseDir := filepath.Dir(srcAbs)
		err = filepath.Walk(srcAbs, func(cur string, info os.FileInfo, werr error) error {
			if werr != nil {
				return werr
			}
			arcName, err := filepath.Rel(baseDir, cur)
			if err != nil {
				return err
			}
			arcName = filepath.ToSlash(arcName)
			hdr, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			if info.IsDir() {
				hdr.Name = arcName + "/"
				_, err = zw.CreateHeader(hdr)
				return err
			}
			hdr.Name = arcName
			hdr.Method = zip.Deflate
			fw, err := zw.CreateHeader(hdr)
			if err != nil {
				return err
			}
			in, err := os.Open(cur)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(fw, in)
			_ = in.Close()
			return cerr
		})
		if err != nil {
			_ = zw.Close()
			return err
		}
	}
	return zw.Close()
}

func writeTar(w io.Writer, cfg config.Config, items []string, useGzip bool) error {
	var out io.Writer = w
	var gw *gzip.Writer
	if useGzip {
		gw = gzip.NewWriter(w)
		out = gw
	}
	tw := tar.NewWriter(out)
	for _, rel := range items {
		srcAbs, _, err := sec.ResolvePath(cfg.RootPath, rel)
		if err != nil {
			_ = tw.Close()
			if gw != nil {
				_ = gw.Close()
			}
			return err
		}
		baseDir := filepath.Dir(srcAbs)
		err = filepath.Walk(srcAbs, func(cur string, info os.FileInfo, werr error) error {
			if werr != nil {
				return werr
			}
			link := ""
			if info.Mode()&os.ModeSymlink != 0 {
				link, _ = os.Readlink(cur)
			}
			hdr, err := tar.FileInfoHeader(info, link)
			if err != nil {
				return err
			}
			arcName, err := filepath.Rel(baseDir, cur)
			if err != nil {
				return err
			}
			hdr.Name = filepath.ToSlash(arcName)
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if info.Mode().IsRegular() {
				in, err := os.Open(cur)
				if err != nil {
					return err
				}
				_, cerr := io.Copy(tw, in)
				_ = in.Close()
				return cerr
			}
			return nil
		})
		if err != nil {
			_ = tw.Close()
			if gw != nil {
				_ = gw.Close()
			}
			return err
		}
	}
	if err := tw.Close(); err != nil {
		if gw != nil {
			_ = gw.Close()
		}
		return err
	}
	if gw != nil {
		return gw.Close()
	}
	return nil
}

func ListContents(cfg config.Config, rel string, maxItems int) ([]EntryInfo, error) {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return nil, err
	}
	if maxItems <= 0 {
		maxItems = 500
	}
	low := strings.ToLower(abs)
	if strings.HasSuffix(low, ".zip") {
		zr, err := zip.OpenReader(abs)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		out := make([]EntryInfo, 0, minInt(len(zr.File), maxItems))
		for i, f := range zr.File {
			if i >= maxItems {
				break
			}
			out = append(out, EntryInfo{Name: f.Name, Size: int64(f.UncompressedSize64), IsDir: f.FileInfo().IsDir()})
		}
		return out, nil
	}
	if strings.HasSuffix(low, ".tar") || strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz") {
		f, err := os.Open(abs)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		var r io.Reader = f
		if strings.HasSuffix(low, ".gz") || strings.HasSuffix(low, ".tgz") {
			gr, err := gzip.NewReader(f)
			if err != nil {
				return nil, err
			}
			defer gr.Close()
			r = gr
		}
		tr := tar.NewReader(r)
		out := []EntryInfo{}
		for len(out) < maxItems {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			out = append(out, EntryInfo{Name: hdr.Name, Size: hdr.Size, IsDir: hdr.Typeflag == tar.TypeDir})
		}
		return out, nil
	}
	return nil, errors.New("format arsip tidak didukung")
}

func normArcPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "/")
	p = strings.TrimSuffix(p, "/")
	return path.Clean(p)
}

func shouldExtract(member string, selected []string) bool {
	if len(selected) == 0 {
		return true
	}
	m := normArcPath(member)
	if m == "." || m == "" {
		return false
	}
	for _, s := range selected {
		sel := normArcPath(s)
		if sel == "." || sel == "" {
			continue
		}
		if m == sel || strings.HasPrefix(m, sel+"/") {
			return true
		}
	}
	return false
}

func Unpack(cfg config.Config, rel string, toFolder bool, selected []string) (string, int, error) {
	abs, cleanRel, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return "", 0, err
	}
	targetDir := filepath.Dir(abs)
	outRelDir := path.Dir(cleanRel)
	if outRelDir == "." {
		outRelDir = ""
	}
	if toFolder {
		base := filepath.Base(abs)
		for _, sfx := range []string{".tar.gz", ".tgz", ".tar", ".zip"} {
			if strings.HasSuffix(strings.ToLower(base), sfx) {
				base = base[:len(base)-len(sfx)]
				break
			}
		}
		if base == "" {
			base = "extracted"
		}
		targetDir = filepath.Join(targetDir, base)
		if err := os.MkdirAll(targetDir, 0755); err != nil {
			return "", 0, err
		}
		if outRelDir == "" {
			outRelDir = base
		} else {
			outRelDir = path.Join(outRelDir, base)
		}
	}

	low := strings.ToLower(abs)
	var count int
	if strings.HasSuffix(low, ".zip") {
		count, err = extractZip(abs, targetDir, selected)
	} else if strings.HasSuffix(low, ".tar") || strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz") {
		count, err = extractTar(abs, targetDir, strings.HasSuffix(low, ".gz") || strings.HasSuffix(low, ".tgz"), selected)
	} else {
		return "", 0, errors.New("format arsip tidak didukung")
	}
	if err != nil {
		return "", count, err
	}
	return outRelDir, count, nil
}

func extractZip(src, dstDir string, selected []string) (int, error) {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return 0, err
	}
	defer zr.Close()
	count := 0
	for _, f := range zr.File {
		if !shouldExtract(f.Name, selected) {
			continue
		}
		dst, err := sec.JoinUnder(dstDir, f.Name)
		if err != nil {
			return count, fmt.Errorf("%s: %w", f.Name, err)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, f.Mode().Perm()|0700); err != nil {
				return count, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return count, err
		}
		rc, err := f.Open()
		if err != nil {
			return count, err
		}
		mode := f.Mode().Perm()
		if mode == 0 {
			mode = 0644
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			_ = rc.Close()
			return count, err
		}
		_, cerr := io.Copy(out, rc)
		_ = rc.Close()
		if oerr := out.Close(); cerr == nil {
			cerr = oerr
		}
		if cerr != nil {
			return count, cerr
		}
		count++
	}
	return count, nil
}

func extractTar(src, dstDir string, useGzip bool, selected []string) (int, error) {
	f, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var r io.Reader = f
	if useGzip {
		gr, err := gzip.NewReader(f)
		if err != nil {
			return 0, err
		}
		defer gr.Close()
		r = gr
	}
	tr := tar.NewReader(r)
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return count, err
		}
		if hdr.Name == "." || hdr.Name == "./" {
			continue
		}
		if !shouldExtract(hdr.Name, selected) {
			continue
		}
		dst, err := sec.JoinUnder(dstDir, hdr.Name)
		if err != nil {
			return count, fmt.Errorf("%s: %w", hdr.Name, err)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, os.FileMode(hdr.Mode).Perm()|0700); err != nil {
				return count, err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
				return count, err
			}
			mode := os.FileMode(hdr.Mode).Perm()
			if mode == 0 {
				mode = 0644
			}
			out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return count, err
			}
			_, cerr := io.Copy(out, tr)
			if oerr := out.Close(); cerr == nil {
				cerr = oerr
			}
			if cerr != nil {
				return count, cerr
			}
			count++
		}
	}
	return count, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
