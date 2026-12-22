package acquire

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"audiosort/internal/release"
)

const (
	// latestMinSeeders is lower than for a search: new releases have had little
	// time to gather seeders.
	latestMinSeeders = 2
	// latestHits is how many catalogue results are compared to a release.
	latestHits = 6
)

// LatestOptions: Queue puts the matches in the queue and remembers the releases
// examined; All examines again the releases already seen.
type LatestOptions struct {
	Queue, All bool
}

// LatestReport is the result of Latest, one line per release examined.
type LatestReport struct {
	Listed   int // releases in the feed
	New      int // releases to examine
	Matched  int // books found, put in the queue with LatestOptions.Queue
	Owned    int // books already there, on their way or excluded
	NotFound int // releases matching no book of the catalogue
	Skipped  int // packs and releases without enough seeders
	Errors   int
	Lines    []Line // plus one without release when part of the feed failed
}

func (rep *LatestReport) add(l Line) {
	rep.Lines = append(rep.Lines, l)
	switch l.Outcome {
	case OutcomeMatched, OutcomeQueued:
		rep.Matched++
	case OutcomeOwned:
		rep.Owned++
	case OutcomeNotFound:
		rep.NotFound++
	case OutcomeSkipped:
		rep.Skipped++
	case OutcomeError:
		rep.Errors++
	}
}

// Latest recognizes the books behind the newest tracker releases. Without
// LatestOptions.Queue it changes nothing but the catalogue cache. The report
// covers what was done even when an error is returned.
func (s *Service) Latest(ctx context.Context, opts LatestOptions) (report LatestReport, err error) {
	defer func() { err = errors.Join(err, s.State.saveCatalog()) }()

	r := s.newRun()
	have, err := r.snapshot(ctx)
	if err != nil {
		return report, err
	}
	releases, err := s.Feed.Latest(ctx)
	if err != nil {
		err = fmt.Errorf("reading the latest releases: %w", err)
		if len(releases) == 0 {
			return report, err
		}
		report.add(Line{Outcome: OutcomeError, Reason: err.Error()}) // some trackers answered
	}
	report.Listed = len(releases)
	s.State.forget(s.clock())
	if !opts.All {
		releases = slices.DeleteFunc(slices.Clone(releases), func(rel release.Release) bool {
			_, seen := s.State.data.Seen[releaseKey(rel)]
			return seen
		})
	}
	report.New = len(releases)

	for i, rel := range releases {
		if err := r.stopped(ctx); err != nil {
			return report, err
		}
		line, matcher := r.examine(ctx, rel, have)
		if line.Outcome == OutcomeError && ctx.Err() != nil {
			return report, r.stopped(ctx)
		}
		if line.Outcome == OutcomeMatched {
			// A second release of the same book is not a second book.
			have.add(line.Book, "already matched by another release")
			if opts.Queue {
				line.Outcome = OutcomeQueued
				s.State.put(Pending{
					Book: line.Book, Matcher: matcher, SearchTitle: release.SearchTitle(line.Book),
					Release: rel, FoundAt: s.clock(), FromFeed: true,
				})
			}
		}
		report.add(line)
		s.logf("[%d/%d] %s: %s", i+1, len(releases), rel.Title, line.Outcome)
		// A release short of seeders is often just young: look at it again next time.
		if opts.Queue && line.Outcome != OutcomeError && !tooFewSeeders(rel) {
			s.State.data.Seen[releaseKey(rel)] = seenRelease{At: s.clock(), Title: rel.Title}
			if err := s.State.save(); err != nil {
				return report, err
			}
		}
	}
	return report, r.stopped(ctx)
}

func tooFewSeeders(rel release.Release) bool {
	return rel.Seeders < latestMinSeeders
}

// releaseKey identifies a release from one run to the next. It is a hash because
// a GUID can hold an API key, which has no place in the state file.
func releaseKey(rel release.Release) string {
	sum := sha256.Sum256([]byte(cmp.Or(rel.GUID, rel.Title)))
	return hex.EncodeToString(sum[:16])
}

// examine finds the book behind a release and whether it is wanted.
func (r *run) examine(ctx context.Context, rel release.Release, have *snapshot) (Line, release.Matcher) {
	line := Line{Release: rel}
	var none release.Matcher
	switch {
	case release.IsPack(rel.Title):
		line.Outcome, line.Reason = OutcomeSkipped, "pack or complete edition"
		return line, none
	case tooFewSeeders(rel):
		line.Outcome, line.Reason = OutcomeSkipped, fmt.Sprintf("fewer than %d seeders", latestMinSeeders)
		return line, none
	}
	if b, ok := r.State.holder(rel); ok {
		line.Book, line.Outcome, line.Reason = b, OutcomeOwned, "this release is already queued or sent"
		return line, none
	}

	b, matcher, reason, err := r.identify(ctx, rel)
	switch {
	case err != nil:
		line.Outcome, line.Reason = OutcomeError, err.Error()
		return line, none
	case reason != "":
		line.Outcome, line.Reason = OutcomeNotFound, reason
		return line, none
	}
	line.Book = b
	line.Reason, err = r.unwanted(ctx, have, b)
	switch {
	case err != nil:
		line.Outcome, line.Reason = OutcomeError, err.Error()
	case line.Reason != "":
		line.Outcome = OutcomeOwned
	case r.State.queued(b):
		line.Outcome, line.Reason = OutcomeOwned, "already in the queue"
	default:
		line.Outcome = OutcomeMatched
	}
	return line, matcher
}

