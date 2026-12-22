package acquire

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"audiosort/internal/release"
)

const (
	sendPause = 20 * time.Second // between two sends
	// freshFor is how long a chosen release is sent without searching again.
	freshFor = time.Hour
	// uncertainPause leaves the downloader the time to show a request whose
	// creation was not confirmed, before trying again.
	uncertainPause = 10 * time.Minute
	// sendMinSeeders is lower than Options.MinSeeders: the book passed the
	// stricter test when it was queued.
	sendMinSeeders = 2
	// maxAttempts is how many refusals a book gets before it leaves the queue: a
	// request that is always refused must not be repeated forever.
	maxAttempts = 3
)

// SendReport is the result of SendQueue, one line per book except those simply
// waiting for room.
type SendReport struct {
	Sent      int
	Uncertain int // sends of this run without a confirmed answer
	Dropped   int // removed from the queue: owned, requested, excluded, refused, or no safe release left
	Errors    int
	Waiting   int // books still in the queue
	Active    int // requests downloading or processing, sends of this run included
	Lines     []Line
}

// SendQueue sends the queued books that fit in the downloader's capacity, M4B
// first, and returns without waiting for more room. The report covers what was
// done even when an error is returned. It needs the catalogue to tell apart the
// volumes that have the same title.
func (s *Service) SendQueue(ctx context.Context) (report SendReport, err error) {
	defer func() { report.Waiting = len(s.State.data.Queue) }()
	defer func() { err = errors.Join(err, s.State.saveCatalog()) }()

	r := s.newRun()
	have, err := r.snapshot(ctx)
	if err != nil {
		return report, err
	}
	report.Active = have.active
	q := &sender{run: r, have: have, report: &report}
	err = q.sendAll(ctx)
	return report, errors.Join(err, q.countRefusals())
}

type sender struct {
	*run
	have   *snapshot
	report *SendReport
	failed []string // ASINs of the books whose send failed in this run
}

func (q *sender) sendAll(ctx context.Context) error {
	var queue []Pending
	for _, p := range q.State.Pending() {
		wanted, err := q.stillWanted(ctx, p)
		if err != nil {
			return err
		}
		if wanted {
			queue = append(queue, p)
		}
	}
	for _, p := range sendingOrder(queue) {
		if err := q.stopped(ctx); err != nil {
			return err
		}
		if err := q.process(ctx, p); err != nil {
			return err
		}
	}
	return q.stopped(ctx)
}

func (q *sender) add(p Pending, outcome Outcome, reason string) {
	q.report.Lines = append(q.report.Lines, Line{Book: p.Book, Release: p.Release, Outcome: outcome, Reason: reason})
	q.logf("%s: %s", p.Book.Title, outcome)
}

// postpone leaves p in the queue because a remote failed. It returns an error
// only when the run must end at once.
func (q *sender) postpone(ctx context.Context, p Pending, err error) error {
	if ctx.Err() != nil {
		return q.stopped(ctx)
	}
	q.report.Errors++
	q.add(p, OutcomeError, err.Error())
	return nil
}

// drop takes p out of the queue and saves the state, with whatever the caller
// noted in it.
func (q *sender) drop(p Pending, outcome Outcome, reason string) error {
	if _, err := q.State.Remove(p.Book.ASIN); err != nil {
		return err
	}
	q.report.Dropped++
	q.add(p, outcome, reason)
	return nil
}

// stillWanted drops p when the book arrived or was requested since it was queued.
// This is also how a send that was uncertain turns out to have worked. It returns
// an error only when the run must end.
func (q *sender) stillWanted(ctx context.Context, p Pending) (bool, error) {
	reason, err := q.unwanted(ctx, q.have, p.Book)
	if err != nil {
		return false, q.postpone(ctx, p, err)
	}
	if reason == "" {
		return true, nil
	}
	if !p.UncertainSince.IsZero() {
		q.State.markSent(p, p.UncertainSince)
	}
	return false, q.drop(p, OutcomeOwned, reason)
}

// sendingOrder puts the M4B first, since they need no conversion. The books
// whose last send failed go last: a request that the downloader keeps refusing
// must not hold back the others.
func sendingOrder(queue []Pending) []Pending {
	rank := func(p Pending) int {
		n := 0
		if !isM4B(p.Release) {
			n++
		}
		if !p.UncertainSince.IsZero() {
			n += 2
		}
		return n
	}
	slices.SortStableFunc(queue, func(a, b Pending) int { return cmp.Compare(rank(a), rank(b)) })
	return queue
}

// isM4B trusts the title when the format is unknown, as in the feed.
func isM4B(rel release.Release) bool {
	if rel.Format == "" {
		return slices.Contains(strings.Fields(release.Normalize(rel.Title)), "m4b")
	}
	return strings.EqualFold(rel.Format, "M4B")
}

// hasRoom reports whether the downloader can take rel now.
func (q *sender) hasRoom(rel release.Release) bool {
	limit := q.Options.MaxActive
	if !isM4B(rel) {
		limit = min(limit, q.Options.MaxActiveMP3)
	}
	return q.report.Active < limit
}

