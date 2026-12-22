package acquire

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"audiosort/internal/release"
)

func missingASINs(plan Plan) []string {
	var out []string
	for _, c := range plan.Missing {
		out = append(out, c.Book.ASIN)
	}
	return out
}

func owns(books ...release.Book) []OwnedBook {
	var out []OwnedBook
	for _, b := range books {
		out = append(out, OwnedBook{ID: "item-" + b.ASIN, ASIN: b.ASIN, Title: b.Title})
	}
	return out
}

func TestMissingOrderAndSources(t *testing.T) {
	w := newWorld(t)
	other := volume("B0AUTRE001", "Sel et boussoles", "1")
	other.Series, other.SeriesASIN = "Archipel noir", "S0ARCHI"
	next := other
	next.ASIN, next.Title = "B0AUTRE002", "La Derniere escale"
	w.addBooks(other, next)
	w.seriesByID["S0ARCHI"] = release.Series{ASIN: "S0ARCHI", Title: "Archipel noir (French Edition)", Books: []release.Book{other, next}}
	w.owned = owns(reine)
	w.categories = []Shelf{{Kind: ShelfCategory, CategoryID: "42", Name: "Aventure"}}
	w.shelves["popular"] = [][]release.Book{{jardin, next}, {phare}}
	w.shelves["new"] = [][]release.Book{{jardin}}
	w.shelves["Aventure"] = [][]release.Book{{moulin, jardin}}

	plan, err := w.Missing(t.Context(), MissingOptions{})
	noError(t, err)
	// Series before single books; one shelf book is enough to bring its series.
	equal(t, "missing", missingASINs(plan), asins(phare, cendres, other, next, jardin, moulin))
	var sources []string
	for _, c := range plan.Missing {
		sources = append(sources, c.Source)
	}
	equal(t, "sources", sources, []string{"library", "library", "popular", "popular", "popular", "Aventure"})
	first := plan.Missing[0]
	check(t, "series", first.Series, saga)
	equal(t, "siblings", first.Siblings, []string{reine.Title, cendres.Title})
	check(t, "clean series name", plan.Missing[2].Series, "Archipel noir")
	check(t, "single book", plan.Missing[4].Series, "")
	check(t, "errors", len(plan.Errors), 0)
	if searched := w.callsTo("search", "submit"); len(searched) > 0 {
		t.Errorf("the trackers must not be queried: %v", searched)
	}

	plan, err = w.Missing(t.Context(), MissingOptions{Sources: []string{"new"}})
	noError(t, err)
	equal(t, "new only", missingASINs(plan), asins(jardin))
	if _, err := w.Missing(t.Context(), MissingOptions{Sources: []string{"old"}}); err == nil {
		t.Error("an unknown source must be refused")
	}
}

func TestMissingReadsPages(t *testing.T) {
	w := newWorld(t)
	w.shelves["new"] = [][]release.Book{{}, {}, {}, {}, {}}
	for pages, want := range map[int]int{0: 3, 2: 2, 9: 5} {
		w.calls = nil
		_, err := w.Missing(t.Context(), MissingOptions{Sources: []string{"new"}, Pages: pages})
		noError(t, err)
		check(t, "pages read", len(w.callsTo("shelf")), want)
	}
}

