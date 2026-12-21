package perms

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/khotiburrahman/fileman-openwrt/internal/config"
	"github.com/khotiburrahman/fileman-openwrt/internal/sec"
)

func Chmod(cfg config.Config, rel, modeStr string) error {
	abs, _, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return err
	}
	mode, err := config.ParseOctalMode(modeStr)
	if err != nil {
		return err
	}
	return os.Chmod(abs, mode)
}

func RChmod(cfg config.Config, rel, dirModeStr, fileModeStr, confirmName string) (int, error) {
	abs, cleanRel, err := sec.ResolvePath(cfg.RootPath, rel)
	if err != nil {
		return 0, err
	}
	if cleanRel == "" {
		return 0, errors.New("rchmod pada root diblokir")
	}
	base := filepath.Base(abs)
	if confirmName != base {
		return 0, errors.New("nama konfirmasi tidak sesuai dengan target")
	}
	info, err := os.Stat(abs)
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, errors.New("rchmod hanya untuk folder")
	}
	dirMode, err := config.ParseOctalMode(dirModeStr)
	if err != nil {
		return 0, errors.New("dir_mode tidak valid")
	}
	fileMode, err := config.ParseOctalMode(fileModeStr)
	if err != nil {
		return 0, errors.New("file_mode tidak valid")
	}
	updated := 0
	err = filepath.WalkDir(abs, func(cur string, d os.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if e := os.Chmod(cur, dirMode); e == nil {
				updated++
			}
			return nil
		}
		if e := os.Chmod(cur, fileMode); e == nil {
			updated++
		}
		return nil
	})
	return updated, err
}