package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"audiosort/pkg/models"
)

// --- helpers ---

// makeBook creates a source audiobook folder holding the given files
// (relative path -> content) and returns the matching Audiobook.
func makeBook(t *testing.T, dir string, files map[string]string, title string) *models.Audiobook {
	t.Helper()
	book := &models.Audiobook{
		Path:     dir,
		Metadata: &models.BookMetadata{Title: title, Authors: []string{"Author"}},
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	// Deterministic order (the scanner reports files sorted by name).
	slices.Sort(names)
	for _, name := range names {
		path := filepath.Join(dir, name)
		writeTestFile(t, path, files[name])
		if isAudioFile(name) {
			book.Files = append(book.Files, models.AudioFile{Path: path, Size: int64(len(files[name]))})
		}
	}
	return book
}

// simulateDevices makes the organizer behave as if srcRoot and destRoot were
// on different filesystems: any rename or hard link between them fails with
// EXDEV, exactly like the kernel does.
func simulateDevices(o *Organizer, srcRoot, destRoot string) {
	crosses := func(a, b string) bool {
		under := func(p, root string) bool { return strings.HasPrefix(p, root+string(filepath.Separator)) }
		return (under(a, srcRoot) && under(b, destRoot)) || (under(a, destRoot) && under(b, srcRoot))
	}
	link, rename := o.link, o.rename
	o.link = func(oldpath, newpath string) error {
		if crosses(oldpath, newpath) {
			return &os.LinkError{Op: "link", Old: oldpath, New: newpath, Err: syscall.EXDEV}
		}
		return link(oldpath, newpath)
	}
	o.rename = func(oldpath, newpath string) error {
		if crosses(oldpath, newpath) {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
		}
		return rename(oldpath, newpath)
	}
}

// --- moves on the same filesystem ---

func TestOrganizer_Move_SameFilesystem(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
		"01.mp3": "one", "02.mp3": "two",
	}, "Title")

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	if res := o.Organize(context.Background(), book); res.Error != nil {
		t.Fatalf("Organize() error = %v", res.Error)
	}

	assertContent(t, filepath.Join(dest, "Author", "Title", "01.mp3"), "one")
	assertContent(t, filepath.Join(dest, "Author", "Title", "02.mp3"), "two")
	assertMissing(t, filepath.Join(src, "Book", "01.mp3"))
	assertMissing(t, filepath.Join(src, "Book", "02.mp3"))
	if book.Status != models.StatusDone {
		t.Errorf("Status = %q, want %q", book.Status, models.StatusDone)
	}
}

func TestOrganizer_Move_FallsBackToRenameWithoutHardLinks(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{"01.mp3": "one"}, "Title")

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	// FAT/exFAT and some network shares do not support hard links.
	o.link = func(oldpath, newpath string) error {
		return &os.LinkError{Op: "link", Old: oldpath, New: newpath, Err: syscall.EPERM}
	}
	if res := o.Organize(context.Background(), book); res.Error != nil {
		t.Fatalf("Organize() error = %v", res.Error)
	}
	assertContent(t, filepath.Join(dest, "Author", "Title", "01.mp3"), "one")
	assertMissing(t, filepath.Join(src, "Book", "01.mp3"))
}

// --- never overwrite ---

func TestOrganizer_NeverOverwritesExistingFile(t *testing.T) {
	for _, copyMode := range []bool{false, true} {
		t.Run(fmt.Sprintf("copyMode=%v", copyMode), func(t *testing.T) {
			src, dest := t.TempDir(), t.TempDir()
			existing := filepath.Join(dest, "Author", "Title", "02.mp3")
			writeTestFile(t, existing, "another book's chapter")

			book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
				"01.mp3": "one", "02.mp3": "two", "03.mp3": "three",
			}, "Title")

			o := NewOrganizer(dest, copyMode, false, PatternAuthorTitle)
			res := o.Organize(context.Background(), book)
			if !errors.Is(res.Error, models.ErrDestinationExists) {
				t.Fatalf("Organize() error = %v, want ErrDestinationExists", res.Error)
			}
			if book.Status != models.StatusError {
				t.Errorf("Status = %q, want %q", book.Status, models.StatusError)
			}

			// The existing file is untouched...
			assertContent(t, existing, "another book's chapter")
			// ...and the conflict is detected before anything is placed.
			assertMissing(t, filepath.Join(dest, "Author", "Title", "01.mp3"))
			assertMissing(t, filepath.Join(dest, "Author", "Title", "03.mp3"))
			for name, content := range map[string]string{"01.mp3": "one", "02.mp3": "two", "03.mp3": "three"} {
				assertContent(t, filepath.Join(src, "Book", name), content)
			}
		})
	}
}