func TestMissingKeepsOnlyWantedBooks(t *testing.T) {
	const dayAgo = -24 * time.Hour
	request := func(status, message string, age time.Duration) func(*world) {
		return func(w *world) {
			w.requests = []Request{{ID: "r1", ASIN: jardin.ASIN, Status: status, Error: message, UpdatedAt: w.at.Add(age)}}
		}
	}
	edit := func(change func(*release.Book)) func(*world) {
		return func(w *world) {
			b := jardin
			change(&b)
			w.addBooks(b)
		}
	}
	for _, tt := range []struct {
		name  string
		setup func(*world)
		want  bool
	}{
		{"nothing special", func(*world) {}, true},
		{"other language", edit(func(b *release.Book) { b.Language = "English" }), false},
		{"unknown language", edit(func(b *release.Book) { b.Language = "" }), false},
		{"abridged", edit(func(b *release.Book) { b.FormatType = "Abridged" }), false},
		{"unknown format", edit(func(b *release.Book) { b.FormatType = "" }), true},
		{"too short", edit(func(b *release.Book) { b.DurationMinutes = 44 }), false},
		{"just long enough", edit(func(b *release.Book) { b.DurationMinutes = 45 }), true},
		{"excluded", func(w *world) { w.Options.Exclude = []string{jardin.ASIN} }, false},
		{"owned", func(w *world) { w.owned = owns(jardin) }, false},
		{"owned, other edition", func(w *world) { w.owned = []OwnedBook{{Title: "LE JARDIN, des Horloges !"}} }, false},
		{"ignored", func(w *world) {
			b := jardin
			b.Ignored = true
			w.shelves["popular"] = [][]release.Book{{b}}
		}, false},
		{"downloading", request(StatusDownloading, "", dayAgo), false},
		{"available", request(StatusAvailable, "", dayAgo), false},
		{"unknown status", request("denied", "", dayAgo), false},
		{"awaiting search", request(StatusAwaitingSearch, "", dayAgo), true},
		{"failed", request(StatusFailed, "no seeders", dayAgo), true},
		{"torrent just replaced", request(StatusFailed, "Torrent not found in qBittorrent", 3*dayAgo+time.Minute), false},
		{"torrent gone for long", request(StatusFailed, "Torrent not found in qBittorrent", 3*dayAgo), true},
		{"failed, then requested again", func(w *world) {
			w.requests = []Request{
				{ID: "r2", ASIN: jardin.ASIN, Status: StatusDownloading, UpdatedAt: w.at},
				{ID: "r1", ASIN: jardin.ASIN, Status: StatusFailed, UpdatedAt: w.at.Add(dayAgo)},
			}
		}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.shelves["popular"] = [][]release.Book{{jardin}}
			tt.setup(w)
			plan, err := w.Missing(t.Context(), MissingOptions{Sources: []string{"popular"}})
			noError(t, err)
			check(t, "missing", len(plan.Missing) == 1, tt.want)
		})
	}
}

func TestMissingSkipsSeries(t *testing.T) {
	complete := volume("B0ENTIER01", saga+" : L'intégrale", "1-3")
	for _, tt := range []struct {
		name       string
		setup      func(*world)
		skip, want int
	}{
		{"complete edition owned", func(w *world) {
			w.owned = append(w.owned, owns(complete)...)
		}, 1, 0},
		{"complete edition owned, its details unavailable", func(w *world) {
			w.owned = append(w.owned, owns(complete)...)
			s := w.seriesByID["S0BRUME"]
			s.Books = append(slices.Clone(s.Books), complete)
			w.seriesByID["S0BRUME"] = s
			w.fail = failOn("book " + complete.ASIN)
		}, 1, 0},
		{"too many volumes", func(w *world) { w.Options.MaxSeriesVolumes = 2 }, 1, 0},
		{"other languages do not count", func(w *world) {
			w.Options.MaxSeriesVolumes = 3
			s := w.seriesByID["S0BRUME"]
			english := single("B0ENGLISH1", "The Drowned Lighthouse")
			english.Language = "English"
			s.Books = append(slices.Clone(s.Books), english)
			w.seriesByID["S0BRUME"] = s
		}, 0, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.addBooks(complete)
			w.owned = owns(phare)
			tt.setup(w)
			plan, err := w.Missing(t.Context(), MissingOptions{Sources: []string{"library"}})
			noError(t, err)
			check(t, "skipped series", len(plan.SkippedSeries), tt.skip)
			check(t, "missing", len(plan.Missing), tt.want)
		})
	}
}

func TestMissingListsATitleOnce(t *testing.T) {
	w := newWorld(t)
	reissue := jardin
	reissue.ASIN, reissue.Title = "B0JARDIN02", "Le jardin des Horloges"
	w.addBooks(reissue)
	w.shelves["popular"] = [][]release.Book{{jardin, reissue, moulin, cendres}}
	w.enqueue(m4b(cendres, "AAA"), cendres)
	w.State.data.Searched[moulin.ASIN] = w.at.Add(-time.Hour)

	plan, err := w.Missing(t.Context(), MissingOptions{Sources: []string{"popular"}})
	noError(t, err)
	equal(t, "missing", missingASINs(plan), asins(phare, reine, jardin))
	check(t, "queued", plan.Queued, 1)
	check(t, "recently searched", plan.RecentlySearched, 1)
}

