package chapters

import (
	"context"
	"errors"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
)

// unlucky is a server that dies with the process at random moments.
type unlucky struct {
	*fakeServer
	crash func()
}

func (u unlucky) Rescan(ctx context.Context, id string) error {
	u.crash()
	defer u.crash()
	return u.fakeServer.Rescan(ctx, id)
}

func (u unlucky) SetChapters(ctx context.Context, id string, list []Chapter) error {
	u.crash()
	defer u.crash()
	return u.fakeServer.SetChapters(ctx, id, list)
}

func (u unlucky) Item(ctx context.Context, id string) (Item, error) {
	u.crash()
	return u.fakeServer.Item(ctx, id)
}

// TestRandomHistories runs and restores the same book again and again while the
// process dies and the disk fails at any point. No file may ever be lost. Once the
// trouble is over, one run leaves the book in order and Restore gives back exactly
// what was there at the start.
func TestRandomHistories(t *testing.T) {
	t.Parallel()
	pool := []string{"01.mp3", "02.mp3", "1 - Le port.mp3", "01 - Le port.mp3", "02 - Le Port.mp3", "03 - Le phare.MP3", "b.mp3",
		"CD1/01.mp3", "CD2/01.mp3", "CD2/02 - Le port.mp3", "02 - Partie 2.mp3", "Partie 1.mp3", "01 - Partie 1.mp3",
		"03 - " + strings.Repeat("é", 100) + ".mp3", "zz - " + strings.Repeat("語", 80) + ".mp3", "Chapitre 1 (1 sur 2).mp3", "Chapitre 1 (2 sur 2).mp3"}
	histories := 40
	if testing.Short() {
		histories = 10
	}
	for seed := range uint64(histories) { //nolint:gosec // a small constant
		rng := rand.New(rand.NewPCG(seed, 1)) //nolint:gosec // a test that can be repeated
		h := newHarness(t)
		h.Log = nil
		h.rebuilds = seed%2 == 0
		rng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		it := h.addBook(t, "b1", "La Dune bleue", pool[:2+rng.IntN(5)]...)
		for i, index := range rng.Perm(len(it.AudioFiles)) { // played in any order
			it.AudioFiles[i].Index = index
		}
		h.chapters(it)
		original, chapters := h.files(t, "b1"), slices.Clone(it.Chapters)

		trouble := true
		crash := func() {
			if trouble && rng.IntN(12) == 0 {
				panic(errCrash)
			}
		}
		h.Server = unlucky{h.fakeServer, crash}
		h.disk = hook(func(string, string, string) error {
			crash()
			if trouble && rng.IntN(16) == 0 {
				return errors.New("bad disk")
			}
			return nil
		})
		for range 1 + rng.IntN(6) {
			survive(func() {
				if rng.IntN(4) == 0 {
					_, _ = h.Restore(t.Context(), "b1")
					return
				}
				opts := RunOptions{Apply: true, RenameFiles: rng.IntN(3) > 0, Repair: rng.IntN(3) == 0}
				if rng.IntN(3) == 0 {
					opts.ItemID = "b1"
				}
				_, _ = h.Run(t.Context(), opts)
			})
			h.age(t)
			if got := h.files(t, "b1"); !maps.Equal(contents(got), contents(original)) {
				t.Fatalf("seed %d: files lost, left: %q", seed, got)
			}
		}

		trouble = false
		for range 2 { // the first one may only undo what was left halfway
			h.run(t, RunOptions{Apply: true, RenameFiles: true})
			h.age(t)
		}
		h.quiet(t, RunOptions{Apply: true, RenameFiles: true})
		for name := range h.files(t, "b1") {
			if strings.Contains(name, ".chapters-") {
				t.Fatalf("seed %d: a temporary name is left: %q", seed, h.files(t, "b1"))
			}
		}
		if _, err := os.Stat(h.StateDir); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Restore(t.Context(), "b1"); err != nil {
			if maps.Equal(h.files(t, "b1"), original) && slices.Equal(it.Chapters, chapters) {
				continue // it never needed a change
			}
			t.Fatalf("seed %d: %v", seed, err)
		}
		if got := h.files(t, "b1"); !maps.Equal(got, original) {
			t.Fatalf("seed %d: restored %q, want %q", seed, got, original)
		}
		if !slices.Equal(it.Chapters, chapters) {
			t.Fatalf("seed %d: restored chapters %q, want %q", seed, titlesOf(it.Chapters), titlesOf(chapters))
		}
	}
}

// contents counts the files by content, whatever their names: a file that has two
// names for an instant counts once.
func contents(files map[string]string) map[string]bool {
	out := make(map[string]bool)
	for _, content := range files {
		out[content] = true
	}
	return out
}
