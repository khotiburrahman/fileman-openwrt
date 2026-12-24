package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/khotiburrahman/fileman-openwrt/internal/archive"
	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/editor"
	fsops "github.com/khotiburrahman/fileman-openwrt/internal/fs"
	"github.com/khotiburrahman/fileman-openwrt/internal/perms"
	"github.com/khotiburrahman/fileman-openwrt/internal/registry"
	"github.com/khotiburrahman/fileman-openwrt/internal/search"
	"github.com/khotiburrahman/fileman-openwrt/internal/sec"
	"github.com/khotiburrahman/fileman-openwrt/internal/transfer"
)

type Server struct {
	store  *config.Store
	reg    *registry.Registry
	web    fs.FS
	procMu sync.Mutex
	procs  map[string]context.CancelFunc
}

func New(store *config.Store, reg *registry.Registry, webFS fs.FS) *Server {
	return &Server{
		store: store,
		reg:   reg,
		web:   webFS,
		procs: map[string]context.CancelFunc{},
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/v1/modules", s.handleModules)
	mux.HandleFunc("/api/v1/fs/list", s.handleList)
	mux.HandleFunc("/api/v1/fs/names", s.handleNames)
	mux.HandleFunc("/api/v1/fs/dirs", s.handleDirs)
	mux.HandleFunc("/api/v1/fs/create", s.handleCreate)
	mux.HandleFunc("/api/v1/fs/symlink", s.handleSymlink)
	mux.HandleFunc("/api/v1/fs/checksum", s.handleChecksum)
	mux.HandleFunc("/api/v1/fs/du", s.handleDirSize)
	mux.HandleFunc("/api/v1/fs/batch-rename", s.handleBatchRename)
	mux.HandleFunc("/api/v1/fs/rename", s.handleRename)
	mux.HandleFunc("/api/v1/fs/copy", s.handleCopy)
	mux.HandleFunc("/api/v1/fs/delete", s.handleDelete)

	mux.HandleFunc("/api/v1/upload/chunk", s.handleUploadChunk)
	mux.HandleFunc("/api/v1/upload/url", s.handleUploadURL)
	mux.HandleFunc("/api/v1/dl", s.handleDownload)
	mux.HandleFunc("/api/v1/dl-zip", s.handleDownloadZip)
	mux.HandleFunc("/api/v1/raw", s.handleRaw)
	mux.HandleFunc("/api/v1/web/", s.handleWebPreview)

	mux.HandleFunc("/api/v1/view/meta", s.handleViewMeta)
	mux.HandleFunc("/api/v1/editor/read", s.handleEditorRead)
	mux.HandleFunc("/api/v1/editor/search", s.handleEditorSearch)
	mux.HandleFunc("/api/v1/editor/save", s.handleEditorSave)
	mux.HandleFunc("/api/v1/editor/backup", s.handleEditorBackup)
	mux.HandleFunc("/api/v1/editor/backups", s.handleEditorBackups)
	mux.HandleFunc("/api/v1/editor/restore", s.handleEditorRestore)
	mux.HandleFunc("/api/v1/editor/diff", s.handleEditorDiff)

	mux.HandleFunc("/api/v1/archive/pack", s.handleArchivePack)
	mux.HandleFunc("/api/v1/archive/unpack", s.handleArchiveUnpack)

	mux.HandleFunc("/api/v1/perms/chmod", s.handleChmod)
	mux.HandleFunc("/api/v1/perms/rchmod", s.handleRChmod)
	mux.HandleFunc("/api/v1/search", s.handleSearch)
	mux.HandleFunc("/api/v1/search/grep", s.handleGrep)
	mux.HandleFunc("/api/v1/settings", s.handleSettings)

	mux.HandleFunc("/api/v1/sys/info", s.handleSysInfo)
	mux.HandleFunc("/api/v1/sys/tail", s.handleTail)
	mux.HandleFunc("/api/v1/exec/run", s.handleExecRun)
	mux.HandleFunc("/api/v1/exec/kill", s.handleExecKill)

	s.reg.MountAll(mux)

	static := http.FileServer(http.FS(s.web))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeErr(w, http.StatusNotFound, "endpoint tidak ditemukan")
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		static.ServeHTTP(w, r)
	})

	return s.withSecurityHeaders(mux)
}

