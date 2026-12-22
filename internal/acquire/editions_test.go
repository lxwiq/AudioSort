package acquire

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"audiosort/internal/release"
)

// editionsWorld has two editions of the second volume, and one release for them.
func editionsWorld(t *testing.T) (*world, release.Book) {
	w := newWorld(t)
	reissue := volume("B0REINE999", reine.Title, "2")
	w.addBooks(reissue)
	w.seriesByID["S0BRUME"] = release.Series{ASIN: "S0BRUME", Title: saga, Books: []release.Book{phare, reine, reissue, cendres}}
	w.owned = owns(phare, cendres)
	w.releases[saga] = []release.Release{m4b(reine, "AAA")}
	w.releases[reine.Title] = w.releases[saga]
	return w, reissue
}

// complete runs "complete --search" then "queue --send" and returns the sends.
func (w *world) complete() []string {
	w.t.Helper()
	w.reopen()
	plan, err := w.Missing(w.t.Context(), MissingOptions{Sources: []string{SourceLibrary}})
	noError(w.t, err)
	_, err = w.Service.Search(w.t.Context(), plan.Missing, 10)
	noError(w.t, err)
	w.send()
	return w.callsTo("submit", "reassign")
}

func TestOneEditionIsEnough(t *testing.T) {
	first := "submit B0REINE002 " + m4b(reine, "AAA").Title
	for _, status := range []string{
		StatusPending, StatusAwaitingApproval, StatusSearching, StatusDownloading, StatusProcessing, StatusDownloaded, StatusAvailable,
	} {
		for _, title := range []string{reine.Title, ""} { // without a title, the catalogue knew it
			w, _ := editionsWorld(t)
			equal(t, status+", first run", w.complete(), []string{first})
			w.requests = []Request{{ID: "r1", ASIN: reine.ASIN, Title: title, Status: status, UpdatedAt: w.at}}
			for range 3 {
				w.at = w.at.Add(20 * 24 * time.Hour)
				equal(t, fmt.Sprintf("%s, title %q, later runs", status, title), w.complete(), nil)
			}
		}
	}
}

// An edition requested by hand is only known by the title of its request.
func TestEditionRequestedByHand(t *testing.T) {
	w, _ := editionsWorld(t)
	w.requests = []Request{{ID: "r1", ASIN: "B0MANUEL01", Title: "la reine des Ronces", Status: StatusDownloading}}
	equal(t, "sends", w.complete(), nil)
	w.requests[0].Status = StatusFailed
	check(t, "sends once it has failed", len(w.complete()), 1)
}

func TestSendCountsUntilItsRequestShows(t *testing.T) {
	w, reissue := editionsWorld(t)
	check(t, "first run", len(w.complete()), 1)
	w.at = w.at.Add(time.Hour)
	equal(t, "request not visible yet", w.complete(), nil)

	// Nor does the feed bring the other edition, under another release name.
	w.feed = []release.Release{feedRelease("Corvin - La Reine des ronces [M4B] BBB", 9)}
	w.hits["corvin la reine des ronces bbb"] = []release.Book{reissue}
	report, err := w.Latest(t.Context(), LatestOptions{})
	noError(t, err)
	equal(t, "latest", outcomes(report.Lines), []Outcome{OutcomeOwned})

	w.at = w.at.Add(sentCover)
	check(t, "the request never showed", len(w.complete()), 1)
}

func TestFailedRequestFreesTheOtherEdition(t *testing.T) {
	w, reissue := editionsWorld(t)
	check(t, "first run", len(w.complete()), 1)
	w.at = w.at.Add(time.Hour)
	w.requests = []Request{{ID: "r1", ASIN: reine.ASIN, Title: reine.Title, Status: StatusFailed, Error: "no peers", UpdatedAt: w.at}}
	w.Options.Exclude = asins(reine)
	equal(t, "the same release will do: it is the same book", w.complete(), []string{
		"submit " + reissue.ASIN + " " + m4b(reine, "AAA").Title})
}

// A release that fits the titles of two books must only be downloaded for one.
func TestSentReleaseIsNotForAnotherBook(t *testing.T) {
	longer := single("B0JARDIN09", "Le Jardin des horloges fanees")
	only := m4b(longer, "AAA")
	w := newWorld(t)
	w.addBooks(longer)
	w.releases[jardin.Title], w.releases[longer.Title] = []release.Release{only}, []release.Release{only}
	w.enqueue(only, longer)
	check(t, "sent", w.send().Sent, 1)

	for range 3 {
		w.at = w.at.Add(60 * 24 * time.Hour)
		w.reopen()
		report, err := w.Service.Search(t.Context(), candidates(jardin), 10)
		noError(t, err)
		equal(t, "search", outcomes(report.Lines), []Outcome{OutcomeNotFound})

		w.feed = []release.Release{only}
		w.hits["maelle corvin le jardin des horloges fanees aaa"] = []release.Book{jardin}
		latest, err := w.Latest(t.Context(), LatestOptions{All: true, Queue: true})
		noError(t, err)
		equal(t, "latest", outcomes(latest.Lines), []Outcome{OutcomeOwned})
		check(t, "latest names the book it was for", latest.Lines[0].Book.ASIN, longer.ASIN)
	}
}

