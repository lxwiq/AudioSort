package acquire

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"audiosort/internal/release"
)

// Where Missing discovers books, in order of priority.
const (
	SourceLibrary    = "library" // other volumes of the series already owned
	SourcePopular    = "popular"
	SourceNew        = "new"
	SourceCategories = "categories"
)

const defaultPages = 3

// MissingOptions selects where to look. No source means all of them; Pages is
// the number of pages read per catalogue shelf, 3 when not positive.
type MissingOptions struct {
	Sources []string
	Pages   int
}

// Candidate is a missing book worth searching for.
type Candidate struct {
	Book     release.Book
	Source   string   // what led to it: a source or the name of a shelf
	Series   string   // clean series name, empty for a single book
	Siblings []string // titles of the other volumes
}

// SkippedSeries is a series left alone on purpose.
type SkippedSeries struct {
	Title, Reason string
}

// Plan is what is missing from the library.
type Plan struct {
	Missing          []Candidate
	Queued           int // also missing, but already in the queue
	RecentlySearched int // also missing, but searched without success lately
	SkippedSeries    []SkippedSeries
	Errors           []string // what could not be examined, so the plan may be incomplete
}

// Missing lists the books absent from the library: the other volumes of the
// series it holds, then what the catalogue shelves show. A shelf book that
// belongs to a series brings the whole series. It queries no tracker and changes
// nothing but the catalogue cache.
func (s *Service) Missing(ctx context.Context, opts MissingOptions) (plan Plan, err error) {
	wants, err := sourceSet(opts.Sources)
	if err != nil {
		return Plan{}, err
	}
	defer func() { err = errors.Join(err, s.State.saveCatalog()) }()

	r := s.newRun()
	have, err := r.snapshot(ctx) // before forgetting: old answers can still name a request
	if err != nil {
		return Plan{}, err
	}
	s.State.forget(s.clock())
	s.logf("%d books with an ASIN in the library", len(have.owned))
	d := &discovery{
		run: r, have: have, plan: &plan,
		listed: make(map[string]bool), complete: make(map[string]bool), planned: make(map[string][]release.Book),
	}
	d.readLibrary(ctx, wants[SourceLibrary])
	d.readShelves(ctx, wants, opts.Pages)
	s.logf("%d series and %d single books to examine", len(d.allSeries), len(d.singles))
	for i, l := range d.allSeries {
		d.progress(ctx, "series examined", i, len(d.allSeries))
		d.examineSeries(ctx, l)
	}
	for i, l := range d.singles {
		d.progress(ctx, "single books examined", i, len(d.singles))
		d.examineSingle(ctx, l)
	}
	return plan, r.stopped(ctx)
}

func sourceSet(names []string) (map[string]bool, error) {
	all := []string{SourceLibrary, SourcePopular, SourceNew, SourceCategories}
	if len(names) == 0 {
		names = all
	}
	set := make(map[string]bool, len(names))
	for _, name := range names {
		if !slices.Contains(all, name) {
			return nil, fmt.Errorf("unknown source %q, expected one of %s", name, strings.Join(all, ", "))
		}
		set[name] = true
	}
	return set, nil
}

// listing is a series or a book to examine, and the first source that named it.
type listing struct{ asin, title, source string }

// discovery builds a Plan. Once the run is stopped its remote calls return at
// once, so the steps need no check of their own beyond reporting errors.
type discovery struct {
	*run
	have               *snapshot
	plan               *Plan
	allSeries, singles []listing                 // in order of priority
	listed             map[string]bool           // ASINs in allSeries or singles
	complete           map[string]bool           // series owned as a complete edition
	planned            map[string][]release.Book // books already in the plan, by titleKey
}

// progress shows that a long step is alive: a first run asks the catalogue about
// every book, which takes minutes.
func (d *discovery) progress(ctx context.Context, what string, done, total int) {
	if done > 0 && done%100 == 0 && d.stopped(ctx) == nil {
		d.logf("%d of %d %s", done, total, what)
	}
}

