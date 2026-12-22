// Package httpjson is the small JSON-over-HTTP plumbing shared by the clients of
// the media server, the downloader and the indexer manager. It never retries,
// bounds what it reads and keeps credentials out of its errors.
package httpjson

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"audiosort/internal/acquire"
	"audiosort/internal/version"
)

const (
	// defaultTimeout bounds a whole exchange. It is long because one search may
	// wait for several slow trackers.
	defaultTimeout = 4 * time.Minute

	// maxResponseBytes leaves room for the listing of a library of many
	// thousands of books, which the media server returns in one answer.
	maxResponseBytes int64 = 64 << 20

	// maxErrorBytes is how much of an error page is read to make the excerpt.
	maxErrorBytes int64 = 64 << 10
)

// Client talks to one server. It is safe for concurrent use.
type Client struct {
	name     string // starts every error
	base     string // without a trailing slash
	http     *http.Client
	maxBytes int64
}

// New returns a client for the server at baseURL, which may have a path
// ("https://example.org/audiobookshelf"). A nil hc gives a client with a four
// minute timeout. Redirects are reported as errors, even with a custom hc: a
// redirected POST would silently become a GET, and an API key header would
// follow to the other host.
func New(name, baseURL string, hc *http.Client) (*Client, error) {
	// The URL is never quoted in the errors, it may hold a password.
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, fmt.Errorf("%s: invalid server URL, expected http(s)://host[:port][/path]", name)
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("%s: the server URL must not contain credentials, a query or a fragment", name)
	}

	client := http.Client{Timeout: defaultTimeout}
	if hc != nil {
		client = *hc
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		name:     name,
		base:     strings.TrimRight(u.String(), "/"),
		http:     &client,
		maxBytes: maxResponseBytes,
	}, nil
}

// Request is one call to the API.
type Request struct {
	Method string
	Path   string // starts with a slash, variable segments escaped with url.PathEscape
	Query  url.Values
	Header map[string]string
	Body   any // sent as JSON, nil for no body

	// StatusOnly accepts an empty answer: for a write, a 2xx says enough. An
	// answer that is not empty is still checked.
	StatusOnly bool
	// MinTimeout extends the timeout of the client for a call known to be long.
	MinTimeout time.Duration
	// Secrets are removed from the text of any error.
	Secrets []string
	// PrivateAnswer marks an answer that holds credentials, such as a session or
	// the download links of a tracker. When it is unexpected, the error says why
	// without quoting it. The answers with an error status are still quoted, with
	// their links and credentials masked like everywhere.
	PrivateAnswer bool
}

// Checker is implemented by the answers that can tell whether they are complete.
// Without it, an answer of another shape would decode as an empty result.
type Checker interface {
	Check() error
}

// Error is a failed exchange. Its text has the method, the path, the status and
// a short excerpt of the answer, without the secrets of the request nor those
// that the links in the answer may carry.
type Error struct {
	Server string
	Method string
	Path   string
	Status int // 0 when the server did not answer
	Detail string

	cause error
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s %s", e.Server, e.Method, e.Path)
	if e.Status != 0 {
		fmt.Fprintf(&b, ": HTTP %s", strings.TrimSpace(fmt.Sprint(e.Status, " ", http.StatusText(e.Status))))
	}
	if e.Detail != "" {
		b.WriteString(": " + e.Detail)
	}
	return b.String()
}

// Unwrap gives acquire.ErrNotFound for a 404 of the API, or the context error
// that ended the exchange. Other causes are only in the text, which is masked.
func (e *Error) Unwrap() error { return e.cause }