// A queue written by an older version can hold a release twice.
func TestReleaseQueuedTwiceIsSentOnce(t *testing.T) {
	longer := single("B0JARDIN09", "Le Jardin des horloges fanees")
	only := m4b(longer, "AAA")
	for _, age := range []time.Duration{0, 2 * time.Hour} {
		w := newWorld(t)
		w.enqueue(only, jardin)
		w.enqueue(only, longer)
		w.at = w.at.Add(age)
		w.releases[jardin.Title], w.releases[longer.Title] = []release.Release{only}, []release.Release{only}
		w.send()
		equal(t, "sends", w.callsTo("submit"), []string{"submit B0JARDIN09 " + only.Title})
	}
}

func TestSeriesTooLong(t *testing.T) {
	tooLong := func(call string) error {
		if call == "series S0BRUME" {
			return fmt.Errorf("client: %w", ErrSeriesTooLong)
		}
		return nil
	}

	t.Run("complete", func(t *testing.T) {
		w := newWorld(t)
		w.owned = owns(phare)
		w.shelves["popular"] = [][]release.Book{{jardin}}
		w.fail = tooLong
		for run, calls := range []int{1, 0} { // the answer is remembered
			w.reopen()
			plan, err := w.Missing(t.Context(), MissingOptions{})
			noError(t, err)
			equal(t, "skipped", plan.SkippedSeries, []SkippedSeries{{Title: saga, Reason: ErrSeriesTooLong.Error()}})
			equal(t, "missing", missingASINs(plan), asins(jardin))
			equal(t, "errors", plan.Errors, nil)
			check(t, fmt.Sprintf("series read in run %d", run+1), len(w.callsTo("series")), calls)
		}
	})
	t.Run("many of them are not an outage", func(t *testing.T) {
		w := newWorld(t)
		for i := range maxCatalogErrors + 1 {
			b := single(fmt.Sprintf("B0LONG%04d", i), fmt.Sprintf("Le Fleuve %d", i))
			b.Series, b.SeriesASIN = "Fleuve", fmt.Sprintf("S0LONG%d", i)
			w.addBooks(b)
			w.owned = append(w.owned, owns(b)...)
		}
		w.fail = func(call string) error {
			if len(call) > 7 && call[:7] == "series " {
				return ErrSeriesTooLong
			}
			return nil
		}
		plan, err := w.Missing(t.Context(), MissingOptions{Sources: []string{SourceLibrary}})
		noError(t, err)
		check(t, "skipped", len(plan.SkippedSeries), maxCatalogErrors+1)
	})
	t.Run("latest", func(t *testing.T) {
		w := newLatestWorld(t)
		w.feed = w.feed[:2]
		w.fail = tooLong
		report, err := w.Latest(t.Context(), LatestOptions{Queue: true})
		noError(t, err)
		equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeNotFound, OutcomeQueued})
		check(t, "reason", report.Lines[0].Reason,
			`could be "La Reine des ronces", but its series has too many volumes to read them all`)
	})
}

func TestRetryReadsTheRequestsAgain(t *testing.T) {
	resend := "submit B0JARDIN01 " + m4b(jardin, "AAA").Title
	for _, tt := range []struct {
		name    string
		setup   func(*world, *Request)
		outcome Outcome // of the uncertain book
		sent    bool
		waiting int
	}{
		{"the request showed meanwhile", func(*world, *Request) {}, OutcomeOwned, false, 0},
		{"it never does", func(_ *world, req *Request) { req.ASIN = "B0AUTRE" }, OutcomeSent, true, 0},
		{"the reading fails", func(w *world, _ *Request) {
			readings := 0
			w.fail = func(call string) error {
				if call == "requests" {
					if readings++; readings == 2 {
						return errRemote
					}
				}
				return nil
			}
		}, OutcomeError, false, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.Options.MaxActive = 100
			w.enqueue(m4b(jardin, "AAA"), jardin)
			w.fail = failOn("submit")
			w.send()
			sentAt := w.at
			w.fail = func(string) error { return nil }
			w.reopen()

			// The next run starts a minute later and sends other books for ten.
			w.at = w.at.Add(time.Minute)
			for i := range 30 {
				b := single(fmt.Sprintf("B0OTHER%03d", i), fmt.Sprintf("Lanterne %c%c%c", 'a'+i%26, 'b'+i/26, 'c'+i%7))
				w.State.put(Pending{Book: b, Release: m4b(b, "AAA"), FoundAt: w.at.Add(time.Hour)})
			}
			appears := Request{ID: "r1", ASIN: jardin.ASIN, Status: StatusDownloading}
			tt.setup(w, &appears)
			w.before = func(string) {
				if w.at.Sub(sentAt) >= 2*time.Minute {
					w.requests = []Request{appears}
				}
			}
			report := w.send()
			check(t, "sends", len(w.callsTo("submit")) == 31, tt.sent)
			check(t, "readings", len(w.callsTo("requests")), 2)
			check(t, "outcome", report.Lines[len(report.Lines)-1].Outcome, tt.outcome)
			check(t, "waiting", report.Waiting, tt.waiting)
			if calls := w.callsTo("submit"); tt.sent {
				check(t, "last send", calls[len(calls)-1], resend)
			}
		})
	}
}

