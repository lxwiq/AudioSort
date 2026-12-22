package relay

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "s3cret-key"

// harness is a relay in front of a fake Prowlarr. It checks at the end of every
// test that the API key was not logged.
type harness struct {
	url      string // of the relay
	upstream string
	handler  *relay

	mu       sync.Mutex
	requests []*http.Request // received by the fake Prowlarr
	log      strings.Builder
}

func start(t *testing.T, prowlarr http.HandlerFunc, opts Options) *harness {
	t.Helper()
	h := &harness{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.requests = append(h.requests, r)
		h.mu.Unlock()
		prowlarr(w, r)
	}))
	t.Cleanup(upstream.Close)

	opts.Log = func(format string, args ...any) {
		h.mu.Lock()
		defer h.mu.Unlock()
		fmt.Fprintf(&h.log, format+"\n", args...)
	}
	handler, err := New(upstream.URL, opts)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		if strings.Contains(h.logged(), testKey) {
			t.Errorf("the log has the API key:\n%s", h.logged())
		}
	})
	h.url, h.upstream, h.handler = server.URL, upstream.URL, handler.(*relay)
	return h
}

func (h *harness) logged() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.log.String()
}

func (h *harness) received() []*http.Request {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.requests)
}

// queries returns the searches that reached the fake Prowlarr, in any order.
func (h *harness) queries() []string {
	var queries []string
	for _, r := range h.received() {
		queries = append(queries, r.URL.Query().Get("query"))
	}
	slices.Sort(queries)
	return queries
}

// do sends a request without following redirects nor decompressing the answer.
func (h *harness) do(t *testing.T, method, path string, header http.Header, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, h.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if header != nil {
		req.Header = header
	}
	transport := &http.Transport{DisableCompression: true}
	defer transport.CloseIdleConnections()
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(got)
}

func (h *harness) search(t *testing.T, query string, categories ...string) (*http.Response, string) {
	t.Helper()
	params := url.Values{"query": {query}, "categories": categories, "type": {"search"}, "apikey": {testKey}}
	return h.do(t, http.MethodGet, searchPath+"?"+params.Encode(), nil, "")
}

// answers replies to each query with a JSON body, and to the others with an
// empty list.
func answers(byQuery map[string]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, ok := byQuery[r.URL.Query().Get("query")]
		if !ok {
			body = "[]"
		}
		_, _ = io.WriteString(w, body)
	}
}

func titles(t *testing.T, body string) []string {
	t.Helper()
	var list []struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("answer is not a list of releases: %v\n%s", err, body)
	}
	found := []string{}
	for _, r := range list {
		found = append(found, r.Title)
	}
	return found
}

