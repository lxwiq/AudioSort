package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"audiosort/pkg/models"
)

// Organizer handles moving or copying audiobook files to their destination.
//
// It is built to never lose data:
//   - an existing destination file is never overwritten or truncated; a
//     conflicting file aborts the book before anything is touched
//     (models.ErrDestinationExists), and a file that already is the source
//     (organizing a library in place) is left alone;
//   - a source file is only deleted once a verified copy exists at the
//     destination (cross-device moves are copy + verify + remove);
//   - placing a book's audio files is all-or-nothing: if any file fails, or
//     the context is cancelled, the files already placed are put back (move)
//     or removed (copy), so a book is never left half-moved.
type Organizer struct {
	destPath  string
	copyMode  bool
	skipExist bool
	pattern   Pattern

	// Filesystem primitives used to place files. They are fields so tests can
	// simulate failures such as cross-device (EXDEV) renames.
	rename func(oldpath, newpath string) error
	link   func(oldpath, newpath string) error

	// destLocks serializes the books that resolve to the same destination
	// folder. Without it, a book could count a file another worker has just
	// placed as "already there" (and delete its own source) while that other
	// book can still fail and roll the file back, leaving the first book
	// reported as organized but incomplete.
	destLocks keyedMutex
}

// keyedMutex is a set of mutexes indexed by string, created on demand and
// dropped once nobody holds or waits for them. The zero value is ready to use.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*keyedLock
}

type keyedLock struct {
	mu   sync.Mutex
	refs int // holders and waiters, guarded by keyedMutex.mu
}

// lock acquires the mutex for key and returns the function that releases it.
func (k *keyedMutex) lock(key string) (unlock func()) {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = make(map[string]*keyedLock)
	}
	l := k.locks[key]
	if l == nil {
		l = &keyedLock{}
		k.locks[key] = l
	}
	l.refs++
	k.mu.Unlock()

	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		k.mu.Lock()
		if l.refs--; l.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

// destLockKey identifies a destination folder for destLocks. Case is folded
// so that names differing only by case, which are one folder on the default
// macOS and Windows filesystems, are serialized too (harmless elsewhere).
func destLockKey(destDir string) string {
	return strings.ToLower(filepath.Clean(destDir))
}

// NewOrganizer creates a new organizer with the specified configuration
func NewOrganizer(destPath string, copyMode, skipExist bool, pattern Pattern) *Organizer {
	return &Organizer{
		destPath:  destPath,
		copyMode:  copyMode,
		skipExist: skipExist,
		pattern:   pattern,
		rename:    os.Rename,
		link:      os.Link,
	}
}

// opState records what has been done (or must be done) for one planned file.
type opState int

const (
	opPending   opState = iota // nothing done yet: the file must be placed
	opInPlace                  // destination already is the source file: never touch it
	opDuplicate                // destination already holds identical content
	opSkipped                  // destination exists and skipExist is set
	opRenamed                  // moved by a rename on the same filesystem
	opCopied                   // copied; in move mode the source is removed on commit
)

// fileOp is one audio file to place at the destination.
type fileOp struct {
	src, dst string
	rel      string // path relative to the book folder, for messages
	state    opState
}

// Organize processes a single audiobook, moving or copying files to the destination
func (o *Organizer) Organize(ctx context.Context, book *models.Audiobook) models.Result {
	start := time.Now()
	result := func(err error) models.Result {
		return models.Result{Audiobook: book, Error: err, Duration: time.Since(start)}
	}
	fail := func(err error) models.Result {
		book.Status = models.StatusError
		book.Error = err.Error()
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			book.Error = "cancelled"
		}
		return result(err)
	}

	// Check context
	if err := ctx.Err(); err != nil {
		return result(err)
	}

	// Validate audiobook
	if book == nil || book.Path == "" {
		return result(models.ErrInvalidPath)
	}

	// Check if metadata is available
	if book.Metadata == nil {
		book.Status = models.StatusError
		book.Error = "no metadata available"
		return result(fmt.Errorf("no metadata available for %s", book.Path))
	}

	// Build destination path using pattern
	relativePath := NewDetector().BuildPath(o.pattern, book.Metadata)
	destDir := filepath.Join(o.destPath, relativePath)

	// One book at a time per destination folder, from the existence check to
	// the last additional file.
	unlock := o.destLocks.lock(destLockKey(destDir))
	defer unlock()
	if err := ctx.Err(); err != nil {
		return result(err)
	}

	if o.skipExist {
		if _, err := os.Stat(destDir); err == nil {
			book.Status = models.StatusSkipped
			book.Error = "destination already exists"
			return result(nil) // Not an error, just skipped
		}
	}

	// Plan every file and detect conflicts before touching the filesystem.
	ops, err := o.plan(book, destDir)
	if err != nil {
		return fail(err)
	}

	book.Status = models.StatusProcessing
	if err := o.place(ctx, destDir, ops); err != nil {
		return fail(err)
	}

	// Covers, metadata files, etc. are copied on a best-effort basis.
	o.copyAdditionalFiles(ctx, book.Path, destDir)

	book.Status = models.StatusDone
	return result(nil)
}

