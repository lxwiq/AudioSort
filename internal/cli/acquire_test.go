package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"audiosort/internal/acquire"
	"audiosort/internal/release"
)

// The fakes below describe an invented library holding the first volume of a
// series of three.

func volume(asin, title, part string) release.Book {
	return release.Book{
		ASIN: asin, Title: title, Author: "Ada Example", Language: "english", FormatType: "unabridged",
		Series: "The Brass Lantern", SeriesPart: part, SeriesASIN: "B0SERIES01", DurationMinutes: 600,
	}
}

var volumes = []release.Book{
	volume("B0EXAMPLE1", "The First Spark", "1"),
	volume("B0EXAMPLE2", "Silent Gears", "2"),
	volume("B0EXAMPLE3", "Copper Storm", "3"),
}

type fakeLibrary struct{}

func (fakeLibrary) Books(context.Context) ([]acquire.OwnedBook, error) {
	return []acquire.OwnedBook{{ID: "item-1", ASIN: "B0EXAMPLE1", Title: "The First Spark"}}, nil
}

type fakeCatalog struct{ seriesErr error }

func (fakeCatalog) Book(_ context.Context, asin string) (release.Book, error) {
	for _, b := range volumes {
		if b.ASIN == asin {
			return b, nil
		}
	}
	return release.Book{}, acquire.ErrNotFound
}

func (c fakeCatalog) Series(context.Context, string) (release.Series, error) {
	return release.Series{ASIN: "B0SERIES01", Title: "The Brass Lantern", Books: volumes}, c.seriesErr
}

func (fakeCatalog) Categories(context.Context) ([]acquire.Shelf, error) { return nil, nil }

func (fakeCatalog) Shelf(context.Context, acquire.Shelf, int) ([]release.Book, bool, error) {
	return nil, false, nil
}

func (fakeCatalog) SearchBooks(_ context.Context, query string) ([]release.Book, error) {
	var found []release.Book
	for _, b := range volumes {
		if strings.Contains(query, strings.Fields(b.Title)[0]) {
			found = append(found, b)
		}
	}
	return found, nil
}

// silentGears is the only release available.
var silentGears = release.Release{
	GUID: "guid-2", Title: "Ada Example - The Brass Lantern 2 - Silent Gears [M4B]", Format: "M4B",
	Size: 300 << 20, Seeders: 9,
}

type fakeDownloader struct {
	searchErr, submitErr error
	submitted            []string
}

func (*fakeDownloader) Requests(context.Context) ([]acquire.Request, error) { return nil, nil }

func (d *fakeDownloader) Search(context.Context, string, string, string) ([]release.Release, error) {
	return []release.Release{silentGears}, d.searchErr
}

func (d *fakeDownloader) SearchRequest(context.Context, string, string) ([]release.Release, error) {
	return []release.Release{silentGears}, d.searchErr
}

func (d *fakeDownloader) Submit(_ context.Context, b release.Book, _ release.Release) error {
	d.submitted = append(d.submitted, b.ASIN)
	return d.submitErr
}

func (d *fakeDownloader) Reassign(context.Context, string, release.Release) error { return d.submitErr }

type fakeFeed struct{}

func (fakeFeed) Latest(context.Context) ([]release.Release, error) {
	return []release.Release{
		silentGears,
		{GUID: "guid-9", Title: "Cy Unknown - A Book Nobody Catalogued [MP3]", Format: "MP3", Size: 200 << 20, Seeders: 5},
		{GUID: "guid-8", Title: "Dee Rare - Lonely [MP3]", Format: "MP3", Size: 200 << 20},
	}, nil
}

// newFakeService returns a service around the fakes, and the console it is
// printed on with its two streams.
func newFakeService(t *testing.T) (svc *acquire.Service, c *console, out, errOut *bytes.Buffer) {
	t.Helper()
	state, err := acquire.OpenState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	out, errOut = &bytes.Buffer{}, &bytes.Buffer{}
	c = newConsole(out, errOut)
	return &acquire.Service{
		Library: fakeLibrary{}, Catalog: fakeCatalog{}, Downloader: &fakeDownloader{}, Feed: fakeFeed{}, State: state,
		Options: acquire.Options{
			Language: "en", MinSeeders: 3, MinDurationMinutes: 45, MaxSeriesVolumes: 40, MaxActive: 24, MaxActiveMP3: 12,
		},
		Log: c.logf,
	}, c, out, errOut
}

