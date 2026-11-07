package metadata

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"audiosort/pkg/models"
)

// fakeSource is a controllable MetadataSource for Fetcher tests.
type fakeSource struct {
	name      string
	books     []models.BookMetadata
	err       error
	delay     time.Duration // answer after this delay (unless cancelled first)
	block     bool          // never answer; wait for cancellation
	panicWith any
	calls     atomic.Int32
	cancelled chan struct{} // closed when a blocked Search sees ctx.Done
}

func (s *fakeSource) Name() string         { return s.name }
func (s *fakeSource) Priority() int        { return 0 }
func (s *fakeSource) Supports(string) bool { return true }
func (s *fakeSource) Search(ctx context.Context, _ string) ([]models.BookMetadata, error) {
	s.calls.Add(1)
	if s.panicWith != nil {
		panic(s.panicWith)
	}
	if s.block {
		<-ctx.Done()
		if s.cancelled != nil {
			close(s.cancelled)
		}
		return nil, ctx.Err()
	}
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.books, s.err
}

func dune(source string) models.BookMetadata {
	return models.BookMetadata{Title: "Dune", Authors: []string{"Frank Herbert"}, Source: source}
}

func TestFetcher_PrefersEarlierSourceOverFasterOne(t *testing.T) {
	// The first-listed source is slower. The old fetcher returned whichever
	// answered first, so the configured order (audible first) was ignored.
	preferred := &fakeSource{name: "audible", delay: 100 * time.Millisecond, books: []models.BookMetadata{dune("audible")}}
	fast := &fakeSource{name: "openlibrary", books: []models.BookMetadata{dune("openlibrary")}}

	got, err := NewFetcher([]MetadataSource{preferred, fast}, nil).Fetch(context.Background(), "Frank Herbert Dune")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if got.Source != "audible" {
		t.Errorf("Source = %q, want the preferred source's equally good match", got.Source)
	}
}

func TestFetcher_PrefersBetterMatchOverSourceOrder(t *testing.T) {
	first := &fakeSource{name: "first", books: []models.BookMetadata{{Title: "Cooking for Two", Authors: []string{"Someone"}, Source: "first"}}}
	second := &fakeSource{name: "second", books: []models.BookMetadata{dune("second")}}

	got, err := NewFetcher([]MetadataSource{first, second}, nil).Fetch(context.Background(), "Frank Herbert - Dune")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if got.Source != "second" {
		t.Errorf("Source = %q, want the result that matches the query", got.Source)
	}
}

func TestFetcher_ConsidersEveryResultOfASource(t *testing.T) {
	src := &fakeSource{name: "src", books: []models.BookMetadata{
		{Title: "Dune Coloring Book", Authors: []string{"Unknown Artist"}},
		{Title: "Dune", Authors: []string{"Frank Herbert"}, ISBN: "wanted"},
	}}

	got, err := NewFetcher([]MetadataSource{src}, nil).Fetch(context.Background(), "Frank Herbert Dune")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if got.ISBN != "wanted" {
		t.Errorf("got %+v, want the second result which matches author and title", got)
	}
}

func TestFetcher_ReturnsEarlyAndCancelsSlowerSources(t *testing.T) {
	fast := &fakeSource{name: "fast", books: []models.BookMetadata{dune("fast")}}
	slow := &fakeSource{name: "slow", block: true, cancelled: make(chan struct{})}

	start := time.Now()
	got, err := NewFetcher([]MetadataSource{fast, slow}, nil).Fetch(context.Background(), "Frank Herbert Dune")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if got.Source != "fast" {
		t.Errorf("Source = %q", got.Source)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Fetch() waited %v for a source that cannot beat a perfect match", elapsed)
	}
	select {
	case <-slow.cancelled:
	case <-time.After(2 * time.Second):
		t.Error("the still-running source was not cancelled")
	}
}

func TestFetcher_PartialMatchWaitsForAllSources(t *testing.T) {
	// The first answer only matches part of the query, so a later source may
	// still do better and must be waited for.
	partial := &fakeSource{name: "partial", books: []models.BookMetadata{{Title: "Dune", Source: "partial"}}}
	full := &fakeSource{name: "full", delay: 50 * time.Millisecond, books: []models.BookMetadata{dune("full")}}

	got, err := NewFetcher([]MetadataSource{partial, full}, nil).Fetch(context.Background(), "Frank Herbert Dune")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if got.Source != "full" {
		t.Errorf("Source = %q, want the later but complete match", got.Source)
	}
}

func TestFetcher_PanickingSourceDoesNotSinkOthers(t *testing.T) {
	bad := &fakeSource{name: "bad", panicWith: "boom"}
	good := &fakeSource{name: "good", books: []models.BookMetadata{dune("good")}}

	got, err := NewFetcher([]MetadataSource{bad, good}, nil).Fetch(context.Background(), "Frank Herbert Dune")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if got.Source != "good" {
		t.Errorf("Source = %q", got.Source)
	}

	_, err = NewFetcher([]MetadataSource{bad}, nil).Fetch(context.Background(), "Frank Herbert Dune")
	if !errors.Is(err, models.ErrNoMetadataFound) || !strings.Contains(err.Error(), "panic: boom") {
		t.Errorf("error = %v, want ErrNoMetadataFound mentioning the panic", err)
	}
}

