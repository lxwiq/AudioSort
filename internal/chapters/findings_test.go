package chapters

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// halfway is a book whose renaming was cut after n changes on the disk.
func halfway(t *testing.T, n int) (h *harness, before map[string]string) {
	t.Helper()
	h = newHarness(t)
	h.addBook(t, "b1", "La Dune bleue", raw...)
	before = h.files(t, "b1")
	h.disk = hook(func(string, string, string) error {
		if n--; n < 0 {
			panic(errCrash)
		}
		return nil
	})
	if !survive(func() { _, _ = h.Run(t.Context(), renaming) }) {
		t.Fatal("no crash")
	}
	h.disk = nil
	return h, before
}

func (h *harness) path(id, name string) string {
	return filepath.Join(h.dir, filepath.FromSlash(h.items[id].RelPath), filepath.FromSlash(name))
}

// The library can be mounted halfway when the next run comes. The journal is the
// only trace of the hidden files, so it is kept until all of them are seen.
func TestJournalSurvivesAMissingFile(t *testing.T) {
	for n := 1; n < 12; n++ {
		h, before := halfway(t, n)
		aside := t.TempDir()
		var names []string // of one file, which can have two for an instant
		for name, content := range h.files(t, "b1") {
			if content == raw[n%3] {
				names = append(names, name)
			}
		}
		for _, name := range names {
			if err := os.Rename(h.path("b1", name), filepath.Join(aside, name)); err != nil {
				t.Fatal(err)
			}
		}
		left := h.files(t, "b1")
		b := only(t, h.run(t, RunOptions{Apply: true}), Failed)
		if !strings.Contains(b.Reason, "not found") || !strings.Contains(b.Reason, namesDir) {
			t.Fatalf("cut after %d changes, reason %q", n, b.Reason)
		}
		if got := h.files(t, "b1"); !maps.Equal(got, left) {
			t.Fatalf("cut after %d changes: files moved while one is missing: %q", n, got)
		}
		for _, name := range names {
			if err := os.Rename(filepath.Join(aside, name), h.path("b1", name)); err != nil {
				t.Fatal(err)
			}
		}
		only(t, h.run(t, RunOptions{Apply: true}), Restored)
		if got := h.files(t, "b1"); !maps.Equal(got, before) {
			t.Fatalf("cut after %d changes: %q", n, got)
		}
	}
}

// A renaming never starts over an unfinished one: its journal would be lost.
func TestJournalIsNeverReplaced(t *testing.T) {
	c := newCircle(t)
	if !survive(func() { _ = breakAfter(c.renamer, 4, true).apply(c.moves, nil, nil) }) {
		t.Fatal("no crash")
	}
	journal := *c.files.Journal
	if err := c.apply(c.moves[:1], nil, nil); err == nil || !strings.Contains(err.Error(), "not finished") {
		t.Errorf("got %v", err)
	}
	if known, err := c.store.bookFiles("b1"); err != nil || !slices.Equal(known.Journal.Moves, journal.Moves) {
		t.Errorf("journal %+v, %v", known.Journal, err)
	}

	// While the undoing fails, the run leaves the book alone.
	h, _ := halfway(t, 3)
	hidden := h.files(t, "b1")
	h.disk = hook(func(string, string, string) error { return errors.New("bad disk") })
	r := h.run(t, renaming)
	only(t, r, Failed)
	if got := h.files(t, "b1"); !maps.Equal(got, hidden) {
		t.Errorf("files changed: %q", got)
	}
}