func checkOutput(t *testing.T, got, want string) {
	t.Helper()
	if want = strings.TrimPrefix(want, "\n"); got != want {
		t.Errorf("stdout =\n%s\nwant\n%s", got, want)
	}
}

func TestComplete_ListsMissingBooks(t *testing.T) {
	t.Parallel()
	svc, c, out, errOut := newFakeService(t)
	if err := c.complete(t.Context(), svc, completeOptions{sources: completeSources, max: 120, pages: 1}); err != nil {
		t.Fatalf("complete() error = %v", err)
	}
	checkOutput(t, out.String(), `
ASIN        BOOK          AUTHOR       SERIES             VOL  FOUND IN
B0EXAMPLE2  Silent Gears  Ada Example  The Brass Lantern  2    library
B0EXAMPLE3  Copper Storm  Ada Example  The Brass Lantern  3    library

2 missing books, not counting 0 already in the queue and 0 searched recently without success. 0 series skipped.
No tracker was searched. Add --search to look for these books and put the safe matches in the queue.
`)
	if errOut.Len() == 0 {
		t.Error("progress should go to stderr")
	}
	if n := len(svc.State.Pending()); n != 0 {
		t.Errorf("%d books queued without --search", n)
	}
}

func TestComplete_SearchFillsTheQueue(t *testing.T) {
	t.Parallel()
	svc, c, out, _ := newFakeService(t)
	opts := completeOptions{search: true, sources: completeSources, max: 120, pages: 1}
	if err := c.complete(t.Context(), svc, opts); err != nil {
		t.Fatalf("complete() error = %v", err)
	}
	checkOutput(t, out.String(), `
RESULT     ASIN        BOOK          AUTHOR       RELEASE OR REASON
queued     B0EXAMPLE2  Silent Gears  Ada Example  M4B 300 MB Ada Example - The Brass Lantern 2 - Silent Gears [M4B]
not found  B0EXAMPLE3  Copper Storm  Ada Example  nothing safe on the trackers

2 missing books, not counting 0 already in the queue and 0 searched recently without success. 0 series skipped.
2 books searched: 1 queued, 1 not found, 0 with a title too vague to search, 0 errors.
1 book in the queue, nothing downloaded yet. Run "audiosort queue --send" to send them.
`)

	// The queue then shows the match, and sends it.
	out.Reset()
	pending := svc.State.Pending()
	pending[0].FoundAt = time.Date(2030, 1, 2, 12, 0, 0, 0, time.Local)
	c.printQueue(pending)
	checkOutput(t, out.String(), `
ASIN        BOOK          STATUS   FOUND       RELEASE
B0EXAMPLE2  Silent Gears  waiting  2030-01-02  M4B 300 MB Ada Example - The Brass Lantern 2 - Silent Gears [M4B]

1 book in the queue.
Nothing was sent. Add --send to hand them to ReadMeABook.
`)

	out.Reset()
	if err := c.sendQueue(t.Context(), svc); err != nil {
		t.Fatalf("sendQueue() error = %v", err)
	}
	checkOutput(t, out.String(), `
RESULT  ASIN        BOOK          AUTHOR       RELEASE OR REASON
sent    B0EXAMPLE2  Silent Gears  Ada Example  M4B 300 MB Ada Example - The Brass Lantern 2 - Silent Gears [M4B]

1 sent, 0 unconfirmed, 0 dropped, 0 errors, 0 still waiting. 1 download in progress (limit 24, 12 for MP3).
`)
}

// What was done before a failure is printed, and the failure still makes the
// command exit with status 1.
func TestComplete_ReportsPartialWorkOnError(t *testing.T) {
	t.Parallel()
	svc, c, out, _ := newFakeService(t)
	ctx, cancel := context.WithCancel(t.Context())
	svc.Log = func(format string, _ ...any) {
		if strings.HasPrefix(format, "[%d/%d]") { // the first book has been searched
			cancel()
		}
	}
	err := c.complete(ctx, svc, completeOptions{search: true, sources: completeSources, max: 120, pages: 1})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("complete() error = %v, want context.Canceled", err)
	}
	if !strings.Contains(out.String(), "queued  B0EXAMPLE2") || !strings.Contains(out.String(), "1 book searched: 1 queued") {
		t.Errorf("the finished search should be reported:\n%s", out)
	}
}