// process sends p if it can go now. It returns an error only when the run must
// end; anything else is a line in the report.
func (q *sender) process(ctx context.Context, p Pending) error {
	if !q.hasRoom(p.Release) {
		return nil
	}
	if !p.UncertainSince.IsZero() {
		if ok, err := q.mayRetry(ctx, p); err != nil || !ok {
			return err
		}
	}
	if err := q.pause(ctx, q.lastSend, sendPause); err != nil {
		return err
	}
	request, stuck := q.have.stuck[p.Book.ASIN]
	taken := q.State.releasesOfOthers(p.Book)[titleKey(p.Release.Title)]
	if p.FromFeed || stuck || taken || q.clock().Sub(p.FoundAt) > freshFor {
		ok, err := q.refresh(ctx, &p, request.ID)
		if err != nil || !ok || !q.hasRoom(p.Release) {
			return err
		}
	}
	return q.send(ctx, p, request.ID)
}

// mayRetry decides whether a book whose last send is unconfirmed can be sent
// again. What counts is that the requests were read long enough after that send
// to show it, so they are read again when the start of the run was too early.
func (q *sender) mayRetry(ctx context.Context, p Pending) (bool, error) {
	if p.UncertainSince.After(q.clock()) {
		p.UncertainSince = q.clock() // the clock was wrong that day: wait from now on
		q.State.put(p)
		if err := q.State.save(); err != nil {
			return false, err
		}
	}
	if q.clock().Sub(p.UncertainSince) < uncertainPause {
		q.add(p, OutcomeUncertain, "sent less than 10 minutes ago without a confirmed answer, waiting")
		return false, nil
	}
	if q.have.readAt.Sub(p.UncertainSince) < uncertainPause {
		if err := q.readRequests(ctx, q.have); err != nil {
			return false, q.postpone(ctx, p, err)
		}
		if ok, err := q.stillWanted(ctx, p); err != nil || !ok {
			return false, err
		}
	}
	if p.Attempts >= maxAttempts {
		q.State.data.Searched[p.Book.ASIN] = q.clock()
		return false, q.drop(p, OutcomeError, fmt.Sprintf("given up after %d failed attempts", p.Attempts))
	}
	return true, nil
}

// refresh searches again and picks the best release of the moment. It reports
// whether p has one. requestID is empty for a book without a request.
func (q *sender) refresh(ctx context.Context, p *Pending, requestID string) (bool, error) {
	var found []release.Release
	var err error
	if requestID == "" {
		found, err = q.search(ctx, p.SearchTitle, p.Book)
	} else {
		found, err = q.query(ctx, func() ([]release.Release, error) {
			return q.Downloader.SearchRequest(ctx, requestID, p.SearchTitle)
		})
	}
	if err != nil {
		return false, q.postpone(ctx, *p, fmt.Errorf("searching again: %w", err))
	}

	best, ok := q.best(found, p.Matcher, p.Book, sendMinSeeders)
	if !ok {
		q.State.data.Searched[p.Book.ASIN] = q.clock()
		return false, q.drop(*p, OutcomeNotFound, "no safe release any more")
	}
	p.Release, p.FoundAt, p.FromFeed = best, q.clock(), false
	q.State.put(*p)
	return true, q.State.save()
}

// send hands p to the downloader. The attempt is recorded first and erased once
// confirmed, so that an error, an interruption or a crash in between leaves the
// book marked as uncertain instead of sending it twice.
func (q *sender) send(ctx context.Context, p Pending, requestID string) error {
	if err := q.stopped(ctx); err != nil {
		return err
	}
	p.UncertainSince = q.clock()
	q.State.put(p)
	if err := q.State.save(); err != nil {
		return err
	}

	var err error
	if requestID == "" {
		err = q.Downloader.Submit(ctx, p.Book, p.Release)
	} else {
		err = q.Downloader.Reassign(ctx, requestID, p.Release)
	}
	q.lastSend = q.clock()
	q.observe(ctx, err, &q.failures.send, maxDownloaderErrors)
	q.report.Active++ // it may have gone through, even after an error
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, ErrUnavailable) {
			q.failed = append(q.failed, p.Book.ASIN)
		}
		q.report.Uncertain++
		q.add(p, OutcomeUncertain, err.Error())
		return nil
	}
	q.State.markSent(p, q.lastSend)
	if _, err := q.State.Remove(p.Book.ASIN); err != nil {
		return errors.Join(fmt.Errorf("%s was sent", p.Book.Title), err)
	}
	q.report.Sent++
	q.add(p, OutcomeSent, "")
	return nil
}

// countRefusals counts an attempt against the books that failed in this run.
// Attempts are for books that the downloader refuses: when it accepted nothing
// and the run had to give up, it is the one that is down.
func (q *sender) countRefusals() error {
	if len(q.failed) == 0 || q.report.Sent == 0 && q.gaveUp != nil {
		return nil
	}
	for _, asin := range q.failed {
		if i := q.State.index(asin); i >= 0 {
			q.State.data.Queue[i].Attempts++
		}
	}
	return q.State.save()
}