// Another program can write a file under the new name at any moment.
func TestRenameNeverReplacesALateFile(t *testing.T) {
	c := newCircle(t)
	c.disk = hooked{c.disk, func(op, from, to string) error {
		if op == "link" && to == "e.mp3" { // after the last check, right before the change
			return os.WriteFile(filepath.Join(c.dir, to), []byte("new"), 0o600)
		}
		return nil
	}}
	if err := c.apply([]move{newMove(0, "a.mp3", "e.mp3")}, nil, nil); err == nil {
		t.Fatal("no error")
	}
	if got, want := c.content(t), circleBefore+" e.mp3=new"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestRenameWithoutHardLinks(t *testing.T) {
	c := newCircle(t)
	c.disk = hooked{c.disk, func(op, _, _ string) error {
		if op == "link" {
			return errors.New("operation not supported")
		}
		return nil
	}}
	if err := c.apply(c.moves, nil, nil); err != nil || c.content(t) != circleAfter {
		t.Errorf("got %s, %v", c.content(t), err)
	}
}

// The titles are sent after the rescan. When that fails, the next run sends them,
// even if the server made its own from the new names.
func TestTitlesAreSentLater(t *testing.T) {
	h := newHarness(t)
	h.rebuilds = true
	it := h.addBook(t, "b1", "La Dune bleue", "01.mp3", "02.mp3")
	it.Chapters = []Chapter{{0, 0, 100, "Le port"}, {1, 100, 200, "Le phare"}}
	h.fail["SetChapters"] = errors.New("boom")
	only(t, h.run(t, renaming), Failed)
	delete(h.fail, "SetChapters")
	only(t, h.run(t, RunOptions{RenameFiles: true}), Skipped)
	only(t, h.run(t, renaming), Applied)
	check(t, "chapters", titlesOf(it.Chapters), []string{"Le port", "Le phare"})
	h.quiet(t, renaming)

	// An undone renaming gives the former titles back too.
	it = h.addBook(t, "b2", "La Dune verte", "01.mp3", "02.mp3")
	it.Chapters = []Chapter{{0, 0, 100, "La mer"}, {1, 100, 200, "Le vent"}}
	h.disk = hook(func(_, _, to string) error {
		if strings.HasPrefix(to, "02 - ") {
			panic(errCrash)
		}
		return nil
	})
	survive(func() { _, _ = h.Run(t.Context(), renaming) })
	h.disk = nil
	only(t, h.run(t, RunOptions{Apply: true}), Restored)
	check(t, "chapters", titlesOf(it.Chapters), []string{"La mer", "Le vent"})
}

// Files that the user took out of the book are in its folder like the others.
func TestRenameWithAnExcludedFile(t *testing.T) {
	h := newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", append(slices.Clone(raw), "99 - Bonus.oga")...)
	it.AudioFiles[3].Excluded = true
	h.chapters(it)
	only(t, h.run(t, renaming), Applied)
	check(t, "files", fileNames(h.files(t, "b1")), []string{"01 - Le port.mp3", "02 - Le phare.mp3", "03 - Le vent.mp3", "99 - Bonus.oga"})
}

func TestRestoreWhatCanBe(t *testing.T) {
	restore := func(t *testing.T, h *harness) BookReport {
		t.Helper()
		r, err := h.Restore(t.Context(), "b1")
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Books) != 1 {
			t.Fatalf("got %+v", r.Books)
		}
		return r.Books[0]
	}
	renamed := func(t *testing.T) (*harness, *Item) {
		t.Helper()
		h := newHarness(t)
		it := h.addBook(t, "b1", "La Dune bleue", raw...)
		only(t, h.run(t, renaming), Applied)
		return h, it
	}

	t.Run("a file is gone", func(t *testing.T) {
		h, it := renamed(t)
		if err := os.Remove(h.path("b1", "02 - Le phare.mp3")); err != nil {
			t.Fatal(err)
		}
		h.scan(it)
		h.chapters(it)
		b := restore(t, h)
		if b.Outcome != Restored || !strings.Contains(b.Reason, "02 - Le phare.mp3 is not there") || !strings.Contains(b.Reason, "300 s") {
			t.Errorf("unexpected report %+v", b)
		}
		check(t, "files", fileNames(h.files(t, "b1")), []string{raw[0], raw[2]})
		if n := len(it.Chapters); n != 2 {
			t.Errorf("%d chapters for the 2 files left: those of 300 s were sent", n)
		}

		h.writeFile(t, "Author/La Dune bleue/02 - Le phare.mp3", raw[1]) // back from a backup
		h.age(t)
		h.scan(it)
		if b := restore(t, h); b.Outcome != Restored || b.Reason != "" {
			t.Errorf("the second time: %+v", b)
		}
		check(t, "files", fileNames(h.files(t, "b1")), raw)
		check(t, "chapters", titlesOf(it.Chapters),
			[]string{"01 - La Dune bleue - Le port", "02 - La Dune bleue - Le phare", "03 - La Dune bleue - Le vent"})
	})
	t.Run("an old name is taken", func(t *testing.T) {
		h, _ := renamed(t)
		h.writeFile(t, "Author/La Dune bleue/"+raw[0], "downloaded again")
		b := restore(t, h)
		if b.Outcome != Restored || !strings.Contains(b.Reason, "another file has this name") {
			t.Errorf("unexpected report %+v", b)
		}
		got := h.files(t, "b1")
		check(t, "files", fileNames(got), []string{"01 - La Dune bleue - Le port.mp3", "01 - Le port.mp3", raw[1], raw[2]})
		if got[raw[0]] != "downloaded again" || got["01 - Le port.mp3"] != raw[0] {
			t.Errorf("contents %q", got)
		}
	})
	t.Run("two files with the same old name", func(t *testing.T) {
		h, it := renamed(t)
		h.writeFile(t, "Author/La Dune bleue/"+raw[0], "downloaded again")
		h.age(t)
		h.scan(it)
		h.chapters(it)
		only(t, h.run(t, renaming), Applied)
		before := contents(h.files(t, "b1"))
		if b := restore(t, h); b.Outcome != Restored || !strings.Contains(b.Reason, "like another file") {
			t.Errorf("unexpected report %+v", b)
		}
		if got := h.files(t, "b1"); !maps.Equal(contents(got), before) || got[raw[0]] == "" {
			t.Errorf("files %q", got)
		}
	})
	t.Run("nothing can be", func(t *testing.T) {
		h, it := renamed(t)
		for name := range h.files(t, "b1") {
			if err := os.Remove(h.path("b1", name)); err != nil {
				t.Fatal(err)
			}
		}
		h.writeFile(t, "Author/La Dune bleue/x.mp3", "x")
		h.scan(it)
		if b := restore(t, h); b.Outcome != Failed || !strings.Contains(b.Reason, "nothing could be put back") || !strings.Contains(b.Reason, "and 1 more") {
			t.Errorf("unexpected report %+v", b)
		}
	})
	t.Run("after a crash", func(t *testing.T) {
		h, before := halfway(t, 5)
		if b := restore(t, h); b.Outcome != Unchanged {
			t.Errorf("unexpected report %+v", b)
		}
		if got := h.files(t, "b1"); !maps.Equal(got, before) {
			t.Errorf("files %q", got)
		}
	})
}

