package acquire

import (
	"context"
	"strings"
	"time"

	"audiosort/internal/release"
)

// Options are the user's rules.
type Options struct {
	Language           string // language code or name ("fr", "pt-BR", "french")
	MinSeeders         int
	MinDurationMinutes int
	MaxSeriesVolumes   int // longer series are skipped
	MaxActive          int // no send once this many requests download or process
	MaxActiveMP3       int // same, for releases that must be re-encoded to M4B
	SearchPause        time.Duration
	Exclude            []string // ASINs never to acquire
}

// Service finds, chooses and sends the missing books. State must be open; the
// clients a method does not use may be nil.
type Service struct {
	Library    Library
	Catalog    Catalog
	Downloader Downloader
	Feed       Feed
	State      *State
	Options    Options
	// Log receives progress while a run is under way. Everything that matters is
	// also in the reports. It may be nil.
	Log func(format string, args ...any)

	// now and sleep are replaced by tests; nil means the real clock.
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error
}

// Outcome is what happened to a book or a release during a run.
type Outcome string

const (
	OutcomeQueued    Outcome = "queued"        // a safe release is waiting to be sent
	OutcomeMatched   Outcome = "matched"       // recognized, but nothing was changed
	OutcomeNotFound  Outcome = "not found"     // nothing safe on the trackers, or not in the catalogue
	OutcomeUnsafe    Outcome = "unsafe"        // nothing distinctive enough to search for
	OutcomeSkipped   Outcome = "skipped"       // release not worth examining
	OutcomeOwned     Outcome = "already there" // owned, requested, queued or excluded
	OutcomeSent      Outcome = "sent"          // accepted by the downloader
	OutcomeUncertain Outcome = "uncertain"     // sent, but nobody knows whether it went through
	OutcomeError     Outcome = "error"         // a remote failed, nothing was concluded
)

// Line is the result for one book. Book or Release is zero when there is none.
type Line struct {
	Book    release.Book
	Release release.Release
	Outcome Outcome
	Reason  string // may be empty
}

func (s *Service) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log(format, args...)
	}
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Service) wait(ctx context.Context, d time.Duration) error {
	if s.sleep != nil {
		return s.sleep(ctx, d)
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

// rightEdition reports whether b is unabridged and in the wanted language. An
// unknown language is not the wanted one.
func (s *Service) rightEdition(b release.Book) bool {
	return sameLanguage(s.Options.Language, b.Language) && !strings.EqualFold(b.FormatType, "abridged")
}

// sameLanguage compares two languages written as codes or names, regions aside.
func sameLanguage(a, b string) bool {
	code := release.LanguageCode(a)
	return code != "" && code == release.LanguageCode(b)
}
