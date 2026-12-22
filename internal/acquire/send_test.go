package acquire

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"audiosort/internal/release"
)

// active returns n requests that occupy the downloader.
func active(n int) []Request {
	var out []Request
	for i := range n {
		status := StatusDownloading
		if i%2 == 1 {
			status = StatusProcessing
		}
		out = append(out, Request{ID: "busy", ASIN: "B0BUSY", Status: status})
	}
	return out
}

func (w *world) send() SendReport {
	w.t.Helper()
	report, err := w.SendQueue(w.t.Context())
	noError(w.t, err)
	return report
}

func TestSendM4BFirst(t *testing.T) {
	w := newWorld(t)
	w.enqueue(mp3(phare, "AAA"), phare)
	w.enqueue(m4b(reine, "AAA"), reine)
	w.enqueue(m4b(jardin, "AAA"), jardin)

	report := w.send()
	equal(t, "sends, without searching again", w.callsTo("submit", "search"), []string{
		"submit B0REINE002 " + m4b(reine, "AAA").Title,
		"submit B0JARDIN01 " + m4b(jardin, "AAA").Title,
		"submit B0PHARE001 " + mp3(phare, "AAA").Title,
	})
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeSent, OutcomeSent, OutcomeSent})
	equal(t, "pauses between sends", w.slept, []time.Duration{20 * time.Second, 20 * time.Second})
	check(t, "sent", report.Sent, 3)
	check(t, "active", report.Active, 3)
	check(t, "queue on disk", len(w.onDisk().Queue), 0)
}

func TestSendRespectsCapacity(t *testing.T) {
	for _, tt := range []struct {
		busy int
		want []string
	}{
		{0, asins(reine, jardin, phare, cendres)},
		{8, asins(reine, jardin, phare)}, // the MP3 limit counts the M4B just sent
		{10, asins(reine, jardin)},       // full for MP3
		{22, asins(reine, jardin)},       // full after the second
		{23, asins(reine)},               // one place left
		{24, nil},                        // full
		{30, nil},                        // over the limit
	} {
		w := newWorld(t)
		w.Options.MaxActiveMP3 = 11
		w.requests = active(tt.busy)
		w.enqueue(mp3(phare, "AAA"), phare)
		w.enqueue(m4b(reine, "AAA"), reine)
		w.enqueue(mp3(cendres, "AAA"), cendres)
		w.enqueue(m4b(jardin, "AAA"), jardin)
		w.at = w.at.Add(2 * time.Hour) // stale, to see that no query is wasted
		for _, b := range []release.Book{phare, cendres} {
			w.releases[b.Title] = []release.Release{mp3(b, "AAA")}
		}
		for _, b := range []release.Book{reine, jardin} {
			w.releases[b.Title] = []release.Release{m4b(b, "AAA")}
		}

		report := w.send()
		var sent []string
		for _, l := range report.Lines {
			sent = append(sent, l.Book.ASIN)
		}
		equal(t, "sent", sent, tt.want)
		check(t, "waiting", report.Waiting, 4-len(tt.want))
		check(t, "left on disk", len(w.onDisk().Queue), 4-len(tt.want))
		check(t, "active", report.Active, tt.busy+len(tt.want))
		check(t, "queries", len(w.callsTo("search")), len(tt.want))
		for _, d := range w.slept {
			if d > sendPause {
				t.Errorf("slept %v: a run must not wait for capacity", d)
			}
		}
	}
}

func TestSendDropsWhatArrivedMeanwhile(t *testing.T) {
	w := newWorld(t)
	w.enqueue(m4b(phare, "AAA"), phare)
	w.enqueue(m4b(reine, "AAA"), reine)
	w.enqueue(m4b(jardin, "AAA"), jardin)
	w.enqueue(m4b(moulin, "AAA"), moulin)
	w.enqueue(m4b(cendres, "AAA"), cendres)
	w.owned = []OwnedBook{{ASIN: phare.ASIN, Title: "Renamed"}, {Title: reine.Title}}
	w.requests = []Request{{ID: "r1", ASIN: jardin.ASIN, Status: StatusPending}}
	w.Options.Exclude = asins(moulin)

	report := w.send()
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{
		OutcomeOwned, OutcomeOwned, OutcomeOwned, OutcomeOwned, OutcomeSent})
	check(t, "dropped", report.Dropped, 4)
	check(t, "waiting", report.Waiting, 0)
	check(t, "queue on disk", len(w.onDisk().Queue), 0)
}

func TestSendNeedsToKnowWhatIsOwned(t *testing.T) {
	for _, remote := range []string{"library", "requests"} {
		w := newWorld(t)
		w.enqueue(m4b(phare, "AAA"), phare)
		w.fail = failOn(remote)
		report, err := w.SendQueue(t.Context())
		if !errors.Is(err, errRemote) {
			t.Errorf("%s: got %v, want its error", remote, err)
		}
		check(t, "sends", len(w.callsTo("submit")), 0)
		check(t, "waiting", report.Waiting, 1)
	}
}