// Do sends the request once and decodes the JSON answer into dst. Any status
// other than 2xx, and any answer that is not the expected JSON, is an *Error.
//
// A nil dst is for the calls whose answer tells nothing: any 2xx is a success,
// except a web page, which comes from something else than the API.
func (c *Client) Do(ctx context.Context, r Request, dst any) error {
	// detail must have gone through excerpt, except for the words written here.
	fail := func(status int, cause error, detail string) error {
		return &Error{Server: c.name, Method: r.Method, Path: r.Path, Status: status, Detail: detail, cause: cause}
	}
	broken := func(status int, err error) error {
		return fail(status, contextError(err), excerpt(withoutURL(err).Error(), r.Secrets))
	}

	req, err := c.build(ctx, r)
	if err != nil {
		return broken(0, err)
	}
	resp, err := c.clientFor(r).Do(req)
	if err != nil {
		return broken(0, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var cause error
		if resp.StatusCode == http.StatusNotFound && !isWebPage(resp) {
			cause = acquire.ErrNotFound
		}
		return fail(resp.StatusCode, cause, errorDetail(resp, r.Secrets))
	}

	body, err := readLimited(resp.Body, c.maxBytes)
	if err != nil {
		return broken(resp.StatusCode, err)
	}
	trimmed := bytes.TrimSpace(body)
	if dst == nil {
		if isWebPage(resp) || bytes.HasPrefix(trimmed, []byte("<")) {
			return fail(resp.StatusCode, nil, "unexpected web page: "+excerpt(string(body), r.Secrets))
		}
		return nil
	}
	if r.StatusOnly && len(trimmed) == 0 {
		return nil
	}
	if err := decode(body, dst); err != nil {
		detail := "unexpected answer (" + excerpt(err.Error(), r.Secrets) + ")"
		if !r.PrivateAnswer {
			detail += ": " + excerpt(string(body), r.Secrets)
		}
		return fail(resp.StatusCode, nil, detail)
	}
	return nil
}

// clientFor returns the client to use for r. The copy made for a longer timeout
// shares the connections of the original.
func (c *Client) clientFor(r Request) *http.Client {
	if c.http.Timeout == 0 || c.http.Timeout >= r.MinTimeout {
		return c.http
	}
	patient := *c.http
	patient.Timeout = r.MinTimeout
	return &patient
}

// isWebPage tells a 404 about the item from one about the address: a proxy or a
// server without this endpoint answers with an HTML page. Taken for a missing
// item, it would make every book look absent from the catalogue.
func isWebPage(resp *http.Response) bool {
	return strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html")
}

func (c *Client) build(ctx context.Context, r Request) (*http.Request, error) {
	if !validPath(r.Path) {
		return nil, errors.New("invalid path (empty identifier?)")
	}
	target := c.base + r.Path
	if len(r.Query) > 0 {
		target += "?" + r.Query.Encode()
	}

	var body io.Reader
	if r.Body != nil {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false) // raw values go back as they came
		if err := enc.Encode(r.Body); err != nil {
			return nil, fmt.Errorf("encode request: %w", err)
		}
		body = &buf
	}

	req, err := http.NewRequestWithContext(ctx, r.Method, target, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "AudioSort/"+version.Version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range r.Header {
		req.Header.Set(name, value)
	}
	return req, nil
}

// validPath refuses the paths an empty or odd identifier gives ("/api/items/",
// "/api/items/.."): they would reach another endpoint.
func validPath(p string) bool {
	rest, ok := strings.CutPrefix(p, "/")
	if !ok || strings.ContainsAny(p, "?#") {
		return false
	}
	for segment := range strings.SplitSeq(rest, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func decode(body []byte, dst any) error {
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		return errors.New("null") // would decode into anything without an error
	}
	if err := json.Unmarshal(body, dst); err != nil {
		if e, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			kind, _, _ := strings.Cut(e.Value, " ") // the rest quotes the value
			return fmt.Errorf("%s in the field %q", kind, e.Field)
		}
		return err
	}
	if c, ok := dst.(Checker); ok {
		return c.Check()
	}
	return nil
}

// readLimited fails, rather than truncating, when r holds more than limit bytes.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read answer: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("answer larger than %d bytes", limit)
	}
	return data, nil
}

// withoutURL drops the *url.Error layers, whose text repeats the whole URL. The
// method and path are already in Error.
func withoutURL(err error) error {
	for {
		e, ok := errors.AsType[*url.Error](err)
		if !ok {
			return err
		}
		err = e.Err
	}
}

// contextError keeps from a transport error only what the callers test. The rest
// of the chain may quote an answer: it must not be within reach of a log.
func contextError(err error) error {
	for _, known := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, known) {
			return known
		}
	}
	return nil
}
