package acquire

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"audiosort/internal/release"
)

// feedRelease is a release as the feed gives it: no format and no raw result.
func feedRelease(title string, seeders int) release.Release {
	return release.Release{GUID: "guid-" + title, Title: title, Size: 300 << 20, Seeders: seeders}
}

// newLatestWorld has a feed with a volume, a single book, a pack, a release
// nobody shares yet and one that is in no catalogue.
func newLatestWorld(t *testing.T) *world {
	w := newWorld(t)
	w.feed = []release.Release{
		feedRelease("Les.Veilleurs.de.Brume.T02.La.Reine.des.ronces.Corvin.2030.FR.[M4B]-AAA", 5),
		feedRelease("Corvin - Le Jardin des horloges [MP3]", 2),
		feedRelease("Les Veilleurs de Brume - Integrale", 50),
		feedRelease("Corvin - Un moulin sous la neige", 1),
		feedRelease("Corvin - Recette de confiture", 9),
	}
	// The catalogue only knows the volume without its number.
	w.hits["les veilleurs de brume la reine des ronces corvin"] = []release.Book{phare, reine}
	w.hits["corvin le jardin des horloges"] = []release.Book{jardin}
	return w
}

func TestLatest(t *testing.T) {
	w := newLatestWorld(t)
	want := []Outcome{OutcomeMatched, OutcomeMatched, OutcomeSkipped, OutcomeSkipped, OutcomeNotFound}
	for range 2 { // looking changes nothing, so the second time gives the same
		report, err := w.Latest(t.Context(), LatestOptions{})
		noError(t, err)
		equal(t, "outcomes", outcomes(report.Lines), want)
		check(t, "book", report.Lines[0].Book.ASIN, reine.ASIN)
		check(t, "new", report.New, 5)
		check(t, "matched", report.Matched, 2)
		check(t, "saved", len(w.onDisk().Seen)+len(w.onDisk().Queue), 0)
		w.reopen()
	}

	want[0], want[1] = OutcomeQueued, OutcomeQueued
	report, err := w.Latest(t.Context(), LatestOptions{Queue: true})
	noError(t, err)
	equal(t, "outcomes", outcomes(report.Lines), want)
	w.reopen()
	queue := w.State.Pending()
	equal(t, "queue", queuedASINs(queue), asins(reine, jardin))
	check(t, "to be searched before it is sent", queue[0].FromFeed, true)
	check(t, "search title", queue[0].SearchTitle, reine.Title)

	report, err = w.Latest(t.Context(), LatestOptions{Queue: true})
	noError(t, err)
	check(t, "listed again", report.Listed, 5)
	check(t, "new, only the one short of seeders", report.New, 1)
	equal(t, "catalogue searches", w.callsTo("find"), nil)

	report, err = w.Latest(t.Context(), LatestOptions{All: true})
	noError(t, err)
	want[0], want[1] = OutcomeOwned, OutcomeOwned
	equal(t, "all of them again", outcomes(report.Lines), want)

	w.at = w.at.Add(seenMemory)
	report, err = w.Latest(t.Context(), LatestOptions{})
	noError(t, err)
	check(t, "new after three months", report.New, 5)
}