func TestNewValidatesUpstream(t *testing.T) {
	for _, bad := range []string{"", "prowlarr:9696", "ftp://prowlarr", "http://", "http://:9696",
		"http://user:hunter2@prowlarr", "http://prowlarr/?apikey=hunter2", "http://prowlarr/#x", "http://hunter2\x7f"} {
		if h, err := New(bad, Options{}); err == nil || h != nil {
			t.Errorf("New(%q) is accepted", bad)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("New(%q) quotes the URL: %v", bad, err)
		}
	}
	h, err := New(" http://prowlarr:9696/ ", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rl := h.(*relay); rl.minSeeders != 2 || rl.timeout != 55*time.Second {
		t.Errorf("defaults = %d seeders, %v", rl.minSeeders, rl.timeout)
	}
}

func TestHealth(t *testing.T) {
	h := start(t, answers(nil), Options{})
	resp, body := h.do(t, http.MethodGet, "/health", nil, "")
	if resp.StatusCode != http.StatusOK || body != "ok" {
		t.Errorf("GET /health = %d %q", resp.StatusCode, body)
	}
	if n := len(h.received()); n != 0 {
		t.Errorf("Prowlarr received %d requests", n)
	}
}

func TestSearchMergesVariants(t *testing.T) {
	const query = "La Brume (French Edition) - Tome 2 Jeanne Ardent"
	h := start(t, answers(map[string]string{
		query:                           `[{"guid":"b","title":"B"},{"guid":"a","title":"A"}]`,
		"La Brume Tome 2 Jeanne Ardent": `[{"guid":"a","title":"A again"},{"guid":"c","title":"C"}]`,
		"La Brume Jeanne Ardent":        `[{"downloadUrl":"d","title":"D"},{"downloadUrl":"d","title":"D again"},{"infoUrl":"e","title":"E"},{"title":"F"},{"title":"F"}]`,
	}), Options{})

	resp, body := h.search(t, query, "3040")
	if got, want := titles(t, body), []string{"B", "A", "C", "D", "E", "F"}; !slices.Equal(got, want) {
		t.Errorf("titles = %q, want %q", got, want)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	want := []string{query, "La Brume Jeanne Ardent", "La Brume Tome 2 Jeanne Ardent"}
	if got := h.queries(); !slices.Equal(got, want) {
		t.Errorf("queries = %q, want %q", got, want)
	}
	for _, r := range h.received() {
		q := r.URL.Query()
		if q.Get("apikey") != testKey || q.Get("type") != "search" || !slices.Equal(q["categories"], []string{"3040"}) {
			t.Errorf("parameters = %v", q)
		}
	}
	if log := h.logged(); !strings.Contains(log, "6 results (4 from the variants") {
		t.Errorf("log = %s", log)
	}
}

// A search is sent with the headers of the client, to the server of the relay.
func TestSearchHeaders(t *testing.T) {
	h := start(t, answers(nil), Options{})
	h.do(t, http.MethodGet, searchPath+"/?query=Brume", http.Header{
		"X-Api-Key": {testKey}, "User-Agent": {"Client/1"}, "Accept-Encoding": {"br"},
		"Connection": {"keep-alive, X-Hop"}, "X-Hop": {"1"}, "Keep-Alive": {"timeout=5"},
	}, "")
	got := h.received()
	if len(got) != 1 {
		t.Fatalf("Prowlarr received %d requests", len(got))
	}
	want := http.Header{
		"X-Api-Key": {testKey}, "User-Agent": {"Client/1"}, "Accept-Encoding": {"gzip"},
		"Connection": {"close"}, // of the relay itself
	}
	if !reflect.DeepEqual(got[0].Header, want) {
		t.Errorf("headers = %v, want %v", got[0].Header, want)
	}
	if "http://"+got[0].Host != h.upstream || got[0].URL.Path != searchPath {
		t.Errorf("sent to %s%s", got[0].Host, got[0].URL.Path)
	}

	h.raw(t, http.MethodGet, searchPath+"?query=Brume", http.Header{}, "")
	if agent, ok := h.received()[1].Header["User-Agent"]; ok {
		t.Errorf("User-Agent = %q, the client sent none", agent)
	}
}

func TestSearchFilters(t *testing.T) {
	const results = `[
		{"guid":"1","title":"Dead","protocol":"torrent","seeders":1},
		{"guid":"2","title":"Dead without a protocol","seeders":0},
		{"guid":"3","title":"Alive","protocol":"torrent","seeders":2},
		{"guid":"4","title":"Unknown seeders","protocol":"torrent","seeders":null},
		{"guid":"5","title":"Usenet","protocol":"usenet","seeders":0},
		{"guid":"6","title":"Brume Integrale","protocol":"torrent","seeders":50}
	]`
	tests := []struct {
		name  string
		query string
		opts  Options
		want  []string
	}{
		{"default", "Brume", Options{}, []string{"Alive", "Unknown seeders", "Usenet"}},
		{"stricter", "Brume", Options{MinSeeders: 3}, []string{"Unknown seeders", "Usenet"}},
		{"no minimum", "Brume", Options{MinSeeders: -1},
			[]string{"Dead", "Dead without a protocol", "Alive", "Unknown seeders", "Usenet"}},
		{"pack wanted", "Brume intégrale", Options{}, []string{"Alive", "Unknown seeders", "Usenet", "Brume Integrale"}},
		{"volume wanted", "Phare Tome 2", Options{}, []string{"Phare T02 La Serie Complete"}},
		{"maybe an audio drama", "Phare", Options{}, []string{"Phare La Serie Complete", "Phare T02 La Serie Complete"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			list := results
			if strings.HasPrefix(tt.query, "Phare") {
				list = `[{"guid":"1","title":"Phare La Serie Complete"},{"guid":"2","title":"Phare T02 La Serie Complete"}]`
			}
			h := start(t, answers(map[string]string{tt.query: list}), tt.opts)
			_, body := h.search(t, tt.query, "3040")
			if got := titles(t, body); !slices.Equal(got, tt.want) {
				t.Errorf("titles = %q, want %q", got, tt.want)
			}
		})
	}
}

// Audiobooks filed under books are shown as audiobooks. The rest of every result
// is byte for byte what Prowlarr sent, unknown fields and odd numbers included.
func TestSearchWidensCategory(t *testing.T) {
	const (
		audio      = `{"guid":"1", "title":"Brume <1> é \u00e9 & co","size":1.50e9,"age":1.0,"categories":[{"id":3030,"name":"Audio"}]}`
		custom     = `{"guid":"2","title":"Phare","size":1,"categories":[{"id":7000},{"id":103030}]}`
		paper      = `{"guid":"3","title":"Brume EPUB","size":900000000,"categories":[{"id":7000}]}`
		small      = `{"guid":"4","title":"Brume MP3","size":1000,"categories":[{"id":7000}]}`
		misfiled   = `{"guid":"5", "nested":{"categories":[1]},"big":12345678901234567890, "categories" : [ {"id":7000,"name":"Livres"} ] ,"title":"Brume MP3","size":2E8}`
		noneListed = `{"guid":"6","title":"Brume M4B","size":200000000,"categories":[ ]}`
		null       = `{"guid":"7","title":"Brume M4B","categories":null,"size":200000000}`
		missing    = `{"guid":"8","title":"Brume M4B","size":200000000}`
	)
	list := "[" + strings.Join([]string{audio, custom, paper, small, misfiled, noneListed, null, missing}, " , ") + "]"
	h := start(t, answers(map[string]string{"Brume": list}), Options{})

	_, body := h.search(t, "Brume", "3030")
	want := "[" + strings.Join([]string{
		audio, custom,
		`{"guid":"5", "nested":{"categories":[1]},"big":12345678901234567890, "categories" : [{"id":3030,"name":"Audio/Audiobook"},{"id":7000,"name":"Livres"} ] ,"title":"Brume MP3","size":2E8}`,
		`{"guid":"6","title":"Brume M4B","size":200000000,"categories":[{"id":3030,"name":"Audio/Audiobook"}]}`,
		`{"guid":"7","title":"Brume M4B","categories":[{"id":3030,"name":"Audio/Audiobook"}],"size":200000000}`,
		`{"categories":[{"id":3030,"name":"Audio/Audiobook"}],"guid":"8","title":"Brume M4B","size":200000000}`,
	}, ",") + "]"
	if body != want {
		t.Errorf("answer:\n%s\nwant:\n%s", body, want)
	}
	if !json.Valid([]byte(body)) {
		t.Error("the answer is not valid JSON")
	}
	if got := h.received()[0].URL.Query()["categories"]; !slices.Equal(got, []string{"3030", "7000"}) {
		t.Errorf("categories = %q", got)
	}
}

// A client that asks for books, or for no audiobook, gets what it asked for.
func TestSearchKeepsOtherCategories(t *testing.T) {
	const list = `[{"guid":"1","title":"Brume EPUB","size":1,"categories":[{"id":7000}]}]`
	for _, categories := range [][]string{{"3030", "7000"}, {"7000"}, {"3040"}, nil} {
		h := start(t, answers(map[string]string{"Brume": list}), Options{})
		if _, body := h.search(t, "Brume", categories...); body != list {
			t.Errorf("%q: answer = %s", categories, body)
		}
		if got := h.received()[0].URL.Query()["categories"]; !slices.Equal(got, categories) {
			t.Errorf("%q: sent categories %q", categories, got)
		}
	}
}

func TestSearchFailures(t *testing.T) {
	const query, variant = "Brume T1", "Brume"
	fail := func(w http.ResponseWriter, status int) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("Retry-After", "30")
		w.Header().Set("Keep-Alive", "timeout=5")
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"status":%d}`, status)
	}
	tests := []struct {
		name              string
		original, variant int // status of each search
		list              string
		status            int
		body              string
	}{
		{"variant fails", 200, 429, `[{"title":"A"}]`, 200, `[{"title":"A"}]`},
		{"original fails", 503, 200, `[{"title":"A"}]`, 200, `[{"title":"A"}]`},
		{"both fail", 503, 429, "", 503, `{"status":503}`},
		{"unauthorized", 401, 401, "", 401, `{"status":401}`},
		// The empty list may only mean that the other search failed.
		{"one fails, nothing found", 200, 429, `[]`, 429, `{"status":429}`},
		{"nothing found", 200, 200, `[]`, 200, `[]`},
		{"empty answers", 200, 200, ``, 200, `[]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := start(t, func(w http.ResponseWriter, r *http.Request) {
				status := tt.original
				if r.URL.Query().Get("query") == variant {
					status = tt.variant
				} else {
					time.Sleep(20 * time.Millisecond) // the first failure is not the fastest
				}
				if status != http.StatusOK {
					fail(w, status)
					return
				}
				_, _ = io.WriteString(w, tt.list)
			}, Options{})
			resp, body := h.search(t, query)
			if resp.StatusCode != tt.status || body != tt.body {
				t.Errorf("answer = %d %s, want %d %s", resp.StatusCode, body, tt.status, tt.body)
			}
			if tt.status != http.StatusOK && (resp.Header.Get("Retry-After") != "30" ||
				resp.Header.Get("Content-Type") != "application/problem+json" || resp.Header.Get("Keep-Alive") != "") {
				t.Errorf("headers = %v", resp.Header)
			}
			if n := len(h.received()); n != 2 {
				t.Errorf("Prowlarr received %d requests, want 2", n)
			}
		})
	}
}