func TestOrganizer_RenameNeverReplacesDestinationCreatedConcurrently(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{"01.mp3": "one"}, "Title")
	dst := filepath.Join(dest, "Author", "Title", "01.mp3")

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	// Another process creates the file between planning and placing.
	link := o.link
	o.link = func(oldpath, newpath string) error {
		if newpath == dst {
			writeTestFile(t, dst, "written by someone else")
		}
		return link(oldpath, newpath)
	}

	res := o.Organize(context.Background(), book)
	if !errors.Is(res.Error, models.ErrDestinationExists) {
		t.Fatalf("Organize() error = %v, want ErrDestinationExists", res.Error)
	}
	assertContent(t, dst, "written by someone else")
	assertContent(t, filepath.Join(src, "Book", "01.mp3"), "one")
}

func TestOrganizer_InPlaceReorganizeDoesNotTruncate(t *testing.T) {
	// Source and destination are the same library: every destination file
	// already is its own source. Copying a file onto itself used to truncate
	// it to zero bytes (audio and covers alike).
	for _, copyMode := range []bool{false, true} {
		t.Run(fmt.Sprintf("copyMode=%v", copyMode), func(t *testing.T) {
			lib := t.TempDir()
			book := makeBook(t, filepath.Join(lib, "Author", "Title"), map[string]string{
				"01.mp3": "one", "cover.jpg": "jpeg",
			}, "Title")

			o := NewOrganizer(lib, copyMode, false, PatternAuthorTitle)
			if res := o.Organize(context.Background(), book); res.Error != nil {
				t.Fatalf("Organize() error = %v", res.Error)
			}
			assertContent(t, filepath.Join(lib, "Author", "Title", "01.mp3"), "one")
			assertContent(t, filepath.Join(lib, "Author", "Title", "cover.jpg"), "jpeg")
		})
	}
}

func TestOrganizer_ResumesWhenIdenticalCopyExists(t *testing.T) {
	// A previous run was interrupted after copying 01.mp3.
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
		"01.mp3": "one", "02.mp3": "two",
	}, "Title")
	writeTestFile(t, filepath.Join(dest, "Author", "Title", "01.mp3"), "one")

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	if res := o.Organize(context.Background(), book); res.Error != nil {
		t.Fatalf("Organize() error = %v", res.Error)
	}
	assertContent(t, filepath.Join(dest, "Author", "Title", "01.mp3"), "one")
	assertContent(t, filepath.Join(dest, "Author", "Title", "02.mp3"), "two")
	assertMissing(t, filepath.Join(src, "Book", "01.mp3"))
	assertMissing(t, filepath.Join(src, "Book", "02.mp3"))
}

// --- cross-device moves ---

