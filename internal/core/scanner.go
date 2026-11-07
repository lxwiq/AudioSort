package core

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"audiosort/pkg/models"

	"github.com/dhowden/tag"
)

var audioExtensions = map[string]bool{
	".mp3":  true,
	".m4a":  true,
	".m4b":  true,
	".flac": true,
	".ogg":  true,
	".wma":  true,
}

const (
	// defaultWorkers is used when the configured worker count is not positive.
	defaultWorkers = 4
	// maxWorkers bounds the worker count: the work is I/O and network bound,
	// and an absurd value must not spawn millions of goroutines or allocate
	// a huge channel buffer.
	maxWorkers = 64
)

// clampWorkers maps a configured worker count onto [1, maxWorkers], using
// defaultWorkers for zero or negative values.
func clampWorkers(n int) int {
	switch {
	case n <= 0:
		return defaultWorkers
	case n > maxWorkers:
		return maxWorkers
	default:
		return n
	}
}

// isAudioFile reports whether the file name has an audio extension (any case).
func isAudioFile(name string) bool {
	return audioExtensions[strings.ToLower(filepath.Ext(name))]
}

// isIgnoredName reports whether a directory entry is OS or NAS bookkeeping
// that must never be treated as part of an audiobook: hidden entries
// (.DS_Store, AppleDouble "._01.mp3" files, .AppleDouble/, .Trashes/...),
// Synology "@eaDir" thumbnails, recycle bins and Windows system files.
func isIgnoredName(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "@eadir", "#recycle", "$recycle.bin", "system volume information", "thumbs.db", "desktop.ini":
		return true
	}
	return false
}

// discDirPattern matches the sub-folders a single audiobook is commonly split
// into: "CD1", "CD 02", "Disc 2", "disk_3", "Part 01", "Disc 1 of 3"...
var discDirPattern = regexp.MustCompile(`(?i)^(?:cd|dis[ck]|part|pt)[\s._-]*\d{1,3}(?:\s*of\s*\d{1,3})?$`)

// isDiscDir reports whether a folder name looks like one disc/part of a
// multi-disc audiobook, whose files belong to the parent folder's book.
func isDiscDir(name string) bool {
	return discDirPattern.MatchString(strings.TrimSpace(name))
}

// Scanner recursively scans directories for audiobook folders
type Scanner struct {
	workers int
}

// NewScanner creates a new scanner with the specified number of workers
// (zero or negative selects the default, very large values are capped).
func NewScanner(workers int) *Scanner {
	return &Scanner{workers: clampWorkers(workers)}
}

// Scan recursively scans the root directory for audiobook folders
// Returns a channel that streams found audiobooks
//
// A folder is an audiobook when it holds audio files directly or in disc
// sub-folders ("CD1", "Disc 2", "Part 01"...); those sub-folders are part of
// the parent's book, not books of their own. Hidden and system entries are
// ignored and symlinked folders are not followed (no loops), except for the
// root itself.
func (s *Scanner) Scan(ctx context.Context, root string) (<-chan models.Audiobook, error) {
	// Validate root path exists
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, models.ErrInvalidPath
	}
	// Report an unreadable root now instead of streaming zero books.
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	_ = dir.Close()

	results := make(chan models.Audiobook)

	go func() {
		defer close(results)
		s.scanDirectory(ctx, root, results)
	}()

	return results, nil
}

// ScanSorted runs Scan to completion and returns the audiobooks found in path
// order (see comparePaths). Scan streams them in the order its parallel
// workers finish, which changes from run to run; a list shown to the user
// must not. If ctx is cancelled it returns the books found until then.
func (s *Scanner) ScanSorted(ctx context.Context, root string) ([]models.Audiobook, error) {
	results, err := s.Scan(ctx, root)
	if err != nil {
		return nil, err
	}
	var books []models.Audiobook
	for book := range results {
		books = append(books, book)
	}
	sortAudiobooks(books)
	return books, nil
}

// sortAudiobooks sorts books by path (see comparePaths).
func sortAudiobooks(books []models.Audiobook) {
	slices.SortFunc(books, func(a, b models.Audiobook) int {
		return comparePaths(a.Path, b.Path)
	})
}