func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16*1024*1024))
	return dec.Decode(dst)
}

func (s *Server) requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		writeErr(w, http.StatusMethodNotAllowed, "method tidak diizinkan")
		return false
	}
	return true
}

func (s *Server) handleModules(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"modules":     s.reg.Infos(),
		"config_path": s.store.Path(),
	})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	res, err := fsops.List(s.store.Get(), q.Get("p"), offset, limit, q.Get("sort"), q.Get("dir"), q.Get("q"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("ETag", res.ETag)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == res.ETag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleNames(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	names, err := fsops.Names(s.store.Get(), q.Get("p"), q.Get("q"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "names": names})
}

func (s *Server) handleDirs(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	cur, parent, dirs, err := fsops.ListDirs(s.store.Get(), r.URL.Query().Get("p"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"path":   cur,
		"parent": parent,
		"dirs":   dirs,
	})
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
		Kind   string `json:"kind"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := fsops.Create(s.store.Get(), req.Parent, req.Name, req.Kind)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": created})
}

func (s *Server) handleSymlink(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
		Target string `json:"target"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := fsops.Symlink(s.store.Get(), req.Parent, req.Name, req.Target)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": created})
}

func (s *Server) handleChecksum(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	md5sum, sha256sum, sz, err := fsops.Checksum(s.store.Get(), r.URL.Query().Get("p"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"md5":    md5sum,
		"sha256": sha256sum,
		"size":   sz,
	})
}

func (s *Server) handleDirSize(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	sz, files, dirs, err := fsops.DirSize(s.store.Get(), r.URL.Query().Get("p"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"size":  sz,
		"files": files,
		"dirs":  dirs,
	})
}

func (s *Server) handleBatchRename(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Dir     string   `json:"dir"`
		Names   []string `json:"names"`
		Prefix  string   `json:"prefix"`
		Suffix  string   `json:"suffix"`
		Find    string   `json:"find"`
		Replace string   `json:"replace"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	done, errs := fsops.BatchRename(s.store.Get(), req.Dir, req.Names, req.Prefix, req.Suffix, req.Find, req.Replace)
	status := http.StatusOK
	if done == 0 && len(errs) > 0 {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{"ok": len(errs) == 0, "done": done, "errors": errs})
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Path    string `json:"path"`
		NewName string `json:"new_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	next, err := fsops.Rename(s.store.Get(), req.Path, req.NewName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": next})
}