func TestSendSearchesAgain(t *testing.T) {
	stored := m4b(jardin, "OLD")
	fresh := releaseOf(jardin, "M4B", "NEW", 2)
	submitFresh := "submit B0JARDIN01 " + fresh.Title
	searchAgain := "search " + jardin.Title
	for _, tt := range []struct {
		name  string
		setup func(*world)
		want  []string
	}{
		{"just found", func(*world) {}, []string{"submit B0JARDIN01 " + stored.Title}},
		{"an hour old", func(w *world) { w.at = w.at.Add(time.Hour) }, []string{"submit B0JARDIN01 " + stored.Title}},
		{"older", func(w *world) { w.at = w.at.Add(time.Hour + time.Second) }, []string{searchAgain, submitFresh}},
		{"from the feed", func(w *world) {
			p := w.State.Pending()[0]
			p.FromFeed = true
			w.State.put(p)
		}, []string{searchAgain, submitFresh}},
		{"existing request", func(w *world) {
			w.requests = []Request{{ID: "r9", ASIN: jardin.ASIN, Status: StatusFailed}}
		}, []string{"search-request r9 " + jardin.Title, "reassign r9 " + fresh.Title}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.enqueue(stored, jardin)
			w.releases[jardin.Title] = []release.Release{releaseOf(jardin, "M4B", "DEAD", 1), fresh}
			tt.setup(w)
			report := w.send()
			equal(t, "calls", w.callsTo("search", "search-request", "submit", "reassign"), tt.want)
			check(t, "sent", report.Sent, 1)
		})
	}
}

func TestSearchingAgainKeepsTrackersCalm(t *testing.T) {
	w := newWorld(t)
	for _, b := range []release.Book{phare, jardin} {
		w.enqueue(m4b(b, "AAA"), b)
	}
	w.at = w.at.Add(2 * time.Hour)
	w.releases[jardin.Title] = []release.Release{m4b(jardin, "AAA")}
	report := w.send()
	// Nothing was sent for the first book, so only the trackers need a pause.
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeNotFound, OutcomeSent})
	equal(t, "pauses", w.slept, []time.Duration{12 * time.Second})
}

func TestSearchAgainConclusions(t *testing.T) {
	stale := func(t *testing.T) *world {
		w := newWorld(t)
		w.enqueue(m4b(jardin, "AAA"), jardin)
		w.at = w.at.Add(2 * time.Hour)
		return w
	}

	t.Run("no release left", func(t *testing.T) {
		w := stale(t)
		report := w.send()
		equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeNotFound})
		disk := w.onDisk()
		check(t, "queue on disk", len(disk.Queue), 0)
		check(t, "remembered", len(disk.Searched), 1)
	})
	t.Run("error", func(t *testing.T) {
		w := stale(t)
		w.fail = failOn("search")
		report := w.send()
		equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeError})
		check(t, "waiting", report.Waiting, 1)
		disk := w.onDisk()
		check(t, "queue on disk", len(disk.Queue), 1)
		check(t, "remembered", len(disk.Searched), 0)
		check(t, "uncertain", disk.Queue[0].UncertainSince.IsZero(), true)
	})
	t.Run("only an MP3 left and no room for it", func(t *testing.T) {
		w := stale(t)
		w.requests = active(12)
		w.releases[jardin.Title] = []release.Release{mp3(jardin, "BBB")}
		report := w.send()
		check(t, "sends", len(w.callsTo("submit")), 0)
		check(t, "waiting", report.Waiting, 1)
		check(t, "new choice", w.onDisk().Queue[0].Release.Title, mp3(jardin, "BBB").Title)
	})
	t.Run("the release of another book", func(t *testing.T) {
		w := stale(t)
		longer := single("B0JARDIN09", "Le Jardin des horloges fanees")
		w.enqueue(m4b(longer, "AAA"), longer) // fits the shorter title too
		w.releases[jardin.Title] = []release.Release{m4b(longer, "AAA")}
		report := w.send()
		equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeNotFound, OutcomeSent})
	})
}

func TestUncertainSend(t *testing.T) {
	request := func(status string) []Request {
		return []Request{{ID: "r1", ASIN: jardin.ASIN, Status: status}}
	}
	for _, tt := range []struct {
		name     string
		after    time.Duration
		requests []Request
		want     []string // sends of the next run
		outcome  Outcome
	}{
		{"went through", time.Minute, request(StatusDownloading), nil, OutcomeOwned},
		{"unknown and too early", 10*time.Minute - time.Second, nil, nil, OutcomeUncertain},
		{"did not go through", 10 * time.Minute, nil, []string{"submit B0JARDIN01 " + m4b(jardin, "AAA").Title}, OutcomeSent},
		{"request created then stuck, too early", time.Minute, request(StatusAwaitingSearch), nil, OutcomeUncertain},
		{"request created then stuck", 10 * time.Minute, request(StatusAwaitingSearch),
			[]string{"reassign r1 " + m4b(jardin, "AAA").Title}, OutcomeSent},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.releases[jardin.Title] = []release.Release{m4b(jardin, "AAA")}
			w.enqueue(m4b(jardin, "AAA"), jardin)
			w.fail = failOn("submit")
			report := w.send()
			check(t, "sends, never retried", len(w.callsTo("submit")), 1)
			equal(t, "first run", outcomes(report.Lines), []Outcome{OutcomeUncertain})
			check(t, "takes a place anyway", report.Active, 1)
			check(t, "waiting", report.Waiting, 1)
			check(t, "marked on disk", w.onDisk().Queue[0].UncertainSince.Equal(w.at), true)

			w.fail = func(string) error { return nil }
			w.reopen()
			w.at = w.at.Add(tt.after)
			w.requests = tt.requests
			report = w.send()
			equal(t, "next run", outcomes(report.Lines), []Outcome{tt.outcome})
			equal(t, "sends", w.callsTo("submit", "reassign"), tt.want)
		})
	}
}