func TestLatestTakesTheBestHit(t *testing.T) {
	longer := single("B0JARDIN09", "Le Jardin des horloges fanees")
	twin := single("B0JARDIN08", "Les Horloges du jardin") // same words, same length
	twin.Title = "Des horloges le Jardin"
	edition := single("B0JARDIN07", jardin.Title)
	const fanees, plain = "Corvin - Le Jardin des horloges fanees", "Corvin - Le Jardin des horloges"
	for _, tt := range []struct {
		name  string
		title string
		hits  []release.Book
		fail  string // book whose details are not available
		want  Outcome
		asin  string
	}{
		{"longer title last", fanees, []release.Book{jardin, longer}, "", OutcomeQueued, longer.ASIN},
		{"longer title first", fanees, []release.Book{longer, jardin}, "", OutcomeQueued, longer.ASIN},
		{"longer title not in the release", plain, []release.Book{longer, jardin}, "", OutcomeQueued, jardin.ASIN},
		{"two books equally good", plain, []release.Book{jardin, twin}, "", OutcomeNotFound, ""},
		{"two editions of one book", plain, []release.Book{jardin, edition}, "", OutcomeQueued, jardin.ASIN},
		{"better hit unavailable", fanees, []release.Book{jardin, longer}, longer.ASIN, OutcomeError, ""},
		{"worse hit unavailable", fanees, []release.Book{jardin, longer}, jardin.ASIN, OutcomeQueued, longer.ASIN},
		{"unrelated hit unavailable", plain, []release.Book{moulin, jardin}, moulin.ASIN, OutcomeQueued, jardin.ASIN},
		{"one of two editions unavailable", plain, []release.Book{jardin, edition}, jardin.ASIN, OutcomeQueued, edition.ASIN},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.addBooks(longer, twin, edition)
			w.feed = []release.Release{feedRelease(tt.title, 5)}
			w.hits[release.Normalize(tt.title)] = tt.hits
			if tt.fail != "" {
				w.fail = failOn("book " + tt.fail)
			}
			report, err := w.Latest(t.Context(), LatestOptions{Queue: true})
			noError(t, err)
			equal(t, "outcomes", outcomes(report.Lines), []Outcome{tt.want})
			check(t, "book", report.Lines[0].Book.ASIN, tt.asin)
			check(t, "queued", len(w.State.Pending()) == 1, tt.want == OutcomeQueued)
		})
	}
}

// The search without the volume number can find a better book than the first one.
func TestLatestTriesBothSearches(t *testing.T) {
	w := newWorld(t)
	longer := single("B0JARDIN09", "Le Jardin des horloges fanees")
	w.addBooks(longer)
	w.feed = []release.Release{feedRelease("Corvin - T01 - Le Jardin des horloges fanees", 5)}
	w.hits["corvin t01 le jardin des horloges fanees"] = []release.Book{jardin}
	w.hits["corvin le jardin des horloges fanees"] = []release.Book{longer}
	report, err := w.Latest(t.Context(), LatestOptions{})
	noError(t, err)
	check(t, "searches", len(w.callsTo("find")), 2)
	check(t, "book", report.Lines[0].Book.ASIN, longer.ASIN)
}

func TestLatestLooksAtSixHits(t *testing.T) {
	w := newLatestWorld(t)
	w.feed = w.feed[1:2]
	key := "corvin le jardin des horloges"
	w.hits[key] = []release.Book{moulin, moulin, moulin, moulin, moulin, jardin}
	report, err := w.Latest(t.Context(), LatestOptions{})
	noError(t, err)
	equal(t, "sixth", outcomes(report.Lines), []Outcome{OutcomeMatched})
	w.hits[key] = append([]release.Book{moulin}, w.hits[key]...)
	report, err = w.Latest(t.Context(), LatestOptions{})
	noError(t, err)
	equal(t, "seventh", outcomes(report.Lines), []Outcome{OutcomeNotFound})
}

func TestLatestLeavesKnownBooks(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setup func(*world)
		want  Outcome
	}{
		{"wanted", func(*world) {}, OutcomeQueued},
		{"owned", func(w *world) { w.owned = owns(jardin) }, OutcomeOwned},
		{"same title owned", func(w *world) { w.owned = []OwnedBook{{Title: jardin.Title}} }, OutcomeOwned},
		{"excluded", func(w *world) { w.Options.Exclude = asins(jardin) }, OutcomeOwned},
		{"queued", func(w *world) { w.enqueue(m4b(jardin, "AAA"), jardin) }, OutcomeOwned},
		{"requested", func(w *world) {
			w.requests = []Request{{ID: "r1", ASIN: jardin.ASIN, Status: StatusProcessing}}
		}, OutcomeOwned},
		{"request stuck", func(w *world) {
			w.requests = []Request{{ID: "r1", ASIN: jardin.ASIN, Status: StatusAwaitingSearch}}
		}, OutcomeQueued},
		{"other language", func(w *world) {
			b := jardin
			b.Language = "German"
			w.addBooks(b)
		}, OutcomeNotFound},
		{"gone from the catalogue", func(w *world) { delete(w.books, jardin.ASIN) }, OutcomeNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newLatestWorld(t)
			w.feed = w.feed[1:2]
			tt.setup(w)
			report, err := w.Latest(t.Context(), LatestOptions{Queue: true})
			noError(t, err)
			equal(t, "outcomes", outcomes(report.Lines), []Outcome{tt.want})
		})
	}
}

