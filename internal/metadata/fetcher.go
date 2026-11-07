package metadata

import (
	"context"
	"fmt"
	"strings"

	"audiosort/internal/cache"
	"audiosort/pkg/models"
)

// Fetcher orchestrates metadata retrieval from multiple sources
type Fetcher struct {
	sources []MetadataSource
	cache   *cache.Store
}

// NewFetcher creates a new metadata fetcher with the given sources and cache.
// Sources are preferred in slice order (callers pass the user's configured
// order); the cache may be nil.
func NewFetcher(sources []MetadataSource, cacheStore *cache.Store) *Fetcher {
	return &Fetcher{
		sources: sources,
		cache:   cacheStore,
	}
}

// sourceAnswer is what one source's goroutine reports back.
type sourceAnswer struct {
	index int
	books []models.BookMetadata
	err   error
}

// Fetch retrieves metadata for the given query.
//
// The cache is checked first. On a miss every source is queried concurrently
// and the best candidate wins: the one matching the most query words (title,
// authors, narrators, series, year), then the one from the earliest source,
// then the source's own ranking. Results without a title are ignored. A
// source that fails, times out or panics does not prevent the others from
// answering.
//
// Fetch returns as soon as the winner can no longer be beaten (it matches
// every query word and every source ahead of it has answered); the sources
// still running are then cancelled. When no source has a result, the error
// wraps models.ErrNoMetadataFound and, if any, the sources' errors.
func (f *Fetcher) Fetch(ctx context.Context, query string) (*models.BookMetadata, error) {
	if strings.TrimSpace(query) == "" {
		return nil, models.ErrNoMetadataFound
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Check cache first
	if f.cache != nil {
		if cached, ok := f.cache.GetMetadata(query); ok {
			result := cached.Metadata
			return &result, nil
		}
	}

	if len(f.sources) == 0 {
		return nil, models.ErrNoMetadataFound
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // stops the sources that are still running once we return

	// Buffered so a goroutine never blocks after Fetch has returned.
	answers := make(chan sourceAnswer, len(f.sources))
	for i, src := range f.sources {
		go func() {
			a := sourceAnswer{index: i}
			defer func() {
				if r := recover(); r != nil {
					a.books, a.err = nil, fmt.Errorf("source #%d (%T): panic: %v", i, src, r)
				}
				answers <- a
			}()
			a.books, a.err = src.Search(ctx, query)
		}()
	}

	queryWords := uniqueWords(query)
	answered := make([]bool, len(f.sources))
	errs := make([]error, len(f.sources)) // by source index, for a stable message
	var (
		best    candidate
		hasBest bool
	)

	for pending := len(f.sources); pending > 0; pending-- {
		var a sourceAnswer
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case a = <-answers:
		}

		answered[a.index] = true
		if a.err != nil {
			errs[a.index] = a.err
			continue
		}
		for rank, book := range a.books {
			if strings.TrimSpace(book.Title) == "" {
				continue
			}
			c := candidate{book: book, matched: matchedWords(queryWords, book), source: a.index, rank: rank}
			if !hasBest || c.betterThan(best) {
				best, hasBest = c, true
			}
		}

		if hasBest && best.matched == len(queryWords) && allAnswered(answered[:best.source]) {
			break // nothing still running can beat it
		}
	}

	if !hasBest {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var failed sourceErrors
		for _, err := range errs {
			if err != nil {
				failed = append(failed, err)
			}
		}
		if len(failed) > 0 {
			return nil, fmt.Errorf("%w: %w", models.ErrNoMetadataFound, failed)
		}
		return nil, models.ErrNoMetadataFound
	}

	result := best.book
	if f.cache != nil {
		_ = f.cache.SetMetadata(query, result)
	}
	return &result, nil
}

// sourceErrors combines the errors of every failed source on a single line
// (errors.Join would use newlines, which break one-line UI error displays)
// while keeping each one reachable through errors.Is/As.
type sourceErrors []error

func (e sourceErrors) Error() string {
	msgs := make([]string, len(e))
	for i, err := range e {
		msgs[i] = err.Error()
	}
	return strings.Join(msgs, "; ")
}

func (e sourceErrors) Unwrap() []error { return e }

func allAnswered(answered []bool) bool {
	for _, a := range answered {
		if !a {
			return false
		}
	}
	return true
}
