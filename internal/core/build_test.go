package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"audiosort/internal/cache"
	"audiosort/internal/config"
	"audiosort/internal/output"
	"audiosort/pkg/models"
)

func TestProcessBooksHonoursSelectionAndStreamsProgress(t *testing.T) {
	p := NewPipeline(PipelineOptions{DryRun: true, Workers: 2})

	books := []models.Audiobook{
		{Path: "/tmp/a"},
		{Path: "/tmp/b"},
		{Path: "/tmp/c"},
	}

	progress := make(chan ProgressUpdate, len(books)+1)
	summary := p.ProcessBooks(context.Background(), books, progress)

	if summary.Total != 3 || summary.Processed != 3 {
		t.Fatalf("expected 3 books processed, got total=%d processed=%d", summary.Total, summary.Processed)
	}

	// The channel must be closed by ProcessBooks; the final update is 3/3.
	var last ProgressUpdate
	count := 0
	for u := range progress {
		last = u
		count++
	}
	if count != 3 {
		t.Fatalf("expected 3 progress updates, got %d", count)
	}
	if last.Done != 3 || last.Total != 3 {
		t.Fatalf("expected final progress 3/3, got %d/%d", last.Done, last.Total)
	}
}

func TestProcessBooksRespectsCancellation(t *testing.T) {
	p := NewPipeline(PipelineOptions{DryRun: true, Workers: 1})

	books := make([]models.Audiobook, 100)
	for i := range books {
		books[i].Path = fmt.Sprintf("/tmp/%d", i)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel before processing starts

	progress := make(chan ProgressUpdate, len(books)+1)
	done := make(chan *models.Summary, 1)
	go func() { done <- p.ProcessBooks(ctx, books, progress) }()

	select {
	case summary := <-done:
		if summary.Total > len(books) {
			t.Fatalf("processed more books than provided: %d", summary.Total)
		}
		// Draining the (closed) progress channel must not block.
		for range progress {
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ProcessBooks did not return after cancellation (possible deadlock)")
	}
}

func TestMetadataSourcesRespectConfigOrder(t *testing.T) {
	cfg := &config.Config{Sources: []string{"googlebooks", "bookinfo"}}
	sources := MetadataSources(cfg)
	if len(sources) != 2 {
		t.Fatalf("expected 2 sources, got %d", len(sources))
	}
	if sources[0].Name() != "googlebooks" || sources[1].Name() != "bookinfo" {
		t.Fatalf("sources should follow config order, got %s, %s", sources[0].Name(), sources[1].Name())
	}
}

func TestMetadataSourcesFallbackUsesCanonicalOrder(t *testing.T) {
	cfg := &config.Config{Sources: nil}
	sources := MetadataSources(cfg)
	if len(sources) != len(config.AvailableSources) {
		t.Fatalf("expected fallback to %d sources, got %d", len(config.AvailableSources), len(sources))
	}
	// Audiobook-specific source first.
	if sources[0].Name() != "audible" {
		t.Fatalf("fallback should query audible first, got %s", sources[0].Name())
	}
}

func TestAudibleRegionFromLanguage(t *testing.T) {
	cases := map[string]string{"fr": "fr", "english": "com", "de": "de", "": "com", "ja": "co.jp"}
	for lang, want := range cases {
		if got := audibleRegion(lang); got != want {
			t.Errorf("audibleRegion(%q) = %q, want %q", lang, got, want)
		}
	}
}

// roundTripFunc adapts a function to http.RoundTripper, to answer HTTP
// requests without the network.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// BookInfo returns a work with several editions; the one in the configured
// preferred_language (default "fr") must win, not always the English one.
func TestMetadataSourcesBookInfoPrefersConfiguredLanguage(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `[]`
		switch r.URL.Path {
		case "/search":
			body = `[{"bookId": 1, "workId": 42}]`
		case "/work/42":
			body = `{"Title": "Dune", "Authors": [{"Name": "Frank Herbert"}], "Books": [
				{"Language": "eng", "Publisher": "Ace", "Description": "A desert planet."},
				{"Language": "fre", "Publisher": "Pocket", "Description": "Une planète désertique."}]}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})}

	tests := []struct {
		lang, wantLanguage, wantPublisher string
	}{
		{config.DefaultConfig().PreferredLanguage, "fr", "Pocket"},
		{"fr", "fr", "Pocket"},
		{"fr_FR", "fr", "Pocket"},
		{"French", "fr", "Pocket"},
		{"en-GB", "en", "Ace"},
		{"de", "en", "Ace"}, // no German edition: the API's order decides
	}
	for _, tt := range tests {
		cfg := &config.Config{Sources: []string{"bookinfo"}, PreferredLanguage: tt.lang}
		sources := metadataSources(cfg, client)
		if len(sources) != 1 {
			t.Fatalf("expected 1 source, got %d", len(sources))
		}
		results, err := sources[0].Search(context.Background(), "dune")
		if err != nil || len(results) != 1 {
			t.Fatalf("preferred_language %q: Search() = %v, %v; want one result", tt.lang, results, err)
		}
		if got := results[0]; got.Language != tt.wantLanguage || got.Publisher != tt.wantPublisher {
			t.Errorf("preferred_language %q: picked the %q edition from %q, want %q from %q",
				tt.lang, got.Language, got.Publisher, tt.wantLanguage, tt.wantPublisher)
		}
	}
}

// Config validation accepts "fr_FR" as well as "fr-FR" in any case, so the
// marketplace mapping must too; a region-qualified tag falls back to its
// language's marketplace unless the region has its own (en-GB, en-AU).
func TestAudibleRegionNormalizesTags(t *testing.T) {
	tests := []struct {
		lang, want string
	}{
		{"fr", "fr"},
		{"FR", "fr"},
		{" fr ", "fr"},
		{"fr-FR", "fr"},
		{"fr_FR", "fr"},
		{"FR_fr", "fr"},
		{"fr_CA", "fr"},
		{"French", "fr"},
		{"de_DE", "de"},
		{"de-AT", "de"},
		{"es_ES", "es"},
		{"it_IT", "it"},
		{"ja_JP", "co.jp"},
		{"JP", "co.jp"},
		{"en_GB", "co.uk"},
		{"EN-gb", "co.uk"},
		{"uk", "co.uk"},
		{"en_AU", "com.au"},
		{"en", "com"},
		{"en_US", "com"},
		{"pt_BR", "com"},
		{"", "com"},
	}
	for _, tt := range tests {
		if got := audibleRegion(tt.lang); got != tt.want {
			t.Errorf("audibleRegion(%q) = %q, want %q", tt.lang, got, tt.want)
		}
	}
}

func TestBuildWritersFromOutputs(t *testing.T) {
	if w := buildWriters(nil, "/dest", true); w != nil {
		t.Fatalf("no outputs should yield no writers, got %d", len(w))
	}
	w := buildWriters([]string{"opf", "cover", "json"}, "/dest", true)
	if len(w) != 3 {
		t.Fatalf("expected 3 writers, got %d", len(w))
	}
	// Unknown output names are ignored.
	if w := buildWriters([]string{"opf", "bogus"}, "/dest", true); len(w) != 1 {
		t.Fatalf("unknown outputs should be skipped, got %d writers", len(w))
	}
}

func TestBuildWritersHonourSkipExisting(t *testing.T) {
	for _, skip := range []bool{true, false} {
		writers := buildWriters([]string{"opf", "cover", "json"}, "/dest", skip)
		if len(writers) != 3 {
			t.Fatalf("expected 3 writers, got %d", len(writers))
		}
		for _, w := range writers {
			var got bool
			switch w := w.(type) {
			case *output.OPFWriter:
				got = w.SkipExisting
			case *output.CoverWriter:
				got = w.SkipExisting
			case *output.JSONWriter:
				got = w.SkipExisting
			default:
				t.Fatalf("unexpected writer type %T", w)
			}
			if got != skip {
				t.Errorf("skip_existing=%v: %T.SkipExisting = %v", skip, w, got)
			}
		}
	}
}

// With skip_existing (the default) the user's own cover.jpg and metadata.opf,
// copied along with the audio files, must survive the sidecar writers (and the
// cover must not even be downloaded); with it off they are replaced.
func TestBuildPipelineSidecarsHonourSkipExisting(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("\xff\xd8\xff\xe0 downloaded jpeg"))
	}))
	defer srv.Close()

	for _, skip := range []bool{true, false} {
		hits.Store(0)
		src, dest := t.TempDir(), t.TempDir()
		book := makeBook(t, filepath.Join(src, "book"), map[string]string{
			"01.mp3":       "audio",
			"cover.jpg":    "my own cover",
			"metadata.opf": "my own opf",
		}, "Title")
		book.Metadata.CoverURL = srv.URL + "/cover.jpg"

		cfg := config.DefaultConfig()
		cfg.Outputs = []string{"opf", "cover"}
		cfg.SkipExisting = skip
		p := BuildPipeline(cfg, src, dest, nil, false)
		summary := p.ProcessBooks(context.Background(), []models.Audiobook{*book}, nil)
		if summary.Processed != 1 {
			t.Fatalf("skip_existing=%v: summary = %+v, want 1 processed (failures: %v)", skip, *summary, summary.Failures)
		}

		dir := filepath.Join(dest, "Author", "Title")
		assertContent(t, filepath.Join(dir, "01.mp3"), "audio")
		cover := readTestFile(t, filepath.Join(dir, "cover.jpg"))
		opf := readTestFile(t, filepath.Join(dir, "metadata.opf"))
		if skip {
			if cover != "my own cover" || opf != "my own opf" {
				t.Errorf("skip_existing=true must keep the existing sidecars, got cover %q, opf %q", cover, opf)
			}
			if n := hits.Load(); n != 0 {
				t.Errorf("skip_existing=true with an existing cover must not download it (%d requests)", n)
			}
		} else {
			if cover == "my own cover" || !strings.Contains(opf, "<package") {
				t.Errorf("skip_existing=false should replace the sidecars, got cover %q, opf %q", cover, opf)
			}
		}
	}
}

// The cache is optional, but a cache that cannot be opened must be reported
// (here: locked by another process), not silently dropped.
func TestBuildFetcherFromConfigReportsCacheErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	cfg := config.DefaultConfig()

	held, err := cache.NewStore(config.CachePath())
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	fetcher, store, err := BuildFetcherFromConfig(cfg)
	if !errors.Is(err, cache.ErrLocked) {
		t.Errorf("a locked cache should be reported with cache.ErrLocked, got %v", err)
	}
	if fetcher == nil || store != nil {
		t.Errorf("without a cache the fetcher must still be built and the store be nil, got fetcher=%v store=%v", fetcher, store)
	}
	if err := held.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	fetcher, store, err = BuildFetcherFromConfig(cfg)
	if err != nil || fetcher == nil || store == nil {
		t.Fatalf("BuildFetcherFromConfig() = %v, %v, %v; want a fetcher and an open store", fetcher, store, err)
	}
	if err := store.Close(); err != nil {
		t.Errorf("Close() error = %v", err)
	}
}