// The listing is made before the repairs, and the book is what counts.
func TestStaleListing(t *testing.T) {
	h := newHarness(t)
	h.rebuilds = true
	it := h.addBook(t, "b1", "La Dune bleue", raw...)
	h.run(t, RunOptions{Apply: true})
	h.writeFile(t, "Author/La Dune bleue/04 - La Dune bleue - La nuit.mp3", "late")
	h.age(t)
	r := h.run(t, RunOptions{Apply: true, Repair: true})
	if len(r.Repairs) != 1 || r.Repairs[0].Outcome != Applied {
		t.Fatalf("repairs %+v", r.Repairs)
	}
	only(t, r, Applied)
	check(t, "chapters", titlesOf(it.Chapters), []string{"Le port", "Le phare", "Le vent", "La nuit"})
	h.quiet(t, RunOptions{Apply: true, Repair: true})
}

// Without the repeated entries the book is shorter, and it is that length that is
// compared with the official recording, in a dry run too.
func TestDoublesDoNotCountInTheDuration(t *testing.T) {
	h := newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", "1.mp3", "2.mp3", "3.mp3")
	it.ASIN = "B0INVENTED"
	h.official["B0INVENTED"] = official(0, 0, 100, "Le port", "Le phare", "Le vent")
	it.AudioFiles = append(it.AudioFiles, it.AudioFiles[0])
	it.Duration = 400
	for _, apply := range []bool{false, true} {
		want := Proposed
		if apply {
			want = Applied
		}
		b := only(t, h.run(t, RunOptions{Repair: true, Apply: apply}), want)
		if !b.Official || b.Reason != officialApplied {
			t.Errorf("apply %v: %+v", apply, b)
		}
	}
	check(t, "chapters", titlesOf(it.Chapters), []string{"Le port", "Le phare", "Le vent"})
}

