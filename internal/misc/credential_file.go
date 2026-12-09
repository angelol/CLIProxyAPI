package misc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// WriteCredentialFile commits complete credentials with private permissions.
// A failed write never truncates the previous token pair. Sync both the new
// contents and the rename before considering a rotating-token save successful.
func WriteCredentialFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	// Avoid generating watcher events for unchanged credentials. Still sync the
	// file and directory: this may be a retry of a failed post-rename sync.
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		if info, err := f.Stat(); err != nil {
			return err
		} else if info.Mode().Perm() != 0o600 {
			if err := f.Chmod(0o600); err != nil {
				return err
			}
		}
		if err := f.Sync(); err != nil {
			return err
		}
		return syncCredentialDirectory(dir)
	}
	f, err := os.CreateTemp(dir, ".credentials-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = f.Close(); _ = os.Remove(tmp) }()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	return syncCredentialDirectory(dir)
}

func syncCredentialDirectory(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	if err = d.Sync(); err != nil {
		return fmt.Errorf("sync credential directory: %w", err)
	}
	return nil
}