// fail notes what could not be examined. An interruption is left out: it makes
// everything fail and is reported once, by the run.
func (d *discovery) fail(ctx context.Context, what string, err error) {
	if ctx.Err() != nil {
		return
	}
	message := what + ": " + err.Error()
	d.plan.Errors = append(d.plan.Errors, message)
	d.logf("%s", message)
}

// failItem is fail for a book or a series, which the catalogue may well not have.
func (d *discovery) failItem(ctx context.Context, what string, err error) {
	if !errors.Is(err, ErrNotFound) {
		d.fail(ctx, what, err)
	}
}

// readLibrary looks up every owned book, even when their series are not asked
// for: this is how complete editions are recognized.
func (d *discovery) readLibrary(ctx context.Context, addSeries bool) {
	for i, asin := range slices.Sorted(maps.Keys(d.have.owned)) {
		if d.stopped(ctx) != nil {
			return
		}
		d.progress(ctx, "books of the library looked up", i, len(d.have.owned))
		b, err := d.book(ctx, asin)
		if err != nil {
			d.failItem(ctx, fmt.Sprintf("owned book %s (%s)", asin, d.have.owned[asin]), err)
			continue
		}
		if b.SeriesASIN == "" {
			continue
		}
		if isCompleteEdition(b.Title) {
			d.complete[b.SeriesASIN] = true
		}
		if addSeries {
			d.list(&d.allSeries, b.SeriesASIN, b.Series, SourceLibrary)
		}
	}
}

func (d *discovery) list(to *[]listing, asin, title, source string) {
	if !d.listed[asin] {
		d.listed[asin] = true
		*to = append(*to, listing{asin, title, source})
	}
}

func (d *discovery) readShelves(ctx context.Context, wants map[string]bool, pages int) {
	if pages <= 0 {
		pages = defaultPages
	}
	var shelves []Shelf
	if wants[SourcePopular] {
		shelves = append(shelves, Shelf{Kind: ShelfPopular, Name: SourcePopular})
	}
	if wants[SourceNew] {
		shelves = append(shelves, Shelf{Kind: ShelfNew, Name: SourceNew})
	}
	if wants[SourceCategories] && d.stopped(ctx) == nil {
		categories, err := askCatalog(ctx, d.run, func() ([]Shelf, error) { return d.Catalog.Categories(ctx) })
		if err != nil {
			d.fail(ctx, "catalogue categories", err)
		}
		shelves = append(shelves, categories...)
	}
	for _, shelf := range shelves {
		d.readShelf(ctx, shelf, pages)
	}
}

func (d *discovery) readShelf(ctx context.Context, shelf Shelf, pages int) {
	more := true
	for page := 1; more && page <= pages && d.stopped(ctx) == nil; page++ {
		books, err := askCatalog(ctx, d.run, func() (books []release.Book, err error) {
			books, more, err = d.Catalog.Shelf(ctx, shelf, page)
			return books, err
		})
		if err != nil {
			d.fail(ctx, fmt.Sprintf("catalogue shelf %s, page %d", shelf.Name, page), err)
			return
		}
		for _, b := range books {
			if d.stopped(ctx) != nil {
				return
			}
			if !b.Ignored {
				d.listBook(ctx, b, shelf.Name)
			}
		}
	}
}

// listBook lists the series of b, or b itself when it has none.
func (d *discovery) listBook(ctx context.Context, b release.Book, source string) {
	details, err := d.book(ctx, b.ASIN)
	switch {
	case err != nil:
		d.failItem(ctx, fmt.Sprintf("book %s (%s)", b.ASIN, b.Title), err)
	case details.SeriesASIN != "":
		d.list(&d.allSeries, details.SeriesASIN, details.Series, source)
	default:
		d.list(&d.singles, b.ASIN, details.Title, source)
	}
}