// What the relay cannot merge is asked again and passed on as it is.
func TestSearchFallsBack(t *testing.T) {
	tests := []struct {
		name, query, body string
		maxBytes          int64
	}{
		{"not JSON", "query=Brume", "<html>busy</html>", 0},
		{"not a list", "query=Brume", `{"records":[]}`, 0},
		{"not releases", "query=Brume", `[1,2]`, 0},
		{"odd size", "query=Brume", `[{"title":"A","size":"1 GB"}]`, 0},
		{"null", "query=Brume", `null`, 0},
		{"wrong after a good release", "query=Brume", `[{"title":"A"}, oops]`, 0},
		{"something after the list", "query=Brume", `[{"title":"A"}] []`, 0},
		{"too many releases", "query=Brume", "[" + strings.Repeat("{},", maxReleases) + "{}]", 0},
		{"release too large", "query=Brume", `[{"title":"` + strings.Repeat("A", maxReleaseBytes) + `"}]`, 0},
		{"too large", "query=Brume", `[{"title":"A"},{"title":"B"}]`, 10},
		{"malformed query", "query=Brume;x=%zz", `[{"title":"A"}]`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := start(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tt.body) }, Options{})
			if tt.maxBytes > 0 {
				h.handler.maxBytes = tt.maxBytes
			}
			rawQuery := tt.query + "&apikey=" + testKey
			resp, body := h.do(t, http.MethodGet, searchPath+"?"+rawQuery, nil, "")
			if resp.StatusCode != http.StatusOK || body != tt.body {
				t.Errorf("answer = %d %.200s", resp.StatusCode, body)
			}
			got := h.received()
			if last := got[len(got)-1]; last.URL.RawQuery != rawQuery {
				t.Errorf("last query = %q, want %q", last.URL.RawQuery, rawQuery)
			}
			if !strings.Contains(h.logged(), "passed on as it is") {
				t.Errorf("log = %s", h.logged())
			}
		})
	}
}

