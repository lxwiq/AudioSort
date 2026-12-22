package readmeabook

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"audiosort/internal/acquire"
	"audiosort/internal/release"
)

func TestRequestsFollowsTheCursor(t *testing.T) {
	c, fake := newTestClient(t, map[string]string{
		"GET /api/requests?limit=100": `{"requests":[{"id":"r1","status":"failed","errorMessage":"gone",
			"updatedAt":"2026-03-04T05:06:07.000Z","audiobook":{"audibleAsin":"a1","title":"Salt Lanterns"}}],"nextCursor":"r1 +/="}`,
		"GET /api/requests?cursor=r1+%2B%2F%3D&limit=100": `{"requests":[{"id":2,"status":"downloading","errorMessage":null,
			"updatedAt":null,"audiobook":{"audibleAsin":null}},{"id":"r3","status":"available","audiobook":null}],"nextCursor":null}`,
	})
	want := []acquire.Request{
		{ID: "r1", ASIN: "A1", Title: "Salt Lanterns", Status: acquire.StatusFailed, Error: "gone", UpdatedAt: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)},
		{ID: "2", Status: acquire.StatusDownloading},
		{ID: "r3", Status: acquire.StatusAvailable},
	}
	got, err := c.Requests(t.Context())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Requests = %+v, %v", got, err)
	}

	fake.status["GET /api/requests?cursor=r1+%2B%2F%3D&limit=100"] = 502
	if got, err := c.Requests(t.Context()); err == nil || got != nil {
		t.Errorf("a partial list was returned: %+v, %v", got, err)
	}
}

