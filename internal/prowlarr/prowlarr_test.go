package prowlarr

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testKey = "prowlarr-test-key"

// newTestClient follows the indexers on a fake server that answers bodies[id],
// or a 500 that echoes the key when the indexer is not there.
func newTestClient(t *testing.T, bodies map[string]string, indexers ...int) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != testKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/prowlarr/api/v1/search" || !q.Has("query") || q.Get("query") != "" ||
			q.Get("type") != "search" || q.Get("limit") != "100" || q.Get("categories") != "3030" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		body, ok := bodies[q.Get("indexerIds")]
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			body = "indexer unavailable, key " + r.Header.Get("X-Api-Key")
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+"/prowlarr/", testKey+"\n", indexers, 3030, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLatestMergesNewestFirst(t *testing.T) {
	c := newTestClient(t, map[string]string{
		"1": `[{"guid":"g1","title":"The.Glass.Orchard.MP3","indexer":"One","size":314572800,"seeders":7,
		        "publishDate":"2026-03-01T10:00:00Z","downloadUrl":"http://example.org/1/download?apikey=prowlarr-test-key"},
		       {"guid":"g2","title":"No Date","indexer":"One","size":null,"seeders":null,"publishDate":null}]`,
		"2": `[{"guid":"g3","title":"Salt Lanterns","indexer":"Two","size":1000,"seeders":3,"publishDate":"2026-03-02T10:00:00Z"}]`,
	}, 1, 2)
	got, err := c.Latest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var guids []string
	for _, r := range got {
		guids = append(guids, r.GUID)
		if r.Raw != nil {
			t.Errorf("%s: Raw would keep the API key: %s", r.GUID, r.Raw)
		}
	}
	if strings.Join(guids, " ") != "g3 g1 g2" {
		t.Fatalf("order = %v", guids)
	}
	if r := got[1]; r.Title != "The.Glass.Orchard.MP3" || r.Indexer != "One" || r.Size != 314572800 || r.Seeders != 7 ||
		!r.PublishedAt.Equal(time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("release = %+v", r)
	}
}

func TestLatestKeepsResultsWhenOneIndexerFails(t *testing.T) {
	c := newTestClient(t, map[string]string{"2": `[{"guid":"g3","title":"Salt Lanterns"}]`, "3": `<html>`}, 1, 2, 3)
	got, err := c.Latest(t.Context())
	if len(got) != 1 || got[0].GUID != "g3" {
		t.Errorf("releases = %+v", got)
	}
	if err == nil {
		t.Fatal("the failures are not reported")
	}
	for _, want := range []string{"indexer 1: ", "HTTP 500", "indexer 3: ", "unexpected answer"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("error leaks the key: %v", err)
	}
}

func TestErrorsNeverShowADownloadLink(t *testing.T) {
	const link = "https://tracker.example/download/5?passkey=TRACKERPASSKEY"
	for name, body := range map[string]string{
		"odd size": `[{"guid":"` + link + `","title":"x","size":"12 GB"}]`,
		"cut":      `[{"guid":"` + link,
		"error":    `{"message":"cannot read ` + link + `"}`,
	} {
		_, err := newTestClient(t, map[string]string{"1": body}, 1).Latest(t.Context())
		if err == nil || strings.Contains(err.Error(), "PASSKEY") {
			t.Errorf("%s: %v", name, err)
		}
	}

	for name, h := range map[string]http.HandlerFunc{
		"status": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"message":"HTTP request failed: [429] at [`+link+`]"}`)
		},
		"redirect": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, link, http.StatusFound) },
	} {
		srv := httptest.NewServer(h)
		c, err := New(srv.URL, testKey, []int{1}, 3030, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Latest(t.Context())
		if err == nil || strings.Contains(err.Error(), "PASSKEY") || !strings.Contains(err.Error(), "https://tracker.example/download/5?[redacted]") {
			t.Errorf("%s: %v", name, err)
		}
		srv.Close()
	}
}

func TestLatestErrors(t *testing.T) {
	for name, body := range map[string]string{"null": `null`, "object": `{"message":"starting"}`} {
		if got, err := newTestClient(t, map[string]string{"1": body}, 1).Latest(t.Context()); err == nil || got != nil {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
	if got, err := newTestClient(t, map[string]string{"1": `[]`}, 1).Latest(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("nothing new is not an error: %v, %v", got, err)
	}
	if _, err := newTestClient(t, nil).Latest(t.Context()); err == nil || !strings.Contains(err.Error(), "no indexer configured") {
		t.Errorf("no indexer: %v", err)
	}
}

func TestLatestStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		cancel()
		_, _ = io.WriteString(w, `[]`)
	}))
	defer srv.Close()
	c, err := New(srv.URL, testKey, []int{1, 2, 3}, 3030, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Latest(ctx); err == nil || got != nil {
		t.Errorf("Latest = %v, %v", got, err)
	}
	if hits != 1 {
		t.Errorf("%d requests after the cancellation", hits-1)
	}
}

func TestNewRequiresURLAndKey(t *testing.T) {
	if _, err := New("", testKey, []int{1}, 3030, nil); err == nil {
		t.Error("empty URL accepted")
	}
	if _, err := New("http://example.org", " ", []int{1}, 3030, nil); err == nil {
		t.Error("empty key accepted")
	}
}
