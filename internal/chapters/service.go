package chapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	// lookupPause spaces the lookups of official chapters: they end up on a free
	// public service.
	lookupPause = time.Second
	// officialMemory is how long a book without official chapters is left alone.
	officialMemory = 30 * 24 * time.Hour
	progressEvery  = 50
)

// Service cleans the chapters of a library.
type Service struct {
	Server Server
	// StateDir holds the memory of past runs and the original chapters.
	StateDir string
	// Region is the Audible region of the official chapters ("fr", "us"...).
	Region string
	// Language names the chapters of the books that have no language of their own
	// ("fr", "English"...). Empty means French.
	Language string
	// LibraryDir is where this machine sees the library folder of the server. It
	// is only needed to rename files and to repair.
	LibraryDir string
	// Log receives progress and warnings. It may be nil.
	Log func(format string, args ...any)

	// Tests replace these.
	now  func() time.Time
	wait func(ctx context.Context, d time.Duration) error
	disk func(book *os.Root) disk
}

// run is one call to Run or Restore.
type run struct {
	Service
	opts    RunOptions
	store   *store
	library *os.Root // nil without a library folder
	report  Report
	lookups int
	// Books that a renaming left halfway. The next run looks at their chapters.
	halfway map[string]bool
	shared  map[string]bool // paths of books that are in two library folders
}

func (s *Service) start(opts RunOptions) (*run, error) {
	r := &run{Service: *s, opts: opts, report: Report{Applied: opts.Apply}, halfway: make(map[string]bool)}
	if r.Log == nil {
		r.Log = func(string, ...any) {}
	}
	if r.now == nil {
		r.now = time.Now
	}
	if r.wait == nil {
		r.wait = sleep
	}
	if r.disk == nil {
		r.disk = func(book *os.Root) disk { return book }
	}
	needLibrary := opts.RenameFiles || opts.Repair
	if needLibrary && s.LibraryDir == "" {
		return r, errors.New("renaming files and repairing need the path of the library folder")
	}
	st, err := openStore(s.StateDir, opts.Apply)
	if err != nil {
		return r, err
	}
	r.store = st
	if s.LibraryDir != "" {
		r.library, err = os.OpenRoot(s.LibraryDir)
		if err != nil && needLibrary {
			r.close()
			return r, fmt.Errorf("opening the library folder: %w", err)
		}
		if err != nil {
			r.Log("opening the library folder: %v", err)
		}
	}
	return r, nil
}