// plan maps every audio file of the book to its destination and inspects what
// already exists there. It fails on any conflict, before anything is written.
func (o *Organizer) plan(book *models.Audiobook, destDir string) ([]fileOp, error) {
	ops := make([]fileOp, 0, len(book.Files))
	seen := make(map[string]string, len(book.Files)) // dst -> src

	for _, audioFile := range book.Files {
		// Keep the layout relative to the book folder (e.g. "CD1/01.mp3"), but
		// never let a file escape the destination book folder.
		rel, err := filepath.Rel(book.Path, audioFile.Path)
		if err != nil || !filepath.IsLocal(rel) {
			rel = filepath.Base(audioFile.Path)
		}
		dst := filepath.Join(destDir, rel)

		if prev, dup := seen[dst]; dup {
			if prev == audioFile.Path {
				continue // the same file listed twice
			}
			return nil, fmt.Errorf("%w: %s and %s would both be written to %s",
				models.ErrDestinationExists, prev, audioFile.Path, dst)
		}
		seen[dst] = audioFile.Path

		state, err := o.inspect(audioFile.Path, dst)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		ops = append(ops, fileOp{src: audioFile.Path, dst: dst, rel: rel, state: state})
	}
	return ops, nil
}

// inspect decides what to do with src given what already exists at dst.
func (o *Organizer) inspect(src, dst string) (opState, error) {
	dstInfo, err := os.Stat(dst)
	if errors.Is(err, fs.ErrNotExist) {
		return opPending, nil
	}
	if err != nil {
		return opPending, err
	}

	srcInfo, err := os.Stat(src)
	if err != nil {
		return opPending, err
	}
	if os.SameFile(srcInfo, dstInfo) {
		// Already organized (the library is being re-organized in place, or
		// the paths only differ by case on a case-insensitive filesystem).
		return opInPlace, nil
	}
	if o.skipExist {
		return opSkipped, nil
	}
	if dstInfo.Mode().IsRegular() && srcInfo.Mode().IsRegular() {
		same, err := sameContent(src, dst, srcInfo.Size(), dstInfo.Size())
		if err != nil {
			return opPending, err
		}
		if same {
			// A previous (interrupted) run already copied this file.
			return opDuplicate, nil
		}
	}
	return opPending, fmt.Errorf("%w: %s", models.ErrDestinationExists, dst)
}

// place executes the plan. It is all-or-nothing: on failure or cancellation
// everything placed so far is rolled back and sources are left untouched.
// Sources of copied files are only removed once every file has been placed.
func (o *Organizer) place(ctx context.Context, destDir string, ops []fileOp) error {
	var createdDirs []string
	mkdir := func(dir string) error {
		created, err := mkdirAllTracked(dir)
		createdDirs = append(createdDirs, created...)
		return err
	}
	abort := func(done []fileOp, cause error) error {
		return errors.Join(cause, o.rollback(done, createdDirs))
	}

	if err := mkdir(destDir); err != nil {
		return abort(nil, fmt.Errorf("failed to create destination directory: %w", err))
	}

	for i := range ops {
		if err := ctx.Err(); err != nil {
			return abort(ops[:i], err)
		}
		op := &ops[i]
		if op.state != opPending {
			continue
		}
		if err := mkdir(filepath.Dir(op.dst)); err != nil {
			return abort(ops[:i], fmt.Errorf("failed to create directory for %s: %w", op.rel, err))
		}

		var err error
		if o.copyMode {
			err = o.copyFile(op.src, op.dst)
			if err == nil {
				op.state = opCopied
			}
		} else {
			op.state, err = o.moveFile(op.src, op.dst)
		}
		if err != nil {
			return abort(ops[:i], fmt.Errorf("failed to process %s: %w", op.rel, err))
		}
	}

	if o.copyMode {
		return nil
	}

	// Commit: every file is safely at the destination; drop the sources that
	// were copied rather than renamed.
	var errs []error
	for _, op := range ops {
		if op.state != opCopied && op.state != opDuplicate {
			continue
		}
		if err := os.Remove(op.src); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("%s was copied but the source could not be removed: %w", op.rel, err))
		}
	}
	return errors.Join(errs...)
}

// rollback undoes the placed files, in reverse order: renamed files are moved
// back, copies are deleted (their sources were never removed). Then it removes
// the directories created for the book, if they are empty.
func (o *Organizer) rollback(done []fileOp, createdDirs []string) error {
	var errs []error
	for i := len(done) - 1; i >= 0; i-- {
		op := done[i]
		switch op.state {
		case opRenamed:
			if err := o.renameNoReplace(op.dst, op.src); err != nil {
				errs = append(errs, fmt.Errorf("rollback: could not move %s back to %s: %w", op.dst, op.src, err))
			}
		case opCopied:
			if err := os.Remove(op.dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, fmt.Errorf("rollback: could not remove copy %s: %w", op.dst, err))
			}
		}
	}
	// Deepest first; os.Remove refuses non-empty directories, so anything
	// another book placed meanwhile is kept.
	for i := len(createdDirs) - 1; i >= 0; i-- {
		_ = os.Remove(createdDirs[i])
	}
	return errors.Join(errs...)
}