func TestFetcher_NilSourceIsTolerated(t *testing.T) {
	good := &fakeSource{name: "good", books: []models.BookMetadata{dune("good")}}
	got, err := NewFetcher([]MetadataSource{nil, good}, nil).Fetch(context.Background(), "Frank Herbert Dune")
	if err != nil || got.Source != "good" {
		t.Fatalf("Fetch() = %+v, %v", got, err)
	}
}

func TestFetcher_AllSourcesFailReportsTheirErrors(t *testing.T) {
	errA := errors.New("audible: unexpected HTTP status 503")
	errB := errors.New("googlebooks: connection refused")
	sources := []MetadataSource{
		&fakeSource{name: "a", err: errA},
		&fakeSource{name: "b", err: errB},
		&fakeSource{name: "c"}, // answers, but with nothing
	}

	_, err := NewFetcher(sources, nil).Fetch(context.Background(), "dune")
	if !errors.Is(err, models.ErrNoMetadataFound) {
		t.Fatalf("error = %v, want ErrNoMetadataFound", err)
	}
	if !errors.Is(err, errA) || !errors.Is(err, errB) {
		t.Errorf("error = %v, want both source errors wrapped", err)
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("error %q should fit on one line", err)
	}
	if want := "no metadata found for query: " + errA.Error() + "; " + errB.Error(); err.Error() != want {
		t.Errorf("error = %q, want %q (source order)", err, want)
	}
}

func TestFetcher_EmptyQuerySkipsSources(t *testing.T) {
	src := &fakeSource{name: "src", books: []models.BookMetadata{dune("src")}}
	_, err := NewFetcher([]MetadataSource{src}, nil).Fetch(context.Background(), "   ")
	if !errors.Is(err, models.ErrNoMetadataFound) {
		t.Errorf("error = %v, want ErrNoMetadataFound", err)
	}
	if n := src.calls.Load(); n != 0 {
		t.Errorf("source called %d times for a blank query", n)
	}
}

func TestFetcher_UntitledResultsAreIgnored(t *testing.T) {
	untitled := &fakeSource{name: "untitled", books: []models.BookMetadata{{Title: "  ", Authors: []string{"Frank Herbert"}}}}
	titled := &fakeSource{name: "titled", books: []models.BookMetadata{{Title: "Dune", Source: "titled"}}}

	got, err := NewFetcher([]MetadataSource{untitled, titled}, nil).Fetch(context.Background(), "Frank Herbert Dune")
	if err != nil || got.Source != "titled" {
		t.Fatalf("Fetch() = %+v, %v; want the titled result", got, err)
	}

	_, err = NewFetcher([]MetadataSource{untitled}, nil).Fetch(context.Background(), "Frank Herbert Dune")
	if !errors.Is(err, models.ErrNoMetadataFound) {
		t.Errorf("error = %v, want ErrNoMetadataFound when only untitled results exist", err)
	}
}

func TestFetcher_ContextDeadlineWhileWaiting(t *testing.T) {
	sources := []MetadataSource{
		&fakeSource{name: "a", block: true},
		&fakeSource{name: "b", block: true},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := NewFetcher(sources, nil).Fetch(ctx, "dune")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Fetch() returned after %v, long after the deadline", elapsed)
	}
}

func TestFetcher_CancelledContextSkipsSources(t *testing.T) {
	src := &fakeSource{name: "src", books: []models.BookMetadata{dune("src")}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := NewFetcher([]MetadataSource{src}, nil).Fetch(ctx, "dune")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if n := src.calls.Load(); n != 0 {
		t.Errorf("source called %d times with a cancelled context", n)
	}
}

func TestWords(t *testing.T) {
	tests := map[string][]string{
		"L'Étranger":                    {"etranger"},
		"Frank Herbert - Dune (01)":     {"frank", "herbert", "dune", "1"},
		"Œuvres complètes, tome 2":      {"oeuvres", "completes", "tome", "2"},
		"J.R.R. Tolkien":                {"tolkien"},
		"  ":                            {},
		"Der Schwarm — Frank Schätzing": {"der", "schwarm", "frank", "schatzing"},
	}
	for in, want := range tests {
		got := words(in)
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("words(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchedWords(t *testing.T) {
	book := models.BookMetadata{
		Title:       "L'Étranger",
		Authors:     []string{"Albert Camus"},
		Narrators:   []string{"Michael Lonsdale"},
		PublishYear: "1942",
	}
	q := uniqueWords("Albert Camus - L'etranger (1942) lu par Lonsdale")
	// albert, camus, etranger, 1942, lonsdale match; "lu" and "par" do not.
	if got := matchedWords(q, book); got != 5 {
		t.Errorf("matchedWords(%q) = %d, want 5", q, got)
	}
}
