package chapters

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var raw = []string{"01 - La Dune bleue - Le port.mp3", "02 - La Dune bleue - Le phare.mp3", "03 - La Dune bleue - Le vent.mp3"}

func TestRunDryThenApply(t *testing.T) {
	h := newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", raw...)
	before := slices.Clone(it.Chapters)

	r := h.run(t, RunOptions{})
	b := only(t, r, Proposed)
	if b.Changed != 3 || b.Samples[0] != (Sample{"01 - La Dune bleue - Le port", "Le port"}) || r.Applied {
		t.Errorf("unexpected proposal: %+v", b)
	}
	if len(h.calls) > 0 || !slices.Equal(it.Chapters, before) {
		t.Errorf("a dry run called %q", h.calls)
	}
	if _, err := os.Stat(h.StateDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a dry run made the state directory: %v", err)
	}

	only(t, h.run(t, RunOptions{Apply: true}), Applied)
	check(t, "chapters", titlesOf(it.Chapters), []string{"Le port", "Le phare", "Le vent"})
	for _, name := range []string{stateFile, backupFile} {
		info, err := os.Stat(filepath.Join(h.StateDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 && os.PathSeparator == '/' {
			t.Errorf("%s has mode %v", name, perm)
		}
	}

	h.quiet(t, RunOptions{Apply: true})
	if h.fetched != 0 {
		t.Errorf("a second run fetched %d books", h.fetched)
	}
	h.quiet(t, RunOptions{})
	h.quiet(t, RunOptions{Apply: true, ItemID: "b1"})
	if files := h.files(t, "b1"); len(files) != 3 || files[raw[0]] != raw[0] {
		t.Errorf("files were touched: %q", files)
	}
}

func TestRunEligibility(t *testing.T) {
	tests := []struct {
		name    string
		change  func(h *harness, it *Item)
		outcome Outcome // empty: nothing to report
		reason  string
		titles  []string // nil: unchanged
	}{
		{"several files", func(*harness, *Item) {}, Applied, "", []string{"Le port", "Le phare", "Le vent"}},
		{"embedded chapters", func(_ *harness, it *Item) {
			it.AudioFiles[1].HasChapters = true
			it.Chapters = []Chapter{{0, 0, 50, "Ch 1 [mp3]"}, {1, 50, 300, "Ch 2 [mp3]"}}
		}, Applied, "", []string{"Chapitre 1", "Chapitre 2"}},
		{"clean already", func(_ *harness, it *Item) {
			it.AudioFiles = it.AudioFiles[:1]
			it.Chapters = []Chapter{{0, 0, 50, "Le port"}, {1, 50, 100, "Le phare"}}
		}, "", "", nil},
		{"excluded files do not count", func(_ *harness, it *Item) {
			it.AudioFiles[1].Excluded, it.AudioFiles[2].Excluded = true, true
			it.Chapters = it.Chapters[:1]
		}, "", "", nil},
		{"playing order", func(_ *harness, it *Item) { it.AudioFiles[0].Index = 9 }, Applied, "", []string{"Le phare", "Le vent", "Le port"}},
		{"no duration", func(_ *harness, it *Item) { it.AudioFiles[2].Duration = 0 }, Skipped, "duration", nil},
		{"listed twice", func(_ *harness, it *Item) { it.AudioFiles = append(it.AudioFiles, it.AudioFiles[0]) }, Skipped, "twice", nil},
		{"chapters set by hand", func(_ *harness, it *Item) {
			it.Chapters = []Chapter{{0, 0, 30, "Un"}, {1, 30, 300, "Deux"}}
		}, "", "", nil},
		{"chapters of an unfinished copy", func(_ *harness, it *Item) {
			it.Chapters = []Chapter{{0, 0, 30, "Un"}, {1, 30, 90, "Deux"}}
		}, Applied, "", []string{"Le port", "Le phare", "Le vent"}},
		{"missing", func(_ *harness, it *Item) { it.Missing = true }, "", "", nil},
		{"server error", func(h *harness, _ *Item) { h.fail["SetChapters"] = errors.New("boom") }, Failed, "boom", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			it := h.addBook(t, "b1", "La Dune bleue", raw...)
			tt.change(h, it)
			want := titlesOf(it.Chapters)
			if tt.titles != nil {
				want = tt.titles
			}
			r := h.run(t, RunOptions{Apply: true})
			if tt.outcome != "" {
				if b := only(t, r, tt.outcome); !strings.Contains(b.Reason, tt.reason) {
					t.Errorf("reason %q, want %q", b.Reason, tt.reason)
				}
			} else if len(r.Books) > 0 {
				t.Errorf("unexpected report %+v", r.Books)
			}
			check(t, "chapters", titlesOf(it.Chapters), want)
			if tt.outcome != Skipped && tt.outcome != Failed {
				h.quiet(t, RunOptions{Apply: true})
			} else if r := h.run(t, RunOptions{Apply: true}); len(r.Books) != 1 {
				t.Errorf("not tried again: %+v", r)
			}
		})
	}
}

func TestRunOfficial(t *testing.T) {
	h := newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", raw...)
	it.ASIN = "b0invented"
	other := h.addBook(t, "b2", "Autre dune", "Autre dune 1.mp3", "Autre dune 2.mp3")
	other.ASIN = "B0NOTTHERE"
	h.official["B0INVENTED"] = official(0, 0, 60, "Chapitre 1", "Chapitre 2", "Chapitre 3", "Chapitre 4", "Chapitre 5")

	h.fail["OfficialChapters"] = errors.New("gateway timeout")
	r := h.run(t, RunOptions{Apply: true})
	if len(r.Books) != 2 || r.Books[0].Outcome != Applied || !strings.Contains(r.Books[0].Reason, "gateway timeout") {
		t.Fatalf("a failed lookup must not stop the titles: %+v", r.Books)
	}
	if h.pauses != 1 {
		t.Errorf("%d pauses for two lookups, want 1", h.pauses)
	}

	// The titles say more than the official ones, in another layout: kept.
	delete(h.fail, "OfficialChapters")
	h.quiet(t, RunOptions{Apply: true})
	check(t, "calls", h.calls, []string{"OfficialChapters B0INVENTED fr", "OfficialChapters B0NOTTHERE fr"})
	h.quiet(t, RunOptions{Apply: true})
	check(t, "calls", h.calls, nil)

	h.now = func() time.Time { return time.Now().Add(officialMemory + time.Hour) }
	h.official["B0NOTTHERE"] = official(0, 0, 50, "Chapitre 1", "Chapitre 2", "Chapitre 3", "Chapitre 4")
	b := only(t, h.run(t, RunOptions{Apply: true}), Applied)
	if b.ID != "b2" || !b.Official || b.Before != 2 || b.After != 4 {
		t.Errorf("unexpected report %+v", b)
	}
	h.quiet(t, RunOptions{Apply: true})
	h.quiet(t, RunOptions{Apply: true, ItemID: "b2"})

	// The server made one chapter per file again, or the user cut one out.
	list := slices.Clone(other.Chapters)
	other.Chapters = []Chapter{{0, 0, 100, "Autre dune 1"}, {1, 100, 200, "Autre dune 2"}}
	only(t, h.run(t, RunOptions{Apply: true}), Applied)
	if !slices.Equal(other.Chapters, list) {
		t.Errorf("official chapters not put back: %q", titlesOf(other.Chapters))
	}
	other.Chapters = append(slices.Clone(list[:2]), Chapter{2, 100, 200, "Chapitre 3"})
	h.quiet(t, RunOptions{Apply: true})
	other.Chapters = list

	// A lookup that fails later must not bring back one chapter per file.
	h.fail["OfficialChapters"] = errors.New("gateway timeout")
	only(t, h.run(t, RunOptions{Apply: true, ItemID: "b2"}), Failed)
	if len(other.Chapters) != 4 {
		t.Errorf("official chapters lost: %q", titlesOf(other.Chapters))
	}
}

func TestBackupComesFirst(t *testing.T) {
	h := newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", raw...)
	if err := os.MkdirAll(filepath.Join(h.StateDir, backupFile), 0o700); err != nil { // so it cannot be a file
		t.Fatal(err)
	}
	before := slices.Clone(it.Chapters)
	if _, err := h.Run(t.Context(), RunOptions{Apply: true, RenameFiles: true}); err == nil {
		t.Fatal("no error")
	}
	if len(h.calls) > 0 || !slices.Equal(it.Chapters, before) || h.files(t, "b1")[raw[0]] == "" {
		t.Errorf("changed without a backup: %q, %q", h.calls, h.files(t, "b1"))
	}
}

func TestRestoreFirstBackup(t *testing.T) {
	h := newHarness(t)
	it := h.addBook(t, "b1", "La Dune bleue", raw...)
	first := slices.Clone(it.Chapters)
	h.run(t, RunOptions{Apply: true})

	// A cut line, as after a crash, then a second change of the same book.
	f, err := os.OpenFile(filepath.Join(h.StateDir, backupFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"id":"b1","chap`)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	it.Chapters[0].Title = "Le port [mp3]"
	only(t, h.run(t, RunOptions{Apply: true, ItemID: "b1"}), Applied)

	if _, err := h.Restore(t.Context(), "b2"); err == nil {
		t.Error("restoring an unknown book: no error")
	}
	r, err := h.Restore(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	only(t, r, Restored)
	if !slices.Equal(it.Chapters, first) {
		t.Errorf("got %+v, want %+v", it.Chapters, first)
	}
	h.quiet(t, RunOptions{Apply: true, RenameFiles: true, Repair: true})
	if r, err = h.Restore(t.Context(), "all"); err != nil {
		t.Fatal(err)
	}
	only(t, r, Unchanged)
	only(t, h.run(t, RunOptions{Apply: true, ItemID: "b1"}), Applied)
}

func TestRunStops(t *testing.T) {
	h := newHarness(t)
	h.addBook(t, "b1", "La Dune bleue", raw...)
	if _, err := h.Run(t.Context(), RunOptions{ItemID: "nope"}); err == nil {
		t.Error("unknown book: no error")
	}
	h.fail["Items"] = errors.New("boom")
	if _, err := h.Run(t.Context(), RunOptions{}); err == nil {
		t.Error("listing failed: no error")
	}
	delete(h.fail, "Items")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := h.Run(ctx, RunOptions{Apply: true}); !errors.Is(err, context.Canceled) || len(r.Books) > 0 {
		t.Errorf("cancelled: %+v, %v", r, err)
	}
	h.LibraryDir = ""
	for _, opts := range []RunOptions{{RenameFiles: true}, {Repair: true}} {
		if _, err := h.Run(t.Context(), opts); err == nil {
			t.Errorf("%+v without a library folder: no error", opts)
		}
	}
	st, err := openStore(h.StateDir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer st.close()
	if _, err := h.Run(t.Context(), RunOptions{Apply: true}); !errors.Is(err, ErrBusy) {
		t.Errorf("second run at the same time: %v", err)
	}
	if err := os.WriteFile(filepath.Join(h.StateDir, stateFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Run(t.Context(), RunOptions{}); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Errorf("corrupt state: %v", err)
	}
}

func TestRepair(t *testing.T) {
	h := newHarness(t)
	h.addBook(t, "b1", "La Dune bleue", raw...)
	h.addBook(t, "b1-ghost", "La Dune bleue").Missing = true
	h.addBook(t, "b6", "La Mer", "01 Un.mp3", "02 Deux.mp3")
	for id, folder := range map[string]string{"b6-other": "another library", "b6-unknown": ""} {
		h.addBook(t, id, "La Mer").Missing = true
		h.folders[id] = folder
	}
	late := h.addBook(t, "b4", "Le Phare", "01 Un.mp3", "02 Deux.mp3")
	late.AudioFiles, late.Chapters = late.AudioFiles[:1], late.Chapters[:1]
	double := h.addBook(t, "b5", "Le Vent", "01 Un.mp3", "02 Deux.mp3")
	double.AudioFiles = append(double.AudioFiles, double.AudioFiles[0])
	h.fail["Rescan"] = errors.New("boom") // so that the double entry stays

	files := len(h.files(t, "b1"))
	want := []Repair{
		{"b1-ghost", "La Dune bleue", RemoveGhost, Proposed, "Author/La Dune bleue"},
		{"b4", "Le Phare", RescanFiles, Proposed, "1 files on the server, 2 on the disk"},
		{"b5", "Le Vent", RescanFiles, Proposed, "3 files on the server, 2 on the disk"},
		{"b5", "Le Vent", DropDoubles, Proposed, "1 of 3 entries"},
	}
	if r := h.run(t, RunOptions{Repair: true}); !slices.Equal(r.Repairs, want) || len(h.calls) > 0 {
		t.Errorf("dry run: %+v, calls %q", r.Repairs, h.calls)
	}
	r := h.run(t, RunOptions{Repair: true, Apply: true})
	var outcomes []Outcome
	for _, rep := range r.Repairs {
		outcomes = append(outcomes, rep.Outcome)
	}
	if !slices.Equal(outcomes, []Outcome{Applied, Failed, Failed, Applied}) {
		t.Errorf("repairs: %+v", r.Repairs)
	}
	if h.items["b1-ghost"] != nil || h.items["b6-other"] == nil || h.items["b6-unknown"] == nil {
		t.Errorf("wrong entries removed, left: %v", h.items)
	}
	if len(double.AudioFiles) != 2 {
		t.Errorf("b5 has %+v", double.AudioFiles)
	}
	if got := len(h.files(t, "b1")); got != files {
		t.Errorf("%d files left of %d", got, files)
	}

	// At most one rescan an hour, even after a failure.
	delete(h.fail, "Rescan")
	h.quiet(t, RunOptions{Repair: true, Apply: true})
	h.now = func() time.Time { return time.Now().Add(rescanPause + time.Minute) }
	if h.run(t, RunOptions{Repair: true, Apply: true}); !slices.Contains(h.calls, "Rescan b4") || len(late.AudioFiles) != 2 {
		t.Errorf("not rescanned: %q", h.calls)
	}
}

func TestRepairWaitsForTheCopy(t *testing.T) {
	h := newHarness(t)
	h.addBook(t, "b1", "La Dune bleue", raw...)
	h.run(t, RunOptions{Apply: true})
	h.writeFile(t, "Author/La Dune bleue/04.mp3", "being copied")
	h.quiet(t, RunOptions{Repair: true, Apply: true})
	h.age(t)
	if r := h.run(t, RunOptions{Repair: true, Apply: true}); len(r.Repairs) != 1 || r.Repairs[0].Outcome != Applied {
		t.Errorf("repairs: %+v", r.Repairs)
	}
}