func TestSendInterrupted(t *testing.T) {
	w := newWorld(t)
	w.enqueue(m4b(jardin, "AAA"), jardin)
	w.enqueue(m4b(moulin, "AAA"), moulin)
	ctx, cancel := context.WithCancel(t.Context())
	w.before = func(call string) {
		if call == "submit B0MOULIN01 "+m4b(moulin, "AAA").Title {
			// A crash here must leave a trace: the book may have been requested.
			queue := w.onDisk().Queue
			equal(t, "queue on disk", queuedASINs(queue), asins(moulin))
			check(t, "marked before the call", queue[0].UncertainSince.IsZero(), false)
			cancel()
		}
	}
	report, err := w.SendQueue(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want an interruption", err)
	}
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeSent, OutcomeUncertain})
	w.reopen()
	check(t, "still marked", w.State.Pending()[0].UncertainSince.IsZero(), false)
}

func TestNothingIsSentWithoutATrace(t *testing.T) {
	w := newWorld(t)
	w.enqueue(m4b(jardin, "AAA"), jardin)
	noError(t, w.State.Close()) // from here nothing can be saved
	if _, err := w.SendQueue(t.Context()); err == nil {
		t.Error("a state that cannot be saved must end the run")
	}
	equal(t, "sends", w.callsTo("submit"), nil)
}

func TestFeedReleaseFormat(t *testing.T) {
	for title, want := range map[string]bool{
		"Corvin.Le.Jardin.FR.[M4B.64.kbps]-AAA": true,
		"Corvin - Le Jardin (mp3)":              false,
		"Corvin - Le Jardin":                    false,
	} {
		check(t, title, isM4B(release.Release{Title: title}), want)
	}
	check(t, "a known format wins", isM4B(release.Release{Title: "M4B", Format: "MP3"}), false)
}

func TestSendInterruptedBetweenBooks(t *testing.T) {
	w := newWorld(t)
	w.enqueue(m4b(jardin, "AAA"), jardin)
	w.enqueue(m4b(moulin, "AAA"), moulin)
	ctx, cancel := context.WithCancel(t.Context())
	w.before = func(call string) {
		if call == "sleep" {
			cancel()
		}
	}
	report, err := w.SendQueue(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want an interruption", err)
	}
	check(t, "sent", report.Sent, 1)
	check(t, "waiting", report.Waiting, 1)
	check(t, "not sent, not uncertain", w.onDisk().Queue[0].UncertainSince.IsZero(), true)
}

func TestSendStopsAfterThreeErrors(t *testing.T) {
	w := newWorld(t)
	for _, b := range []release.Book{phare, reine, cendres, jardin} {
		w.enqueue(m4b(b, "AAA"), b)
	}
	w.enqueue(mp3(moulin, "AAA"), moulin)
	w.fail = failOn("submit")
	report, err := w.SendQueue(t.Context())
	if !errors.Is(err, errRemote) {
		t.Fatalf("got %v, want the last error", err)
	}
	check(t, "uncertain", report.Uncertain, 3)
	check(t, "waiting", report.Waiting, 5)

	// The next run starts with the books that were never refused, even an MP3.
	w.at = w.at.Add(20 * time.Minute)
	w.reopen()
	w.fail = failOn("submit B0PHARE001", "submit B0REINE002", "submit B0CENDRE03")
	report, err = w.SendQueue(t.Context())
	if !errors.Is(err, errRemote) {
		t.Fatalf("got %v, want the last error", err)
	}
	equal(t, "outcomes", outcomes(report.Lines), slices.Concat(
		[]Outcome{OutcomeSent, OutcomeSent}, slices.Repeat([]Outcome{OutcomeUncertain}, 3)))
}

func TestSendGivesUpOnARefusedBook(t *testing.T) {
	w := newWorld(t)
	w.enqueue(m4b(reine, "AAA"), reine)
	w.fail = failOn("submit")
	for range maxAttempts {
		report := w.send()
		equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeUncertain})
		w.reopen()
		w.at = w.at.Add(uncertainPause)
	}
	report := w.send()
	equal(t, "outcomes", outcomes(report.Lines), []Outcome{OutcomeError})
	equal(t, "sends", w.callsTo("submit"), nil)
	check(t, "dropped", report.Dropped, 1)
	check(t, "queue on disk", len(w.onDisk().Queue), 0)
	check(t, "left alone for a while", w.State.recentlySearched(reine.ASIN, w.at), true)
}
