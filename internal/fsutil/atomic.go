package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const writableMode = 0o600

func replaceFile(tmp, path string) error {
	err := os.Rename(tmp, path)
	if err != nil && runtime.GOOS == "windows" {
		if _, statErr := os.Stat(path); statErr == nil {
			if chmodErr := os.Chmod(path, writableMode); chmodErr != nil {
				return chmodErr
			}

			return os.Rename(tmp, path)
		}
	}

	return err
}

func syncDirectory(path string) error {
	dir, err := os.Open(filepath.Clean(path))
	if err != nil {
		return fmt.Errorf("open directory %s: %w", path, err)
	}
	defer func() { _ = dir.Close() }()

	if err := dir.Sync(); err != nil && runtime.GOOS != "windows" {
		return fmt.Errorf("sync directory %s: %w", path, err)
	}

	return nil
}
