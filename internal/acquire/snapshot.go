package acquire

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"audiosort/internal/release"
)

const (
	// replacedMemory is how long a request whose torrent vanished counts as in
	// progress: the torrent was replaced and the new download follows its course.
	replacedMemory = 3 * 24 * time.Hour
	// sentCover is how long a book that was sent counts as requested while its
	// request does not show.
	sentCover = 24 * time.Hour
)

// snapshot is what the user already has, is getting, or refuses.
type snapshot struct {
	library  []OwnedBook
	readAt   time.Time          // when the reading of the requests began
	owned    map[string]string  // titles in the library, by ASIN
	asins    map[string]string  // why a book is there or on its way, by ASIN
	titles   map[string][]claim // same, by titleKey
	excluded map[string]bool    // ASINs refused by the user
	stuck    map[string]Request // by ASIN
	active   int                // requests downloading or processing
}

// claim is a book that is there or on its way.
type claim struct {
	book   release.Book // only ASIN and title until its place in the series is needed
	reason string
}

// add claims the ASIN and the title of b. The first reason given is kept.
func (have *snapshot) add(b release.Book, reason string) {
	if b.ASIN != "" && have.asins[b.ASIN] == "" {
		have.asins[b.ASIN] = reason
	}
	if key := titleKey(b.Title); key != "" {
		have.titles[key] = append(have.titles[key], claim{b, reason})
	}
}

// snapshot reads the library and the requests. Any error ends the run: with a
// partial view, books already there would be acquired again.
func (r *run) snapshot(ctx context.Context) (*snapshot, error) {
	books, err := r.Library.Books(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the library: %w", err)
	}
	have := &snapshot{library: books}
	return have, r.readRequests(ctx, have)
}

// readRequests reads the requests and brings have up to date with them. After an
// error have is unchanged.
func (r *run) readRequests(ctx context.Context, have *snapshot) error {
	now := r.clock() // before the call: a request made meanwhile may be missed
	requests, err := r.Downloader.Requests(ctx)
	r.observe(ctx, err, &r.failures.downloader, maxDownloaderErrors)
	if err != nil {
		return fmt.Errorf("reading the requests: %w", err)
	}

	*have = snapshot{
		library:  have.library,
		readAt:   now,
		owned:    make(map[string]string),
		asins:    make(map[string]string),
		titles:   make(map[string][]claim),
		excluded: make(map[string]bool),
		stuck:    make(map[string]Request),
	}
	for _, asin := range r.Options.Exclude {
		have.excluded[asinKey(asin)] = true
	}
	for _, b := range have.library {
		asin := asinKey(b.ASIN)
		if asin != "" {
			have.owned[asin] = b.Title
		}
		have.add(release.Book{ASIN: asin, Title: b.Title}, "already in the library")
	}
	for _, req := range requests {
		r.addRequest(have, req)
	}
	for _, sent := range r.State.data.Sent {
		// Once the request shows it speaks for itself, even to say that it failed.
		req, stuck := have.stuck[sent.Book.ASIN]
		failed := stuck && req.UpdatedAt.After(sent.At)
		if !failed && now.Sub(sent.At) < sentCover {
			have.add(sent.Book, "already sent, its request does not show yet")
		}
	}
	return nil
}

func (r *run) addRequest(have *snapshot, req Request) {
	req.ASIN = asinKey(req.ASIN)
	if req.Status == StatusDownloading || req.Status == StatusProcessing {
		have.active++
	}
	if isStuck(req, have.readAt) {
		if known, ok := have.stuck[req.ASIN]; !ok || req.UpdatedAt.After(known.UpdatedAt) {
			have.stuck[req.ASIN] = req
		}
		return
	}
	title := cmp.Or(req.Title, r.State.knownTitle(req.ASIN))
	have.add(release.Book{ASIN: req.ASIN, Title: title}, "already requested ("+req.Status+")")
}

// isStuck reports whether a request waits for a release nobody is looking for
// any more, so that it can be given one. Every other request is left alone.
func isStuck(req Request, now time.Time) bool {
	switch req.Status {
	case StatusAwaitingSearch:
		return true
	case StatusFailed:
		replaced := strings.Contains(strings.ToLower(req.Error), "not found in qbittorrent")
		return !replaced || now.Sub(req.UpdatedAt) >= replacedMemory
	default:
		return false
	}
}

// unwanted returns why b must not be acquired, or "" when it can be. A book that
// is there under the same title counts as another edition of b, unless the
// catalogue says that it is another volume. An error means that nobody knows.
func (r *run) unwanted(ctx context.Context, have *snapshot, b release.Book) (string, error) {
	if have.excluded[b.ASIN] {
		return "excluded by the configuration", nil
	}
	if reason := have.asins[b.ASIN]; reason != "" {
		return reason, nil
	}
	for _, c := range have.titles[titleKey(b.Title)] {
		other := c.book
		if b.SeriesPart != "" && other.SeriesASIN == "" && other.ASIN != "" {
			details, err := r.book(ctx, other.ASIN)
			if err == nil {
				other = details
			} else if !errors.Is(err, ErrNotFound) {
				return "", fmt.Errorf("looking up %s, which has the same title: %w", other.ASIN, err)
			}
		}
		if !differentVolumes(other, b) {
			return "same title " + c.reason, nil
		}
	}
	return "", nil
}
