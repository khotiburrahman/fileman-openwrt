package transfer

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/sec"
)

func HandleChunkUpload(cfg config.Config, r *http.Request) (map[string]any, error) {
	maxPart := cfg.ChunkSize + 2*1024*1024
	if err := r.ParseMultipartForm(4 * 1024 * 1024); err != nil {
		return nil, fmt.Errorf("form upload tidak valid: %w", err)
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	dirRel := r.FormValue("p")
	rawName := r.FormValue("name")
	uploadID := r.FormValue("upload_id")
	index, err := strconv.Atoi(r.FormValue("index"))
	if err != nil || index < 0 {
		return nil, errors.New("index chunk tidak valid")
	}
	total, err := strconv.Atoi(r.FormValue("total"))
	if err != nil || total < 1 || index >= total {
		return nil, errors.New("total chunk tidak valid")
	}

	validName, err := sec.ValidateName(rawName)
	if err != nil {
		return nil, err
	}
	if !sec.ExtAllowed(validName, cfg.AllowedUploadExt) {
		return nil, errors.New("ekstensi upload tidak diizinkan")
	}
	dirAbs, cleanDir, err := sec.ResolvePath(cfg.RootPath, dirRel)
	if err != nil {
		return nil, err
	}

	relDir := strings.TrimSpace(r.FormValue("rel_dir"))
	targetAbs := dirAbs
	targetClean := cleanDir
	if relDir != "" {
		subClean := sec.CleanRel(relDir)
		if subClean != "" {
			joined, jerr := sec.JoinUnder(dirAbs, subClean)
			if jerr != nil {
				return nil, jerr
			}
			dirMode, merr := config.ParseOctalMode(cfg.DefaultChmod)
			if merr != nil {
				dirMode = 0755
			}
			dirMode |= 0755
			if mkerr := os.MkdirAll(joined, dirMode); mkerr != nil {
				return nil, mkerr
			}
			// Pastikan chmod +x diterapkan pada setiap subfolder yang baru dibuat.
			cur := joined
			for len(cur) > len(dirAbs) {
				_ = os.Chmod(cur, dirMode)
				cur = filepath.Dir(cur)
			}
			targetAbs = joined
			if targetClean != "" {
				targetClean = path.Join(targetClean, subClean)
			} else {
				targetClean = subClean
			}
		}
	}

	chunkFile, _, err := r.FormFile("chunk")
	if err != nil {
		return nil, errors.New("field chunk tidak ditemukan")
	}
	defer chunkFile.Close()

	sum := sha1.Sum([]byte(uploadID + "|" + validName))
	partPath := filepath.Join(targetAbs, ".fileman_part_"+hex.EncodeToString(sum[:8])+".part")
	flag := os.O_CREATE | os.O_WRONLY
	if index == 0 {
		flag |= os.O_TRUNC
	} else {
		flag |= os.O_APPEND
	}
	out, err := os.OpenFile(partPath, flag, 0600)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(out, io.LimitReader(chunkFile, maxPart))
	cerr := out.Close()
	if err != nil {
		return nil, err
	}
	if cerr != nil {
		return nil, cerr
	}
	st, err := os.Stat(partPath)
	if err != nil {
		return nil, err
	}
	if st.Size() > cfg.MaxUploadSize {
		_ = os.Remove(partPath)
		return nil, errors.New("ukuran file melebihi max_upload_size")
	}

	if index+1 < total {
		return map[string]any{
			"done":     false,
			"index":    index,
			"received": n,
			"size":     st.Size(),
		}, nil
	}

	mode, err := config.ParseOctalMode(cfg.DefaultChmod)
	if err != nil {
		mode = 0755
	}
	fileMode := mode | 0111
	finalAbs := filepath.Join(targetAbs, validName)
	if err := os.Chmod(partPath, fileMode); err != nil {
		return nil, err
	}
	if err := os.Rename(partPath, finalAbs); err != nil {
		return nil, err
	}
	finalRel := validName
	if targetClean != "" {
		finalRel = path.Join(targetClean, validName)
	}
	return map[string]any{
		"done": true,
		"path": finalRel,
		"name": validName,
		"size": st.Size(),
	}, nil
}

func UploadFromURL(ctx context.Context, cfg config.Config, dirRel, rawURL, customName string) (map[string]any, error) {
	u, err := sec.ValidateRemoteURL(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	dirAbs, cleanDir, err := sec.ResolvePath(cfg.RootPath, dirRel)
	if err != nil {
		return nil, err
	}

	client := &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("terlalu banyak redirect")
			}
			_, err := sec.ValidateRemoteURL(req.Context(), req.URL.String())
			return err
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("server remote membalas HTTP %d", resp.StatusCode)
	}

	name := strings.TrimSpace(customName)
	if name == "" {
		name = path.Base(u.Path)
		if decoded, e := url.PathUnescape(name); e == nil {
			name = decoded
		}
		if name == "" || name == "/" || name == "." {
			name = "download.bin"
		}
	}
	validName, err := sec.ValidateName(name)
	if err != nil {
		return nil, err
	}
	if !sec.ExtAllowed(validName, cfg.AllowedUploadExt) {
		return nil, errors.New("ekstensi file remote tidak diizinkan")
	}

	tmp, err := os.CreateTemp(dirAbs, ".url-*.part")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	written, err := io.Copy(tmp, io.LimitReader(resp.Body, cfg.MaxUploadSize+1))
	cerr := tmp.Close()
	if err != nil {
		return nil, err
	}
	if cerr != nil {
		return nil, cerr
	}
	if written > cfg.MaxUploadSize {
		return nil, errors.New("ukuran file melebihi max_upload_size")
	}
	mode, err := config.ParseOctalMode(cfg.DefaultChmod)
	if err != nil {
		mode = 0755
	}
	fileMode := mode | 0111
	if err := os.Chmod(tmpName, fileMode); err != nil {
		return nil, err
	}
	finalAbs := filepath.Join(dirAbs, validName)
	if err := os.Rename(tmpName, finalAbs); err != nil {
		return nil, err
	}
	cleanup = false
	finalRel := validName
	if cleanDir != "" {
		finalRel = path.Join(cleanDir, validName)
	}
	return map[string]any{
		"name": validName,
		"path": finalRel,
		"size": written,
	}, nil
}

