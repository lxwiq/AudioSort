package httpjson

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"audiosort/internal/acquire"
)

// serve starts a server and returns a client for it and its request counter.
func serve(t *testing.T, h http.HandlerFunc) (*Client, *atomic.Int32) {
	t.Helper()
	hits := new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := New("demo", srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, hits
}

func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

type listAnswer struct {
	Items *[]string `json:"items"`
}

func (a *listAnswer) Check() error {
	if a.Items == nil {
		return errors.New("no items")
	}
	return nil
}

func TestNewValidatesURL(t *testing.T) {
	tests := []struct {
		url  string
		base string // empty when refused
	}{
		{"http://example.org", "http://example.org"},
		{" https://example.org:8080/ ", "https://example.org:8080"},
		{"https://example.org/audiobookshelf", "https://example.org/audiobookshelf"},
		{"https://example.org/audiobookshelf//", "https://example.org/audiobookshelf"},
		{"", ""},
		{"example.org", ""},
		{"localhost:8080", ""},
		{"ftp://example.org", ""},
		{"http://", ""},
		{"http://:8080", ""},
		{"http://user:hunter2@example.org", ""},
		{"http://user:hunter2@example.org:port", ""},
		{"http://example.org/?token=hunter2", ""},
		{"http://example.org/#hunter2", ""},
	}
	for _, tt := range tests {
		c, err := New("demo", tt.url, nil)
		if tt.base == "" {
			if err == nil {
				t.Errorf("New(%q) accepted an invalid URL", tt.url)
			} else if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("New(%q) leaks the URL: %v", tt.url, err)
			}
			continue
		}
		if err != nil || c.base != tt.base {
			t.Errorf("New(%q) = %+v, %v, want base %q", tt.url, c, err, tt.base)
		}
	}
}

func TestNewClientDefaults(t *testing.T) {
	c, err := New("demo", "http://example.org", nil)
	if err != nil || c.http.Timeout != 4*time.Minute {
		t.Errorf("default timeout = %v, %v", c.http.Timeout, err)
	}
	custom := &http.Client{Timeout: time.Second}
	c, err = New("demo", "http://example.org", custom)
	if err != nil || c.http.Timeout != time.Second {
		t.Errorf("custom timeout = %v, %v", c.http.Timeout, err)
	}
	if custom.CheckRedirect != nil {
		t.Error("New changed the caller's client")
	}
}

func TestDoSendsRequest(t *testing.T) {
	c, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.RequestURI != "/sub/api/a%2Fb?q=x+%26+y" {
			t.Errorf("request = %s %s", r.Method, r.RequestURI)
		}
		if got := strings.TrimSpace(string(body)); got != `{"url":"http://example.org/?a=1&b=<2>"}` {
			t.Errorf("body = %s", got)
		}
		if r.Header.Get("X-Key") != "k" || r.Header.Get("Content-Type") != "application/json" ||
			!strings.HasPrefix(r.Header.Get("User-Agent"), "AudioSort/") {
			t.Errorf("headers = %v", r.Header)
		}
		_, _ = io.WriteString(w, `{"items":["one"]}`)
	})
	c.base += "/sub"
	var got listAnswer
	err := c.Do(t.Context(), Request{
		Method: http.MethodPost,
		Path:   "/api/" + url.PathEscape("a/b"),
		Query:  url.Values{"q": {"x & y"}},
		Header: map[string]string{"X-Key": "k"},
		Body:   map[string]string{"url": "http://example.org/?a=1&b=<2>"},
	}, &got)
	if err != nil || got.Items == nil || len(*got.Items) != 1 {
		t.Errorf("Do = %+v, %v", got, err)
	}
}

