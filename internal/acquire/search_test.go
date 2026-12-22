package acquire

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"audiosort/internal/release"
)

func candidate(b release.Book) Candidate {
	c := Candidate{Book: b, Source: "library"}
	if b.SeriesASIN == "" {
		return c
	}
	c.Series = saga
	for _, other := range []release.Book{phare, reine, cendres} {
		if other.ASIN != b.ASIN {
			c.Siblings = append(c.Siblings, other.Title)
		}
	}
	return c
}

func candidates(books ...release.Book) []Candidate {
	var out []Candidate
	for _, b := range books {
		out = append(out, candidate(b))
	}
	return out
}

func TestSearchBySeriesThenTitle(t *testing.T) {
	w := newWorld(t)
	w.releases[saga] = []release.Release{mp3(phare, "AAA"), m4b(phare, "BBB"), m4b(reine, "BBB")}
	w.releases[cendres.Title] = []release.Release{mp3(cendres, "CCC")}

	report, err := w.Service.Search(t.Context(), candidates(phare, reine, cendres, jardin), 10)
	noError(t, err)
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeQueued, OutcomeQueued, OutcomeQueued, OutcomeNotFound})
	// One query for the series, then one title for each book it did not give.
	equal(t, "queries", w.callsTo("search"), []string{
		"search " + saga, "search " + cendres.Title, "search " + jardin.Title})
	equal(t, "pauses between queries", w.slept, []time.Duration{12 * time.Second, 12 * time.Second})
	check(t, "searched", report.Searched, 4)
	check(t, "queued", report.Queued, 3)
	check(t, "not found", report.NotFound, 1)

	w.reopen()
	queue := w.State.Pending()
	equal(t, "queue", queuedASINs(queue), asins(phare, reine, cendres))
	check(t, "M4B preferred", queue[0].Release.Title, m4b(phare, "BBB").Title)
	check(t, "query of a volume", queue[0].SearchTitle, saga)
	check(t, "query by title", queue[2].SearchTitle, cendres.Title)
	check(t, "searched without success", w.State.recentlySearched(jardin.ASIN, w.at), true)
	check(t, "found books are not", len(w.State.data.Searched), 1)
}

func TestSearchUsesAReleaseOnce(t *testing.T) {
	w := newWorld(t)
	longer := single("B0JARDIN09", "Le Jardin des horloges fanees")
	w.addBooks(longer)
	only := []release.Release{m4b(longer, "AAA")} // fits both titles
	w.releases[jardin.Title], w.releases[longer.Title] = only, only

	report, err := w.Service.Search(t.Context(), candidates(longer, jardin), 10)
	noError(t, err)
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeQueued, OutcomeNotFound})

	// The queue of an earlier run holds its releases too.
	w.State.data.Searched = map[string]time.Time{}
	noError(t, w.State.save())
	w.reopen()
	report, err = w.Service.Search(t.Context(), candidates(longer, jardin), 10)
	noError(t, err)
	equal(t, "next run", outcomes(report.Lines), []Outcome{OutcomeNotFound})
}

func TestSearchNothingSafe(t *testing.T) {
	w := newWorld(t)
	eponymous := volume("B0BRUME000", saga, "0")
	report, err := w.Service.Search(t.Context(), candidates(eponymous, jardin, moulin), 1)
	noError(t, err)
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeUnsafe, OutcomeNotFound})
	equal(t, "the limit counts searched books only", w.callsTo("search"), []string{"search " + jardin.Title})
	if !strings.Contains(report.Lines[0].Reason, "nothing safe to search") {
		t.Errorf("reason: %q", report.Lines[0].Reason)
	}
}

func TestNotFoundIsRememberedTwoWeeks(t *testing.T) {
	w := newWorld(t)
	w.shelves["popular"] = [][]release.Book{{jardin}}
	missing := func() int {
		t.Helper()
		w.reopen()
		plan, err := w.Missing(t.Context(), MissingOptions{Sources: []string{"popular"}})
		noError(t, err)
		return len(plan.Missing)
	}
	_, err := w.Service.Search(t.Context(), candidates(jardin), 10)
	noError(t, err)
	check(t, "the same day", missing(), 0)
	w.at = w.at.Add(searchMemory)
	check(t, "two weeks later", missing(), 1)
}

func TestSearchErrorIsNotNotFound(t *testing.T) {
	w := newWorld(t)
	w.fail = failOn("search " + saga) // the title search answers, with nothing
	report, err := w.Service.Search(t.Context(), candidates(phare, jardin), 10)
	noError(t, err)
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeError, OutcomeNotFound})
	if !strings.Contains(report.Lines[0].Reason, errRemote.Error()) {
		t.Errorf("reason: %q", report.Lines[0].Reason)
	}
	w.reopen()
	check(t, "remembered after an error", w.State.recentlySearched(phare.ASIN, w.at), false)
	check(t, "remembered after an answer", w.State.recentlySearched(jardin.ASIN, w.at), true)

	// The title alone can still find the book.
	w.releases[phare.Title] = []release.Release{m4b(phare, "AAA")}
	report, err = w.Service.Search(t.Context(), candidates(phare), 10)
	noError(t, err)
	equal(t, "found by title", outcomes(report.Lines), []Outcome{OutcomeQueued})
}

func TestSearchStopsAfterThreeErrors(t *testing.T) {
	w := newWorld(t)
	books := []release.Book{jardin, moulin}
	for _, title := range []string{"Trois lampes rouges", "Une valise verte", "Quatre hivers muets", "Le violon casse"} {
		books = append(books, single("B0"+title[:5], title))
	}
	down := map[int]bool{1: true, 2: true, 4: true, 5: true, 6: true} // an answer in between starts the count again
	n := 0
	w.fail = func(call string) error {
		if n++; down[n] {
			return errRemote
		}
		return nil
	}
	report, err := w.Service.Search(t.Context(), candidates(books...), 10)
	if !errors.Is(err, errRemote) {
		t.Fatalf("got %v, want the last error", err)
	}
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{
		OutcomeError, OutcomeError, OutcomeNotFound, OutcomeError, OutcomeError, OutcomeError})

	w.fail = failOn("search")
	w.calls = nil
	report, err = w.Service.Search(t.Context(), candidates(phare, reine, cendres), 10)
	if !errors.Is(err, errRemote) {
		t.Fatalf("got %v, want the last error", err)
	}
	check(t, "queries, two per volume", len(w.callsTo("search")), 3)
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeError, OutcomeError})
}

func TestSearchInterrupted(t *testing.T) {
	for _, moment := range []string{"search " + moulin.Title, "sleep"} {
		w := newWorld(t)
		w.releases[jardin.Title] = []release.Release{m4b(jardin, "AAA")}
		ctx, cancel := context.WithCancel(t.Context())
		w.before = func(call string) {
			if call != moment {
				return
			}
			// What was found so far is already on disk, not only in memory.
			equal(t, "queue on disk", queuedASINs(w.onDisk().Queue), asins(jardin))
			cancel()
		}
		report, err := w.Service.Search(ctx, candidates(jardin, moulin, phare), 10)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want an interruption", err)
		}
		equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeQueued})
		w.reopen()
		equal(t, "queue", queuedASINs(w.State.Pending()), asins(jardin))
		check(t, "the interrupted search is not remembered", len(w.State.data.Searched), 0)
	}
}