// Two library folders can hold the same relative path, and this machine only sees
// one of them.
func TestSamePathInTwoLibraries(t *testing.T) {
	h := newHarness(t)
	h.addBook(t, "b1", "La Dune bleue", raw...)
	twin := *h.items["b1"]
	twin.ID = "b2"
	h.items["b2"], h.folders["b2"] = &twin, "another library"
	r := h.run(t, RunOptions{RenameFiles: true, Repair: true, Apply: true})
	if len(r.Books) != 2 || r.Books[0].Outcome != Skipped || !strings.Contains(r.Books[0].Reason, "two library folders") {
		t.Errorf("got %+v", r.Books)
	}
	check(t, "calls", h.calls, nil)
	check(t, "files", fileNames(h.files(t, "b1")), raw)

	// Titles go through the server, which does not mix the two books up.
	for _, b := range h.run(t, RunOptions{Repair: true, Apply: true}).Books {
		if b.Outcome != Applied {
			t.Errorf("titles only: %+v", b)
		}
	}
	check(t, "files", fileNames(h.files(t, "b1")), raw)
}

// Removing an entry loses the progress of its listeners, so everything is checked
// again right before.
func TestGhostsAreCheckedAgain(t *testing.T) {
	tests := []struct {
		name    string
		change  func(t *testing.T, h *harness) // between the listing and the removal
		removed bool
	}{
		{"still a ghost", func(*testing.T, *harness) {}, true},
		{"a scan found its files", func(_ *testing.T, h *harness) { h.items["b1"].Missing = false }, false},
		{"the other one is missing now", func(_ *testing.T, h *harness) { h.items["b2"].Missing = true }, false},
		{"it moved", func(_ *testing.T, h *harness) { h.items["b1"].RelPath = "Author/Elsewhere" }, false},
		{"the other one is gone", func(_ *testing.T, h *harness) { delete(h.items, "b2") }, false},
		{"files of the ghost on the disk", func(t *testing.T, h *harness) {
			h.writeFile(t, "Author/La Dune bleue/04.mp3", "only the ghost knew it")
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			ghost := *h.addBook(t, "b2", "La Dune bleue", raw...)
			ghost.ID, ghost.Missing = "b1", true
			h.items["b1"], h.folders["b1"] = &ghost, "main"
			h.Server = changing{h.fakeServer, func() { tt.change(t, h) }}
			r := h.run(t, RunOptions{Repair: true, Apply: true})
			if _, there := h.items["b1"]; there == tt.removed {
				t.Errorf("removed: %v, repairs %+v", !there, r.Repairs)
			}
			if outcome := r.Repairs[0].Outcome; (outcome == Applied) != tt.removed {
				t.Errorf("outcome %s", outcome)
			}
		})
	}
}

// A copy that lacks files keeps their names: a transfer that starts again would
// otherwise put each of them there twice.
func TestIncompleteCopyKeepsItsNames(t *testing.T) {
	h := newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", raw...)
	it.ASIN = "B0INVENTED"
	h.official["B0INVENTED"] = official(0, 0, 100, "Un", "Deux", "Trois", "Quatre", "Cinq")
	b := only(t, h.run(t, renaming), Applied)
	if b.FilesRenamed != 0 || !strings.Contains(b.Reason, "files may be missing") {
		t.Errorf("got %+v", b)
	}
	check(t, "chapters", titlesOf(it.Chapters), []string{"Le port", "Le phare", "Le vent"})
	check(t, "files", fileNames(h.files(t, "b1")), raw)
	h.quiet(t, renaming)

	h.writeFile(t, it.RelPath+"/04 - La Dune bleue - La nuit.mp3", "x")
	h.writeFile(t, it.RelPath+"/05 - La Dune bleue - Le jour.mp3", "y")
	h.age(t)
	h.scan(it)
	h.now = func() time.Time { return time.Now().Add(time.Minute) }
	if b := only(t, h.run(t, renaming), Applied); b.FilesRenamed != 5 {
		t.Errorf("once complete: %+v", b)
	}
}
