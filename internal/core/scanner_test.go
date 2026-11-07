package core

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"audiosort/pkg/models"
)

// scanAll runs a scan and collects the books by path, failing the test if
// the scan does not finish in time (e.g. a symlink loop).
func scanAll(t *testing.T, root string) map[string]models.Audiobook {
	t.Helper()
	results, err := NewScanner(4).Scan(context.Background(), root)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	books := map[string]models.Audiobook{}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case book, ok := <-results:
			if !ok {
				return books
			}
			books[book.Path] = book
		case <-timeout:
			t.Fatal("Scan() did not finish")
		}
	}
}

func fileNames(book models.Audiobook) []string {
	var names []string
	for _, f := range book.Files {
		rel, err := filepath.Rel(book.Path, f.Path)
		if err != nil {
			rel = f.Path
		}
		names = append(names, filepath.ToSlash(rel))
	}
	slices.Sort(names)
	return names
}

func TestNewScanner_CapsHugeWorkerCounts(t *testing.T) {
	if got := NewScanner(1 << 30).workers; got != maxWorkers {
		t.Errorf("workers = %d, want %d", got, maxWorkers)
	}
	if got := NewScanner(maxWorkers).workers; got != maxWorkers {
		t.Errorf("workers = %d, want %d", got, maxWorkers)
	}
}

func TestScanner_Scan_MixedCaseExtensions(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"01.MP3", "02.M4B", "03.Flac", "notes.TXT"} {
		writeTestFile(t, filepath.Join(root, "Book", name), "x")
	}

	books := scanAll(t, root)
	book, ok := books[filepath.Join(root, "Book")]
	if !ok || len(books) != 1 {
		t.Fatalf("books = %v, want only Book", books)
	}
	if got, want := fileNames(book), []string{"01.MP3", "02.M4B", "03.Flac"}; !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
}

func TestScanner_Scan_IgnoresHiddenAndSystemEntries(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Book", "01.mp3"), "audio")
	writeTestFile(t, filepath.Join(root, "Book", "._01.mp3"), "appledouble")
	writeTestFile(t, filepath.Join(root, "Book", ".DS_Store"), "finder")
	// Netatalk keeps resource forks named exactly like the real files.
	writeTestFile(t, filepath.Join(root, "Book", ".AppleDouble", "01.mp3"), "fork")
	writeTestFile(t, filepath.Join(root, "@eaDir", "Book", "01.mp3"), "thumbnail data")
	writeTestFile(t, filepath.Join(root, "#recycle", "Deleted", "01.mp3"), "deleted")
	// Only AppleDouble leftovers: not a book.
	writeTestFile(t, filepath.Join(root, "Junk", "._02.mp3"), "appledouble")

	books := scanAll(t, root)
	if len(books) != 1 {
		t.Fatalf("found %d books (%v), want only Book", len(books), books)
	}
	book := books[filepath.Join(root, "Book")]
	if got, want := fileNames(book), []string{"01.mp3"}; !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
}

func TestScanner_Scan_MultiDiscIsOneBook(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{
		"Book/cover.jpg",
		"Book/CD1/01.mp3", "Book/CD1/02.mp3", "Book/CD 2/01.mp3",
		"Other/Disc 1/01.mp3", "Other/disc_02/01.mp3",
		"Parts/Part 01/01.mp3", "Parts/Part 02/01.mp3",
		"Mixed/intro.mp3", "Mixed/Disk 1/01.mp3",
		"Huge/Part 1/CD1/01.mp3", "Huge/Part 1/CD2/01.mp3",
	} {
		writeTestFile(t, filepath.Join(root, filepath.FromSlash(f)), "x")
	}

	books := scanAll(t, root)
	want := map[string][]string{
		"Book":  {"CD 2/01.mp3", "CD1/01.mp3", "CD1/02.mp3"},
		"Other": {"Disc 1/01.mp3", "disc_02/01.mp3"},
		"Parts": {"Part 01/01.mp3", "Part 02/01.mp3"},
		"Mixed": {"Disk 1/01.mp3", "intro.mp3"},
		"Huge":  {"Part 1/CD1/01.mp3", "Part 1/CD2/01.mp3"},
	}
	if len(books) != len(want) {
		var paths []string
		for p := range books {
			paths = append(paths, p)
		}
		t.Fatalf("found books %v, want %d (disc folders must not be books of their own)", paths, len(want))
	}
	for dir, files := range want {
		book, ok := books[filepath.Join(root, dir)]
		if !ok {
			t.Errorf("book %s not found", dir)
			continue
		}
		if got := fileNames(book); !slices.Equal(got, files) {
			t.Errorf("%s files = %v, want %v", dir, got, files)
		}
	}
}

func TestScanner_Scan_DiscRootIsScanned(t *testing.T) {
	root := filepath.Join(t.TempDir(), "CD1")
	writeTestFile(t, filepath.Join(root, "01.mp3"), "x")

	books := scanAll(t, root)
	if _, ok := books[root]; !ok || len(books) != 1 {
		t.Fatalf("books = %v, want the root itself", books)
	}
}

