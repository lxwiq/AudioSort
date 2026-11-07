package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"audiosort/internal/version"
)

const (
	// defaultRequestTimeout bounds a whole request (connect, headers and body)
	// for sources constructed without an explicit client.
	defaultRequestTimeout = 15 * time.Second

	// maxResponseBytes caps how much of a response body is buffered. Catalog
	// answers are a few hundred KB at most; anything larger is rejected rather
	// than read into memory.
	maxResponseBytes int64 = 4 << 20

	// maxDrainBytes is how much of a non-200 body is discarded before closing,
	// so the keep-alive connection can be reused without reading a huge error
	// page.
	maxDrainBytes int64 = 64 << 10
)

// defaultHTTPClient is shared by every source built without a client, so they
// share one connection pool and never run without a timeout.
var defaultHTTPClient = &http.Client{Timeout: defaultRequestTimeout}

// retryPolicy controls how throttled (429) and transient server-error (5xx)
// responses are retried. It is a variable only so tests can shrink the delays.
var retryPolicy = struct {
	maxAttempts   int           // total attempts, including the first one
	baseDelay     time.Duration // backoff before the first retry, doubled after
	maxRetryAfter time.Duration // longest server-requested wait we accept
}{
	maxAttempts:   3,
	baseDelay:     500 * time.Millisecond,
	maxRetryAfter: 10 * time.Second,
}

// clientOrDefault returns c, or the shared default client when c is nil.
func clientOrDefault(c *http.Client) *http.Client {
	if c == nil {
		return defaultHTTPClient
	}
	return c
}

// orDefault returns s, or def when s is empty (e.g. a zero-value source).
func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// userAgent identifies the application without any personal information.
func userAgent() string {
	return "AudioSort/" + version.Version
}

// httpStatusError reports a non-200 answer from a metadata API.
type httpStatusError struct {
	source     string
	statusCode int
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("%s: unexpected HTTP status %d %s", e.source, e.statusCode, http.StatusText(e.statusCode))
}

// getJSON performs a GET (with retries, see getBody) and decodes the JSON body
// into dst.
func getJSON(ctx context.Context, client *http.Client, source, rawURL string, dst any) error {
	body, err := getBody(ctx, client, source, rawURL)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("%s: decode response: %w", source, err)
	}
	return nil
}

// getBody performs a GET request and returns the (size-limited) body of a 200
// answer. 429 and transient 5xx answers are retried a bounded number of times
// with exponential backoff, honoring a reasonable Retry-After header. Transport
// errors are not retried: the client timeout already bounds them and retrying
// a dead host would only multiply the wait. Cancelling ctx aborts both the
// request in flight and any pending backoff.
func getBody(ctx context.Context, client *http.Client, source, rawURL string) ([]byte, error) {
	client = clientOrDefault(client)
	attempts := max(retryPolicy.maxAttempts, 1)

	for attempt := 1; ; attempt++ {
		body, retryAfter, hasRetryAfter, err := doGet(ctx, client, source, rawURL)
		if err == nil {
			return body, nil
		}

		var statusErr *httpStatusError
		if !errors.As(err, &statusErr) || !retryableStatus(statusErr.statusCode) || attempt >= attempts {
			return nil, err
		}

		delay := backoffDelay(attempt)
		if hasRetryAfter {
			if retryAfter > retryPolicy.maxRetryAfter {
				// The server asks for a longer pause than a batch run can
				// afford: give up on this source instead of stalling.
				return nil, err
			}
			delay = retryAfter
		}
		if err := sleepCtx(ctx, delay); err != nil {
			return nil, err
		}
	}
}

// doGet performs a single GET attempt. On a non-200 answer it returns an
// *httpStatusError plus the parsed Retry-After header, if any.
func doGet(ctx context.Context, client *http.Client, source, rawURL string) (body []byte, retryAfter time.Duration, hasRetryAfter bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, false, fmt.Errorf("%s: build request: %w", source, err)
	}
	req.Header.Set("User-Agent", userAgent())
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, false, fmt.Errorf("%s: %w", source, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBytes))
		retryAfter, hasRetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		return nil, retryAfter, hasRetryAfter, &httpStatusError{source: source, statusCode: resp.StatusCode}
	}

	body, err = readLimited(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, 0, false, fmt.Errorf("%s: %w", source, err)
	}
	return body, 0, false, nil
}

// readLimited reads at most limit bytes from r and fails, rather than silently
// truncating, when there is more.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response body exceeds %d bytes", limit)
	}
	return data, nil
}

// retryableStatus reports whether an HTTP status is worth retrying.
func retryableStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	}
	return false
}

// backoffDelay returns the wait before retry number attempt (1-based):
// baseDelay doubled per attempt, plus up to 50% jitter so concurrent workers
// that were throttled together do not retry in lockstep.
func backoffDelay(attempt int) time.Duration {
	d := retryPolicy.baseDelay << (attempt - 1)
	if d <= 0 {
		return 0
	}
	return d + rand.N(d/2+1)
}

// parseRetryAfter parses a Retry-After header, either delta-seconds or an
// HTTP date, relative to now. A date in the past yields zero.
func parseRetryAfter(v string, now time.Time) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs < 0 {
			return 0, false
		}
		if secs > int64(24*time.Hour/time.Second) {
			secs = int64(24 * time.Hour / time.Second) // avoid Duration overflow
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0), true
	}
	return 0, false
}

// sleepCtx waits for d or until ctx is done, whichever comes first.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
