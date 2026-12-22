package metadata

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// withRetryPolicy swaps the package retry policy for the duration of a test.
func withRetryPolicy(t *testing.T, attempts int, base, maxRetryAfter time.Duration) {
	t.Helper()
	saved := retryPolicy
	retryPolicy.maxAttempts = attempts
	retryPolicy.baseDelay = base
	retryPolicy.maxRetryAfter = maxRetryAfter
	t.Cleanup(func() { retryPolicy = saved })
}

// sequenceServer answers request i with statuses[i] (the last status repeats)
// and counts the requests it served.
func sequenceServer(t *testing.T, statuses []int, retryAfter string, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1)) - 1
		status := statuses[min(i, len(statuses)-1)]
		if status != http.StatusOK && retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestGetBody_RetriesTransientErrorsThenSucceeds(t *testing.T) {
	withRetryPolicy(t, 3, time.Millisecond, time.Second)
	srv, calls := sequenceServer(t, []int{503, 502, 200}, "", `{"ok":true}`)

	body, err := getBody(context.Background(), srv.Client(), "test", srv.URL)
	if err != nil {
		t.Fatalf("getBody() error = %v", err)
	}
	if string(body) != `{"ok":true}` {
		t.Errorf("body = %q", body)
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("requests = %d, want 3", got)
	}
}

func TestGetBody_RetryIsBounded(t *testing.T) {
	withRetryPolicy(t, 3, time.Millisecond, time.Second)
	srv, calls := sequenceServer(t, []int{500}, "", "boom")

	_, err := getBody(context.Background(), srv.Client(), "test", srv.URL)
	var statusErr *httpStatusError
	if !errors.As(err, &statusErr) || statusErr.statusCode != 500 {
		t.Fatalf("error = %v, want HTTP 500 status error", err)
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("requests = %d, want exactly 3 attempts", got)
	}
}

func TestGetBody_DoesNotRetryClientErrors(t *testing.T) {
	withRetryPolicy(t, 3, time.Millisecond, time.Second)
	for _, status := range []int{400, 401, 403, 404} {
		srv, calls := sequenceServer(t, []int{status}, "", "nope")
		_, err := getBody(context.Background(), srv.Client(), "test", srv.URL)
		if err == nil {
			t.Fatalf("status %d: expected an error", status)
		}
		if !strings.Contains(err.Error(), "test:") {
			t.Errorf("status %d: error %q should name the source", status, err)
		}
		if got := calls.Load(); got != 1 {
			t.Errorf("status %d: requests = %d, want 1 (no retry)", status, got)
		}
	}
}

func TestGetBody_HonorsRetryAfter(t *testing.T) {
	// The exponential backoff is set absurdly high: the test only finishes in
	// time if the server's "Retry-After: 0" is used instead.
	withRetryPolicy(t, 3, time.Hour, time.Second)
	srv, calls := sequenceServer(t, []int{429, 200}, "0", "{}")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := getBody(ctx, srv.Client(), "test", srv.URL); err != nil {
		t.Fatalf("getBody() error = %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("requests = %d, want 2", got)
	}
}

func TestGetBody_GivesUpWhenRetryAfterTooLong(t *testing.T) {
	withRetryPolicy(t, 3, time.Millisecond, time.Second)
	srv, calls := sequenceServer(t, []int{429}, "3600", "slow down")

	start := time.Now()
	_, err := getBody(context.Background(), srv.Client(), "test", srv.URL)
	var statusErr *httpStatusError
	if !errors.As(err, &statusErr) || statusErr.statusCode != http.StatusTooManyRequests {
		t.Fatalf("error = %v, want HTTP 429 status error", err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("requests = %d, want 1 (server asked to wait an hour)", got)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("getBody() blocked for %v instead of giving up", elapsed)
	}
}

func TestGetBody_CancelDuringBackoff(t *testing.T) {
	withRetryPolicy(t, 3, time.Hour, time.Hour)
	srv, _ := sequenceServer(t, []int{503}, "", "")

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)

	done := make(chan error, 1)
	go func() {
		_, err := getBody(ctx, srv.Client(), "test", srv.URL)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("getBody() did not return after the context was cancelled")
	}
}

func TestGetBody_RejectsOversizedBody(t *testing.T) {
	big := strings.Repeat("x", int(maxResponseBytes)+1)
	srv, _ := sequenceServer(t, []int{200}, "", big)

	_, err := getBody(context.Background(), srv.Client(), "test", srv.URL)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("error = %v, want size-limit error", err)
	}
}

func TestGetBody_SendsGenericHeaders(t *testing.T) {
	var ua, accept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		accept = r.Header.Get("Accept")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()

	if _, err := getBody(context.Background(), srv.Client(), "test", srv.URL); err != nil {
		t.Fatalf("getBody() error = %v", err)
	}
	if !strings.HasPrefix(ua, "AudioSort/") {
		t.Errorf("User-Agent = %q, want AudioSort/<version>", ua)
	}
	if accept != "application/json" {
		t.Errorf("Accept = %q, want application/json", accept)
	}
}

func TestGetJSON_MalformedJSON(t *testing.T) {
	srv, _ := sequenceServer(t, []int{200}, "", `{"items": [`)
	var dst map[string]any
	err := getJSON(context.Background(), srv.Client(), "test", srv.URL, &dst)
	if err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("error = %v, want decode error", err)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		in     string
		want   time.Duration
		wantOK bool
	}{
		{"", 0, false},
		{"0", 0, true},
		{" 7 ", 7 * time.Second, true},
		{"-3", 0, false},
		{"soon", 0, false},
		{now.Add(30 * time.Second).Format(http.TimeFormat), 30 * time.Second, true},
		{now.Add(-time.Minute).Format(http.TimeFormat), 0, true},
		{"99999999999999", 24 * time.Hour, true},
	}
	for _, tt := range tests {
		got, ok := parseRetryAfter(tt.in, now)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("parseRetryAfter(%q) = (%v, %v), want (%v, %v)", tt.in, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestNilClientUsesSharedClientWithTimeout(t *testing.T) {
	clients := map[string]*http.Client{
		"googlebooks": NewGoogleBooks(nil).client,
		"openlibrary": NewOpenLibrary(nil).client,
		"bookinfo":    NewBookInfo(nil).client,
		"audible":     NewAudible(nil, "").client,
	}
	for name, c := range clients {
		if c == nil {
			t.Errorf("%s: nil client would panic on the first request", name)
			continue
		}
		if c.Timeout <= 0 {
			t.Errorf("%s: default client has no timeout", name)
		}
	}
}

func TestNewAudible_RegionValidation(t *testing.T) {
	tests := map[string]string{
		"":                   "com",
		"fr":                 "fr",
		" DE ":               "de",
		"co.uk":              "co.uk",
		"com.au":             "com.au",
		"co.jp":              "co.jp",
		"evil.example/x?y=":  "com",
		"com@attacker.test":  "com",
		"toolongregion.dddd": "com",
	}
	for in, want := range tests {
		if got := NewAudible(nil, in).region; got != want {
			t.Errorf("NewAudible(region=%q).region = %q, want %q", in, got, want)
		}
	}
}