// comparePaths orders paths case-insensitively, one path element at a time
// (a folder's books come right after it: "Saga/Vol 1" sorts before
// "Saga - Extras"), with the exact paths breaking ties so the order is total
// and stable.
func comparePaths(a, b string) int {
	if c := strings.Compare(pathSortKey(a), pathSortKey(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// pathSortKey folds case and maps the separator to the lowest byte, so that
// comparing keys compares paths element by element.
func pathSortKey(path string) string {
	return strings.ReplaceAll(strings.ToLower(path), string(filepath.Separator), "\x00")
}

// scanDirectory walks the directory tree and identifies audiobook folders
func (s *Scanner) scanDirectory(ctx context.Context, root string, results chan<- models.Audiobook) {
	// filepath.WalkDir does not descend into a root that is a symlink: walk
	// its target, but keep reporting paths under the root the caller gave.
	walkRoot := root
	if info, err := os.Lstat(root); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			walkRoot = resolved
		}
	}

	// Use a semaphore to limit concurrent directory processing
	semaphore := make(chan struct{}, s.workers)
	var wg sync.WaitGroup

	_ = filepath.WalkDir(walkRoot, func(path string, d fs.DirEntry, err error) error {
		// Check context cancellation
		if ctx.Err() != nil {
			return filepath.SkipAll
		}

		if err != nil {
			return nil // Skip directories with errors
		}

		if !d.IsDir() {
			return nil
		}

		isRoot := path == walkRoot
		if !isRoot {
			if isIgnoredName(d.Name()) {
				return filepath.SkipDir
			}
			if isDiscDir(d.Name()) {
				// Its files are reported with the parent folder's book;
				// still walk it in case it holds unrelated nested books.
				return nil
			}
		}

		if walkRoot != root {
			if rel, err := filepath.Rel(walkRoot, path); err == nil {
				path = filepath.Join(root, rel)
			}
		}

		// Check if this directory contains audio files
		wg.Add(1)
		select {
		case semaphore <- struct{}{}: // Acquire semaphore
		case <-ctx.Done():
			wg.Done()
			return filepath.SkipAll
		}

		go func(dirPath string) {
			defer wg.Done()
			defer func() { <-semaphore }() // Release semaphore

			audiobook := s.analyzeDirectory(ctx, dirPath)
			if audiobook != nil {
				select {
				case results <- *audiobook:
				case <-ctx.Done():
					return
				}
			}
		}(path)

		return nil
	})

	// Wait for all workers to complete
	wg.Wait()
}

// analyzeDirectory checks if a directory is an audiobook folder and extracts file info
func (s *Scanner) analyzeDirectory(ctx context.Context, dirPath string) *models.Audiobook {
	// Check context
	if ctx.Err() != nil {
		return nil
	}

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil
	}

	audioFiles := collectBookFiles(dirPath, entries)

	// Return this directory as an audiobook if it contains audio files
	if len(audioFiles) > 0 {
		return &models.Audiobook{
			Path:   dirPath,
			Files:  audioFiles,
			Probe:  readProbe(audioFiles[0].Path),
			Status: models.StatusPending,
		}
	}

	return nil
}

// collectBookFiles returns the audio files of the book in dirPath: its own
// audio files plus those of its disc sub-folders (Book/CD1/*.mp3,
// Book/Part 1/CD2/*.mp3...). Symlinked folders are not followed.
func collectBookFiles(dirPath string, entries []fs.DirEntry) []models.AudioFile {
	audioFiles := collectAudioFiles(dirPath, entries)
	for _, entry := range entries {
		if !entry.IsDir() || !isDiscDir(entry.Name()) {
			continue
		}
		discPath := filepath.Join(dirPath, entry.Name())
		discEntries, err := os.ReadDir(discPath)
		if err != nil {
			continue
		}
		audioFiles = append(audioFiles, collectBookFiles(discPath, discEntries)...)
	}
	return audioFiles
}

// collectAudioFiles returns the audio files among a directory's entries. Only
// regular files count (a symlink counts when it points to one): hidden/system
// files such as AppleDouble "._01.mp3" are not audio, and opening a named pipe
// to read its tags would block forever.
func collectAudioFiles(dirPath string, entries []fs.DirEntry) []models.AudioFile {
	var audioFiles []models.AudioFile
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || isIgnoredName(name) || !isAudioFile(name) {
			continue
		}

		fullPath := filepath.Join(dirPath, name)
		var info fs.FileInfo
		var err error
		if entry.Type()&fs.ModeSymlink != 0 {
			info, err = os.Stat(fullPath) // size and type of the target
		} else {
			info, err = entry.Info()
		}
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		audioFiles = append(audioFiles, models.AudioFile{
			Path:     fullPath,
			Size:     info.Size(),
			Duration: 0, // Duration will be extracted later if needed
		})
	}
	return audioFiles
}

// readProbe reads embedded tags from a single audio file to derive hints about
// the book. It reads only the tag header (not the whole file). Returns nil when
// no useful tags are present.
func readProbe(path string) *models.Probe {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	m, err := tag.ReadFrom(f)
	if err != nil {
		return nil
	}

	// For audiobooks the book title is usually the album (each file is a
	// chapter/part); the author is usually the album-artist.
	title := m.Album()
	if title == "" {
		title = m.Title()
	}
	author := m.AlbumArtist()
	if author == "" {
		author = m.Artist()
	}

	year := ""
	if y := m.Year(); y > 0 {
		year = strconv.Itoa(y)
	}

	if title == "" && author == "" {
		return nil
	}
	return &models.Probe{Title: title, Author: author, Year: year}
}