func TestDoStatusErrors(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		want     string
		notFound bool
	}{
		{"not found", 404, "Not Found", "demo: GET /api/x: HTTP 404 Not Found: Not Found", true},
		{"wrong address", 404, "<html>No such page</html>", "demo: GET /api/x: HTTP 404 Not Found: <html>No such page</html>", false},
		{"server error", 500, "{\n  \"error\": \"boom\"\n}", `demo: GET /api/x: HTTP 500 Internal Server Error: { "error": "boom" }`, false},
		{"empty body", 503, "", "demo: GET /api/x: HTTP 503 Service Unavailable", false},
		{"unknown status", 599, "", "demo: GET /api/x: HTTP 599", false},
		{"terminal escapes", 400, "a\x1b[31mb\x00\xff", "demo: GET /api/x: HTTP 400 Bad Request: a[31mb", false},
		{"long body", 400, strings.Repeat("é", 500), "demo: GET /api/x: HTTP 400 Bad Request: " + strings.Repeat("é", 200) + "...", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, hits := serve(t, reply(tt.status, tt.body))
			err := c.Do(t.Context(), Request{Method: http.MethodGet, Path: "/api/x", Query: url.Values{"q": {"private"}}}, &listAnswer{})
			if err == nil || err.Error() != tt.want {
				t.Errorf("error = %v, want %s", err, tt.want)
			}
			if errors.Is(err, acquire.ErrNotFound) != tt.notFound {
				t.Errorf("errors.Is(ErrNotFound) = %v", !tt.notFound)
			}
			if e, ok := errors.AsType[*Error](err); !ok || e.Status != tt.status {
				t.Errorf("status = %+v", e)
			}
			if hits.Load() != 1 {
				t.Errorf("%d requests sent, want 1", hits.Load())
			}
		})
	}
}