func TestScanner_Scan_NestedBooks(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Author", "Book 1", "01.mp3"), "x")
	writeTestFile(t, filepath.Join(root, "Author", "Book 2", "01.mp3"), "x")
	writeTestFile(t, filepath.Join(root, "Author", "Series", "Book 3", "01.mp3"), "x")
	if err := os.MkdirAll(filepath.Join(root, "Empty", "Deeper"), 0o755); err != nil {
		t.Fatal(err)
	}

	books := scanAll(t, root)
	for _, dir := range []string{"Author/Book 1", "Author/Book 2", "Author/Series/Book 3"} {
		if _, ok := books[filepath.Join(root, filepath.FromSlash(dir))]; !ok {
			t.Errorf("book %s not found", dir)
		}
	}
	if len(books) != 3 {
		t.Errorf("found %d books, want 3", len(books))
	}
}

func TestScanner_Scan_SymlinkLoopTerminates(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Book", "01.mp3"), "x")
	if err := os.Symlink(root, filepath.Join(root, "Book", "loop")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	if err := os.Symlink("..", filepath.Join(root, "Book", "parent")); err != nil {
		t.Fatal(err)
	}

	books := scanAll(t, root)
	if len(books) != 1 {
		t.Errorf("found %d books, want 1", len(books))
	}
}

func TestScanner_Scan_SymlinkedRoot(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	writeTestFile(t, filepath.Join(real, "Book", "01.mp3"), "x")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}

	books := scanAll(t, link)
	book, ok := books[filepath.Join(link, "Book")]
	if !ok || len(books) != 1 {
		t.Fatalf("books = %v, want %s (paths stay under the given root)", books, filepath.Join(link, "Book"))
	}
	if got := book.Files[0].Path; got != filepath.Join(link, "Book", "01.mp3") {
		t.Errorf("file path = %s", got)
	}
}

func TestScanner_Scan_SymlinkedAudioFiles(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "real.mp3")
	writeTestFile(t, target, "0123456789")
	if err := os.MkdirAll(filepath.Join(root, "Book"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "Book", "01.mp3")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "missing.mp3"), filepath.Join(root, "Book", "02.mp3")); err != nil {
		t.Fatal(err)
	}

	books := scanAll(t, root)
	book := books[filepath.Join(root, "Book")]
	if got, want := fileNames(book), []string{"01.mp3"}; !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v (a dangling link is not audio)", got, want)
	}
	if book.Files[0].Size != 10 {
		t.Errorf("size = %d, want the target's size 10", book.Files[0].Size)
	}
}

func skipIfPermissionsIgnored(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions are not enforced on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
}

func TestScanner_Scan_UnreadableDirectoryIsSkipped(t *testing.T) {
	skipIfPermissionsIgnored(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Good", "01.mp3"), "x")
	locked := filepath.Join(root, "Locked")
	writeTestFile(t, filepath.Join(locked, "Book", "01.mp3"), "x")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	books := scanAll(t, root)
	if _, ok := books[filepath.Join(root, "Good")]; !ok || len(books) != 1 {
		t.Errorf("books = %v, want only Good", books)
	}
}

func TestScanner_Scan_UnreadableRootIsAnError(t *testing.T) {
	skipIfPermissionsIgnored(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Book", "01.mp3"), "x")
	if err := os.Chmod(root, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })

	if _, err := NewScanner(4).Scan(context.Background(), root); err == nil {
		t.Error("Scan() of an unreadable root should fail instead of finding nothing")
	}
}

func TestScanner_Scan_CancelledWhileConsumerIsGone(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 50; i++ {
		writeTestFile(t, filepath.Join(root, fmt.Sprintf("Book %02d", i), "01.mp3"), "x")
	}

	ctx, cancel := context.WithCancel(context.Background())
	results, err := NewScanner(2).Scan(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	<-results // read one book, then walk away
	cancel()

	// The scanner must notice and close the channel (no leaked goroutines).
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-results:
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("results channel not closed after cancellation")
		}
	}
}

// --- detector ---

func TestDetector_Detect_TiesAreDeterministic(t *testing.T) {
	dest := t.TempDir()
	// One author/title book and one author/series/title book: a tie.
	writeTestFile(t, filepath.Join(dest, "A", "Book", "01.mp3"), "x")
	writeTestFile(t, filepath.Join(dest, "B", "Series", "Book", "01.mp3"), "x")

	d := NewDetector()
	for i := 0; i < 50; i++ {
		if got := d.Detect(dest); got != PatternAuthorTitle {
			t.Fatalf("run %d: Detect() = %q, want %q on a tie", i, got, PatternAuthorTitle)
		}
	}
}