func TestCatalogueAnswersAreCached(t *testing.T) {
	w := newWorld(t)
	w.owned = append(owns(phare), OwnedBook{ASIN: "B0INCONNU1", Title: "Gone from the catalogue"})
	missing := func() []string {
		t.Helper()
		w.reopen()
		plan, err := w.Missing(t.Context(), MissingOptions{Sources: []string{"library"}})
		noError(t, err)
		equal(t, "missing", missingASINs(plan), asins(reine, cendres))
		return w.callsTo("book", "series")
	}
	equal(t, "first run", missing(), []string{
		"book B0INCONNU1", "book B0PHARE001", "series S0BRUME", "book B0REINE002", "book B0CENDRE03"})
	equal(t, "second run", missing(), nil)
	w.at = w.at.Add(seriesMemory)
	equal(t, "a week later", missing(), []string{"series S0BRUME"})
	w.at = w.at.Add(bookMemory)
	check(t, "a month later", len(missing()), 5)
}

func TestCatalogueCallsAreSpaced(t *testing.T) {
	w := newWorld(t)
	w.owned = owns(phare)
	_, err := w.Missing(t.Context(), MissingOptions{Sources: []string{"library"}})
	noError(t, err)
	equal(t, "pauses", w.slept, []time.Duration{catalogPause, catalogPause, catalogPause})
}

func TestMissingReportsCatalogueErrors(t *testing.T) {
	w := newWorld(t)
	w.owned = owns(phare)
	w.shelves["popular"] = [][]release.Book{{jardin}}
	w.fail = func(call string) error {
		switch call {
		case "book " + reine.ASIN:
			return errRemote
		case "categories":
			return ErrNotFound // normal for a book, not for a listing
		}
		return nil
	}
	plan, err := w.Missing(t.Context(), MissingOptions{})
	noError(t, err)
	equal(t, "missing", missingASINs(plan), asins(cendres, jardin))
	check(t, "errors", len(plan.Errors), 2)

	w.fail = func(string) error { return nil }
	w.reopen()
	plan, err = w.Missing(t.Context(), MissingOptions{})
	noError(t, err)
	equal(t, "an error is not remembered", missingASINs(plan), asins(reine, cendres, jardin))
}

func TestMissingGivesUp(t *testing.T) {
	w := newWorld(t)
	for _, letter := range strings.Split("ABCDEFGHIJKLMNOP", "") {
		w.owned = append(w.owned, OwnedBook{ASIN: "B0" + letter, Title: letter})
	}
	w.fail = failOn("book")
	_, err := w.Missing(t.Context(), MissingOptions{})
	if !errors.Is(err, errRemote) {
		t.Fatalf("got %v, want the last error", err)
	}
	check(t, "calls", len(w.callsTo("book", "shelf", "categories")), maxCatalogErrors)

	for _, remote := range []string{"library", "requests"} {
		w.reopen()
		w.fail = failOn(remote)
		if _, err := w.Missing(t.Context(), MissingOptions{}); !errors.Is(err, errRemote) {
			t.Errorf("%s: got %v, want its error", remote, err)
		}
		check(t, "catalogue calls without knowing what is owned", len(w.callsTo("book")), 0)
	}
}

func TestRealClockCanBeInterrupted(t *testing.T) {
	s := &Service{}
	noError(t, s.wait(t.Context(), time.Nanosecond))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.wait(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want an interruption", err)
	}
}

func TestMissingInterrupted(t *testing.T) {
	w := newWorld(t)
	w.owned = owns(phare)
	ctx, cancel := context.WithCancel(t.Context())
	w.before = func(call string) {
		if call == "book "+reine.ASIN {
			cancel()
		}
	}
	plan, err := w.Missing(ctx, MissingOptions{Sources: []string{"library"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want an interruption", err)
	}
	check(t, "an interruption is not a catalogue error", len(plan.Errors), 0)

	w.before = func(string) {}
	w.reopen()
	_, err = w.Missing(t.Context(), MissingOptions{Sources: []string{"library"}})
	noError(t, err)
	equal(t, "calls left for the next run", w.callsTo("book", "series"), []string{"book B0REINE002", "book B0CENDRE03"})
}