func TestOrganizer_Move_CrossDeviceCopiesVerifiesAndRemoves(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
		"01.mp3": "one", "CD2/01.mp3": "disc two",
	}, "Title")

	srcFile := filepath.Join(src, "Book", "01.mp3")
	mtime := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(srcFile, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(srcFile, 0o640); err != nil {
		t.Fatal(err)
	}

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	simulateDevices(o, src, dest)

	if res := o.Organize(context.Background(), book); res.Error != nil {
		t.Fatalf("Organize() error = %v", res.Error)
	}

	dstFile := filepath.Join(dest, "Author", "Title", "01.mp3")
	assertContent(t, dstFile, "one")
	assertContent(t, filepath.Join(dest, "Author", "Title", "CD2", "01.mp3"), "disc two")
	assertMissing(t, srcFile)
	assertMissing(t, filepath.Join(src, "Book", "CD2", "01.mp3"))

	info, err := os.Stat(dstFile)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(mtime) {
		t.Errorf("mtime = %v, want %v (preserved like a rename)", info.ModTime(), mtime)
	}
	if info.Mode().Perm() != 0o640 && os.PathSeparator == '/' {
		t.Errorf("mode = %v, want 0640", info.Mode().Perm())
	}
	assertNoTempFiles(t, dest)
}

func TestOrganizer_Move_CrossDeviceFailureKeepsEverySource(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
		"01.mp3": "one", "02.mp3": "two", "03.mp3": "three",
	}, "Title")

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	simulateDevices(o, src, dest)
	// Putting the finished copy of 03.mp3 into place fails (e.g. the disk
	// is full), after 01 and 02 were copied across.
	link, rename := o.link, o.rename
	failOn03 := func(oldpath, newpath string) error {
		if strings.HasPrefix(filepath.Base(oldpath), ".audiosort-") && filepath.Base(newpath) == "03.mp3" {
			return &os.LinkError{Op: "link", Old: oldpath, New: newpath, Err: syscall.ENOSPC}
		}
		return nil
	}
	o.link = func(oldpath, newpath string) error {
		if err := failOn03(oldpath, newpath); err != nil {
			return err
		}
		return link(oldpath, newpath)
	}
	o.rename = func(oldpath, newpath string) error {
		if err := failOn03(oldpath, newpath); err != nil {
			return err
		}
		return rename(oldpath, newpath)
	}

	res := o.Organize(context.Background(), book)
	if res.Error == nil {
		t.Fatal("Organize() should fail")
	}

	// Sources are only removed once the whole book is safely copied.
	for name, content := range map[string]string{"01.mp3": "one", "02.mp3": "two", "03.mp3": "three"} {
		assertContent(t, filepath.Join(src, "Book", name), content)
	}
	// The partial copies were cleaned up, including the folders created.
	assertMissing(t, filepath.Join(dest, "Author"))
}

// --- all-or-nothing ---

func TestOrganizer_Move_FailureRollsBackPlacedFiles(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
		"01.mp3": "one", "02.mp3": "two", "03.mp3": "three",
	}, "Title")

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	link, rename := o.link, o.rename
	o.link = func(oldpath, newpath string) error {
		if filepath.Base(oldpath) == "03.mp3" {
			return &os.LinkError{Op: "link", Old: oldpath, New: newpath, Err: syscall.EIO}
		}
		return link(oldpath, newpath)
	}
	o.rename = func(oldpath, newpath string) error {
		if filepath.Base(oldpath) == "03.mp3" {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EIO}
		}
		return rename(oldpath, newpath)
	}

	res := o.Organize(context.Background(), book)
	if !errors.Is(res.Error, syscall.EIO) {
		t.Fatalf("Organize() error = %v, want EIO", res.Error)
	}

	// The two files already moved were put back: the book is not split.
	for name, content := range map[string]string{"01.mp3": "one", "02.mp3": "two", "03.mp3": "three"} {
		assertContent(t, filepath.Join(src, "Book", name), content)
	}
	assertMissing(t, filepath.Join(dest, "Author"))
}

func TestOrganizer_Copy_FailureRemovesPartialCopies(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
		"01.mp3": "one", "02.mp3": "two",
	}, "Title")
	// 02.mp3 vanishes before it can be copied.
	if err := os.Remove(filepath.Join(src, "Book", "02.mp3")); err != nil {
		t.Fatal(err)
	}

	o := NewOrganizer(dest, true, false, PatternAuthorTitle)
	if res := o.Organize(context.Background(), book); res.Error == nil {
		t.Fatal("Organize() should fail")
	}
	assertContent(t, filepath.Join(src, "Book", "01.mp3"), "one")
	assertMissing(t, filepath.Join(dest, "Author"))
}