func TestDetector_Detect_MultiDiscBooks(t *testing.T) {
	t.Run("author/title with disc folders", func(t *testing.T) {
		dest := t.TempDir()
		writeTestFile(t, filepath.Join(dest, "Author", "Book", "CD1", "01.mp3"), "x")
		writeTestFile(t, filepath.Join(dest, "Author", "Book", "CD2", "01.mp3"), "x")
		if got := NewDetector().Detect(dest); got != PatternAuthorTitle {
			t.Errorf("Detect() = %q, want %q (disc folders are not titles)", got, PatternAuthorTitle)
		}
	})
	t.Run("title with disc folders", func(t *testing.T) {
		dest := t.TempDir()
		writeTestFile(t, filepath.Join(dest, "Book", "Disc 1", "01.mp3"), "x")
		writeTestFile(t, filepath.Join(dest, "Book", "Disc 2", "01.mp3"), "x")
		if got := NewDetector().Detect(dest); got != PatternTitle {
			t.Errorf("Detect() = %q, want %q", got, PatternTitle)
		}
	})
	t.Run("author/series/title", func(t *testing.T) {
		dest := t.TempDir()
		writeTestFile(t, filepath.Join(dest, "Author", "Series", "Book", "01.mp3"), "x")
		if got := NewDetector().Detect(dest); got != PatternAuthorSeriesTitle {
			t.Errorf("Detect() = %q, want %q", got, PatternAuthorSeriesTitle)
		}
	})
}

func TestDetector_Detect_IgnoresHiddenFolders(t *testing.T) {
	dest := t.TempDir()
	writeTestFile(t, filepath.Join(dest, "Author", "Book", "01.mp3"), "x")
	// Volume bookkeeping would otherwise vote for "title".
	writeTestFile(t, filepath.Join(dest, ".Trashes", "01.mp3"), "x")
	writeTestFile(t, filepath.Join(dest, ".Recycle", "01.mp3"), "x")
	if got := NewDetector().Detect(dest); got != PatternAuthorTitle {
		t.Errorf("Detect() = %q, want %q", got, PatternAuthorTitle)
	}
}

func TestIsDiscDir(t *testing.T) {
	for name, want := range map[string]bool{
		"CD1": true, "cd 02": true, "CD-3": true, "Disc 2": true, "disk_10": true,
		"Part 01": true, "part1": true, "Pt 3": true, "Disc 1 of 3": true,
		"Book": false, "CD": false, "Disc One": false, "Part of Me": false,
		"Harry Potter CD1": false, "1984": false, ".CD1": false,
	} {
		if got := isDiscDir(name); got != want {
			t.Errorf("isDiscDir(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestIsIgnoredName(t *testing.T) {
	for name, want := range map[string]bool{
		".DS_Store": true, "._01.mp3": true, ".AppleDouble": true, "@eaDir": true,
		"#recycle": true, "$RECYCLE.BIN": true, "Thumbs.db": true, "desktop.ini": true,
		"01.mp3": false, "Book": false, "cover.jpg": false,
	} {
		if got := isIgnoredName(name); got != want {
			t.Errorf("isIgnoredName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestSortAudiobooks(t *testing.T) {
	want := []string{
		"/lib/alpha",
		"/lib/Beta",
		"/lib/beta", // same name but for case: the exact path breaks the tie
		"/lib/Saga/Vol 1",
		"/lib/saga/vol 2",
		"/lib/Saga - Extras", // after the Saga folder's books, not before them
		"/lib/zeta",
	}
	for i := range want {
		want[i] = filepath.FromSlash(want[i])
	}

	rng := rand.New(rand.NewPCG(1, 2))
	for run := 0; run < 20; run++ {
		books := make([]models.Audiobook, len(want))
		for i, p := range want {
			books[i].Path = p
		}
		rng.Shuffle(len(books), func(i, j int) { books[i], books[j] = books[j], books[i] })

		sortAudiobooks(books)
		got := make([]string, len(books))
		for i, b := range books {
			got[i] = b.Path
		}
		if !slices.Equal(got, want) {
			t.Fatalf("sortAudiobooks() order:\n got %q\nwant %q", got, want)
		}
	}
}

// Scan streams books in worker completion order; ScanSorted must return the
// same, path-ordered list on every run of the same library.
func TestScanner_ScanSorted_IsDeterministic(t *testing.T) {
	root := t.TempDir()
	var rel []string
	for i := 0; i < 30; i++ {
		name := fmt.Sprintf("Book %02d", i)
		if i%2 == 1 {
			name = strings.ToLower(name) // case must not split the list in two
		}
		rel = append(rel, name)
	}
	rel = append(rel, filepath.Join("Saga", "Vol 1"), filepath.Join("Saga", "Vol 2"), "Saga - Extras")

	var want []string
	for _, r := range rel {
		want = append(want, filepath.Join(root, r))
	}
	for i := len(want) - 1; i >= 0; i-- {
		writeTestFile(t, filepath.Join(want[i], "01.mp3"), "x")
	}

	for run := 0; run < 5; run++ {
		books, err := NewScanner(8).ScanSorted(context.Background(), root)
		if err != nil {
			t.Fatalf("ScanSorted() error = %v", err)
		}
		got := make([]string, len(books))
		for i, b := range books {
			got[i] = b.Path
		}
		if !slices.Equal(got, want) {
			t.Fatalf("run %d: ScanSorted() order:\n got %q\nwant %q", run, got, want)
		}
	}

	if _, err := NewScanner(1).ScanSorted(context.Background(), filepath.Join(root, "missing")); err == nil {
		t.Error("ScanSorted() on a missing root should fail like Scan")
	}
}
