package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// trickyQuery contains characters that break a hand-built query string.
const trickyQuery = `Tom & Jerry #1 + "Zoé"?=`

// jsonServer serves fixed JSON bodies by URL path and records every request URL.
type jsonServer struct {
	*httptest.Server
	mu   sync.Mutex
	urls []*url.URL
}

func newJSONServer(t *testing.T, routes map[string]string) *jsonServer {
	t.Helper()
	js := &jsonServer{}
	js.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		js.mu.Lock()
		js.urls = append(js.urls, r.URL)
		js.mu.Unlock()
		body, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(js.Close)
	return js
}

func (js *jsonServer) requests() []*url.URL {
	js.mu.Lock()
	defer js.mu.Unlock()
	return append([]*url.URL(nil), js.urls...)
}

func (js *jsonServer) only(t *testing.T) *url.URL {
	t.Helper()
	reqs := js.requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	return reqs[0]
}

func TestGoogleBooks_SearchRequestAndParse(t *testing.T) {
	srv := newJSONServer(t, map[string]string{"/volumes": `{
	  "items": [{"volumeInfo": {
	    "title": "Dune", "authors": ["Frank Herbert"], "publisher": "Ace",
	    "publishedDate": "1990-09-01", "language": "en",
	    "industryIdentifiers": [{"type": "ISBN_13", "identifier": "9780441172719"}],
	    "imageLinks": {"thumbnail": "https://books.google.com/t.jpg"}
	  }}]
	}`})
	g := NewGoogleBooks(srv.Client())
	g.baseURL = srv.URL

	books, err := g.Search(context.Background(), trickyQuery)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}

	q := srv.only(t).Query()
	if q.Get("q") != trickyQuery {
		t.Errorf("q = %q, want the query escaped and round-tripped intact", q.Get("q"))
	}
	if q.Get("maxResults") != "5" {
		t.Errorf("maxResults = %q", q.Get("maxResults"))
	}

	if len(books) != 1 {
		t.Fatalf("expected 1 book, got %d", len(books))
	}
	b := books[0]
	if b.Title != "Dune" || b.PublishYear != "1990" || b.ISBN != "9780441172719" || b.Source != "googlebooks" {
		t.Errorf("unexpected book: %+v", b)
	}
}

func TestOpenLibrary_SearchRequestAndParse(t *testing.T) {
	srv := newJSONServer(t, map[string]string{"/search.json": `{
	  "docs": [{"title": "Dune", "author_name": ["Frank Herbert"], "first_publish_year": 1965,
	            "cover_i": 123, "isbn": ["9780441172719"]}]
	}`})
	o := NewOpenLibrary(srv.Client())
	o.baseURL = srv.URL

	books, err := o.Search(context.Background(), trickyQuery)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}

	q := srv.only(t).Query()
	if q.Get("q") != trickyQuery {
		t.Errorf("q = %q, want the query escaped and round-tripped intact", q.Get("q"))
	}
	if q.Get("limit") != "5" || q.Get("fields") == "" {
		t.Errorf("limit = %q, fields = %q", q.Get("limit"), q.Get("fields"))
	}

	if len(books) != 1 {
		t.Fatalf("expected 1 book, got %d", len(books))
	}
	b := books[0]
	if b.Title != "Dune" || b.PublishYear != "1965" || b.Source != "openlibrary" {
		t.Errorf("unexpected book: %+v", b)
	}
	if b.CoverURL != "https://covers.openlibrary.org/b/id/123-L.jpg" {
		t.Errorf("cover = %q", b.CoverURL)
	}
}