func TestOrganizer_CancelMidBookRollsBack(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
		"01.mp3": "one", "02.mp3": "two", "03.mp3": "three",
	}, "Title")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	link := o.link
	o.link = func(oldpath, newpath string) error {
		err := link(oldpath, newpath)
		cancel() // the user quits right after the first file was moved
		return err
	}

	res := o.Organize(ctx, book)
	if !errors.Is(res.Error, context.Canceled) {
		t.Fatalf("Organize() error = %v, want context.Canceled", res.Error)
	}
	if book.Error != "cancelled" {
		t.Errorf("book.Error = %q, want %q", book.Error, "cancelled")
	}
	for name, content := range map[string]string{"01.mp3": "one", "02.mp3": "two", "03.mp3": "three"} {
		assertContent(t, filepath.Join(src, "Book", name), content)
	}
	assertMissing(t, filepath.Join(dest, "Author"))
}

// --- layout ---

func TestOrganizer_MultiDiscKeepsDiscFolders(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
		"CD1/01.mp3": "disc one", "CD2/01.mp3": "disc two",
	}, "Title")

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	if res := o.Organize(context.Background(), book); res.Error != nil {
		t.Fatalf("Organize() error = %v", res.Error)
	}
	assertContent(t, filepath.Join(dest, "Author", "Title", "CD1", "01.mp3"), "disc one")
	assertContent(t, filepath.Join(dest, "Author", "Title", "CD2", "01.mp3"), "disc two")
}

func TestOrganizer_FileOutsideBookFolderStaysInBookDestination(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	outside := filepath.Join(src, "Elsewhere", "01.mp3")
	writeTestFile(t, outside, "one")
	if err := os.MkdirAll(filepath.Join(src, "Book"), 0o755); err != nil {
		t.Fatal(err)
	}
	book := &models.Audiobook{
		Path:     filepath.Join(src, "Book"),
		Files:    []models.AudioFile{{Path: outside}},
		Metadata: &models.BookMetadata{Title: "Title", Authors: []string{"Author"}},
	}

	o := NewOrganizer(dest, true, false, PatternAuthorTitle)
	if res := o.Organize(context.Background(), book); res.Error != nil {
		t.Fatalf("Organize() error = %v", res.Error)
	}
	assertContent(t, filepath.Join(dest, "Author", "Title", "01.mp3"), "one")
	assertMissing(t, filepath.Join(dest, "Author", "Elsewhere"))
}