func (s *Server) handleCopy(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Sources []string `json:"sources"`
		Dest    string   `json:"dest"`
		Move    bool     `json:"move"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	done, errs := fsops.CopyOrMove(s.store.Get(), req.Sources, req.Dest, req.Move)
	status := http.StatusOK
	if done == 0 && len(errs) > 0 {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{"ok": len(errs) == 0, "done": done, "errors": errs})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	deleted, errs := fsops.Delete(s.store.Get(), req.Paths)
	status := http.StatusOK
	if deleted == 0 && len(errs) > 0 {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{"ok": len(errs) == 0, "deleted": deleted, "errors": errs})
}

func (s *Server) handleUploadChunk(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	res, err := transfer.HandleChunkUpload(s.store.Get(), r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res["ok"] = true
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUploadURL(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Dir  string `json:"dir"`
		URL  string `json:"url"`
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := transfer.UploadFromURL(r.Context(), s.store.Get(), req.Dir, req.URL, req.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res["ok"] = true
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	if err := transfer.ServeFile(w, r, s.store.Get(), r.URL.Query().Get("p"), true); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) handleDownloadZip(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	if err := transfer.ServeZipDir(w, r, s.store.Get(), r.URL.Query().Get("p")); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) handleRaw(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	if err := transfer.ServeFile(w, r, s.store.Get(), r.URL.Query().Get("p"), false); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) handleWebPreview(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/api/v1/web/")
	if err := transfer.ServeWeb(w, r, s.store.Get(), rel); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) handleViewMeta(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	cfg := s.store.Get()
	rel := r.URL.Query().Get("p")
	abs, cleanRel, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := os.Stat(abs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ext := strings.ToLower(filepath.Ext(abs))
	mimeType := mime.TypeByExtension(ext)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	kind := "text"
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".ico":
		kind = "image"
	case ".mp4", ".webm", ".mkv", ".mov", ".m4v":
		kind = "video"
	case ".mp3", ".wav", ".ogg", ".m4a", ".flac":
		kind = "audio"
	case ".zip", ".tar", ".tgz", ".gz":
		if strings.HasSuffix(strings.ToLower(abs), ".zip") || strings.HasSuffix(strings.ToLower(abs), ".tar") || strings.HasSuffix(strings.ToLower(abs), ".tar.gz") || strings.HasSuffix(strings.ToLower(abs), ".tgz") {
			kind = "archive"
		}
	case ".pdf":
		kind = "pdf"
	}
	resp := map[string]any{
		"ok":       true,
		"path":     cleanRel,
		"name":     filepath.Base(abs),
		"size":     info.Size(),
		"mod_unix": info.ModTime().Unix(),
		"mime":     mimeType,
		"kind":     kind,
	}
	if kind == "archive" {
		if items, aerr := archive.ListContents(cfg, cleanRel, 500); aerr == nil {
			resp["entries"] = items
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleEditorRead(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	from, _ := strconv.Atoi(q.Get("from"))
	lines, _ := strconv.Atoi(q.Get("lines"))
	res, err := editor.ReadLines(s.store.Get(), q.Get("p"), from, lines)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleEditorSearch(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	matchCase := q.Get("case") == "1" || q.Get("case") == "true"
	wholeWord := q.Get("word") == "1" || q.Get("word") == "true"
	limit, _ := strconv.Atoi(q.Get("limit"))
	hits, err := editor.Search(s.store.Get(), q.Get("p"), q.Get("q"), matchCase, wholeWord, limit)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hits": hits})
}

func (s *Server) handleEditorSave(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
		Text string `json:"text"`
		From int    `json:"from"`
		To   int    `json:"to"`
		EOL  string `json:"eol"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sz, err := editor.Save(s.store.Get(), req.Path, req.Mode, req.Text, req.From, req.To, req.EOL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "size": sz})
}

func (s *Server) handleEditorBackup(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	bak, err := editor.Backup(s.store.Get(), req.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backup": bak})
}

func (s *Server) handleEditorBackups(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	list, err := editor.ListBackups(s.store.Get(), r.URL.Query().Get("p"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backups": list})
}

func (s *Server) handleEditorRestore(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Path   string `json:"path"`
		Backup string `json:"backup"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := editor.RestoreBackup(s.store.Get(), req.Path, req.Backup); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleEditorDiff(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	lines, added, removed, err := editor.DiffBackup(s.store.Get(), q.Get("p"), q.Get("backup"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"lines":   lines,
		"added":   added,
		"removed": removed,
	})
}

func (s *Server) handleArchivePack(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Dir    string   `json:"dir"`
		Items  []string `json:"items"`
		Name   string   `json:"name"`
		Format string   `json:"format"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	outRel, sz, err := archive.Pack(s.store.Get(), req.Dir, req.Items, req.Name, req.Format)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": outRel, "size": sz})
}

func (s *Server) handleArchiveUnpack(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Path     string   `json:"path"`
		ToFolder bool     `json:"to_folder"`
		Selected []string `json:"selected"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	outDir, count, err := archive.Unpack(s.store.Get(), req.Path, req.ToFolder, req.Selected)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dir": outDir, "extracted": count})
}

func (s *Server) handleChmod(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := perms.Chmod(s.store.Get(), req.Path, req.Mode); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRChmod(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Path        string `json:"path"`
		DirMode     string `json:"dir_mode"`
		FileMode    string `json:"file_mode"`
		ConfirmName string `json:"confirm_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := perms.RChmod(s.store.Get(), req.Path, req.DirMode, req.FileMode, req.ConfirmName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": updated})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	depth, _ := strconv.Atoi(q.Get("depth"))
	hits, truncated, err := search.Find(s.store.Get(), q.Get("p"), q.Get("q"), limit, depth)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hits": hits, "truncated": truncated})
}

func (s *Server) handleGrep(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	matchCase := q.Get("case") == "1" || q.Get("case") == "true"
	limit, _ := strconv.Atoi(q.Get("limit"))
	depth, _ := strconv.Atoi(q.Get("depth"))
	hits, truncated, err := search.Grep(s.store.Get(), q.Get("p"), q.Get("q"), matchCase, limit, depth)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hits": hits, "truncated": truncated})
}

func (s *Server) handleSysInfo(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	var memTotalKB, memAvailKB int64
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 2 {
				continue
			}
			val, _ := strconv.ParseInt(fields[1], 10, 64)
			switch fields[0] {
			case "MemTotal:":
				memTotalKB = val
			case "MemAvailable:":
				memAvailKB = val
			case "MemFree:":
				if memAvailKB == 0 {
					memAvailKB = val
				}
			}
		}
	}
	cfg := s.store.Get()
	diskOut := ""
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "df", "-h", cfg.RootPath).Output(); err == nil {
		diskOut = strings.TrimSpace(string(out))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"mem_total_kb": memTotalKB,
		"mem_avail_kb": memAvailKB,
		"disk":         diskOut,
	})
}