func TestBookInfo_SearchSkipsResultsWithoutWorkID(t *testing.T) {
	srv := newJSONServer(t, map[string]string{
		"/search":  `[{"bookId": 1, "workId": 0}, {"bookId": 2, "workId": 42}]`,
		"/work/42": `{"Title": "Dune", "Authors": [{"Name": "Frank Herbert"}], "ReleaseDateRaw": "1965-08-01"}`,
	})
	b := NewBookInfo(srv.Client())
	b.baseURL = srv.URL

	books, err := b.Search(context.Background(), trickyQuery)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	reqs := srv.requests()
	if len(reqs) != 2 {
		t.Fatalf("expected search + work requests, got %d", len(reqs))
	}
	if q := reqs[0].Query().Get("q"); q != trickyQuery {
		t.Errorf("q = %q, want the query escaped and round-tripped intact", q)
	}
	if path := reqs[1].Path; path != "/work/42" {
		t.Errorf("work request path = %q, want /work/42 (workId 0 must be skipped)", path)
	}
	if len(books) != 1 || books[0].Title != "Dune" || books[0].PublishYear != "1965" {
		t.Errorf("unexpected books: %+v", books)
	}
}

func TestBookInfo_SearchNoResults(t *testing.T) {
	srv := newJSONServer(t, map[string]string{"/search": `[]`})
	b := NewBookInfo(srv.Client())
	b.baseURL = srv.URL

	books, err := b.Search(context.Background(), "nothing")
	if err != nil || len(books) != 0 {
		t.Fatalf("Search() = %v, %v; want no books and no error", books, err)
	}
}

func TestAudible_SearchRequest(t *testing.T) {
	srv := newJSONServer(t, map[string]string{"/1.0/catalog/products": audibleFixture})
	a := NewAudible(srv.Client(), "fr")
	a.baseURL = srv.URL

	books, err := a.Search(context.Background(), trickyQuery)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	q := srv.only(t).Query()
	if q.Get("keywords") != trickyQuery {
		t.Errorf("keywords = %q, want the query escaped and round-tripped intact", q.Get("keywords"))
	}
	if len(books) != 1 || books[0].ASIN != "B017V4IM1G" {
		t.Errorf("unexpected books: %+v", books)
	}
}

// TestSources_ErrorResponses checks every source reports non-200 answers and
// malformed bodies as errors instead of returning empty or garbage results.
func TestSources_ErrorResponses(t *testing.T) {
	withRetryPolicy(t, 2, time.Millisecond, time.Second)

	type sourceFactory func(c *http.Client, base string) MetadataSource
	sources := map[string]sourceFactory{
		"googlebooks": func(c *http.Client, base string) MetadataSource {
			s := NewGoogleBooks(c)
			s.baseURL = base
			return s
		},
		"openlibrary": func(c *http.Client, base string) MetadataSource {
			s := NewOpenLibrary(c)
			s.baseURL = base
			return s
		},
		"bookinfo": func(c *http.Client, base string) MetadataSource {
			s := NewBookInfo(c)
			s.baseURL = base
			return s
		},
		"audible": func(c *http.Client, base string) MetadataSource {
			s := NewAudible(c, "com")
			s.baseURL = base
			return s
		},
	}

	responses := map[string]struct {
		status int
		body   string
	}{
		"server error": {http.StatusInternalServerError, `{"error":"boom"}`},
		"not found":    {http.StatusNotFound, `not found`},
		"malformed":    {http.StatusOK, `{"items": [ {"volumeInfo": `},
		"wrong shape":  {http.StatusOK, `"just a string"`},
	}

	for name, factory := range sources {
		for rname, resp := range responses {
			t.Run(name+"/"+rname, func(t *testing.T) {
				var calls atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.WriteHeader(resp.status)
					_, _ = w.Write([]byte(resp.body))
				}))
				defer srv.Close()

				books, err := factory(srv.Client(), srv.URL).Search(context.Background(), "dune")
				if err == nil {
					t.Fatalf("Search() = %v, want an error", books)
				}
				if resp.status == http.StatusInternalServerError && calls.Load() != 2 {
					t.Errorf("5xx should be retried: %d requests, want 2", calls.Load())
				}
			})
		}
	}
}

// TestSources_ContextCancellation checks the caller's context reaches the
// HTTP request, so a slow API cannot outlive a cancelled scan.
func TestSources_ContextCancellation(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	g := NewGoogleBooks(srv.Client())
	g.baseURL = srv.URL

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := g.Search(ctx, "dune")
	if err == nil {
		t.Fatal("Search() should fail when the context expires")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("Search() took %v; the context deadline was not propagated", elapsed)
	}
}