// An answer cut in the middle is a failed search: asking again would not help the
// trackers.
func TestSearchCut(t *testing.T) {
	h := start(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, `[{"title":"A"},`)
	}, Options{})
	if resp, body := h.search(t, "Brume"); resp.StatusCode != http.StatusGatewayTimeout {
		t.Errorf("answer = %d %s", resp.StatusCode, body)
	}
	if n := len(h.received()); n != 1 {
		t.Errorf("Prowlarr received %d requests, want 1", n)
	}
}

// endless repeats a text for ever.
type endless struct {
	text string
	at   int
}

func (e *endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = e.text[(e.at+i)%len(e.text)]
	}
	e.at += len(p)
	return len(p), nil
}

// A server that never stops cannot fill the memory.
func TestReadReleasesIsBounded(t *testing.T) {
	for _, tt := range []struct{ name, start, repeated string }{
		{"tiny releases", "[", "{},"},
		{"one long title", `[{"title":"`, "A"},
		{"many categories", `[{"categories":[`, "{},"},
		{"spaces", "[", " "},
		{"large releases", "[", `{"title":"` + strings.Repeat("A", 1<<19) + `"},`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			body := io.MultiReader(strings.NewReader(tt.start), &endless{text: tt.repeated})
			list, err := readReleases(http.MaxBytesReader(nil, io.NopCloser(body), maxSearchBytes))
			runtime.ReadMemStats(&after)
			if err == nil {
				t.Fatalf("%d releases read", len(list))
			}
			// Everything allocated on the way, garbage included.
			if total := int64(after.TotalAlloc - before.TotalAlloc); total > 8*maxSearchBytes {
				t.Errorf("%d MB allocated", total>>20)
			}
		})
	}
}