func TestLatestTakesABookOnce(t *testing.T) {
	w := newLatestWorld(t)
	w.feed = []release.Release{w.feed[1], feedRelease("Corvin - Le Jardin des horloges [M4B]", 4)}
	for _, queue := range []bool{false, true} {
		report, err := w.Latest(t.Context(), LatestOptions{Queue: queue})
		noError(t, err)
		check(t, "matched", report.Matched, 1)
		check(t, "already there", report.Owned, 1)
	}
	check(t, "queue", len(w.State.Pending()), 1)
}

func TestLatestErrorsAreNotRemembered(t *testing.T) {
	for _, call := range []string{"find", "book " + reine.ASIN, "series"} {
		w := newLatestWorld(t)
		w.feed = w.feed[:1]
		w.fail = failOn(call)
		report, err := w.Latest(t.Context(), LatestOptions{Queue: true})
		noError(t, err)
		equal(t, call, outcomes(report.Lines), []Outcome{OutcomeError})

		w.fail = func(string) error { return nil }
		w.reopen()
		report, err = w.Latest(t.Context(), LatestOptions{Queue: true})
		noError(t, err)
		equal(t, call+", next run", outcomes(report.Lines), []Outcome{OutcomeQueued})
	}
}

func TestLatestFeedErrors(t *testing.T) {
	w := newLatestWorld(t)
	w.fail = failOn("feed")
	report, err := w.Latest(t.Context(), LatestOptions{})
	noError(t, err)
	check(t, "one tracker down: errors", report.Errors, 1)
	check(t, "one tracker down: matches", report.Matched, 2)

	w.feed = nil
	if _, err := w.Latest(t.Context(), LatestOptions{}); !errors.Is(err, errRemote) {
		t.Errorf("all trackers down: got %v, want the error", err)
	}
}

func TestReleasesWithoutGUIDAreRemembered(t *testing.T) {
	w := newLatestWorld(t)
	for i := range w.feed {
		w.feed[i].GUID = ""
	}
	for _, want := range []int{5, 1} { // the one short of seeders is not remembered
		report, err := w.Latest(t.Context(), LatestOptions{Queue: true})
		noError(t, err)
		check(t, "new", report.New, want)
	}
}

func TestLatestInterrupted(t *testing.T) {
	w := newLatestWorld(t)
	ctx, cancel := context.WithCancel(t.Context())
	w.before = func(call string) {
		if call == "find corvin le jardin des horloges" {
			cancel()
		}
	}
	report, err := w.Latest(ctx, LatestOptions{Queue: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want an interruption", err)
	}
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeQueued})
	disk := w.onDisk()
	equal(t, "queue on disk", queuedASINs(disk.Queue), asins(reine))
	check(t, "releases seen", len(disk.Seen), 1)
}

func TestLatestSpacesItsCalls(t *testing.T) {
	w := newLatestWorld(t)
	_, err := w.Latest(t.Context(), LatestOptions{})
	noError(t, err)
	calls := len(w.callsTo("find", "book", "series"))
	check(t, "pauses", len(w.slept), calls-1)
	for _, d := range w.slept {
		check(t, "pause", d, 200*time.Millisecond)
	}
}

func TestNoGUIDInTheStateFile(t *testing.T) {
	w := newLatestWorld(t)
	_, err := w.Latest(t.Context(), LatestOptions{Queue: true})
	noError(t, err)
	raw, err := os.ReadFile(filepath.Join(w.dir, stateFile))
	noError(t, err)
	check(t, "remembered", len(w.onDisk().Seen) > 0, true)
	check(t, "GUID saved", strings.Contains(string(raw), "guid-"), false)
}
