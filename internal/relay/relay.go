// Package relay is an HTTP relay between ReadMeABook and Prowlarr that finds
// more audiobooks.
//
// ReadMeABook searches the exact title of the catalogue in the audiobook
// category only, while trackers name releases in their own way and file some
// audiobooks under plain books. The relay adds better worded searches, looks in
// both categories, and leaves out what ReadMeABook would wrongly pick: torrents
// without seeders and packs of several volumes. Everything else goes through
// unchanged.
package relay

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

const (
	defaultMinSeeders = 2
	defaultTimeout    = 55 * time.Second

	searchPath = "/api/v1/search"
)

// Options adjusts the relay. The zero value is ready to use.
type Options struct {
	// MinSeeders is the fewest seeders of the torrents worth showing. Zero means
	// 2, and a negative number shows them all.
	MinSeeders int

	// Timeout is how long Prowlarr may take to answer a search, or to start
	// answering any other request. Zero means 55 seconds.
	Timeout time.Duration

	// Log receives one line per search and per failure, never an API key. It is
	// called from several goroutines at once. Nil discards them.
	Log func(format string, args ...any)
}

type relay struct {
	upstream   *url.URL
	searches   http.RoundTripper
	others     http.RoundTripper
	minSeeders int
	timeout    time.Duration
	maxBytes   int64 // of each search answer
	log        func(format string, args ...any)
}

// call is one request to the relay. Whatever it logs or answers by itself goes
// through logf and fail, which hide the API key of the request.
type call struct {
	*relay
	r *http.Request
}

// New returns the relay for the Prowlarr server at upstream, which may have a
// path ("http://prowlarr:9696/prowlarr"). Whatever a request says, the relay
// connects to no other server. It needs no API key, clients send theirs.
func New(upstream string, opts Options) (http.Handler, error) {
	// The URL is never quoted in the errors, it may hold a password.
	u, err := url.Parse(strings.TrimSpace(upstream))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, errors.New("relay: invalid Prowlarr URL, expected http(s)://host[:port][/path]")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("relay: the Prowlarr URL must not contain credentials, a query or a fragment")
	}

	rl := &relay{
		upstream:   u,
		minSeeders: cmp.Or(opts.MinSeeders, defaultMinSeeders),
		timeout:    cmp.Or(opts.Timeout, defaultTimeout),
		maxBytes:   maxSearchBytes,
		log:        opts.Log,
	}
	if rl.log == nil {
		rl.log = func(string, ...any) {}
	}

	// Proxy is left out on purpose: HTTP_PROXY must not get the API key.
	searches := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: rl.timeout}).DialContext,
		TLSHandshakeTimeout:   rl.timeout,
		ResponseHeaderTimeout: rl.timeout,
		// Go writes what arrives on an idle connection, maybe the end of an answer
		// with download links, to the standard log.
		DisableKeepAlives: true,
	}
	// Searches are read here, so the transport negotiates compression by itself.
	// For the rest that is between the client and Prowlarr.
	others := searches.Clone()
	others.DisableCompression = true
	rl.searches, rl.others = searches, others
	return rl, nil
}

func (rl *relay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c := call{rl, r}
	// Not a ServeMux: it would redirect the paths that it finds unclean.
	if r.Method == http.MethodGet {
		switch {
		case r.URL.Path == "/health":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "ok")
			return
		case strings.TrimRight(r.URL.Path, "/") == searchPath:
			err := c.search(w)
			if err == nil {
				return
			}
			c.logf("search passed on as it is: %v", err)
		}
	}
	c.passOn(w)
}

// passOn lets Prowlarr answer the request, whatever it is.
func (c call) passOn(w http.ResponseWriter) {
	w.Header()["Content-Type"] = nil // no guess when Prowlarr does not tell the type
	proxy := httputil.ReverseProxy{
		Rewrite:   c.rewrite,
		Transport: c.others,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			c.logf("%s %q failed: %v", c.r.Method, c.r.URL.Path, err)
			c.fail(w, http.StatusBadGateway, err)
		},
		ErrorLog: log.New(logWriter(c.logf), "", 0),
	}
	proxy.ServeHTTP(w, c.r)
}

// rewrite sends a request to Prowlarr, and undoes the other changes that
// ReverseProxy makes by default.
func (rl *relay) rewrite(pr *httputil.ProxyRequest) {
	pr.SetURL(rl.upstream)
	pr.Out.URL.Opaque = "" // would replace the path
	pr.Out.URL.RawQuery = pr.In.URL.RawQuery
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		if values, ok := pr.In.Header[name]; ok {
			pr.Out.Header[name] = values
		}
	}
}

func (c call) logf(format string, args ...any) {
	c.log("%s", hideKey(fmt.Sprintf(format, args...), c.r))
}

// fail tells the client that Prowlarr did not answer.
func (c call) fail(w http.ResponseWriter, status int, err error) {
	http.Error(w, hideKey("Prowlarr did not answer: "+err.Error(), c.r), status)
}

// logWriter lets a log.Logger write to call.logf.
type logWriter func(format string, args ...any)

func (f logWriter) Write(line []byte) (int, error) {
	f("%s", bytes.TrimSpace(line))
	return len(line), nil
}
