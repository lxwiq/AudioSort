package output

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// sidecarPerm is the mode of every file the writers create. Sidecars must be
// readable by media servers (AudiobookShelf, Plex) that often run as a
// different user, so they are world-readable but only owner-writable.
const sidecarPerm fs.FileMode = 0o644

// chmodFile sets the mode of a temporary file; a variable so tests can
// simulate filesystems that refuse chmod.
var chmodFile = (*os.File).Chmod

// targetDir joins basePath and destPath, refuses destinations that would land
// outside basePath (e.g. "../x"), and creates the directory if needed.
func targetDir(basePath, destPath string) (string, error) {
	full := filepath.Join(basePath, destPath)
	rel, err := filepath.Rel(filepath.Clean(basePath), full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("destination %q escapes output directory %q", destPath, basePath)
	}
	if err := os.MkdirAll(full, 0o755); err != nil {
		return "", fmt.Errorf("failed to create directory: %w", err)
	}
	return full, nil
}

// fileExists reports whether path exists (as anything: file, dir, symlink).
func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// writeFileAtomic writes data to path through a temporary file in the same
// directory followed by a rename, so readers never observe a partially written
// file and a crash leaves either the previous version or the new one in place.
func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	return writeAtomic(path, perm, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// writeAtomic is the streaming form of writeFileAtomic: fill writes the file
// content. If fill (or any later step) fails, the temporary file is removed and
// the existing file at path, if any, is left untouched.
func writeAtomic(path string, perm fs.FileMode, fill func(io.Writer) error) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	closed := false
	defer func() {
		if err == nil {
			return
		}
		if !closed {
			_ = tmp.Close()
		}
		_ = os.Remove(tmpName)
	}()

	if err = fill(tmp); err != nil {
		return err
	}
	// CreateTemp uses 0600; widen to the requested mode before publishing.
	// Best effort: filesystems without Unix permissions (FAT/exFAT SD cards
	// and USB drives on Linux) reject chmod with EPERM, and the file must
	// still be written there, with whatever mode the mount gives it.
	_ = chmodFile(tmp, perm)
	if err = tmp.Sync(); err != nil {
		return err
	}
	closed = true
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("failed to replace %s: %w", filepath.Base(path), err)
	}
	return nil
}