func TestSearchTimeout(t *testing.T) {
	h := start(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, Options{Timeout: 50 * time.Millisecond})
	resp, body := h.search(t, "Brume")
	if resp.StatusCode != http.StatusGatewayTimeout || strings.Contains(body, testKey) {
		t.Errorf("search = %d %s", resp.StatusCode, body)
	}
	resp, body = h.do(t, http.MethodGet, "/api/v1/indexer?apikey="+testKey, nil, "")
	if resp.StatusCode != http.StatusBadGateway || strings.Contains(body, testKey) {
		t.Errorf("other request = %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(h.logged(), `GET "/api/v1/indexer" failed`) {
		t.Errorf("log = %s", h.logged())
	}
}

func TestUnreachable(t *testing.T) {
	h := start(t, answers(nil), Options{})
	closed := httptest.NewServer(nil)
	closed.Close()
	h.handler.upstream, _ = url.Parse(closed.URL)

	if resp, body := h.search(t, "Brume"); resp.StatusCode != http.StatusGatewayTimeout || strings.Contains(body, testKey) {
		t.Errorf("search = %d %s", resp.StatusCode, body)
	}
	resp, body := h.do(t, http.MethodPost, "/api/v1/indexer/test", http.Header{"X-Api-Key": {testKey}}, "{}")
	if resp.StatusCode != http.StatusBadGateway || strings.Contains(body, testKey) {
		t.Errorf("other request = %d %s", resp.StatusCode, body)
	}
}

// rawServer answers the head of each request with whatever reply returns, HTTP or
// not.
func rawServer(t *testing.T, reply func(head []string) string) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var head []string
				for lines := bufio.NewScanner(conn); lines.Scan() && lines.Text() != ""; {
					head = append(head, lines.Text())
				}
				_, _ = io.WriteString(conn, reply(head))
			}()
		}
	}()
	return "http://" + ln.Addr().String()
}

// Go quotes in its errors the answers that it cannot read, and a service that is
// not Prowlarr may send the request back.
func TestKeyIsHidden(t *testing.T) {
	const key = `s3cret/key+"é`
	echoLine := func(head []string) string { return head[0] + "\r\n\r\n" }
	echoKeyHeader := func(head []string) string {
		for _, line := range head {
			if name, _, _ := strings.Cut(line, ":"); name == "X-Api-Key" || name == "Authorization" {
				return line[strings.LastIndex(line, " ")+1:] + "\r\n\r\n"
			}
		}
		return "no key\r\n\r\n"
	}
	inTrailer := func(head []string) string {
		return "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n1\r\n[\r\n0\r\n" + head[0] + "\r\n\r\n"
	}
	afterAnswer := func(head []string) string {
		return "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\n[]" + head[0] + "\r\n"
	}
	inQuery := "&apikey=" + url.QueryEscape(key)
	tests := []struct {
		name, query string
		header      http.Header
		reply       func([]string) string
	}{
		{"query", inQuery, nil, echoLine},
		{"query in another case", "&ApiKey=" + url.QueryEscape(key), nil, echoLine},
		{"query escaped another way", "&api%6Bey=%73" + strings.ToLower(url.QueryEscape(key[1:])), nil, echoLine},
		{"malformed query", inQuery + "&x=%zz", nil, echoLine},
		{"query after a semicolon", ";apikey=" + url.QueryEscape(key), nil, echoLine},
		{"header", "", http.Header{"X-Api-Key": {key}}, echoKeyHeader},
		{"bearer", "", http.Header{"Authorization": {"Bearer " + key}}, echoKeyHeader},
		{"trailer", inQuery, nil, inTrailer},
		{"after the answer", inQuery, nil, afterAnswer},
	}
	var standard syncWriter // where net/http writes by itself
	log.SetOutput(&standard)
	defer log.SetOutput(os.Stderr)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logged syncWriter
			handler, err := New(rawServer(t, tt.reply), Options{Log: func(format string, args ...any) {
				fmt.Fprintf(&logged, format+"\n", args...)
			}})
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(handler)
			defer server.Close()
			h := &harness{url: server.URL}
			for _, path := range []string{searchPath + "?query=Brume", "/api/v1/indexer?x=1"} {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.url+path+tt.query, nil)
				if err != nil {
					t.Fatal(err)
				}
				maps.Copy(req.Header, tt.header)
				resp, err := http.DefaultTransport.RoundTrip(req)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body) // cut when the trailer is wrong
				resp.Body.Close()
				if strings.Contains(string(body), "3cret") {
					t.Errorf("%s: the client received %s", path, body)
				}
			}
			if strings.Contains(logged.String(), "3cret") {
				t.Errorf("logged: %s", logged.String())
			}
			if tt.name != "after the answer" && !strings.Contains(logged.String(), hidden) {
				t.Errorf("nothing was hidden, the test proves nothing: %s", logged.String())
			}
		})
	}
	if strings.Contains(standard.String(), "3cret") {
		t.Errorf("standard log: %s", standard.String())
	}
}