// fit is a catalogue book whose title is in the release.
type fit struct {
	book    release.Book
	matcher release.Matcher
	// At most one of these is set, when the book could not be checked.
	doubt string // it never will be
	err   error  // the catalogue failed
}

func (f fit) checked() bool { return f.doubt == "" && f.err == nil }

// identify looks the release up in the catalogue, with its volume number and
// then without, and returns the book that fits it best. When there is none it
// says why, or returns an error if that cannot be concluded.
func (r *run) identify(ctx context.Context, rel release.Release) (b release.Book, m release.Matcher, reason string, err error) {
	var fits []fit
	compared := make(map[string]bool)
	withVolume, withoutVolume := release.CleanTitle(rel.Title)
	for _, query := range slices.Compact([]string{withVolume, withoutVolume}) {
		if query == "" {
			continue
		}
		hits, err := askCatalog(ctx, r, func() ([]release.Book, error) { return r.Catalog.SearchBooks(ctx, query) })
		if err != nil {
			return b, m, "", err
		}
		for _, hit := range hits[:min(len(hits), latestHits)] {
			if hit.Ignored || compared[hit.ASIN] {
				continue
			}
			compared[hit.ASIN] = true
			if f, ok := r.compare(ctx, rel, hit); ok {
				fits = append(fits, f)
			}
			if err := r.stopped(ctx); err != nil {
				return b, m, "", err
			}
		}
	}
	best, reason, err := bestFit(fits)
	return best.book, best.matcher, reason, err
}

// compare checks one catalogue search result against the release.
func (r *run) compare(ctx context.Context, rel release.Release, hit release.Book) (fit, bool) {
	b, err := r.book(ctx, hit.ASIN)
	switch {
	case errors.Is(err, ErrNotFound):
		return fit{}, false
	case err != nil:
		return fit{book: hit, err: err}, mayBe(rel, hit)
	case !r.rightEdition(b):
		return fit{}, false
	case b.SeriesASIN == "":
		m, ok := release.Identify(rel, b, nil)
		return fit{book: b, matcher: m}, ok
	}
	// Without the other volumes a neighbour could be taken for this book.
	series, err := r.series(ctx, b.SeriesASIN)
	switch {
	case errors.Is(err, ErrNotFound):
		return fit{}, false
	case errors.Is(err, ErrSeriesTooLong):
		doubt := fmt.Sprintf("could be %q, but its series has %v", b.Title, ErrSeriesTooLong)
		return fit{book: b, doubt: doubt}, mayBe(rel, b)
	case err != nil:
		return fit{book: b, err: err}, mayBe(rel, b)
	}
	m, ok := release.Identify(rel, b, &series)
	return fit{book: b, matcher: m}, ok
}

// mayBe reports whether rel can be b, for a book that could not be checked. Too
// little is known to say yes, but enough to say no.
func mayBe(rel release.Release, b release.Book) bool {
	if b.Title == "" || b.Author == "" {
		return true // a search result without details
	}
	m, ok := release.NewMatcher(b, b.Series, nil)
	return ok && m.Match(rel.Title)
}

// bestFit chooses the book with the most title words, then with the longest
// title: a release of "The Garden of Clocks" fits "The Garden" too. It takes none
// when two different books are equally good.
func bestFit(fits []fit) (best fit, reason string, err error) {
	if len(fits) == 0 {
		return fit{}, "no book of the catalogue matches", nil
	}
	rank := func(a, b fit) int {
		return cmp.Or(
			cmp.Compare(len(release.Words(a.book.Title)), len(release.Words(b.book.Title))),
			cmp.Compare(len(titleKey(a.book.Title)), len(titleKey(b.book.Title))),
		)
	}
	best = fits[0]
	for _, f := range fits[1:] {
		if c := rank(f, best); c > 0 || c == 0 && !best.checked() && f.checked() {
			best = f
		}
	}
	for _, f := range fits {
		if rank(f, best) != 0 || sameBook(f.book, best.book) {
			continue
		}
		if f.err != nil {
			return fit{}, "", f.err
		}
		return fit{}, fmt.Sprintf("%q and %q match equally well", best.book.Title, f.book.Title), nil
	}
	return best, best.doubt, best.err
}