// A confirmation that comes late is a send like another: its release is taken.
func TestLateConfirmationIsRemembered(t *testing.T) {
	w := newWorld(t)
	w.enqueue(m4b(jardin, "AAA"), jardin)
	w.fail = failOn("submit")
	w.send()
	w.fail = func(string) error { return nil }
	w.requests = []Request{{ID: "r1", ASIN: jardin.ASIN, Status: StatusDownloading}}
	w.send()
	holder, ok := w.State.holder(m4b(jardin, "AAA"))
	check(t, "remembered", ok && holder.ASIN == jardin.ASIN, true)
	check(t, "on disk", len(w.onDisk().Sent), 1)
}

func TestSendDatedInTheFuture(t *testing.T) {
	w := newWorld(t)
	w.enqueue(m4b(jardin, "AAA"), jardin)
	p := w.State.Pending()[0]
	p.UncertainSince = w.at.Add(48 * time.Hour) // the clock was wrong
	w.State.put(p)
	equal(t, "first run", outcomes(w.send().Lines), []Outcome{OutcomeUncertain})
	w.at = w.at.Add(uncertainPause)
	equal(t, "ten minutes later", outcomes(w.send().Lines), []Outcome{OutcomeSent})
}

func TestOutageKeepsTheQueue(t *testing.T) {
	w := newWorld(t)
	for i := range 10 {
		b := single(fmt.Sprintf("B0OTHER%03d", i), fmt.Sprintf("Lanterne %c%c%c", 'a'+i, 'b'+i, 'c'+i))
		w.enqueue(m4b(b, "AAA"), b)
		w.releases[b.Title] = []release.Release{m4b(b, "AAA")}
	}
	w.fail = failOn("submit") // the searches made before each send do work
	for range 2 * maxAttempts {
		w.at = w.at.Add(2 * time.Hour)
		w.reopen()
		report, err := w.SendQueue(t.Context())
		if !errors.Is(err, errRemote) {
			t.Fatalf("got %v, want the last error", err)
		}
		check(t, "sends tried", len(w.callsTo("submit")), maxDownloaderErrors)
		check(t, "waiting", report.Waiting, 10)
	}
	for _, p := range w.onDisk().Queue {
		check(t, "attempts of "+p.Book.ASIN, p.Attempts, 0)
	}
	w.fail = func(string) error { return nil }
	w.at = w.at.Add(2 * time.Hour)
	check(t, "sent once it is back", w.send().Sent, 10)
}

// With a single book left there is no other one to tell an outage from a refusal.
func TestOutageKeepsTheLastBook(t *testing.T) {
	w := newWorld(t)
	w.enqueue(m4b(phare, "AAA"), phare)
	w.releases[phare.Title] = []release.Release{m4b(phare, "AAA")}
	w.fail = func(call string) error {
		if strings.HasPrefix(call, "submit") {
			return fmt.Errorf("%w: connection refused", ErrUnavailable)
		}
		return nil
	}
	for range 2 * maxAttempts {
		w.at = w.at.Add(2 * time.Hour)
		check(t, "waiting", w.send().Waiting, 1)
	}
	w.fail = func(string) error { return nil }
	w.at = w.at.Add(2 * time.Hour)
	check(t, "sent once it is back", w.send().Sent, 1)
}

// Three refused books in a row look like an outage, but not when another one went
// through in the same run.
func TestRefusalsCountWhenOthersGoThrough(t *testing.T) {
	w := newWorld(t)
	refused := []release.Book{phare, reine, cendres}
	for _, b := range refused {
		w.State.put(Pending{Book: b, Release: m4b(b, "AAA"), FoundAt: w.at.Add(24 * time.Hour)})
	}
	w.fail = failOn("submit B0PHARE001", "submit B0REINE002", "submit B0CENDRE03")
	for i := range maxAttempts {
		b := single(fmt.Sprintf("B0OTHER%03d", i), fmt.Sprintf("Lanterne %c%c%c", 'a'+i, 'b'+i, 'c'+i))
		w.State.put(Pending{Book: b, Release: m4b(b, "AAA"), FoundAt: w.at})
		if i == 0 { // refused books go last from their first failure on
			w.State.data.Queue[0], w.State.data.Queue[3] = w.State.data.Queue[3], w.State.data.Queue[0]
		}
		report, err := w.SendQueue(t.Context())
		if !errors.Is(err, errRemote) {
			t.Fatalf("got %v, want the last error", err)
		}
		check(t, "sent", report.Sent, 1)
		w.at = w.at.Add(uncertainPause)
	}
	report := w.send()
	equal(t, "given up", outcomes(report.Lines), []Outcome{OutcomeError, OutcomeError, OutcomeError})
	check(t, "waiting", report.Waiting, 0)
}
