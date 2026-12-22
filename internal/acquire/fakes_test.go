package acquire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"audiosort/internal/release"
)

// Invented series and books used by the tests. Every volume of the saga has its
// own title, as the matching rules require.
const (
	author = "Maelle Corvin"
	saga   = "Les Veilleurs de Brume"
)

var (
	phare   = volume("B0PHARE001", "Le Phare englouti", "1")
	reine   = volume("B0REINE002", "La Reine des ronces", "2")
	cendres = volume("B0CENDRE03", "Cendres et lanternes", "3")
	jardin  = single("B0JARDIN01", "Le Jardin des horloges")
	moulin  = single("B0MOULIN01", "Un moulin sous la neige")

	errRemote = errors.New("remote says 502")
)

func volume(asin, title, part string) release.Book {
	b := single(asin, title)
	b.Series, b.SeriesASIN, b.SeriesPart = saga, "S0BRUME", part
	return b
}

func single(asin, title string) release.Book {
	return release.Book{
		ASIN: asin, Title: title, Author: author,
		Language: "French", FormatType: "unabridged", DurationMinutes: 600,
	}
}

// m4b and mp3 make a plausible release of b, unique by its tag.
func m4b(b release.Book, tag string) release.Release { return releaseOf(b, "M4B", tag, 10) }
func mp3(b release.Book, tag string) release.Release { return releaseOf(b, "MP3", tag, 10) }

func releaseOf(b release.Book, format, tag string, seeders int) release.Release {
	title := fmt.Sprintf("%s - %s [%s]-%s", b.Author, b.Title, format, tag)
	return release.Release{
		GUID: "guid-" + title, Title: title, Indexer: "tracker", Format: format,
		Size: 300 << 20, Seeders: seeders, Raw: json.RawMessage(fmt.Sprintf(`{"title":%q}`, title)),
	}
}

// world is a Service whose remotes, clock and sleeps are fake. Sleeping only
// moves the clock forward.
type world struct {
	*Service
	t   *testing.T
	dir string
	at  time.Time

	owned      []OwnedBook
	books      map[string]release.Book
	seriesByID map[string]release.Series
	shelves    map[string][][]release.Book // pages by shelf name
	categories []Shelf
	hits       map[string][]release.Book // catalogue search
	requests   []Request
	releases   map[string][]release.Release // tracker answers by search title
	feed       []release.Release

	// fail returns the error of a call, given its text as recorded in calls.
	fail func(call string) error
	// before runs ahead of every call and every sleep.
	before func(call string)

	calls []string
	times map[string]time.Time // last time of each call
	slept []time.Duration
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{
		t: t, dir: filepath.Join(t.TempDir(), "state"),
		at:         time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC),
		books:      make(map[string]release.Book),
		seriesByID: make(map[string]release.Series),
		shelves:    make(map[string][][]release.Book),
		hits:       make(map[string][]release.Book),
		releases:   make(map[string][]release.Release),
		fail:       func(string) error { return nil },
		before:     func(string) {},
		times:      make(map[string]time.Time),
	}
	w.Service = &Service{
		Library: w, Catalog: w, Downloader: w, Feed: feedFunc(w.latest),
		Options: Options{
			Language: "fr", MinSeeders: 3, MinDurationMinutes: 45, MaxSeriesVolumes: 40,
			MaxActive: 24, MaxActiveMP3: 12, SearchPause: 12 * time.Second,
		},
		Log: t.Logf,
		now: func() time.Time { return w.at },
		sleep: func(ctx context.Context, d time.Duration) error {
			w.before("sleep")
			if err := ctx.Err(); err != nil {
				return err
			}
			w.slept = append(w.slept, d)
			w.at = w.at.Add(d)
			return nil
		},
	}
	w.addBooks(phare, reine, cendres, jardin, moulin)
	w.seriesByID["S0BRUME"] = release.Series{ASIN: "S0BRUME", Title: saga, Books: []release.Book{phare, reine, cendres}}
	w.reopen()
	t.Cleanup(func() { _ = w.State.Close() })
	return w
}

// reopen loads the state again from disk, as the next run would.
func (w *world) reopen() {
	w.t.Helper()
	if w.State != nil {
		if err := w.State.Close(); err != nil {
			w.t.Fatal(err)
		}
	}
	state, err := OpenState(w.dir)
	if err != nil {
		w.t.Fatal(err)
	}
	w.State = state
	w.calls = nil
}

func (w *world) addBooks(books ...release.Book) {
	for _, b := range books {
		w.books[b.ASIN] = b
	}
}

// enqueue saves b in the queue with this release, found now.
func (w *world) enqueue(rel release.Release, b release.Book) {
	w.t.Helper()
	c := candidate(b)
	matcher, ok := release.NewMatcher(b, c.Series, c.Siblings)
	if !ok {
		w.t.Fatalf("no matcher for %s", b.Title)
	}
	w.State.put(Pending{Book: b, Matcher: matcher, SearchTitle: b.Title, Release: rel, FoundAt: w.at})
	if err := w.State.save(); err != nil {
		w.t.Fatal(err)
	}
}