func TestOrganizer_DuplicateDestinationNamesAreRejected(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	a := filepath.Join(src, "A", "01.mp3")
	b := filepath.Join(src, "B", "01.mp3")
	writeTestFile(t, a, "a")
	writeTestFile(t, b, "b")
	if err := os.MkdirAll(filepath.Join(src, "Book"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Both files live outside the book folder, so both fall back to 01.mp3.
	book := &models.Audiobook{
		Path:     filepath.Join(src, "Book"),
		Files:    []models.AudioFile{{Path: a}, {Path: b}},
		Metadata: &models.BookMetadata{Title: "Title", Authors: []string{"Author"}},
	}

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	if res := o.Organize(context.Background(), book); !errors.Is(res.Error, models.ErrDestinationExists) {
		t.Fatalf("Organize() error = %v, want ErrDestinationExists", res.Error)
	}
	assertContent(t, a, "a")
	assertContent(t, b, "b")
	assertMissing(t, filepath.Join(dest, "Author"))
}

func TestOrganizer_AdditionalFiles(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	book := makeBook(t, filepath.Join(src, "Book"), map[string]string{
		"01.mp3":      "one",
		"COVER.JPG":   "upper-case cover",
		"._COVER.JPG": "appledouble",
		"notes.txt":   "new notes",
		"album.nfo":   "nfo",
		"ignored.pdf": "pdf",
	}, "Title")
	destBook := filepath.Join(dest, "Author", "Title")
	writeTestFile(t, filepath.Join(destBook, "notes.txt"), "user's own notes")

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	if res := o.Organize(context.Background(), book); res.Error != nil {
		t.Fatalf("Organize() error = %v", res.Error)
	}

	assertContent(t, filepath.Join(destBook, "COVER.JPG"), "upper-case cover")
	assertContent(t, filepath.Join(destBook, "album.nfo"), "nfo")
	assertContent(t, filepath.Join(destBook, "notes.txt"), "user's own notes") // never overwritten
	assertMissing(t, filepath.Join(destBook, "._COVER.JPG"))
	assertMissing(t, filepath.Join(destBook, "ignored.pdf"))
	// Additional files are copied, never moved.
	assertContent(t, filepath.Join(src, "Book", "COVER.JPG"), "upper-case cover")
}

// --- concurrency ---

func TestOrganizer_ConcurrentBooksWithSameDestinationLoseNothing(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	const books = 8
	files := []string{"01.mp3", "02.mp3", "03.mp3"}

	var list []*models.Audiobook
	for i := 0; i < books; i++ {
		content := map[string]string{}
		for _, f := range files {
			content[f] = fmt.Sprintf("book %d %s", i, f)
		}
		// Every book resolves to the same Author/Title destination.
		list = append(list, makeBook(t, filepath.Join(src, fmt.Sprint(i)), content, "Title"))
	}

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	results := make([]models.Result, books)
	var wg sync.WaitGroup
	for i, book := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = o.Organize(context.Background(), book)
		}()
	}
	wg.Wait()

	succeeded := 0
	for i, res := range results {
		if res.Error == nil {
			succeeded++
		}
		for _, f := range files {
			want := fmt.Sprintf("book %d %s", i, f)
			srcPath := filepath.Join(src, fmt.Sprint(i), f)
			dstPath := filepath.Join(dest, "Author", "Title", f)
			if res.Error == nil {
				assertContent(t, dstPath, want)
				assertMissing(t, srcPath)
			} else {
				// A book that lost the race is left exactly where it was.
				assertContent(t, srcPath, want)
			}
		}
	}
	if succeeded > 1 {
		t.Errorf("%d books claim the same destination files", succeeded)
	}
}

// --- low-level helpers ---

func TestCopyFile_PreservesModeAndRefusesToOverwrite(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp3")
	dst := filepath.Join(dir, "dst.mp3")
	writeTestFile(t, src, "content")
	if err := os.Chmod(src, 0o600); err != nil {
		t.Fatal(err)
	}

	o := NewOrganizer(dir, true, false, PatternAuthorTitle)
	if err := o.copyFile(src, dst); err != nil {
		t.Fatalf("copyFile() error = %v", err)
	}
	assertContent(t, dst, "content")
	if info, err := os.Stat(dst); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}

	writeTestFile(t, src, "changed")
	if err := o.copyFile(src, dst); !errors.Is(err, models.ErrDestinationExists) {
		t.Fatalf("copyFile() over an existing file: error = %v, want ErrDestinationExists", err)
	}
	assertContent(t, dst, "content")
	assertNoTempFiles(t, dir)
}

func assertNoTempFiles(t *testing.T, root string) {
	t.Helper()
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".audiosort-") {
			t.Errorf("leftover temporary file %s", path)
		}
		return nil
	})
}