func ServeFile(w http.ResponseWriter, r *http.Request, cfg config.Config, rel string, download bool) error {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("tidak dapat mengunduh direktori secara langsung")
	}
	f, err := os.Open(abs)
	if err != nil {
		return err
	}
	defer f.Close()

	name := filepath.Base(abs)
	if download {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
	} else {
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".html", ".htm", ".xhtml", ".svg", ".xml", ".js", ".mjs":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		default:
			if ct := mime.TypeByExtension(ext); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}
	http.ServeContent(w, r, name, info.ModTime(), f)
	return nil
}

func ServeZipDir(w http.ResponseWriter, r *http.Request, cfg config.Config, rel string) error {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("target bukan direktori")
	}
	baseName := filepath.Base(abs)
	if baseName == "" || baseName == string(os.PathSeparator) {
		baseName = "root"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": baseName + ".zip"}))
	w.Header().Set("X-Content-Type-Options", "nosniff")

	zw := zip.NewWriter(w)
	defer zw.Close()

	baseDir := filepath.Dir(abs)
	return filepath.Walk(abs, func(cur string, fi os.FileInfo, werr error) error {
		if werr != nil {
			return nil
		}
		if cur != abs && fi.IsDir() && (cur == "/proc" || cur == "/sys" || cur == "/dev") {
			return filepath.SkipDir
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		arcName, err := filepath.Rel(baseDir, cur)
		if err != nil {
			return nil
		}
		arcName = filepath.ToSlash(arcName)
		hdr, err := zip.FileInfoHeader(fi)
		if err != nil {
			return nil
		}
		if fi.IsDir() {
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
			return nil
		}
		_, cerr := io.Copy(fw, in)
		_ = in.Close()
		return cerr
	})
}