// onDisk decodes the state file as another process would see it now.
func (w *world) onDisk() stateData {
	w.t.Helper()
	var data stateData
	raw, err := os.ReadFile(filepath.Join(w.dir, stateFile))
	if errors.Is(err, os.ErrNotExist) {
		return data
	}
	if err == nil {
		err = json.Unmarshal(raw, &data)
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return data
}

func (w *world) call(ctx context.Context, format string, args ...any) error {
	text := fmt.Sprintf(format, args...)
	w.before(text)
	w.calls = append(w.calls, text)
	w.times[text] = w.at
	if err := ctx.Err(); err != nil {
		return err
	}
	return w.fail(text)
}

// callsTo lists the calls starting with one of the given words.
func (w *world) callsTo(kinds ...string) []string {
	var out []string
	for _, c := range w.calls {
		kind, _, _ := strings.Cut(c, " ")
		if slices.Contains(kinds, kind) {
			out = append(out, c)
		}
	}
	return out
}

func (w *world) Books(ctx context.Context) ([]OwnedBook, error) {
	return w.owned, w.call(ctx, "library")
}

func (w *world) Book(ctx context.Context, asin string) (release.Book, error) {
	if err := w.call(ctx, "book %s", asin); err != nil {
		return release.Book{}, err
	}
	b, ok := w.books[asin]
	if !ok {
		return release.Book{}, fmt.Errorf("book %s: %w", asin, ErrNotFound)
	}
	return b, nil
}

func (w *world) Series(ctx context.Context, asin string) (release.Series, error) {
	if err := w.call(ctx, "series %s", asin); err != nil {
		return release.Series{}, err
	}
	s, ok := w.seriesByID[asin]
	if !ok {
		return release.Series{}, fmt.Errorf("series %s: %w", asin, ErrNotFound)
	}
	return s, nil
}

func (w *world) Categories(ctx context.Context) ([]Shelf, error) {
	return w.categories, w.call(ctx, "categories")
}

func (w *world) Shelf(ctx context.Context, shelf Shelf, page int) ([]release.Book, bool, error) {
	if err := w.call(ctx, "shelf %s %d", shelf.Name, page); err != nil {
		return nil, false, err
	}
	pages := w.shelves[shelf.Name]
	if page > len(pages) {
		return nil, false, nil
	}
	return pages[page-1], page < len(pages), nil
}

func (w *world) SearchBooks(ctx context.Context, query string) ([]release.Book, error) {
	return w.hits[release.Normalize(query)], w.call(ctx, "find %s", release.Normalize(query))
}

func (w *world) Requests(ctx context.Context) ([]Request, error) {
	return w.requests, w.call(ctx, "requests")
}

func (w *world) Search(ctx context.Context, title, _, _ string) ([]release.Release, error) {
	if err := w.call(ctx, "search %s", title); err != nil {
		return nil, err
	}
	return w.releases[title], nil
}

func (w *world) SearchRequest(ctx context.Context, id, title string) ([]release.Release, error) {
	if err := w.call(ctx, "search-request %s %s", id, title); err != nil {
		return nil, err
	}
	return w.releases[title], nil
}

func (w *world) Submit(ctx context.Context, b release.Book, rel release.Release) error {
	return w.call(ctx, "submit %s %s", b.ASIN, rel.Title)
}

func (w *world) Reassign(ctx context.Context, id string, rel release.Release) error {
	return w.call(ctx, "reassign %s %s", id, rel.Title)
}

type feedFunc func(context.Context) ([]release.Release, error)

func (f feedFunc) Latest(ctx context.Context) ([]release.Release, error) { return f(ctx) }

func (w *world) latest(ctx context.Context) ([]release.Release, error) {
	return w.feed, w.call(ctx, "feed")
}

// failOn makes the calls starting with one of the prefixes fail.
func failOn(prefixes ...string) func(string) error {
	return func(call string) error {
		if slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(call, p) }) {
			return errRemote
		}
		return nil
	}
}

func outcomes(lines []Line) []Outcome {
	var out []Outcome
	for _, l := range lines {
		out = append(out, l.Outcome)
	}
	return out
}

func asins(books ...release.Book) []string {
	var out []string
	for _, b := range books {
		out = append(out, b.ASIN)
	}
	return out
}

func queuedASINs(queue []Pending) []string {
	var out []string
	for _, p := range queue {
		out = append(out, p.Book.ASIN)
	}
	return out
}

func equal[T comparable](t *testing.T, what string, got, want []T) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %v\nwant %v", what, got, want)
	}
}

func check[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func noError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
