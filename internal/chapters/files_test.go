package chapters

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var renaming = RunOptions{RenameFiles: true, Apply: true}

func fileNames(files map[string]string) []string { return slices.Sorted(maps.Keys(files)) }

func TestRenameFiles(t *testing.T) {
	h := newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", "CD1/01 LDB Le port.MP3", "CD1/02 LDB Le phare.mp3", "CD2/03 LDB Le vent.mp3", "cover.jpg")
	original := h.files(t, "b1")
	seed := filepath.Join(t.TempDir(), "seed.mp3") // the same file, shared with a torrent
	if err := os.Link(filepath.Join(h.dir, "Author", "La Dune bleue", "CD1", "01 LDB Le port.MP3"), seed); err != nil {
		t.Skipf("no hard links here: %v", err)
	}

	b := only(t, h.run(t, RunOptions{RenameFiles: true}), Proposed)
	if b.FilesRenamed != 3 || b.FileSamples[0] != (Sample{"CD1/01 LDB Le port.MP3", "CD1/01 - Le port.mp3"}) {
		t.Errorf("unexpected proposal %+v", b)
	}
	if got := h.files(t, "b1"); !maps.Equal(got, original) {
		t.Fatalf("a dry run renamed files: %q", got)
	}

	only(t, h.run(t, renaming), Applied)
	check(t, "calls", h.calls, []string{"Rescan b1", "SetChapters b1"})
	check(t, "chapters", titlesOf(it.Chapters), []string{"Le port", "Le phare", "Le vent"})
	want := map[string]string{
		"CD1/01 - Le port.mp3":  original["CD1/01 LDB Le port.MP3"],
		"CD1/02 - Le phare.mp3": original["CD1/02 LDB Le phare.mp3"],
		"CD2/03 - Le vent.mp3":  original["CD2/03 LDB Le vent.mp3"],
		"cover.jpg":             "cover.jpg",
	}
	if got := h.files(t, "b1"); !maps.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	shared, errA := os.Stat(seed)
	renamed, errB := os.Stat(filepath.Join(h.dir, "Author", "La Dune bleue", "CD1", "01 - Le port.mp3"))
	if errA != nil || errB != nil || !os.SameFile(shared, renamed) {
		t.Errorf("the renamed file is no longer the shared one: %v, %v", errA, errB)
	}

	for _, opts := range []RunOptions{{}, {RenameFiles: true}, {ItemID: "b1"}, {ItemID: "b1", RenameFiles: true}} {
		opts.Apply = true
		h.quiet(t, opts)
	}

	r, err := h.Restore(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if b := only(t, r, Restored); b.FilesRenamed != 3 {
		t.Errorf("unexpected report %+v", b)
	}
	if got := h.files(t, "b1"); !maps.Equal(got, original) {
		t.Errorf("restored files: %q, want %q", got, original)
	}
	check(t, "restored chapters", titlesOf(it.Chapters), []string{"01 LDB Le port", "02 LDB Le phare", "03 LDB Le vent"})
	if left, _ := os.ReadDir(filepath.Join(h.StateDir, namesDir)); len(left) > 0 {
		t.Errorf("names still remembered: %v", left)
	}
	h.quiet(t, renaming)
}

func TestRenameGuards(t *testing.T) {
	const book = "Author/La Dune bleue/"
	tests := []struct {
		name   string
		change func(t *testing.T, h *harness, it *Item)
		reason string
	}{
		{"file not on the server", func(t *testing.T, h *harness, _ *Item) {
			h.writeFile(t, book+"04 - Bonus.mp3", "x")
			h.age(t)
		}, "lists 3 files, not the same as the 4"},
		{"file gone", func(_ *testing.T, _ *harness, it *Item) { it.AudioFiles[1].Path = "elsewhere.mp3" }, "not the same"},
		{"recent file", func(t *testing.T, h *harness, _ *Item) { h.writeFile(t, book+"notes.txt", "x") }, "less than 10 minutes"},
		{"no duration", func(_ *testing.T, _ *harness, it *Item) { it.AudioFiles[0].Duration = 0 }, "duration"},
		{"parent folder", func(_ *testing.T, _ *harness, it *Item) { it.RelPath = "Author/../../outside" }, "unsafe"},
		{"absolute folder", func(_ *testing.T, h *harness, it *Item) { it.RelPath = filepath.ToSlash(h.dir) + "/" + book }, "unsafe"},
		{"whole library", func(_ *testing.T, _ *harness, it *Item) { it.RelPath = "" }, "unsafe"},
		{"file outside the book", func(_ *testing.T, _ *harness, it *Item) { it.AudioFiles[0].Path = "../La Dune bleue/" + raw[0] }, "not the same"},
		{"folder linked from outside", func(t *testing.T, h *harness, it *Item) {
			outside := t.TempDir()
			for _, name := range raw {
				if err := os.WriteFile(filepath.Join(outside, name), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(outside, filepath.Join(h.dir, "link")); err != nil {
				t.Skip(err)
			}
			it.RelPath = "link"
		}, "opening the book folder"},
		{"linked file", func(t *testing.T, h *harness, _ *Item) {
			p := filepath.Join(h.dir, filepath.FromSlash(book), raw[0])
			target := filepath.Join(t.TempDir(), "real.mp3")
			if err := errors.Join(os.Rename(p, target), os.Symlink(target, p)); err != nil {
				t.Skip(err)
			}
			h.age(t)
		}, "not the same"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			tt.change(t, h, h.addBook(t, "b1", "La Dune bleue", raw...))
			h.disk = hook(func(op, from, to string) error { t.Errorf("%s %s %s", op, from, to); return nil })
			b := only(t, h.run(t, renaming), Skipped)
			if !strings.Contains(b.Reason, tt.reason) {
				t.Errorf("reason %q, want %q", b.Reason, tt.reason)
			}
			check(t, "calls", h.calls, nil)
		})
	}
}

func TestRenameWaitsForTheCopy(t *testing.T) {
	h := newHarness(t)
	h.addBook(t, "b1", "La Dune bleue", raw...)
	h.now = func() time.Time { return time.Now().Add(-55 * time.Minute) } // the files are 5 minutes old
	only(t, h.run(t, renaming), Skipped)
	h.now = nil
	only(t, h.run(t, renaming), Applied)
}

// swapped is a book whose first two files are played the other way round, and
// whose third one only changes case.
func swapped(t *testing.T) (h *harness, order func()) {
	t.Helper()
	h = newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", "01 - Un.mp3", "02 - Deux.mp3", "03 - trois.mp3", "04 - Quatre.mp3")
	order = func() {
		for i, index := range []int{2, 1, 3, 4} {
			it.AudioFiles[i].Index = index
		}
	}
	order()
	return h, order
}

var swappedNames = []string{"01 - Deux.mp3", "02 - Un.mp3", "03 - Trois.mp3", "04 - Quatre.mp3"}

func TestRenameSwapsAndChangesCase(t *testing.T) {
	h, _ := swapped(t)
	only(t, h.run(t, renaming), Applied)
	got := h.files(t, "b1")
	check(t, "files", fileNames(got), swappedNames)
	if got["01 - Deux.mp3"] != "02 - Deux.mp3" || got["03 - Trois.mp3"] != "03 - trois.mp3" {
		t.Errorf("contents moved to the wrong file: %q", got)
	}
}

// hooked calls before each time a name is about to change on the disk.
type hooked struct {
	disk
	before func(op, from, to string) error
}

func hook(before func(op, from, to string) error) func(*os.Root) disk {
	return func(book *os.Root) disk { return hooked{book, before} }
}

func (h hooked) Link(from, to string) error {
	if err := h.before("link", from, to); err != nil {
		return err
	}
	return h.disk.Link(from, to)
}

func (h hooked) Remove(name string) error {
	if err := h.before("remove", name, ""); err != nil {
		return err
	}
	return h.disk.Remove(name)
}

func (h hooked) Rename(from, to string) error {
	if err := h.before("rename", from, to); err != nil {
		return err
	}
	return h.disk.Rename(from, to)
}

func TestCrashIsRepairedByTheNextRun(t *testing.T) {
	for n := range 2 * 6 { // three files move twice, each with a link and a removal
		h, order := swapped(t)
		before := h.files(t, "b1")
		left := n
		h.disk = hook(func(string, string, string) error {
			if left--; left < 0 {
				panic(errCrash)
			}
			return nil
		})
		if !survive(func() { _, _ = h.Run(t.Context(), renaming) }) {
			t.Fatal("no crash")
		}
		h.disk = nil

		if r := h.run(t, RunOptions{}); r.Books[0].Outcome != Skipped || !strings.Contains(r.Books[0].Reason, "interrupted") {
			t.Errorf("dry run: %+v", r.Books)
		}
		dir := h.LibraryDir
		h.LibraryDir = ""
		if r := h.run(t, RunOptions{Apply: true}); r.Books[0].Outcome != Failed {
			t.Errorf("without the library folder: %+v", r.Books)
		}
		h.LibraryDir = dir
		if r := h.run(t, RunOptions{Apply: true}); r.Books[0].Outcome != Restored {
			t.Fatalf("crash at rename %d: %+v", n, r.Books)
		}
		if got := h.files(t, "b1"); !maps.Equal(got, before) {
			t.Fatalf("crash at rename %d: %q", n, got)
		}
		h.age(t)
		order() // the rescan sorted the files by name
		only(t, h.run(t, renaming), Applied)
		check(t, "files", fileNames(h.files(t, "b1")), swappedNames)
	}
}

// The files are renamed but the server could not be told: the next run does it.
func TestRescanIsRemembered(t *testing.T) {
	h := newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", raw...)
	h.fail["Rescan"] = errors.New("boom")
	if b := only(t, h.run(t, renaming), Failed); !strings.Contains(b.Reason, "boom") {
		t.Errorf("reason %q", b.Reason)
	}
	delete(h.fail, "Rescan")
	only(t, h.run(t, renaming), Applied)
	check(t, "calls", h.calls, []string{"Rescan b1", "SetChapters b1"})
	check(t, "chapters", titlesOf(it.Chapters), []string{"Le port", "Le phare", "Le vent"})
	h.quiet(t, renaming)
}

// circle is a folder where a, b and c take each other's names and d changes case:
// its names look almost the same before and after.
type circle struct {
	renamer
	dir   string
	store *store
	moves []move
}

const (
	circleBefore = "a.mp3=a.mp3 b.mp3=b.mp3 c.mp3=c.mp3 d.mp3=d.mp3"
	circleAfter  = "D.mp3=d.mp3 a.mp3=c.mp3 b.mp3=a.mp3 c.mp3=b.mp3"
)

func newCircle(t *testing.T) *circle {
	t.Helper()
	c := &circle{dir: t.TempDir(), store: &store{dir: t.TempDir()}}
	for i, m := range [][2]string{{"a.mp3", "b.mp3"}, {"b.mp3", "c.mp3"}, {"c.mp3", "a.mp3"}, {"d.mp3", "D.mp3"}} {
		if err := os.WriteFile(filepath.Join(c.dir, m[0]), []byte(m[0]), 0o600); err != nil {
			t.Fatal(err)
		}
		c.moves = append(c.moves, newMove(i, m[0], m[1]))
	}
	book, err := os.OpenRoot(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	c.renamer = renamer{book: book, disk: book, files: &bookFiles{ID: "b1"}, save: c.store.saveBookFiles}
	return c
}

// content lists the files, hidden ones too, as name=contents.
func (c *circle) content(t *testing.T) string {
	t.Helper()
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(c.dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e.Name()+"="+string(data))
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

var errCrash = errors.New("crash")

// breakAfter lets n steps through (links, removals and saves). The next one panics,
// like a process that dies, or fails once, like a bad disk.
func breakAfter(r renamer, n int, crash bool) renamer {
	noLink := false
	step := func(op string) error {
		if noLink && op == "rename" {
			noLink = false
			return errCrash // the fallback does not work either
		}
		n--
		if n < 0 && crash {
			panic(errCrash)
		}
		if n == -1 {
			noLink = op == "link"
			return errCrash
		}
		return nil
	}
	save := r.save
	r.disk = hooked{r.disk, func(op, _, _ string) error { return step(op) }}
	r.save = func(b bookFiles) error {
		if err := step("save"); err != nil {
			return err
		}
		return save(b)
	}
	return r
}

// survive runs f and reports whether it crashed.
func survive(f func()) (crashed bool) {
	defer func() {
		if p := recover(); p != nil {
			if p != any(errCrash) {
				panic(p)
			}
			crashed = true
		}
	}()
	f()
	return false
}

func TestRenameSurvivesACrashAnywhere(t *testing.T) {
	const steps = 3 + 2*2*4 // saves, and four files that move twice with a link and a removal
	for n := range steps + 1 {
		c := newCircle(t)
		var err error
		crashed := survive(func() { err = breakAfter(c.renamer, n, true).apply(c.moves, nil, nil) })
		if n == steps {
			if crashed || err != nil || c.content(t) != circleAfter {
				t.Fatalf("without a crash: %v, %s", err, c.content(t))
			}
			break
		}
		if !crashed {
			t.Fatalf("no crash at step %d", n)
		}
		// The next process only knows what is on the disk. It crashes too, a little
		// later each time.
		for m := 0; ; m++ {
			known, err := c.store.bookFiles("b1")
			if err != nil {
				t.Fatal(err)
			}
			if known.Journal == nil {
				break
			}
			next := c.renamer
			next.files = &known
			if !survive(func() { err = breakAfter(next, m, true).undo() }) && err != nil {
				t.Fatalf("crash at step %d, repair: %v", n, err)
			}
		}
		if got := c.content(t); got != circleBefore {
			t.Fatalf("crash at step %d: got %s", n, got)
		}
	}
}

func TestRenameRollsBack(t *testing.T) {
	for n := range 2 + 2*2*4 { // all but the last save, after which the next run undoes it all
		c := newCircle(t)
		if err := breakAfter(c.renamer, n, false).apply(c.moves, nil, nil); !errors.Is(err, errCrash) {
			t.Fatalf("failure at step %d: got %v", n, err)
		}
		if got := c.content(t); got != circleBefore || c.files.Journal != nil {
			t.Errorf("failure at step %d: got %s, journal %v", n, got, c.files.Journal)
		}
	}
}

func TestRenameNeverReplacesAFile(t *testing.T) {
	c := newCircle(t)
	moves := []move{newMove(0, "a.mp3", "e.mp3"), newMove(1, "b.mp3", "f.mp3")}
	c.disk = hooked{c.disk, func(_, from, _ string) error {
		if from == "b.mp3" { // another program creates the target meanwhile
			if err := os.WriteFile(filepath.Join(c.dir, "f.mp3"), []byte("new"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}}
	if err := c.apply(moves, nil, nil); err == nil {
		t.Fatal("no error")
	}
	if got, want := c.content(t), circleBefore+" f.mp3=new"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if err := c.apply(moves, nil, nil); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("target there from the start: %v", err)
	}
	if err := c.apply([]move{newMove(0, "a.mp3", "../out.mp3")}, nil, nil); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Errorf("target outside: %v", err)
	}
}

func TestTargetNames(t *testing.T) {
	files := []AudioFile{{Path: "a.MP3"}, {Path: "CD2/b.m4a"}}
	taken := map[string]bool{"a.mp3": true, "cd2/b.m4a": true, "cd2/02 - le port.m4a": true}
	check(t, "taken", french.targetNames(files, []string{"Le port (1/2)", "Le port"}, taken),
		[]string{"01 - Le port (1 sur 2).mp3", "CD2/02 - Le port_.m4a"})

	many, titles := make([]AudioFile, 100), make([]string, 100)
	for i := range many {
		many[i].Path, titles[i] = fmt.Sprint(i, ".mp3"), "x"
	}
	if got := french.targetNames(many, titles, nil)[4]; got != "005 - X.mp3" {
		t.Errorf("got %q", got)
	}
}

func TestFileTitle(t *testing.T) {
	for in, want := range map[string]string{
		`Quoi : "ici" ?`: "Quoi - ici", "Le port:": "Le port", "12:30": "1230", `"ici"`: "Ici", "A/B": "AB", "Fin...": "Fin", "Un\x00\n": "Un",
		"A" + strings.Repeat("a", 118) + " b": "A" + strings.Repeat("a", 118),
		strings.Repeat("語", 100):              strings.Repeat("語", 78),
	} {
		if got := french.fileTitle(in); got != want {
			t.Errorf("fileTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
