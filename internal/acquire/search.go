package acquire

import (
	"context"
	"errors"

	"audiosort/internal/release"
)

// SearchReport is the result of Search, one line per book examined.
type SearchReport struct {
	Searched int // books looked up on the trackers
	Queued   int
	NotFound int
	Unsafe   int // title too close to the series name to be searched safely
	Errors   int
	Lines    []Line
}

func (rep *SearchReport) add(l Line) {
	rep.Lines = append(rep.Lines, l)
	switch l.Outcome {
	case OutcomeQueued:
		rep.Queued++
	case OutcomeNotFound:
		rep.NotFound++
	case OutcomeUnsafe:
		rep.Unsafe++
	case OutcomeError:
		rep.Errors++
	}
}

// Search looks for a safe release for each candidate, one tracker query at a
// time, and puts what it finds in the queue. It stops after limit books searched.
// The state is saved after every book: an interruption loses nothing. The report
// covers what was done even when an error is returned.
func (s *Service) Search(ctx context.Context, candidates []Candidate, limit int) (SearchReport, error) {
	var report SearchReport
	r := s.newRun()
	s.State.forget(s.clock())
	total := min(len(candidates), max(limit, 0))
	for _, c := range candidates {
		if report.Searched >= limit {
			break
		}
		if err := r.stopped(ctx); err != nil {
			return report, err
		}
		if s.State.queued(c.Book) {
			continue
		}
		matcher, ok := release.NewMatcher(c.Book, c.Series, c.Siblings)
		if !ok {
			report.add(Line{Book: c.Book, Outcome: OutcomeUnsafe, Reason: "the title is just the series name, nothing safe to search"})
			continue
		}

		p, err := r.find(ctx, c, matcher)
		if err != nil && ctx.Err() != nil {
			return report, r.stopped(ctx)
		}
		report.Searched++
		line := Line{Book: c.Book, Release: p.Release, Outcome: OutcomeQueued}
		switch {
		case err != nil:
			line.Outcome, line.Reason = OutcomeError, err.Error()
		case p.FoundAt.IsZero():
			line.Outcome, line.Reason = OutcomeNotFound, "nothing safe on the trackers"
			s.State.data.Searched[c.Book.ASIN] = s.clock()
		default:
			delete(s.State.data.Searched, c.Book.ASIN)
			s.State.put(p)
		}
		report.add(line)
		s.logf("[%d/%d] %s: %s", report.Searched, total, c.Book.Title, line.Outcome)
		if line.Outcome != OutcomeError {
			if err := s.State.save(); err != nil {
				return report, err
			}
		}
	}
	return report, r.stopped(ctx)
}

// find searches the series name first, because one query then serves all the
// volumes, and the title next. It returns a zero Pending when neither gives a
// safe release, and an error when that cannot be concluded.
func (r *run) find(ctx context.Context, c Candidate, m release.Matcher) (Pending, error) {
	var errs error
	for _, title := range []string{c.Series, release.SearchTitle(c.Book)} {
		if title == "" {
			continue
		}
		found, err := r.search(ctx, title, c.Book)
		if err != nil {
			errs = errors.Join(errs, err)
			if r.stopped(ctx) != nil {
				break
			}
			continue
		}
		if best, ok := r.best(found, m, c.Book, r.Options.MinSeeders); ok {
			return Pending{Book: c.Book, Matcher: m, SearchTitle: title, Release: best, FoundAt: r.clock()}, nil
		}
	}
	return Pending{}, errs
}