type syncWriter struct {
	mu sync.Mutex
	b  strings.Builder
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *syncWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

func TestKeyIsHiddenInErrorPages(t *testing.T) {
	h := start(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Cannot GET "+r.URL.String(), http.StatusNotFound)
	}, Options{})
	resp, body := h.do(t, http.MethodGet, searchPath+"?query=Brume&apikey="+testKey, nil, "")
	if want := "Cannot GET " + searchPath + "?apikey=" + hidden + "&query=Brume\n"; resp.StatusCode != http.StatusNotFound || body != want {
		t.Errorf("answer = %d %q, want %q", resp.StatusCode, body, want)
	}
}

func TestHideKey(t *testing.T) {
	const key = `a/b c"é&<`
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.Header.Set("X-Api-Key", key)
	quoted, err := json.Marshal(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range []string{
		key,
		url.QueryEscape(key),
		strings.ToLower(url.QueryEscape(key)),
		url.QueryEscape(url.QueryEscape(key)),
		url.PathEscape(key),
		strings.Trim(string(quoted), `"`),
		strings.Trim(strconv.Quote(key), `"`),
		strings.Trim(strconv.QuoteToASCII(key), `"`),
		html.EscapeString(key),
		strings.ReplaceAll(key, "/", `\/`),
	} {
		if got := hideKey("x="+form+"&y", r); got != "x="+hidden+"&y" {
			t.Errorf("hideKey(%q) = %q", form, got)
		}
	}

	if got := hideKey("nothing to hide", httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/?apikey=", nil)); got != "nothing to hide" {
		t.Errorf("without a key: %q", got)
	}
	// Too long to look for: nothing of the text is kept.
	r.Header.Set("X-Api-Key", strings.Repeat("k", maxKeyRunes+1))
	if got := hideKey("text", r); got != hidden {
		t.Errorf("with a huge key: %q", got)
	}
}

// gzipped compresses the answers of h whether or not the client asked for it.
func gzipped(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		defer zw.Close()
		h(gzipWriter{w, zw}, r)
	}
}

type gzipWriter struct {
	http.ResponseWriter
	zw *gzip.Writer
}

func (w gzipWriter) Write(p []byte) (int, error) { return w.zw.Write(p) }