func (s *Server) handleTail(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodGet) {
		return
	}
	cfg := s.store.Get()
	abs, _, err := sec.ResolvePath(cfg.RootPath, r.URL.Query().Get("p"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	nLines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	if nLines <= 0 || nLines > 500 {
		nLines = 100
	}
	info, err := os.Stat(abs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if info.IsDir() {
		writeErr(w, http.StatusBadRequest, "target adalah direktori")
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	defer f.Close()

	const maxRead int64 = 128 * 1024
	start := info.Size() - maxRead
	if start < 0 {
		start = 0
	}
	_, _ = f.Seek(start, io.SeekStart)
	buf, err := io.ReadAll(f)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	lines := strings.Split(strings.ReplaceAll(string(buf), "\r\n", "\n"), "\n")
	if len(lines) > nLines {
		lines = lines[len(lines)-nLines:]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"size": info.Size(),
		"text": strings.Join(lines, "\n"),
	})
}

func (s *Server) handleExecRun(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ID   string `json:"id"`
		Path string `json:"path"`
		Args string `json:"args"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := s.store.Get()
	abs, _, err := sec.ResolvePath(cfg.RootPath, req.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := os.Stat(abs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if info.IsDir() {
		writeErr(w, http.StatusBadRequest, "tidak bisa menjalankan direktori")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	id := strings.TrimSpace(req.ID)
	if id != "" {
		s.procMu.Lock()
		s.procs[id] = cancel
		s.procMu.Unlock()
		defer func() {
			s.procMu.Lock()
			delete(s.procs, id)
			s.procMu.Unlock()
			cancel()
		}()
	} else {
		defer cancel()
	}

	extraArgs := strings.Fields(req.Args)
	var cmd *exec.Cmd
	if strings.HasSuffix(strings.ToLower(abs), ".sh") {
		allArgs := append([]string{abs}, extraArgs...)
		cmd = exec.CommandContext(ctx, "sh", allArgs...)
	} else {
		cmd = exec.CommandContext(ctx, abs, extraArgs...)
	}
	cmd.Dir = filepath.Dir(abs)

	out, runErr := cmd.CombinedOutput()
	if len(out) > 256*1024 {
		out = out[:256*1024]
	}
	errMsg := ""
	if runErr != nil {
		errMsg = runErr.Error()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     runErr == nil,
		"output": string(out),
		"error":  errMsg,
	})
}

func (s *Server) handleExecKill(w http.ResponseWriter, r *http.Request) {
	if !s.requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.procMu.Lock()
	cancel, ok := s.procs[req.ID]
	s.procMu.Unlock()
	if ok {
		cancel()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"config_path": s.store.Path(),
			"settings":    s.store.Get(),
		})
	case http.MethodPut, http.MethodPost:
		cur := s.store.Get()
		var patch config.Config
		patch = cur
		if err := decodeJSON(r, &patch); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(patch.Listen) == "" {
			patch.Listen = cur.Listen
		}
		if err := patch.Normalize(); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if info, serr := os.Stat(patch.RootPath); serr != nil || !info.IsDir() {
			writeErr(w, http.StatusBadRequest, "root_path tidak ditemukan atau bukan folder")
			return
		}
		updated, err := s.store.Update(patch)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": updated})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method tidak diizinkan")
	}
}
