package transfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/sec"
)

func ServeWeb(w http.ResponseWriter, r *http.Request, cfg config.Config, rel string) error {
	if !cfg.EnableWebPreview {
		return errors.New("fitur web preview dinonaktifkan di config.json")
	}
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("target adalah direktori")
	}

	ext := strings.ToLower(filepath.Ext(abs))
	if ext == ".php" {
		return servePHP(w, r, cfg, abs)
	}

	f, err := os.Open(abs)
	if err != nil {
		return err
	}
	defer f.Close()

	if ct := mime.TypeByExtension(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		switch ext {
		case ".html", ".htm":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		case ".svg":
			w.Header().Set("Content-Type", "image/svg+xml")
		case ".js", ".mjs":
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		}
	}
	http.ServeContent(w, r, filepath.Base(abs), info.ModTime(), f)
	return nil
}

func findPHPBin(cfg config.Config) (bin string, isCGI bool, err error) {
	if cfg.PHPBin != "" {
		p, e := exec.LookPath(cfg.PHPBin)
		if e != nil {
			return "", false, fmt.Errorf("php_bin %q tidak ditemukan: %w", cfg.PHPBin, e)
		}
		return p, strings.Contains(strings.ToLower(filepath.Base(p)), "cgi"), nil
	}
	for _, cand := range []string{"php-cgi", "php8-cgi", "php7-cgi"} {
		if p, e := exec.LookPath(cand); e == nil {
			return p, true, nil
		}
	}
	for _, cand := range []string{"php", "php8-cli", "php8", "php7"} {
		if p, e := exec.LookPath(cand); e == nil {
			return p, false, nil
		}
	}
	return "", false, errors.New("binary PHP tidak ditemukan di OpenWrt (pasang php8-cgi atau php8-cli)")
}

func servePHP(w http.ResponseWriter, r *http.Request, cfg config.Config, abs string) error {
	bin, isCGI, err := findPHPBin(cfg)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if isCGI {
		cmd = exec.CommandContext(ctx, bin)
	} else {
		cmd = exec.CommandContext(ctx, bin, abs)
	}
	cmd.Dir = filepath.Dir(abs)

	var body []byte
	if r.Body != nil {
		defer r.Body.Close()
		body, _ = io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
		if len(body) > 0 {
			cmd.Stdin = bytes.NewReader(body)
		}
	}

	if isCGI {
		env := append(os.Environ(),
			"REDIRECT_STATUS=200",
			"GATEWAY_INTERFACE=CGI/1.1",
			"SERVER_PROTOCOL="+r.Proto,
			"REQUEST_METHOD="+r.Method,
			"SCRIPT_FILENAME="+abs,
			"SCRIPT_NAME="+r.URL.Path,
			"REQUEST_URI="+r.URL.RequestURI(),
			"QUERY_STRING="+r.URL.RawQuery,
			"CONTENT_LENGTH="+strconv.Itoa(len(body)),
			"CONTENT_TYPE="+r.Header.Get("Content-Type"),
			"HTTP_HOST="+r.Host,
			"HTTP_COOKIE="+r.Header.Get("Cookie"),
			"HTTP_USER_AGENT="+r.UserAgent(),
		)
		cmd.Env = env
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	if !isCGI {
		if runErr != nil && stdout.Len() == 0 {
			return fmt.Errorf("eksekusi PHP gagal: %v (%s)", runErr, strings.TrimSpace(stderr.String()))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(stdout.Bytes())
		return nil
	}

	raw := stdout.Bytes()
	if runErr != nil && len(raw) == 0 {
		return fmt.Errorf("eksekusi PHP CGI gagal: %v (%s)", runErr, strings.TrimSpace(stderr.String()))
	}

	var headerPart, bodyPart []byte
	if idx := bytes.Index(raw, []byte("\r\n\r\n")); idx >= 0 {
		headerPart = raw[:idx]
		bodyPart = raw[idx+4:]
	} else if idx := bytes.Index(raw, []byte("\n\n")); idx >= 0 {
		headerPart = raw[:idx]
		bodyPart = raw[idx+2:]
	} else {
		bodyPart = raw
	}

	statusCode := http.StatusOK
	for _, line := range strings.Split(string(headerPart), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if strings.EqualFold(k, "Status") {
			fields := strings.Fields(v)
			if len(fields) > 0 {
				if code, cerr := strconv.Atoi(fields[0]); cerr == nil && code >= 100 && code <= 599 {
					statusCode = code
				}
			}
			continue
		}
		w.Header().Add(k, v)
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	w.WriteHeader(statusCode)
	_, _ = w.Write(bodyPart)
	return nil
}