func TestComplete_WarnsWhenTheListMayBeIncomplete(t *testing.T) {
	t.Parallel()
	svc, c, out, errOut := newFakeService(t)
	svc.Catalog = fakeCatalog{seriesErr: errors.New("catalogue is down")}
	if err := c.complete(t.Context(), svc, completeOptions{sources: completeSources, max: 120, pages: 1}); err != nil {
		t.Fatalf("complete() error = %v", err)
	}
	if !strings.HasPrefix(out.String(), "0 missing books") || strings.Contains(out.String(), "--search") {
		t.Errorf("stdout =\n%s", out)
	}
	for _, want := range []string{"catalogue is down", "warning: 1 item could not be examined"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr should contain %q:\n%s", want, errOut)
		}
	}
}

func TestLatest_ListsMatchesOnly(t *testing.T) {
	t.Parallel()
	svc, c, out, errOut := newFakeService(t)
	if err := c.latest(t.Context(), svc, latestOptions{}); err != nil {
		t.Fatalf("latest() error = %v", err)
	}
	checkOutput(t, out.String(), `
RESULT   ASIN        BOOK          AUTHOR       RELEASE OR REASON
matched  B0EXAMPLE2  Silent Gears  Ada Example  M4B 300 MB Ada Example - The Brass Lantern 2 - Silent Gears [M4B]

3 releases listed, 3 to examine: 1 matched, 0 already there, 1 not in the catalogue, 1 skipped, 0 errors.
Nothing was changed. Add --queue to put the matches in the queue.
`)
	if !strings.Contains(errOut.String(), "A Book Nobody Catalogued") {
		t.Errorf("the other releases should be named on stderr:\n%s", errOut)
	}

	out.Reset()
	if err := c.latest(t.Context(), svc, latestOptions{queue: true}); err != nil {
		t.Fatalf("latest() error = %v", err)
	}
	if !strings.Contains(out.String(), "queued  B0EXAMPLE2") || !strings.Contains(out.String(), "1 book in the queue") {
		t.Errorf("stdout =\n%s", out)
	}

	out.Reset()
	if err := c.latest(t.Context(), svc, latestOptions{queue: true}); err != nil {
		t.Fatalf("latest() error = %v", err)
	}
	// The third release has no seeder yet: it is worth another look.
	if !strings.HasPrefix(out.String(), "3 releases listed, 1 to examine") {
		t.Errorf("the releases seen should not be examined again:\n%s", out)
	}
}

func TestQueue_UnconfirmedSend(t *testing.T) {
	t.Parallel()
	svc, c, out, _ := newFakeService(t)
	svc.Downloader = &fakeDownloader{submitErr: errors.New("no answer")}
	if err := c.complete(t.Context(), svc, completeOptions{search: true, sources: completeSources, max: 1, pages: 1}); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	if err := c.sendQueue(t.Context(), svc); err != nil {
		t.Fatalf("sendQueue() error = %v", err)
	}
	for _, want := range []string{"uncertain  B0EXAMPLE2", "(no answer)", "0 sent, 1 unconfirmed", "1 still waiting", "Run the command again later"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout should contain %q:\n%s", want, out)
		}
	}

	out.Reset()
	c.printQueue(svc.State.Pending())
	for _, want := range []string{"unconfirmed", "drops the book after 3 failed attempts"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout should contain %q:\n%s", want, out)
		}
	}
}

func TestQueue_Remove(t *testing.T) {
	t.Parallel()
	svc, c, out, _ := newFakeService(t)
	if err := c.complete(t.Context(), svc, completeOptions{search: true, sources: completeSources, max: 1, pages: 1}); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	if err := c.removeFromQueue(svc.State, "B0EXAMPLE2"); err != nil {
		t.Fatalf("removeFromQueue() error = %v", err)
	}
	if !strings.Contains(out.String(), "Removed Silent Gears (B0EXAMPLE2)") || !strings.Contains(out.String(), "acquire.exclude") {
		t.Errorf("stdout = %q", out)
	}
	if n := len(svc.State.Pending()); n != 0 {
		t.Errorf("%d books left in the queue", n)
	}
}
