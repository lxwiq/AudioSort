package core

import (
	"context"
	"crypto/sha256"
	"io/fs"
	"path/filepath"
	"testing"
	"time"
)

// fsEntry describes one filesystem entry for snapshot comparisons.
type fsEntry struct {
	mode    fs.FileMode
	size    int64
	modTime time.Time
	sum     [sha256.Size]byte
}

// snapshot records every entry under root (type, permissions, size, mtime and
// content hash), so any write, creation, deletion or chmod shows up.
func snapshot(t *testing.T, root string) map[string]fsEntry {
	t.Helper()
	snap := map[string]fsEntry{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		e := fsEntry{mode: info.Mode(), size: info.Size(), modTime: info.ModTime()}
		if info.Mode().IsRegular() {
			if e.sum, err = hashFile(path); err != nil {
				return err
			}
		}
		snap[path] = e
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot(%s): %v", root, err)
	}
	return snap
}

func assertUnchanged(t *testing.T, before, after map[string]fsEntry) {
	t.Helper()
	for path, b := range before {
		a, ok := after[path]
		switch {
		case !ok:
			t.Errorf("dry run removed %s", path)
		case a != b:
			t.Errorf("dry run modified %s: %+v -> %+v", path, b, a)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("dry run created %s", path)
		}
	}
}

// TestDryRun_MakesNoFilesystemWrites runs the whole pipeline in dry-run mode
// (both entry points, move and copy, existing and missing destination, with
// sidecar writers configured) and checks that the source and destination
// trees are bit-for-bit identical afterwards and that no writer ran.
func TestDryRun_MakesNoFilesystemWrites(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dest := filepath.Join(root, "dest")

	books := booksWithMetadata(t, src, 3)
	writeTestFile(t, filepath.Join(src, "multi", "CD1", "01.mp3"), "disc 1")
	writeTestFile(t, filepath.Join(src, "multi", "CD2", "01.mp3"), "disc 2")
	// An existing destination book that a real run would merge into.
	writeTestFile(t, filepath.Join(dest, "Author", "Title 000", "02.mp3"), "existing")

	for _, tc := range []struct {
		name     string
		copyMode bool
		dest     string
	}{
		{"move into existing library", false, dest},
		{"copy into existing library", true, dest},
		{"move into missing destination", false, filepath.Join(root, "new-dest")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := snapshot(t, root)
			writer := &recordingWriter{}
			p := NewPipeline(PipelineOptions{
				SourcePath: src, DestPath: tc.dest, Workers: 4,
				CopyMode: tc.copyMode, DryRun: true, Writers: []Writer{writer},
			})

			// Summary problems are reported with Errorf so the filesystem
			// comparison below always runs.
			summary := p.ProcessBooks(context.Background(), books, nil)
			if summary.Total != len(books) || summary.Errors != 0 {
				t.Errorf("ProcessBooks summary = %+v", *summary)
			}
			summary, err := p.Run(context.Background(), src)
			if err != nil {
				t.Errorf("Run() error = %v", err)
			} else if summary.Total != 4 || summary.Errors != 0 {
				t.Errorf("Run summary = %+v, want the 4 scanned books", *summary)
			}

			if got := writer.calls.Load(); got != 0 {
				t.Errorf("dry run called writers %d times", got)
			}
			assertUnchanged(t, before, snapshot(t, root))
		})
	}
}
