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
}

type SettingsPatch struct {
	ShowHidden     *bool   `json:"show_hidden"`
	HideCols       *bool   `json:"hide_cols"`
	Theme          *string `json:"theme"`
	ErrorReporting *bool   `json:"error_reporting"`
	DefaultChmod   *string `json:"default_chmod"`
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
	}
}

type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

func Load(path string) (*Store, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err := writeAtomic(path, cfg); err != nil {
			return nil, fmt.Errorf("create default config: %w", err)
		}
	} else {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	normalize(&cfg)
	info, err := os.Stat(cfg.RootPath)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("root_path %q is not an accessible directory", cfg.RootPath)
	}
	return &Store{path: path, cfg: cfg}, nil
}

func normalize(c *Config) {
	if strings.TrimSpace(c.Listen) == "" {
		c.Listen = "0.0.0.0:9999"
	}
	if strings.TrimSpace(c.RootPath) == "" {
		c.RootPath = "/"
	}
	c.RootPath = filepath.Clean(c.RootPath)
	if c.Theme != "light" && c.Theme != "dark" {
		c.Theme = "dark"
	}
	if c.DefaultChmod == "" {
		c.DefaultChmod = "0755"
	}
	if c.MaxUploadSize <= 0 {
		c.MaxUploadSize = 5000000000
	}
	if c.ChunkSize <= 0 {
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
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.cfg
	c.AllowedFileExt = append([]string{}, s.cfg.AllowedFileExt...)
	c.AllowedUploadExt = append([]string{}, s.cfg.AllowedUploadExt...)
	c.ExcludeItems = append([]string{}, s.cfg.ExcludeItems...)
	return c
}

func (s *Store) ApplyOverrides(listen, root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if listen != "" {
		s.cfg.Listen = listen
	}
	if root != "" {
		s.cfg.RootPath = filepath.Clean(root)
	}
}

func (s *Store) DefaultMode() os.FileMode {
	c := s.Get()
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(c.DefaultChmod), "0"), 8, 32)
	if err != nil {
		return 0755
	}
	return os.FileMode(v & 0777)
}

func (s *Store) UpdateSettings(p SettingsPatch) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg
	if p.ShowHidden != nil {
		next.ShowHidden = *p.ShowHidden
	}
	if p.HideCols != nil {
		next.HideCols = *p.HideCols
	}
	if p.Theme != nil {
		if *p.Theme != "light" && *p.Theme != "dark" {
			return s.cfg, errors.New("theme must be light or dark")
		}
		next.Theme = *p.Theme
	}
	if p.ErrorReporting != nil {
		next.ErrorReporting = *p.ErrorReporting
	}
	if p.DefaultChmod != nil {
		raw := strings.TrimSpace(*p.DefaultChmod)
		v, err := strconv.ParseUint(raw, 8, 32)
		if err != nil || v > 0777 {
			return s.cfg, errors.New("invalid default_chmod (octal 0000-0777)")
		}
		next.DefaultChmod = fmt.Sprintf("%04o", v)
	}
	if err := writeAtomic(s.path, next); err != nil {
		return s.cfg, err
	}
	s.cfg = next
	return s.cfg, nil
}

func writeAtomic(target string, c Config) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(dir, ".cfg-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	_ = os.Chmod(tmpName, 0644)
	if err := os.Rename(tmpName, target); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