func (r *run) close() {
	r.store.close()
	if r.library != nil {
		_ = r.library.Close()
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Run cleans the chapters of the library, or shows what it would do. A book that
// fails is in the report and does not stop the others. An error means that the
// run stopped; the report then holds what was done before.
func (s *Service) Run(ctx context.Context, opts RunOptions) (Report, error) {
	r, err := s.start(opts)
	if err != nil {
		return r.report, err
	}
	defer r.close()
	return r.report, r.all(ctx)
}

func (r *run) all(ctx context.Context) error {
	items, err := r.list(ctx)
	if err != nil {
		return err
	}
	if err := r.finishRenames(ctx, items); err != nil {
		return err
	}
	if items, err = r.listAgain(ctx, items, len(r.report.Books) > 0); err != nil {
		return err
	}
	if r.opts.Repair {
		if err := r.repair(ctx, items); err != nil {
			return err
		}
		if items, err = r.listAgain(ctx, items, len(r.report.Repairs) > 0); err != nil {
			return err
		}
	}
	if id := r.opts.ItemID; id != "" {
		items = slices.DeleteFunc(items, func(it ItemSummary) bool { return it.ID != id })
		if len(items) == 0 {
			return fmt.Errorf("no book %q in the library", id)
		}
	}
	fetched := 0
	for i, it := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.halfway[it.ID] {
			continue // in the report already
		}
		if it.Missing {
			if r.opts.ItemID != "" {
				r.skip(it.ID, it.Title, "its files are missing")
			}
			continue
		}
		r.report.Checked++
		if r.opts.ItemID == "" && r.settled(it) {
			r.report.Unchanged++
			continue
		}
		if fetched++; fetched%progressEvery == 0 {
			r.Log("%d of %d books looked at", i, len(items))
		}
		if err := r.book(ctx, it); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) list(ctx context.Context) ([]ItemSummary, error) {
	items, err := r.Server.Items(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the library: %w", err)
	}
	r.shared = make(map[string]bool)
	folders := make(map[string]string, len(items))
	for _, it := range items {
		if first, seen := folders[it.RelPath]; seen && first != it.FolderID {
			r.shared[it.RelPath] = true
		}
		folders[it.RelPath] = it.FolderID
	}
	return items, nil
}

// listAgain refreshes the listing when the server may have changed since.
func (r *run) listAgain(ctx context.Context, items []ItemSummary, changed bool) ([]ItemSummary, error) {
	if !changed || !r.opts.Apply {
		return items, nil
	}
	return r.list(ctx)
}

// settled reports whether nothing is left to do for a book, judging by the
// listing alone. This is what makes a run every few minutes cheap.
func (r *run) settled(it ItemSummary) bool {
	b, known := r.store.data.Books[it.ID]
	if !known || b.Restored {
		return known
	}
	return b.Files == it.NumAudioFiles && b.Chapters == it.NumChapters && !r.officialDue(b) &&
		(b.FilesNamed || !r.opts.RenameFiles || it.NumAudioFiles < 2)
}

// officialDue reports whether the official chapters are worth asking for.
func (r *run) officialDue(b bookState) bool {
	if b.Official == officialApplied || b.Official == officialKept || b.Official == officialRefused {
		return false
	}
	return r.now().Sub(b.CheckedAt) >= officialMemory
}

func (r *run) add(b BookReport) { r.report.Books = append(r.report.Books, b) }

func (r *run) skip(id, title, reason string) {
	r.add(BookReport{ID: id, Title: title, Outcome: Skipped, Reason: reason})
}

// fail records the failure of a book. When the run was cancelled the book is not
// to blame, and the error stops the run.
func (r *run) fail(ctx context.Context, b BookReport, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	b.Outcome, b.Reason = Failed, err.Error()
	r.add(b)
	return nil
}

// plan is what a book should look like.
type plan struct {
	item     Item
	chapters []Chapter
	moves    []move
	files    bookFiles
	changed  time.Time // last change in the folder of the book
	next     bookState
}

func (r *run) book(ctx context.Context, sum ItemSummary) error {
	item, err := r.Server.Item(ctx, sum.ID)
	if err != nil {
		return r.fail(ctx, BookReport{ID: sum.ID, Title: sum.Title}, err)
	}
	if item.Missing {
		r.skip(sum.ID, item.Title, "its files are missing")
		return nil
	}
	rep := BookReport{ID: sum.ID, Title: item.Title, Before: len(item.Chapters)}
	// The listing can be older than the book: only the book tells what it is now.
	old := r.store.data.Books[sum.ID]
	sameFiles := r.opts.ItemID == "" && old.Files == len(item.AudioFiles)
	p := plan{item: item}
	d := draft{item: item, fallback: r.Language, keep: sameFiles && old.Chapters == len(item.Chapters)}
	if files := playingFiles(item); chaptersFromFiles(files) {
		d.files = files
		reason, err := r.lookAtFiles(ctx, &d, &p)
		if err != nil {
			return err
		}
		if reason != "" {
			r.skip(sum.ID, item.Title, reason)
			return nil
		}
		if follows(item.Chapters, d.files) && !slices.Contains(d.raw(titlesOf(item.Chapters)), false) {
			d.keep = false // the server made its own chapters again
		}
	}
	p.next.Files = len(p.item.AudioFiles)
	p.next.FilesNamed = r.opts.RenameFiles || sameFiles && old.FilesNamed

	var lookup error
	// When the server made its own chapters again, the official ones are lost.
	if sameFiles && d.keep && !r.officialDue(old) {
		p.next.Official, p.next.CheckedAt, p.next.Shorter = old.Official, old.CheckedAt, old.Shorter
	} else if p.item.Duration > 0 {
		var status string
		if d.official, status, lookup = r.official(ctx, p.item); lookup == nil {
			p.next.Official, p.next.CheckedAt = status, r.now()
			p.next.Shorter = d.official != nil && shorter(*d.official, p.item.Duration)
		}
	}
	done := d.decide()
	p.chapters, rep.Official = done.chapters, done.replaced
	if done.official != "" {
		p.next.Official = done.official
	}
	if done.targets != nil && !p.next.Shorter {
		p.moves = newMoves(d.files, done.targets)
	}
	if len(p.moves) > 0 && r.now().Sub(p.changed) < settleTime {
		r.skip(sum.ID, item.Title, "its folder changed less than 10 minutes ago")
		return nil
	}
	p.next.Chapters = len(p.chapters)
	rep.describe(p)
	rep.Reason = p.next.Official
	if p.next.Shorter && r.opts.RenameFiles {
		rep.Reason += ", files may be missing so they keep their names"
	}
	if lookup != nil {
		rep.Reason = fmt.Sprintf("looking up the official chapters: %v", lookup)
		if ctx.Err() != nil {
			return r.fail(ctx, rep, lookup)
		}
	}
	return r.carryOut(ctx, p, rep, lookup)
}

// carryOut applies the plan, or only reports it in a dry run.
func (r *run) carryOut(ctx context.Context, p plan, rep BookReport, lookup error) error {
	write := !sameChapters(p.item.Chapters, p.chapters)
	switch {
	case !write && len(p.moves) == 0:
		if lookup != nil {
			rep.Outcome = Failed
			r.add(rep)
		} else {
			r.report.Unchanged++
			if r.opts.ItemID != "" {
				rep.Outcome = Unchanged
				r.add(rep)
			}
		}
	case !r.opts.Apply:
		rep.Outcome = Proposed
		r.add(rep)
	default:
		if err := r.backUp(p.item); err != nil {
			return err // it would be the same for the next book
		}
		if len(p.moves) > 0 {
			// The server may make its own chapters again from the new names, so the
			// chapters are part of the renaming.
			if err := r.renameBook(p.files, p.moves, p.item.Chapters, p.chapters); err != nil {
				return r.fail(ctx, rep, fmt.Errorf("renaming the files: %w", err))
			}
			if err := r.finishRename(ctx, rep.ID); err != nil {
				return r.fail(ctx, rep, err)
			}
		} else if err := r.Server.SetChapters(ctx, rep.ID, p.chapters); err != nil {
			return r.fail(ctx, rep, fmt.Errorf("setting the chapters: %w", err))
		}
		rep.Outcome = Applied
		r.add(rep)
	}
	if !r.opts.Apply {
		return nil
	}
	return r.store.setBook(rep.ID, p.next)
}

func (r *run) backUp(item Item) error {
	return r.store.addBackup(backup{ID: item.ID, Title: item.Title, At: r.now(),
		Duration: item.Duration, Chapters: item.Chapters})
}

// official returns the official chapters of a book, or nil and the reason why it
// has none.
func (r *run) official(ctx context.Context, item Item) (*OfficialChapters, string, error) {
	asin := strings.ToUpper(strings.TrimSpace(item.ASIN))
	if !asinPattern.MatchString(asin) {
		return nil, officialNoASIN, nil
	}
	if r.lookups++; r.lookups > 1 {
		if err := r.wait(ctx, lookupPause); err != nil {
			return nil, "", err
		}
	}
	o, err := r.Server.OfficialChapters(ctx, asin, r.Region)
	if err != nil {
		return nil, "", err
	}
	return &o, "", nil
}

// describe fills in what changes.
func (b *BookReport) describe(p plan) {
	b.After = len(p.chapters)
	b.Changed, b.Samples = compare(titlesOf(p.item.Chapters), titlesOf(p.chapters))
	var from, to []string
	for _, m := range p.moves {
		from, to = append(from, m.From), append(to, m.To)
	}
	b.FilesRenamed, b.FileSamples = compare(from, to)
}

// compare counts the differences and returns the first three and the last one.
func compare(before, after []string) (int, []Sample) {
	at := func(list []string, i int) string {
		if i < len(list) {
			return list[i]
		}
		return ""
	}
	var out []Sample
	n := 0
	for i := range max(len(before), len(after)) {
		s := Sample{Before: at(before, i), After: at(after, i)}
		if s.Before == s.After {
			continue
		}
		if n++; n <= 4 {
			out = append(out, s)
		} else {
			out[3] = s
		}
	}
	return n, out
}
