package readmeabook

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"audiosort/internal/acquire"
)

const (
	testUser     = "reader"
	testPassword = `pass"word`
)

// server is a fake ReadMeABook. It accepts one token at a time, answers the
// routes ("GET /api/x?page=2") in order and records what it receives.
type server struct {
	token  string // "" refuses every token
	logins int
	login  string // answer to the login, the token by default
	routes map[string]string
	status map[string]int // 200 by default
	calls  []string
	bodies []string
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if r.URL.Path == "/api/auth/local/login" {
		s.logins++
		var in map[string]string
		if err := json.Unmarshal(body, &in); err != nil || in["username"] != testUser || in["password"] != testPassword {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write(body) // the worst server: it echoes the password
			return
		}
		if s.login != "" {
			_, _ = io.WriteString(w, s.login)
			return
		}
		fmt.Fprintf(w, `{"accessToken":"token-%d","refreshToken":"refresh"}`, s.logins)
		return
	}
	call := r.Method + " " + r.URL.RequestURI()
	s.calls = append(s.calls, call)
	s.bodies = append(s.bodies, strings.TrimSpace(string(body)))
	if s.token == "" || r.Header.Get("Authorization") != "Bearer "+s.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "refused: "+r.Header.Get("Authorization"))
		return
	}
	answer, ok := s.routes[call]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"NotFound"}`)
		return
	}
	if status := s.status[call]; status != 0 {
		w.WriteHeader(status)
	}
	_, _ = io.WriteString(w, answer)
}

func newTestClient(t *testing.T, routes map[string]string) (*Client, *server) {
	t.Helper()
	fake := &server{token: "token-1", routes: routes, status: map[string]int{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, testUser, testPassword, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.pagePause = 0
	return c, fake
}

func TestLoginIsReused(t *testing.T) {
	c, fake := newTestClient(t, map[string]string{"GET /api/audiobooks/search?q=x": `{"results":[]}`})
	for range 3 {
		if _, err := c.SearchBooks(t.Context(), "x"); err != nil {
			t.Fatal(err)
		}
	}
	if fake.logins != 1 {
		t.Errorf("%d logins, want 1", fake.logins)
	}
}

func TestExpiredTokenLogsInOnceAndResends(t *testing.T) {
	const call = "POST /api/audiobooks/search-torrents"
	c, fake := newTestClient(t, map[string]string{call: `{"results":[]}`})
	if _, err := c.Search(t.Context(), "Salt Lanterns", "Ada Moreau", "B0TEST0001"); err != nil {
		t.Fatal(err)
	}
	fake.token = "token-2" // the first one expires
	fake.calls, fake.bodies = nil, nil
	if _, err := c.Search(t.Context(), "Salt Lanterns", "Ada Moreau", "B0TEST0001"); err != nil {
		t.Fatal(err)
	}
	if fake.logins != 2 || !slices.Equal(fake.calls, []string{call, call}) {
		t.Errorf("%d logins, calls %v", fake.logins, fake.calls)
	}
	if fake.bodies[0] == "" || fake.bodies[0] != fake.bodies[1] {
		t.Errorf("the body was not sent again: %q", fake.bodies)
	}
}

func TestTokenAlwaysRefused(t *testing.T) {
	c, fake := newTestClient(t, nil)
	fake.token = ""
	_, err := c.Requests(t.Context())
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), "token-") {
		t.Errorf("error leaks the token: %v", err)
	}
	if fake.logins != 2 || len(fake.calls) != 2 {
		t.Errorf("%d logins and %d calls, want 2 and 2", fake.logins, len(fake.calls))
	}
}

func TestLoginFailures(t *testing.T) {
	c, fake := newTestClient(t, nil)
	c.password = `other"secret`
	_, err := c.Book(t.Context(), "B0TEST0001")
	if err == nil || !strings.Contains(err.Error(), "POST /api/auth/local/login: HTTP 401") {
		t.Fatalf("wrong password: %v", err)
	}
	if s := err.Error(); strings.Contains(s, "secret") || strings.Contains(s, testUser) {
		t.Errorf("error leaks the credentials: %v", err)
	}
	if fake.logins != 1 || len(fake.calls) != 0 {
		t.Errorf("%d logins and %d calls, want 1 and 0", fake.logins, len(fake.calls))
	}

	for _, answer := range []string{`{}`, `{"token":"brand-new"}`, `{"accessToken":""}`, `{"accessToken":"brand-new"`, `<html>brand-new</html>`} {
		c, fake := newTestClient(t, nil)
		fake.login = answer
		if _, err := c.Requests(t.Context()); err == nil || strings.Contains(err.Error(), "brand-new") {
			t.Errorf("login answer %s: %v", answer, err)
		}
	}
}

func TestServerDownIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c, err := New(srv.URL, testUser, testPassword, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if got, err := c.Search(t.Context(), "a", "b", "c"); err == nil || got != nil {
		t.Errorf("Search = %v, %v", got, err)
	}
	if _, err := c.Book(t.Context(), "B0TEST0001"); err == nil || errors.Is(err, acquire.ErrNotFound) {
		t.Errorf("Book = %v", err)
	}
}

func TestNewRequiresCredentials(t *testing.T) {
	for _, args := range [][3]string{
		{"", testUser, testPassword},
		{"http://example.org", "", testPassword},
		{"http://example.org", testUser, ""},
	} {
		if _, err := New(args[0], args[1], args[2], nil); err == nil {
			t.Errorf("New(%q) accepted", args)
		}
	}
}