func TestRequestsUnexpectedAnswers(t *testing.T) {
	for name, answer := range map[string]string{
		"no list":        `{"nextCursor":null}`,
		"null list":      `{"requests":null}`,
		"no identifier":  `{"requests":[{"status":"failed"}]}`,
		"no status":      `{"requests":[{"id":"r1"}]}`,
		"date":           `{"requests":[{"id":"r1","status":"failed","updatedAt":"yesterday"}]}`,
		"html":           `<html></html>`,
		"looping cursor": `{"requests":[],"nextCursor":"again"}`,
	} {
		c, fake := newTestClient(t, map[string]string{
			"GET /api/requests?limit=100":              answer,
			"GET /api/requests?cursor=again&limit=100": answer,
		})
		if got, err := c.Requests(t.Context()); err == nil || got != nil {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
		if len(fake.calls) > 2 {
			t.Errorf("%s: %d calls", name, len(fake.calls))
		}
	}
}

// requestServer pages like the real one: before version 1.1.4 there is no cursor,
// no total and no maximum, after it at most 100 requests at once.
func requestServer(t *testing.T, n int, old bool) (*Client, *[]string) {
	t.Helper()
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/local/login" {
			_, _ = io.WriteString(w, `{"accessToken":"token"}`)
			return
		}
		calls = append(calls, r.URL.RawQuery)
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil {
			t.Errorf("limit: %v", err)
		}
		start := 0
		if !old {
			limit = min(limit, 100)
			start, _ = strconv.Atoi(r.URL.Query().Get("cursor"))
		}
		end := min(start+limit, n)
		page := []map[string]any{}
		for i := start; i < end; i++ {
			page = append(page, map[string]any{"id": i + 1, "status": "available", "audiobook": map[string]any{"audibleAsin": fmt.Sprintf("A%d", i)}})
		}
		answer := map[string]any{"success": true, "requests": page, "count": len(page)}
		if !old {
			answer["counts"], answer["nextCursor"] = map[string]int{"all": n}, nil
			if end < n {
				answer["nextCursor"] = strconv.Itoa(end)
			}
		}
		if err := json.NewEncoder(w).Encode(answer); err != nil {
			t.Errorf("answer: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, testUser, testPassword, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, &calls
}

func TestRequestsListsEverythingWhateverTheVersion(t *testing.T) {
	for _, tt := range []struct {
		n     int
		old   bool
		calls int
	}{
		{0, false, 1}, {99, false, 1}, {100, false, 1}, {101, false, 2}, {250, false, 3},
		{0, true, 1}, {99, true, 1}, {100, true, 2}, {101, true, 2}, {1000, true, 3}, {1234, true, 3},
	} {
		c, calls := requestServer(t, tt.n, tt.old)
		got, err := c.Requests(t.Context())
		if err != nil || len(got) != tt.n || len(*calls) != tt.calls {
			t.Errorf("%d requests, old %v: got %d in %d calls, %v", tt.n, tt.old, len(got), len(*calls), err)
			continue
		}
		seen := map[string]bool{}
		for _, r := range got {
			seen[r.ASIN] = true
		}
		if len(seen) != tt.n {
			t.Errorf("%d requests, old %v: %d different books", tt.n, tt.old, len(seen))
		}
	}
}

func TestRequestsChecksTheTotal(t *testing.T) {
	const (
		first  = "GET /api/requests?limit=100"
		second = "GET /api/requests?cursor=r1&limit=100"
	)
	page := func(id, cursor string, total int) string {
		return fmt.Sprintf(`{"requests":[{"id":%q,"status":"available"}],"nextCursor":%s,"counts":{"all":%d}}`, id, cursor, total)
	}
	for name, tt := range map[string]struct {
		routes map[string]string
		ok     bool
	}{
		"some are missing":     {map[string]string{first: page("r1", "null", 5)}, false},
		"the cursor is lost":   {map[string]string{first: page("r1", `"r1"`, 3), second: page("r2", "null", 3)}, false},
		"one more in between":  {map[string]string{first: page("r1", `"r1"`, 2), second: page("r2", "null", 3)}, true},
		"one less in between":  {map[string]string{first: page("r1", `"r1"`, 3), second: page("r2", "null", 2)}, true},
		"the total is missing": {map[string]string{first: `{"requests":[{"id":"r1","status":"available"}],"counts":{}}`}, true},
	} {
		c, _ := newTestClient(t, tt.routes)
		got, err := c.Requests(t.Context())
		if (err == nil) != tt.ok || !tt.ok && got != nil {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

// The answers about releases hold the links of the trackers, with the passkey of
// the user.
func TestErrorsNeverShowADownloadLink(t *testing.T) {
	const (
		search   = "POST /api/audiobooks/search-torrents"
		again    = "POST /api/requests/r1/interactive-search"
		submit   = "POST /api/audiobooks/request-with-torrent"
		reassign = "POST /api/requests/r1/select-torrent"
		list     = "GET /api/requests?limit=100"
	)
	r := release.Release{Raw: json.RawMessage(`{"title":"x"}`)}
	for call, send := range map[string]func(c *Client) error{
		search:   func(c *Client) error { _, err := c.Search(t.Context(), "a", "b", "c"); return err },
		again:    func(c *Client) error { _, err := c.SearchRequest(t.Context(), "r1", ""); return err },
		submit:   func(c *Client) error { return c.Submit(t.Context(), release.Book{ASIN: "A1"}, r) },
		reassign: func(c *Client) error { return c.Reassign(t.Context(), "r1", r) },
		list:     func(c *Client) error { _, err := c.Requests(t.Context()); return err },
	} {
		for _, link := range []string{
			"https://tracker.example/dl/1?passkey=TRACKERPASSKEY", `https:\/\/tracker.example\/TRACKERPASSKEY\/dl?a=1\u0026b=2`,
			"magnet:?xt=urn:btih:abc&tr=https%3A%2F%2Ftracker.example%2FTRACKERPASSKEY",
		} {
			for _, answer := range []struct {
				status int
				body   string
			}{
				{200, `{"success":false,"message":"cannot read ` + link + `","results":[{"guid":"` + link + `"}]}`},
				{200, `{"requests":[{"selectedTorrent":{"guid":"` + link + `"}}],"results":[{"guid":"` + link + `"}`},
				{200, `{"results":[{"title":["` + link + `"]}],"requests":[{"id":"r1","status":"failed","updatedAt":"` + link + `"}],"success":false}`},
				{409, `{"error":"Duplicate","request":{"selectedTorrent":{"downloadUrl":"` + link + `"}}}`},
				{500, `{"error":"Failed to add torrent ` + link + `"}`},
			} {
				c, fake := newTestClient(t, map[string]string{call: answer.body})
				fake.status[call] = answer.status
				err := send(c)
				if err == nil {
					t.Errorf("%s, %d %s: no error", call, answer.status, answer.body)
				} else if strings.Contains(err.Error(), "PASSKEY") {
					t.Errorf("%s: %v", call, err)
				}
			}
		}
	}
}

func TestFailedSearchSaysWhy(t *testing.T) {
	const call = "POST /api/audiobooks/search-torrents"
	for answer, want := range map[string]string{
		`{"success":false,"message":"indexers are busy","results":[]}`:                                  "indexers are busy",
		`{"results":[],"searchFailures":{"failed":2,"total":3,"errors":["timeout","connect refused"]}}`: `2 of 3 tracker searches failed: ["timeout" "connect refused"]`,
		`{"message":"x"}`: "no list of results",
	} {
		c, _ := newTestClient(t, map[string]string{call: answer})
		if _, err := c.Search(t.Context(), "a", "b", "c"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %s", err, want)
		}
	}

	// What the other trackers found is still good to take.
	c, _ := newTestClient(t, map[string]string{call: `{"results":[{"title":"x"}],"searchFailures":{"failed":1,"total":3,"errors":[]}}`})
	if got, err := c.Search(t.Context(), "a", "b", "c"); err != nil || len(got) != 1 {
		t.Errorf("Search = %+v, %v", got, err)
	}
}

func TestSearchKeepsRawResults(t *testing.T) {
	const raw = `{"guid":"g1","title":"Salt.Lanterns.M4B","indexer":"One","format":"M4B","size":314572800,"seeders":12,` +
		`"publishDate":"2026-03-04T05:06:07.000Z","downloadUrl":"http://example.org/d?a=1&b=<2>","score":0.30000000000000004,"rank":12345678901234567890}`
	c, fake := newTestClient(t, map[string]string{
		"POST /api/audiobooks/search-torrents":        `{"success":true,"results":[` + raw + `,{"title":"Bare","format":null,"size":null,"seeders":null}]}`,
		"POST /api/requests/r%201/interactive-search": `{"results":[]}`,
	})
	got, err := c.Search(t.Context(), "Salt Lanterns", "Ada Moreau", "A1")
	if err != nil || len(got) != 2 {
		t.Fatalf("Search = %+v, %v", got, err)
	}
	want := release.Release{GUID: "g1", Title: "Salt.Lanterns.M4B", Indexer: "One", Format: "M4B", Size: 314572800, Seeders: 12,
		PublishedAt: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC), Raw: json.RawMessage(raw)}
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("release = %+v", got[0])
	}
	if got[1].Title != "Bare" || got[1].Format != "" || got[1].Seeders != 0 {
		t.Errorf("release with nulls = %+v", got[1])
	}

	for _, title := range []string{"", "The Harbour"} {
		if got, err := c.SearchRequest(t.Context(), "r 1", title); err != nil || len(got) != 0 {
			t.Errorf("SearchRequest(%q) = %+v, %v", title, got, err)
		}
	}
	if want := []string{
		`{"asin":"A1","author":"Ada Moreau","title":"Salt Lanterns"}`, `{}`, `{"customTitle":"The Harbour"}`,
	}; !slices.Equal(fake.bodies, want) {
		t.Errorf("bodies = %q", fake.bodies)
	}
}

func TestSearchErrorsAreNotEmptyResults(t *testing.T) {
	const call = "POST /api/audiobooks/search-torrents"
	for name, answer := range map[string]string{
		"no list":    `{"message":"no indexer"}`,
		"null list":  `{"results":null}`,
		"failure":    `{"success":false,"results":[]}`,
		"trackers":   `{"success":true,"results":[],"searchFailures":{"failed":2,"total":2,"errors":["timeout"]}}`,
		"odd result": `{"results":[{"title":{"en":"x"}}]}`,
		"empty":      ``,
	} {
		c, _ := newTestClient(t, map[string]string{call: answer})
		if got, err := c.Search(t.Context(), "a", "b", "c"); err == nil || got != nil {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	c, fake := newTestClient(t, map[string]string{call: `{"error":"tracker timeout"}`})
	fake.status[call] = 500
	if _, err := c.Search(t.Context(), "a", "b", "c"); err == nil || !strings.Contains(err.Error(), "tracker timeout") {
		t.Errorf("error = %v", err)
	}
	if len(fake.calls) != 1 {
		t.Errorf("the search was sent %d times", len(fake.calls))
	}
}

func TestSubmitAndReassign(t *testing.T) {
	const (
		submit   = "POST /api/audiobooks/request-with-torrent"
		reassign = "POST /api/requests/r1/select-torrent"
		raw      = `{"title":"Salt.Lanterns","downloadUrl":"http://example.org/d?a=1&b=<2>","rank":12345678901234567890}`
	)
	c, fake := newTestClient(t, map[string]string{submit: `{"success":true,"request":{"id":"r9"}}`, reassign: `{"success":true}`})
	fake.status[submit] = 201
	book := release.Book{ASIN: "A1", Title: "Salt Lanterns", Author: "Ada Moreau", Narrator: "Sam Reed", CoverURL: "http://example.org/c.jpg",
		ReleaseDate: "2025-02-03", Rating: 4.5, DurationMinutes: 612, Series: "The Harbour", SeriesPart: "1", Language: "english"}
	r := release.Release{Title: "Salt.Lanterns", Raw: json.RawMessage(raw)}
	if err := c.Submit(t.Context(), book, r); err != nil {
		t.Error(err)
	}
	if err := c.Submit(t.Context(), release.Book{ASIN: "A2", Title: "Bare"}, r); err != nil {
		t.Error(err)
	}
	if err := c.Reassign(t.Context(), "r1", r); err != nil {
		t.Error(err)
	}
	want := []string{
		`{"audiobook":{"asin":"A1","title":"Salt Lanterns","author":"Ada Moreau","narrator":"Sam Reed","coverArtUrl":"http://example.org/c.jpg",` +
			`"durationMinutes":612,"releaseDate":"2025-02-03","rating":4.5},"torrent":` + raw + `}`,
		`{"audiobook":{"asin":"A2","title":"Bare","author":""},"torrent":` + raw + `}`,
		`{"torrent":` + raw + `}`,
	}
	if !slices.Equal(fake.bodies, want) {
		t.Errorf("bodies = %q", fake.bodies)
	}
}

func TestEmptyAnswerConfirmsASend(t *testing.T) {
	const call = "POST /api/audiobooks/request-with-torrent"
	c, fake := newTestClient(t, map[string]string{call: ""})
	fake.status[call] = 201
	if err := c.Submit(t.Context(), release.Book{ASIN: "A1"}, release.Release{Raw: json.RawMessage(`{"title":"x"}`)}); err != nil {
		t.Error(err)
	}
}

func TestSubmitIsNeverRetried(t *testing.T) {
	const call = "POST /api/audiobooks/request-with-torrent"
	r := release.Release{Raw: json.RawMessage(`{"title":"x"}`)}
	for name, answer := range map[string]struct {
		status int
		body   string
	}{
		"server error": {500, `{"error":"boom"}`},
		"conflict":     {409, `{"error":"already requested"}`},
		"failure":      {200, `{"success":false,"message":"refused"}`},
		"login page":   {200, `<html></html>`},
	} {
		c, fake := newTestClient(t, map[string]string{call: answer.body})
		fake.status[call] = answer.status
		if err := c.Submit(t.Context(), release.Book{ASIN: "A1"}, r); err == nil {
			t.Errorf("%s: no error", name)
		}
		if len(fake.calls) != 1 {
			t.Errorf("%s: sent %d times", name, len(fake.calls))
		}
	}
}

func TestSubmitTellsAnOutageFromARefusal(t *testing.T) {
	const call = "POST /api/audiobooks/request-with-torrent"
	r := release.Release{Raw: json.RawMessage(`{"title":"x"}`)}
	for status, want := range map[int]bool{502: true, 503: true, 403: true, 500: false, 409: false, 400: false} {
		c, fake := newTestClient(t, map[string]string{call: `{"error":"boom"}`})
		fake.status[call] = status
		err := c.Submit(t.Context(), release.Book{ASIN: "A1"}, r)
		if got := errors.Is(err, acquire.ErrUnavailable); got != want {
			t.Errorf("HTTP %d: unavailable = %v (%v)", status, got, err)
		}
	}
}

func TestSubmitRefusesWhatItCannotSend(t *testing.T) {
	c, fake := newTestClient(t, nil)
	good := release.Release{Raw: json.RawMessage(`{"title":"x"}`)}
	for _, raw := range []string{"", "null", "[]", `{"cut":`} {
		bad := release.Release{Title: "x", Raw: json.RawMessage(raw)}
		if err := c.Submit(t.Context(), release.Book{ASIN: "A1"}, bad); err == nil {
			t.Errorf("Submit accepted the raw result %q", raw)
		}
		if err := c.Reassign(t.Context(), "r1", bad); err == nil {
			t.Errorf("Reassign accepted the raw result %q", raw)
		}
	}
	if err := c.Submit(t.Context(), release.Book{}, good); err == nil {
		t.Error("Submit accepted a book without ASIN")
	}
	if err := c.Reassign(t.Context(), "", good); err == nil {
		t.Error("Reassign accepted an empty request identifier")
	}
	if len(fake.calls) != 0 {
		t.Errorf("calls = %v", fake.calls)
	}
}
