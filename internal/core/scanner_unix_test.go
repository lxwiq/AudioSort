//go:build unix

package core

import (
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func TestScanner_Scan_SkipsNamedPipes(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Book", "01.mp3"), "x")
	// Opening a FIFO to read its tags would block the scan forever.
	if err := syscall.Mkfifo(filepath.Join(root, "Book", "00.mp3"), 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}

	books := scanAll(t, root) // fails on timeout if the scan hangs
	book := books[filepath.Join(root, "Book")]
	if got, want := fileNames(book), []string{"01.mp3"}; !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
}