func TestSameContent(t *testing.T) {
	dir := t.TempDir()
	big := bytes.Repeat([]byte("abcdefgh"), 64*1024/8) // exactly one chunk
	cases := []struct {
		name string
		a, b []byte
		want bool
	}{
		{"identical", []byte("same"), []byte("same"), true},
		{"empty", nil, nil, true},
		{"different size", []byte("short"), []byte("longer"), false},
		{"same size, different bytes", []byte("abcd"), []byte("abce"), false},
		{"chunk multiple", big, big, true},
		{"differs after first chunk", append(append([]byte{}, big...), 'x'), append(append([]byte{}, big...), 'y'), false},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := filepath.Join(dir, fmt.Sprintf("a%d", i))
			b := filepath.Join(dir, fmt.Sprintf("b%d", i))
			if err := os.WriteFile(a, tc.a, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b, tc.b, 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := sameContent(a, b, int64(len(tc.a)), int64(len(tc.b)))
			if err != nil {
				t.Fatalf("sameContent() error = %v", err)
			}
			if got != tc.want {
				t.Errorf("sameContent() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMkdirAllTracked(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "a", "b", "c")

	created, err := mkdirAllTracked(target)
	if err != nil {
		t.Fatalf("mkdirAllTracked() error = %v", err)
	}
	want := []string{filepath.Join(root, "a"), filepath.Join(root, "a", "b"), target}
	if fmt.Sprint(created) != fmt.Sprint(want) {
		t.Errorf("created = %v, want %v", created, want)
	}

	created, err = mkdirAllTracked(target)
	if err != nil || len(created) != 0 {
		t.Errorf("existing directory: created = %v, err = %v; want none", created, err)
	}
}

func TestIsCrossDevice(t *testing.T) {
	if !isCrossDevice(&os.LinkError{Op: "rename", Err: syscall.EXDEV}) {
		t.Error("EXDEV should be a cross-device error")
	}
	if isCrossDevice(&os.LinkError{Op: "rename", Err: syscall.ENOENT}) {
		t.Error("ENOENT is not a cross-device error")
	}
	if isCrossDevice(errors.New("boom")) {
		t.Error("a plain error is not a cross-device error")
	}
}

func TestOrganizer_DuplicateIsNotTrustedWhileAnotherBookMayRollBack(t *testing.T) {
	// Two copies of the same book resolve to one destination: 01.mp3 is
	// identical, 02.mp3 differs. Book B must not count A's freshly placed
	// 01.mp3 as "already there" and delete its own source while A can still
	// fail and roll that file back.
	src, dest := t.TempDir(), t.TempDir()
	filesA := map[string]string{"01.mp3": "same chapter", "02.mp3": "edition A"}
	filesB := map[string]string{"01.mp3": "same chapter", "02.mp3": "edition B"}
	bookA := makeBook(t, filepath.Join(src, "A"), filesA, "Title")
	bookB := makeBook(t, filepath.Join(src, "B"), filesB, "Title")

	o := NewOrganizer(dest, false, false, PatternAuthorTitle)
	srcA02 := filepath.Join(src, "A", "02.mp3")
	bDone := make(chan models.Result, 1)
	var once sync.Once
	link := o.link
	o.link = func(oldpath, newpath string) error {
		if oldpath == srcA02 {
			// A has placed 01.mp3 and is about to place 02.mp3: B runs
			// now, in another worker. Give it time to finish if it can.
			once.Do(func() {
				go func() { bDone <- o.Organize(context.Background(), bookB) }()
				select {
				case res := <-bDone:
					bDone <- res
				case <-time.After(300 * time.Millisecond):
				}
			})
		}
		return link(oldpath, newpath)
	}

	resA := o.Organize(context.Background(), bookA)
	resB := <-bDone

	succeeded := 0
	for _, tc := range []struct {
		name  string
		res   models.Result
		files map[string]string
	}{{"A", resA, filesA}, {"B", resB, filesB}} {
		if tc.res.Error == nil {
			succeeded++
		}
		for name, content := range tc.files {
			if tc.res.Error == nil {
				// A book reported as organized is complete at the destination.
				assertContent(t, filepath.Join(dest, "Author", "Title", name), content)
				assertMissing(t, filepath.Join(src, tc.name, name))
			} else {
				// A book that failed is left exactly where it was.
				assertContent(t, filepath.Join(src, tc.name, name), content)
			}
		}
	}
	if succeeded != 1 {
		t.Errorf("%d books succeeded, want exactly 1 (A: %v, B: %v)", succeeded, resA.Error, resB.Error)
	}
	if n := len(o.destLocks.locks); n != 0 {
		t.Errorf("%d destination locks left behind", n)
	}
}
