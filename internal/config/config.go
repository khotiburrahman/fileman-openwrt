package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const DefaultPath = "/etc/fileman-openwrt/config.json"

type Config struct {
	Listen           string   `json:"listen"`
	RootPath         string   `json:"root_path"`
	ShowHidden       bool     `json:"show_hidden"`
	HideCols         bool     `json:"hide_cols"`
	Theme            string   `json:"theme"`
	ErrorReporting   bool     `json:"error_reporting"`
	DefaultChmod     string   `json:"default_chmod"`
	MaxUploadSize    int64    `json:"max_upload_size"`
	ChunkSize        int64    `json:"chunk_size"`
	AllowedFileExt   []string `json:"allowed_file_ext"`
	AllowedUploadExt []string `json:"allowed_upload_ext"`
	ExcludeItems     []string `json:"exclude_items"`
	EnableWebPreview bool     `json:"enable_web_preview"`
	PHPBin           string   `json:"php_bin"`
	WebPreviewExt    []string `json:"web_preview_ext"`
}

func Default() Config {
	return Config{
		Listen:           "0.0.0.0:9999",
		RootPath:         "/",
		ShowHidden:       true,
		HideCols:         false,
		Theme:            "dark",
		ErrorReporting:   false,
		DefaultChmod:     "0755",
		MaxUploadSize:    5000000000,
		ChunkSize:        2000000,
		AllowedFileExt:   []string{},
		AllowedUploadExt: []string{},
		ExcludeItems:     []string{},
		EnableWebPreview: true,
		PHPBin:           "",
		WebPreviewExt:    []string{"html", "htm", "php", "svg"},
	}
}

func (c *Config) Normalize() error {
	c.Listen = strings.TrimSpace(c.Listen)
	if c.Listen == "" {
		c.Listen = "0.0.0.0:9999"
	}
	c.RootPath = strings.TrimSpace(c.RootPath)
	if c.RootPath == "" {
		c.RootPath = "/"
	}
	absRoot, err := filepath.Abs(c.RootPath)
	if err != nil {
		return fmt.Errorf("root_path tidak valid: %w", err)
	}
	c.RootPath = filepath.Clean(absRoot)

	if c.Theme != "light" && c.Theme != "dark" {
		c.Theme = "dark"
	}
	if _, err := ParseOctalMode(c.DefaultChmod); err != nil {
		c.DefaultChmod = "0755"
	}
	if c.MaxUploadSize <= 0 {
		c.MaxUploadSize = 5000000000
	}
	if c.ChunkSize < 64*1024 {
		c.ChunkSize = 2000000
	}
	if c.AllowedFileExt == nil {
		c.AllowedFileExt = []string{}
	}
	if c.AllowedUploadExt == nil {
		c.AllowedUploadExt = []string{}
	}
	if c.ExcludeItems == nil {
		c.ExcludeItems = []string{}
	}
	c.PHPBin = strings.TrimSpace(c.PHPBin)
	if c.WebPreviewExt == nil {
		c.WebPreviewExt = []string{"html", "htm", "php", "svg"}
	}
	return nil
}

func ParseOctalMode(s string) (os.FileMode, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 4 {
		return 0, errors.New("format chmod harus 3 atau 4 digit oktal")
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return 0, errors.New("mode oktal tidak valid")
	}
	return os.FileMode(v & 0777), nil
}

type Store struct {
	mu      sync.RWMutex
	path    string
	cfg     Config
	version int64
}

func Load(path string) (*Store, error) {
	cfg := Default()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if err := cfg.Normalize(); err != nil {
				return nil, err
			}
			s := &Store{path: path, cfg: cfg, version: 1}
			if werr := s.writeAtomic(cfg); werr != nil {
				return nil, werr
			}
			return s, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("JSON config rusak: %w", err)
	}
	if err := cfg.Normalize(); err != nil {
		return nil, err
	}
	return &Store{path: path, cfg: cfg, version: 1}, nil
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	cp.AllowedFileExt = append([]string{}, s.cfg.AllowedFileExt...)
	cp.AllowedUploadExt = append([]string{}, s.cfg.AllowedUploadExt...)
	cp.ExcludeItems = append([]string{}, s.cfg.ExcludeItems...)
	cp.WebPreviewExt = append([]string{}, s.cfg.WebPreviewExt...)
	return cp
}

func (s *Store) Version() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.version
}

func (s *Store) Update(next Config) (Config, error) {
	if err := next.Normalize(); err != nil {
		return Config{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writeAtomic(next); err != nil {
		return Config{}, err
	}
	s.cfg = next
	s.version++
	return next, nil
}

func (s *Store) writeAtomic(cfg Config) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