func TestCompressedAnswers(t *testing.T) {
	const list = `[{"title":"Brume"}]`
	h := start(t, gzipped(answers(map[string]string{"Brume": list})), Options{})

	// A search is decompressed: the client may not have asked for gzip.
	resp, body := h.search(t, "Brume")
	if body != list || resp.Header.Get("Content-Encoding") != "" {
		t.Errorf("search = %q, encoded as %q", body, resp.Header.Get("Content-Encoding"))
	}

	// The limit is on the decompressed size.
	h2 := start(t, gzipped(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "["+strings.Repeat(" ", 1<<20)+"]")
	}), Options{})
	h2.handler.maxBytes = 1 << 19
	h2.search(t, "Brume")
	if !strings.Contains(h2.logged(), "too large") {
		t.Errorf("log = %s", h2.logged())
	}

	// Anything else is between the client and Prowlarr.
	resp, body = h.do(t, http.MethodGet, "/api/v1/indexer", http.Header{"Accept-Encoding": {"gzip, br"}}, "")
	zr, err := gzip.NewReader(strings.NewReader(body))
	if err != nil || resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("answer is not compressed: %v, %v", err, resp.Header)
	}
	if plain, _ := io.ReadAll(zr); string(plain) != "[]" {
		t.Errorf("answer = %q", plain)
	}
	got := h.received()
	if accept := got[len(got)-1].Header.Get("Accept-Encoding"); accept != "gzip, br" {
		t.Errorf("Accept-Encoding = %q", accept)
	}
}

func TestPassThrough(t *testing.T) {
	h := start(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		header := w.Header()
		header["Content-Type"] = nil // as a server that does not tell it
		header["Set-Cookie"] = []string{"a=1", "b=2"}
		header.Set("X-Body", string(body))
		header.Set("Keep-Alive", "timeout=5")
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "d8:announce\x00\xff")
	}, Options{})

	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, "/1/download?apikey=" + testKey + "&link=a%2Bb+c%20d;e&file=%zz&a&a=", ""},
		{http.MethodGet, "//api/../a%2Fb/%c3%A9%20?", ""},
		{http.MethodPost, "/api/v1/indexer/test?forceTest=true", `{"name":"x"}`},
		{http.MethodPut, "/api/v1/indexer/1", "{}"},
		{http.MethodPatch, "/api/v1/indexer/1", "{}"},
		{http.MethodDelete, "/api/v1/indexer/1", ""},
		{http.MethodOptions, "/api/v1/indexer", ""},
		{http.MethodPost, "/health", ""},
		{http.MethodPost, searchPath, `{"guid":"x"}`},
		{http.MethodGet, searchPath + "/bulk", ""},
		{http.MethodHead, searchPath + "?query=Brume%20T1", ""},
	} {
		sent := http.Header{
			"X-Api-Key": {testKey}, "Accept": {"a", "b"}, "User-Agent": nil,
			"Forwarded": {"for=192.0.2.1"}, "X-Forwarded-For": {"192.0.2.1"}, "X-Forwarded-Proto": {"https"}, "X-Forwarded-Host": {"app.example"},
			"Connection": {"X-Hop"}, "X-Hop": {"1"}, "Proxy-Authorization": {"Basic x"},
		}
		resp, body := h.raw(t, tt.method, tt.path, sent, tt.body)

		all := h.received()
		got := all[len(all)-1]
		if got.Method != tt.method || got.RequestURI != tt.path {
			t.Errorf("%s %s arrived as %s %s", tt.method, tt.path, got.Method, got.RequestURI)
		}
		if "http://"+got.Host != h.upstream {
			t.Errorf("%s %s: Host = %q", tt.method, tt.path, got.Host)
		}
		got.Header.Del("Content-Length") // added with the body
		want := http.Header{
			"X-Api-Key": {testKey}, "Accept": {"a", "b"}, "Connection": {"close"},
			"Forwarded": {"for=192.0.2.1"}, "X-Forwarded-For": {"192.0.2.1"}, "X-Forwarded-Proto": {"https"}, "X-Forwarded-Host": {"app.example"},
		}
		if !reflect.DeepEqual(got.Header, want) {
			t.Errorf("%s %s: headers = %v, want %v", tt.method, tt.path, got.Header, want)
		}

		if resp.StatusCode != http.StatusTeapot || resp.Header.Get("X-Body") != tt.body ||
			!slices.Equal(resp.Header["Set-Cookie"], []string{"a=1", "b=2"}) {
			t.Errorf("%s %s: answer = %d %v", tt.method, tt.path, resp.StatusCode, resp.Header)
		}
		if resp.Header.Get("Keep-Alive") != "" || resp.Header.Get("Content-Type") != "" {
			t.Errorf("%s %s: answer headers = %v", tt.method, tt.path, resp.Header)
		}
		if tt.method != http.MethodHead && body != "d8:announce\x00\xff" {
			t.Errorf("%s %s: body = %q", tt.method, tt.path, body)
		}
	}
}

