package acquire

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"audiosort/internal/release"
)

const (
	// bookMemory and seriesMemory are how long catalogue answers are reused.
	// Series are short-lived because they gain volumes.
	bookMemory   = 30 * 24 * time.Hour
	seriesMemory = 7 * 24 * time.Hour

	catalogPause = 200 * time.Millisecond // between two catalogue calls
	catalogBatch = 25                     // answers kept in memory before writing them

	// A run gives up after this many errors in a row. The catalogue gets more
	// because a few consecutive books can fail on their own, and errors are not
	// remembered: with a low limit they would block every run.
	maxDownloaderErrors = 3
	maxCatalogErrors    = 10
)

// run paces the remote calls of one Service call and decides when to give up.
type run struct {
	*Service
	lastCatalog time.Time // end of the last call of each kind
	lastQuery   time.Time
	lastSend    time.Time
	failures    failures
	gaveUp      error                           // set once the run must stop
	searches    map[searchKey][]release.Release // tracker answers of this run
}

// failures counts the errors in a row, by kind of call: one kind can fail while
// the others work, and must not be hidden by them.
type failures struct{ catalog, downloader, send int }

type searchKey struct{ title, author string }

func (s *Service) newRun() *run {
	return &run{Service: s, searches: make(map[searchKey][]release.Release)}
}

// stopped returns why the run must end now, or nil.
func (r *run) stopped(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("interrupted: %w", err)
	}
	return r.gaveUp
}

// pause waits until gap has passed since last.
func (r *run) pause(ctx context.Context, last time.Time, gap time.Duration) error {
	if err := r.stopped(ctx); err != nil {
		return err
	}
	if last.IsZero() {
		return nil
	}
	if left := gap - r.clock().Sub(last); left > 0 {
		if err := r.wait(ctx, left); err != nil {
			return fmt.Errorf("interrupted: %w", err)
		}
	}
	return nil
}

// observe updates one of the counts of errors in a row. Any answer resets it, and
// an interruption is not the remote's fault.
func (r *run) observe(ctx context.Context, err error, inARow *int, limit int) {
	if err == nil {
		*inARow = 0
		return
	}
	if ctx.Err() != nil {
		return
	}
	*inARow++
	if *inARow >= limit {
		r.gaveUp = fmt.Errorf("stopped after %d errors in a row, the last one: %w", *inARow, err)
	}
}

// isAnswer reports whether the catalogue answered: these errors tell something
// about the item asked for, and nothing about the health of the catalogue.
func isAnswer(err error) bool {
	return err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrSeriesTooLong)
}

// askCatalog makes one paced catalogue call.
func askCatalog[T any](ctx context.Context, r *run, call func() (T, error)) (T, error) {
	if err := r.pause(ctx, r.lastCatalog, catalogPause); err != nil {
		var zero T
		return zero, err
	}
	v, err := call()
	r.lastCatalog = r.clock()
	failure := err
	if isAnswer(err) {
		failure = nil
	}
	r.observe(ctx, failure, &r.failures.catalog, maxCatalogErrors)
	return v, err
}

// recall answers from the cache, or asks the catalogue and remembers its answer.
// Errors are never remembered.
func recall[T any](ctx context.Context, r *run, cache map[string]cached[T], asin string, memory time.Duration, call func() (T, error)) (T, error) {
	if hit, ok := cache[asin]; ok && r.clock().Sub(hit.At) < memory {
		switch {
		case hit.NotFound:
			return hit.Value, fmt.Errorf("%s: %w", asin, ErrNotFound)
		case hit.TooLong:
			return hit.Value, fmt.Errorf("%s: %w", asin, ErrSeriesTooLong)
		}
		return hit.Value, nil
	}
	v, err := askCatalog(ctx, r, call)
	if !isAnswer(err) {
		return v, err
	}
	cache[asin] = cached[T]{
		At: r.clock(), NotFound: errors.Is(err, ErrNotFound), TooLong: errors.Is(err, ErrSeriesTooLong), Value: v,
	}
	r.State.unsaved++
	if r.State.unsaved >= catalogBatch {
		if saveErr := r.State.saveCatalog(); saveErr != nil {
			r.gaveUp = saveErr
		}
	}
	return v, err
}

func (r *run) book(ctx context.Context, asin string) (release.Book, error) {
	if asin == "" {
		return release.Book{}, fmt.Errorf("book without ASIN: %w", ErrNotFound)
	}
	return recall(ctx, r, r.State.catalog.Books, asin, bookMemory, func() (release.Book, error) {
		b, err := r.Catalog.Book(ctx, asin)
		// The user can change this at any time: only the listings, which are
		// fresher, are trusted for it.
		b.Ignored = false
		return b, err
	})
}

func (r *run) series(ctx context.Context, asin string) (release.Series, error) {
	return recall(ctx, r, r.State.catalog.Series, asin, seriesMemory, func() (release.Series, error) {
		s, err := r.Catalog.Series(ctx, asin)
		if err != nil {
			s.Books = nil // never use part of a series
		}
		return s, err
	})
}

// search queries the trackers. One series name serves all its volumes, so the
// answers are kept for the length of the run.
func (r *run) search(ctx context.Context, title string, b release.Book) ([]release.Release, error) {
	key := searchKey{title, release.SearchAuthor(b)}
	if found, ok := r.searches[key]; ok {
		return found, nil
	}
	found, err := r.query(ctx, func() ([]release.Release, error) {
		return r.Downloader.Search(ctx, key.title, key.author, b.ASIN)
	})
	if err == nil {
		r.searches[key] = found
	}
	return found, err
}

// best picks the release of b among those that are not for another book.
func (r *run) best(found []release.Release, m release.Matcher, b release.Book, minSeeders int) (release.Release, bool) {
	taken := r.State.releasesOfOthers(b)
	free := slices.DeleteFunc(slices.Clone(found), func(rel release.Release) bool { return taken[titleKey(rel.Title)] })
	return release.Best(free, m, b, minSeeders, nil)
}

// query makes one paced tracker query. Trackers ban clients that ask too often.
func (r *run) query(ctx context.Context, call func() ([]release.Release, error)) ([]release.Release, error) {
	if err := r.pause(ctx, r.lastQuery, r.Options.SearchPause); err != nil {
		return nil, err
	}
	found, err := call()
	r.lastQuery = r.clock()
	r.observe(ctx, err, &r.failures.downloader, maxDownloaderErrors)
	return found, err
}