func TestDoUnexpectedAnswers(t *testing.T) {
	for name, body := range map[string]string{
		"html":         "<html>Please log in</html>",
		"empty":        "",
		"null":         " null ",
		"cut":          `{"items":["on`,
		"other shape":  `{"message":"maintenance"}`,
		"null list":    `{"items":null}`,
		"other type":   `{"items":"none"}`,
		"other object": `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := serve(t, reply(200, body))
			err := c.Do(t.Context(), Request{Method: http.MethodGet, Path: "/api/x"}, &listAnswer{})
			if err == nil || !strings.HasPrefix(err.Error(), "demo: GET /api/x: HTTP 200 OK: unexpected answer (") {
				t.Errorf("error = %v", err)
			}
		})
	}

	c, _ := serve(t, reply(200, `{"items":[]}`))
	if err := c.Do(t.Context(), Request{Method: http.MethodGet, Path: "/api/x"}, &listAnswer{}); err != nil {
		t.Errorf("an empty list is a valid answer: %v", err)
	}
}

func TestDoStatusOnly(t *testing.T) {
	for answer, ok := range map[string]bool{"": true, " \n": true, `{"items":[]}`: true, `{}`: false, "<html></html>": false, "null": false} {
		c, _ := serve(t, reply(200, answer))
		err := c.Do(t.Context(), Request{Method: http.MethodPost, Path: "/api/x", StatusOnly: true}, &listAnswer{})
		if (err == nil) != ok {
			t.Errorf("answer %q: %v", answer, err)
		}
	}
	c, _ := serve(t, reply(500, ""))
	if err := c.Do(t.Context(), Request{Method: http.MethodPost, Path: "/api/x", StatusOnly: true}, &listAnswer{}); err == nil {
		t.Error("an empty 500 was accepted")
	}
}

func TestDoWithoutDestination(t *testing.T) {
	for answer, ok := range map[string]bool{"": true, "OK": true, `{"result":"UPDATED"}`: true, "null": true, "<html>Log in</html>": false} {
		c, _ := serve(t, reply(200, answer))
		err := c.Do(t.Context(), Request{Method: http.MethodDelete, Path: "/api/x"}, nil)
		if (err == nil) != ok {
			t.Errorf("answer %q: %v", answer, err)
		}
	}
	c, _ := serve(t, reply(403, "Forbidden"))
	if err := c.Do(t.Context(), Request{Method: http.MethodDelete, Path: "/api/x"}, nil); err == nil {
		t.Error("a 403 was accepted")
	}
}

func TestDoMinTimeout(t *testing.T) {
	c, _ := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, "OK")
	})
	c.http.Timeout = 20 * time.Millisecond
	r := Request{Method: http.MethodPost, Path: "/api/x"}
	if err := c.Do(t.Context(), r, nil); err == nil {
		t.Error("the usual timeout does not apply")
	}
	r.MinTimeout = time.Minute
	if err := c.Do(t.Context(), r, nil); err != nil {
		t.Errorf("a long call was cut: %v", err)
	}
	if c.http.Timeout != 20*time.Millisecond {
		t.Error("the timeout changed for the other calls")
	}

	for _, tt := range []struct{ timeout, min, want time.Duration }{
		{0, time.Minute, 0}, // no timeout stays so
		{time.Hour, time.Minute, time.Hour},
		{time.Second, time.Minute, time.Minute},
		{time.Second, 0, time.Second},
	} {
		c.http.Timeout = tt.timeout
		if got := c.clientFor(Request{MinTimeout: tt.min}).Timeout; got != tt.want {
			t.Errorf("timeout %v with a minimum of %v = %v, want %v", tt.timeout, tt.min, got, tt.want)
		}
	}
}

func TestDoAnswerSizeLimit(t *testing.T) {
	c, _ := serve(t, reply(200, `{"items":["`+strings.Repeat("x", 100)+`"]}`))
	c.maxBytes = 50
	err := c.Do(t.Context(), Request{Method: http.MethodGet, Path: "/api/x"}, &listAnswer{})
	if err == nil || !strings.Contains(err.Error(), "larger than 50 bytes") {
		t.Errorf("error = %v", err)
	}
}

func TestDoRedactsSecrets(t *testing.T) {
	const password = `p"a<s&s wörd/1`
	echoes := []string{
		password,
		`{"password":"p\"a<s&s wörd/1"}`,
		`{"password":"p\"a\u003cs\u0026s wörd/1"}`,
		`<b>p&#34;a&lt;s&amp;s wörd/1</b>`,
		`?p=p%22a%3Cs%26s+w%C3%B6rd%2F1`,
		`/p%22a%3Cs&s%20w%C3%B6rd%2F1/`,
		"bob" + password, // the user name is the start of a longer secret
	}
	for _, echo := range echoes {
		for _, status := range []int{200, 401} {
			c, _ := serve(t, reply(status, echo))
			err := c.Do(t.Context(), Request{
				Method: http.MethodPost, Path: "/login", Secrets: []string{"", "bob", password, "bob" + password},
			}, &listAnswer{})
			if err == nil {
				t.Fatal("no error")
			}
			if s := err.Error(); strings.Contains(s, "rd/1") || strings.Contains(s, "rd%2F1") || strings.Contains(s, "bob") ||
				!strings.Contains(s, redacted) {
				t.Errorf("echo %s, status %d: %s", echo, status, s)
			}
		}
	}
}

func TestDoPrivateAnswer(t *testing.T) {
	for answer, reason := range map[string]string{
		`{"token":"sesame"}`: "no items",
		`{"items":31337}`:    `number in the field "items"`,
		`{"items":"sesame"}`: `string in the field "items"`,
		`null`:               "null",
	} {
		c, _ := serve(t, reply(200, answer))
		err := c.Do(t.Context(), Request{Method: http.MethodPost, Path: "/login", PrivateAnswer: true}, &listAnswer{})
		if want := "demo: POST /login: HTTP 200 OK: unexpected answer (" + reason + ")"; err == nil || err.Error() != want {
			t.Errorf("answer %s: %v, want %s", answer, err, want)
		}
	}
	c, _ := serve(t, reply(200, `{"items":["sesame`))
	err := c.Do(t.Context(), Request{Method: http.MethodPost, Path: "/login", PrivateAnswer: true}, &listAnswer{})
	if err == nil || strings.Contains(err.Error(), "sesame") {
		t.Errorf("cut answer: %v", err)
	}
}

func TestDoTransportErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c, err := New("demo", srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
	r := Request{Method: http.MethodGet, Path: "/api/x", Query: url.Values{"q": {"private"}}}
	err = c.Do(t.Context(), r, &listAnswer{})
	if err == nil || !strings.HasPrefix(err.Error(), "demo: GET /api/x: ") || strings.Contains(err.Error(), "private") {
		t.Errorf("server down: %v", err)
	}
	if errors.Is(err, acquire.ErrNotFound) {
		t.Error("a server that is down is not a missing item")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Do(ctx, r, &listAnswer{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}

func TestDoRefusesRedirects(t *testing.T) {
	other, otherHits := serve(t, reply(200, `{"items":[]}`))
	c, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.base+"/api/x?key=secret", http.StatusFound)
	})
	err := c.Do(t.Context(), Request{Method: http.MethodPost, Path: "/api/x", Secrets: []string{"secret"}}, &listAnswer{})
	if err == nil || !strings.Contains(err.Error(), "redirected to "+other.base+"/api/x?[redacted], check the server URL") {
		t.Errorf("error = %v", err)
	}
	if otherHits.Load() != 0 {
		t.Error("the redirect was followed")
	}
}

func TestDoRefusesOddPaths(t *testing.T) {
	c, hits := serve(t, reply(200, `{"items":[]}`))
	for _, id := range []string{"", ".", ".."} {
		if err := c.Do(t.Context(), Request{Method: http.MethodGet, Path: "/api/items/" + url.PathEscape(id)}, &listAnswer{}); err == nil {
			t.Errorf("identifier %q accepted", id)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests sent", hits.Load())
	}
}