func (d *discovery) examineSeries(ctx context.Context, l listing) {
	if d.stopped(ctx) != nil {
		return
	}
	series, err := d.series(ctx, l.asin)
	if errors.Is(err, ErrSeriesTooLong) {
		d.skip(cmp.Or(series.Title, l.title, l.asin), ErrSeriesTooLong.Error())
		return
	}
	if err != nil {
		d.failItem(ctx, "series "+l.asin, err)
		return
	}
	if d.complete[l.asin] || slices.ContainsFunc(series.Books, d.isOwnedCompleteEdition) {
		d.skip(series.Title, "the complete edition is already in the library or requested")
		return
	}
	volumes := slices.DeleteFunc(slices.Clone(series.Books), func(b release.Book) bool {
		return !sameLanguage(d.Options.Language, b.Language)
	})
	if len(volumes) > d.Options.MaxSeriesVolumes {
		d.skip(series.Title, fmt.Sprintf("%d volumes, more than the limit of %d", len(volumes), d.Options.MaxSeriesVolumes))
		return
	}
	for _, b := range volumes {
		if d.stopped(ctx) != nil {
			return
		}
		if b.Ignored || d.have.excluded[b.ASIN] || d.have.asins[b.ASIN] != "" {
			continue
		}
		details, err := d.book(ctx, b.ASIN)
		if err != nil {
			d.failItem(ctx, fmt.Sprintf("book %s (%s)", b.ASIN, b.Title), err)
			continue
		}
		d.consider(ctx, Candidate{
			Book: details, Source: l.source,
			Series: release.SeriesName(series.Title), Siblings: siblings(volumes, b.ASIN),
		})
	}
}

func (d *discovery) skip(title, reason string) {
	d.plan.SkippedSeries = append(d.plan.SkippedSeries, SkippedSeries{Title: title, Reason: reason})
}

func (d *discovery) isOwnedCompleteEdition(b release.Book) bool {
	return isCompleteEdition(b.Title) && (d.have.asins[b.ASIN] != "" || len(d.have.titles[titleKey(b.Title)]) > 0)
}

func siblings(volumes []release.Book, asin string) []string {
	var titles []string
	for _, b := range volumes {
		if b.ASIN != asin {
			titles = append(titles, b.Title)
		}
	}
	return titles
}

func (d *discovery) examineSingle(ctx context.Context, l listing) {
	if d.stopped(ctx) != nil {
		return
	}
	b, err := d.book(ctx, l.asin)
	if err != nil {
		d.failItem(ctx, "book "+l.asin, err)
		return
	}
	d.consider(ctx, Candidate{Book: b, Source: l.source})
}

// consider adds c to the plan if the user wants it and does not have it.
func (d *discovery) consider(ctx context.Context, c Candidate) {
	key := titleKey(c.Book.Title)
	if !d.rightEdition(c.Book) || c.Book.DurationMinutes < d.Options.MinDurationMinutes ||
		slices.ContainsFunc(d.planned[key], func(b release.Book) bool { return sameBook(b, c.Book) }) {
		return
	}
	reason, err := d.unwanted(ctx, d.have, c.Book)
	if err != nil {
		d.fail(ctx, fmt.Sprintf("book %s (%s)", c.Book.ASIN, c.Book.Title), err)
	}
	if err != nil || reason != "" {
		return
	}
	d.planned[key] = append(d.planned[key], c.Book)
	switch {
	case d.State.queued(c.Book):
		d.plan.Queued++
	case d.State.recentlySearched(c.Book.ASIN, d.clock()):
		d.plan.RecentlySearched++
	default:
		d.plan.Missing = append(d.plan.Missing, c)
	}
}

// isCompleteEdition recognizes a single book holding a whole series.
func isCompleteEdition(title string) bool {
	return slices.Contains(strings.Fields(release.Normalize(title)), "integrale")
}