// raw writes a request as it is given, which http.Client does not allow.
func (h *harness) raw(t *testing.T, method, target string, header http.Header, body string) (*http.Response, string) {
	t.Helper()
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(t.Context(), "tcp", strings.TrimPrefix(h.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	var b strings.Builder
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\n", method, target)
	if header.Get("Host") == "" {
		b.WriteString("Host: relay.example\r\n")
	}
	if body != "" {
		fmt.Fprintf(&b, "Content-Length: %d\r\n", len(body))
	}
	_ = header.Write(&b)
	b.WriteString("\r\n" + body)
	if _, err := io.WriteString(conn, b.String()); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: method})
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	return resp, string(got)
}

// Whatever a request says, only the configured server is contacted.
func TestOnlyTalksToUpstream(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("the other server received %s %s", r.Method, r.RequestURI)
	}))
	defer other.Close()
	host := strings.TrimPrefix(other.URL, "http://")
	t.Setenv("HTTP_PROXY", other.URL)
	t.Setenv("http_proxy", other.URL)

	h := start(t, func(w http.ResponseWriter, r *http.Request) {
		if "http://"+r.Host != "http://"+r.Context().Value(http.LocalAddrContextKey).(net.Addr).String() {
			t.Errorf("Host = %q", r.Host)
		}
		w.Header().Set("Location", other.URL+"/login?apikey="+testKey)
		w.WriteHeader(http.StatusFound)
	}, Options{})
	header := http.Header{"Host": {host}, "X-Forwarded-Host": {host}}
	for _, target := range []string{
		other.URL + "/api/v1/indexer",
		other.URL + searchPath + "?query=Brume",
		"http:" + host + "/x",
		"//" + host + "/x",
		"/@" + host,
		"/api/v1/indexer",
		searchPath + "?query=Brume",
	} {
		before := len(h.received())
		resp, _ := h.raw(t, http.MethodGet, target, header, "")
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != other.URL+"/login?apikey="+testKey {
			t.Errorf("%s: answer = %d %v", target, resp.StatusCode, resp.Header)
		}
		if n := len(h.received()) - before; n != 1 {
			t.Errorf("%s: Prowlarr received %d requests", target, n)
		}
	}

	// A tunnel is refused.
	if resp, _ := h.raw(t, http.MethodConnect, host, header, ""); resp.StatusCode != http.StatusBadGateway {
		t.Errorf("CONNECT = %d", resp.StatusCode)
	}
}

func TestUpstreamPath(t *testing.T) {
	h := start(t, answers(nil), Options{})
	handler, err := New(h.upstream+"/prowlarr/", Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{searchPath, "/api/v1/indexer"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	}
	got := h.received()
	if len(got) != 2 || got[0].URL.Path != "/prowlarr"+searchPath || got[1].URL.Path != "/prowlarr/api/v1/indexer" {
		t.Errorf("Prowlarr received %v", got)
	}
}

// The start of an answer reaches the client while Prowlarr still sends the rest.
func TestPassThroughStreams(t *testing.T) {
	release := make(chan struct{})
	h := start(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, " last")
	}, Options{})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.url+"/1/download", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	first := make([]byte, 5)
	if _, err := io.ReadFull(resp.Body, first); err != nil || string(first) != "first" {
		t.Errorf("start of the answer = %q, %v", first, err)
	}
	close(release)
	if rest, err := io.ReadAll(resp.Body); err != nil || string(rest) != " last" {
		t.Errorf("rest of the answer = %q, %v", rest, err)
	}
}

func TestClientCancellation(t *testing.T) {
	for _, path := range []string{searchPath + "?query=Brume+T1", "/1/download"} {
		arrived, cancelled := make(chan struct{}, 2), make(chan struct{}, 2)
		h := start(t, func(_ http.ResponseWriter, r *http.Request) {
			arrived <- struct{}{}
			<-r.Context().Done()
			cancelled <- struct{}{}
		}, Options{})
		ctx, cancel := context.WithCancel(t.Context())
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.url+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-arrived
			cancel()
		}()
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
			t.Errorf("%s: answer = %d", path, resp.StatusCode)
		}
		select {
		case <-cancelled:
		case <-time.After(5 * time.Second):
			t.Errorf("%s: Prowlarr still works for a client that left", path)
		}
	}
}