// moveFile moves src to dst without ever replacing dst. A same-filesystem move
// is a rename (opRenamed). A cross-device move is a verified copy (opCopied):
// the caller removes the source once the whole book is in place.
func (o *Organizer) moveFile(src, dst string) (opState, error) {
	// Never move a symlink itself (a relative link would break): copy what
	// it points to and leave the target where it is.
	if info, err := os.Lstat(src); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		if err := o.copyNoReplace(src, dst, true); err != nil {
			return opPending, err
		}
		return opCopied, nil
	}

	err := o.renameNoReplace(src, dst)
	if err == nil {
		return opRenamed, nil
	}
	if !isCrossDevice(err) {
		return opPending, err
	}
	if err := o.copyNoReplace(src, dst, true); err != nil {
		return opPending, err
	}
	return opCopied, nil
}

// renameNoReplace renames src to dst on the same filesystem, failing with
// models.ErrDestinationExists instead of replacing an existing dst (os.Rename
// silently replaces it). It returns the cross-device error untouched so the
// caller can fall back to copying.
func (o *Organizer) renameNoReplace(src, dst string) error {
	// A hard link fails atomically when dst exists, which closes the race
	// with other workers (or programs) writing to the same folder.
	err := o.link(src, dst)
	if err == nil {
		if err := os.Remove(src); err != nil {
			// Both names point to the same data; drop the new one so the
			// file stays exactly where it was.
			_ = os.Remove(dst)
			return err
		}
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %s", models.ErrDestinationExists, dst)
	}
	if isCrossDevice(err) {
		return err
	}

	// Hard links are not supported here (FAT/exFAT, some network shares):
	// check, then rename.
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%w: %s", models.ErrDestinationExists, dst)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return o.rename(src, dst)
}

// copyFile copies src to dst (copy mode), never replacing an existing dst.
func (o *Organizer) copyFile(src, dst string) error {
	return o.copyNoReplace(src, dst, false)
}

// copyNoReplace copies src to dst without ever replacing dst. The data is
// written to a temporary file in the destination folder, flushed to disk and
// only then moved into place, so dst never exists half-written. With verify,
// the temporary file is read back and compared to what was read from src.
// Permissions and modification time are preserved.
func (o *Organizer) copyNoReplace(src, dst string, verify bool) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !srcInfo.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", src)
	}

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".audiosort-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	placed := false
	defer func() {
		if !placed {
			_ = os.Remove(tmpName)
		}
	}()

	sum, n, err := copyAndHash(tmp, src, verify)
	if err == nil && n != srcInfo.Size() {
		err = fmt.Errorf("short copy of %s: %d of %d bytes (file changed while copying?)", src, n, srcInfo.Size())
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}

	if err := os.Chmod(tmpName, srcInfo.Mode().Perm()); err != nil {
		return err
	}
	// Best effort: some filesystems refuse to set times.
	_ = os.Chtimes(tmpName, srcInfo.ModTime(), srcInfo.ModTime())

	if verify {
		written, err := hashFile(tmpName)
		if err != nil {
			return fmt.Errorf("copy verification failed: %w", err)
		}
		if written != sum {
			return fmt.Errorf("copy verification failed: %s differs from %s", dst, src)
		}
	}

	if err := o.renameNoReplace(tmpName, dst); err != nil {
		return err
	}
	placed = true
	return nil
}

// copyAdditionalFiles copies non-audio files (covers, metadata, cue sheets...)
// from the top of the source folder to the destination. It is best effort and
// never overwrites anything: a file that cannot be copied is skipped.
func (o *Organizer) copyAdditionalFiles(ctx context.Context, srcDir, dstDir string) {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return
	}

	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}

		name := entry.Name()
		if entry.IsDir() || isIgnoredName(name) || !o.shouldCopyAdditionalFile(name) {
			continue
		}

		srcFile := filepath.Join(srcDir, name)
		dstFile := filepath.Join(dstDir, name)
		if state, err := o.inspect(srcFile, dstFile); err != nil || state != opPending {
			continue // already there, identical, or a conflict: leave it
		}
		_ = o.copyFile(srcFile, dstFile)
	}
}

// shouldCopyAdditionalFile determines if a non-audio file should be copied
func (o *Organizer) shouldCopyAdditionalFile(filename string) bool {
	// Common metadata and cover file extensions
	additionalExts := map[string]bool{
		".jpg":  true,
		".jpeg": true,
		".png":  true,
		".gif":  true,
		".webp": true,
		".opf":  true,
		".txt":  true,
		".nfo":  true,
		".json": true,
		".xml":  true,
		".cue":  true,
	}

	ext := strings.ToLower(filepath.Ext(filename))
	return additionalExts[ext]
}
