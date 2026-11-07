package core

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"audiosort/internal/metadata"
	"audiosort/pkg/models"
)

// Writer is an interface for components that write output files (metadata, covers, etc.)
type Writer interface {
	Write(ctx context.Context, book *models.Audiobook, destPath string) error
}

// PipelineOptions configures the pipeline execution
type PipelineOptions struct {
	SourcePath string
	DestPath   string
	Pattern    Pattern
	Workers    int
	CopyMode   bool
	SkipExist  bool
	DryRun     bool
	Fetcher    *metadata.Fetcher
	Writers    []Writer
}

// Pipeline orchestrates the entire audiobook processing workflow
type Pipeline struct {
	scanner   *Scanner
	fetcher   *metadata.Fetcher
	organizer *Organizer
	detector  *Detector
	writers   []Writer
	workers   int
	dryRun    bool
}

// NewPipeline creates a new processing pipeline with the given options
func NewPipeline(opts PipelineOptions) *Pipeline {
	workers := clampWorkers(opts.Workers)

	scanner := NewScanner(workers)
	detector := NewDetector()

	// Detect pattern if not explicitly set
	pattern := opts.Pattern
	if pattern == "" {
		pattern = detector.Detect(opts.DestPath)
	}

	var organizer *Organizer
	if !opts.DryRun {
		organizer = NewOrganizer(opts.DestPath, opts.CopyMode, opts.SkipExist, pattern)
	}

	return &Pipeline{
		scanner:   scanner,
		fetcher:   opts.Fetcher,
		organizer: organizer,
		detector:  detector,
		writers:   opts.Writers,
		workers:   workers,
		dryRun:    opts.DryRun,
	}
}

// ProgressUpdate reports how many books have finished processing out of the total.
type ProgressUpdate struct {
	Done  int
	Total int
}

// ProcessBooks runs the metadata/organize stages over an already-scanned set of
// audiobooks, instead of re-scanning the source. It honours the caller's
// selection and streams a ProgressUpdate after each book completes (when
// progress is non-nil). The progress channel is closed before returning.
//
// Run is intentionally left untouched so the CLI path keeps its scan-everything
// behaviour.
func (p *Pipeline) ProcessBooks(ctx context.Context, books []models.Audiobook, progress chan<- ProgressUpdate) *models.Summary {
	start := time.Now()
	total := len(books)

	// Feed the selected books into the existing worker pool.
	bookChan := make(chan models.Audiobook)
	go func() {
		defer close(bookChan)
		for _, book := range books {
			select {
			case bookChan <- book:
			case <-ctx.Done():
				return
			}
		}
	}()

	results := p.processAudiobooks(ctx, bookChan)

	summary := &models.Summary{}
	done := 0
	for result := range results {
		tally(summary, result)

		done++
		if progress != nil {
			update := ProgressUpdate{Done: done, Total: total}
			select {
			case progress <- update:
			case <-ctx.Done():
				// The consumer may be gone: never let a cancelled run
				// block on progress reporting, but keep the update if
				// there is room for it.
				select {
				case progress <- update:
				default:
				}
			}
		}
	}

	sortSummary(summary)
	summary.Duration = time.Since(start)
	if progress != nil {
		close(progress)
	}
	return summary
}

// Run executes the full pipeline: scan -> fetch metadata -> organize -> write outputs
func (p *Pipeline) Run(ctx context.Context, sourcePath string) (*models.Summary, error) {
	start := time.Now()

	// Phase 1: Scan for audiobooks
	audiobookChan, err := p.scanner.Scan(ctx, sourcePath)
	if err != nil {
		return nil, err
	}

	// Phase 2 & 3: Fetch metadata and organize (in parallel using worker pool)
	results := p.processAudiobooks(ctx, audiobookChan)

	// Phase 4: Collect and summarize results
	summary := p.collectResults(results)
	sortSummary(summary)
	summary.Duration = time.Since(start)

	return summary, nil
}

// processAudiobooks processes audiobooks through the metadata fetching and organization stages.
// The caller must drain the returned channel until it is closed.
func (p *Pipeline) processAudiobooks(ctx context.Context, audiobookChan <-chan models.Audiobook) <-chan models.Result {
	results := make(chan models.Result)

	// Worker pool for parallel processing
	var wg sync.WaitGroup
	workerChan := make(chan models.Audiobook, p.workers)

	// Start workers
	for i := 0; i < p.workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.worker(ctx, workerChan, results)
		}()
	}

	// Feed workers
	go func() {
		defer close(workerChan)
		for {
			select {
			case <-ctx.Done():
				return
			case audiobook, ok := <-audiobookChan:
				if !ok {
					return
				}
				select {
				case workerChan <- audiobook:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	// Close results channel when all workers are done
	go func() {
		wg.Wait()
		close(results)
	}()

	return results
}

// worker processes individual audiobooks: fetch metadata -> organize -> write outputs
//
// Once cancelled it stops taking new books, but the result of a book it has
// started is always delivered (the consumer drains results until close):
// dropping it would hide files that were moved, or a rollback error.
func (p *Pipeline) worker(ctx context.Context, books <-chan models.Audiobook, results chan<- models.Result) {
	for book := range books {
		if ctx.Err() != nil {
			return
		}
		results <- p.processOne(ctx, &book)
	}
}

// processOne processes a single audiobook through all stages
func (p *Pipeline) processOne(ctx context.Context, book *models.Audiobook) models.Result {
	start := time.Now()

	// Check context
	select {
	case <-ctx.Done():
		return models.Result{
			Audiobook: book,
			Error:     ctx.Err(),
			Duration:  time.Since(start),
		}
	default:
	}

	// Stage 1: Fetch metadata
	if p.fetcher != nil {
		query := inferQuery(book)
		metadata, err := p.fetcher.Fetch(ctx, query)
		if err != nil {
			book.Status = models.StatusError
			book.Error = "metadata fetch failed"
			return models.Result{
				Audiobook: book,
				Error:     err,
				Duration:  time.Since(start),
			}
		}
		book.Metadata = metadata
	}

	// Stage 2: Organize (move/copy files)
	if !p.dryRun && p.organizer != nil {
		result := p.organizer.Organize(ctx, book)
		if result.Error != nil {
			return result
		}

		// Stage 3: Write additional outputs (metadata files, covers, etc.),
		// only for books that were actually placed: a skipped book's
		// destination belongs to an existing book and must not be touched.
		// A sidecar that cannot be written does not fail the book (its audio
		// files are in place): it is reported as a warning and the remaining
		// writers still run.
		if len(p.writers) > 0 && book.Status == models.StatusDone {
			destPath := p.detector.BuildPath(p.organizer.pattern, book.Metadata)
			for _, writer := range p.writers {
				if err := writer.Write(ctx, book, destPath); err != nil {
					result.Warnings = append(result.Warnings, err)
				}
			}
		}

		return result
	}

	// Dry run mode
	book.Status = models.StatusDone
	return models.Result{
		Audiobook: book,
		Error:     nil,
		Duration:  time.Since(start),
	}
}

// collectResults aggregates processing results into a summary
func (p *Pipeline) collectResults(results <-chan models.Result) *models.Summary {
	summary := &models.Summary{}
	for result := range results {
		tally(summary, result)
	}
	return summary
}

// sortSummary puts the summary's result lists in path order: the workers
// finish in any order, and the lists are shown to the user.
func sortSummary(summary *models.Summary) {
	byPath := func(a, b models.Result) int { return comparePaths(resultPath(a), resultPath(b)) }
	slices.SortStableFunc(summary.Failures, byPath)
	slices.SortStableFunc(summary.Warned, byPath)
}

func resultPath(r models.Result) string {
	if r.Audiobook == nil {
		return ""
	}
	return r.Audiobook.Path
}

// tally adds one book's result to the summary.
func tally(summary *models.Summary, result models.Result) {
	summary.Total++
	switch {
	case result.Error != nil:
		summary.Errors++
		summary.Failures = append(summary.Failures, result)
	case result.Audiobook != nil && result.Audiobook.Status == models.StatusSkipped:
		summary.Skipped++
	default:
		summary.Processed++
	}
	if len(result.Warnings) > 0 {
		summary.Warnings += len(result.Warnings)
		summary.Warned = append(summary.Warned, result)
	}
}

// inferQuery generates a search query from an audiobook's embedded tags when
// available, falling back to the folder name.
func inferQuery(book *models.Audiobook) string {
	if book == nil {
		return ""
	}

	// Prefer embedded tags: they are far more reliable than folder-name guesses.
	if book.Probe != nil && book.Probe.Title != "" {
		query := book.Probe.Title
		if book.Probe.Author != "" {
			query = book.Probe.Author + " " + query
		}
		return cleanQuery(query)
	}

	if book.Path == "" {
		return ""
	}

	// Fall back to the directory name (folder names usually contain title/author).
	return cleanQuery(filepath.Base(book.Path))
}

// Regular expressions used by cleanQuery, compiled once instead of on every
// book.
var (
	// Content in brackets and parentheses (quality info, etc.):
	// [anything] or (anything)
	bracketRegex = regexp.MustCompile(`[\[\(][^\]\)]*[\]\)]`)

	// Common audio format/quality terms
	noiseRegexes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\bmp3\b`),
		regexp.MustCompile(`(?i)\bm4a\b`),
		regexp.MustCompile(`(?i)\bm4b\b`),
		regexp.MustCompile(`(?i)\bflac\b`),
		regexp.MustCompile(`(?i)\bogg\b`),
		regexp.MustCompile(`(?i)\bwma\b`),
		regexp.MustCompile(`(?i)\d+\s*kbps?\b`),
		regexp.MustCompile(`(?i)\d+\s*kb/s\b`),
		regexp.MustCompile(`(?i)\d+k\b`),
	}

	spaceRegex = regexp.MustCompile(`\s+`)
)

// cleanQuery removes noise from folder names to create better search queries
func cleanQuery(query string) string {
	// Remove content in brackets and parentheses (quality info, etc.)
	query = bracketRegex.ReplaceAllString(query, "")

	// Replace underscores with spaces
	query = strings.ReplaceAll(query, "_", " ")

	// Remove common audio format/quality terms
	for _, re := range noiseRegexes {
		query = re.ReplaceAllString(query, "")
	}

	// Clean up multiple spaces and trim
	query = spaceRegex.ReplaceAllString(query, " ")
	query = strings.TrimSpace(query)

	// Remove trailing/leading dashes and hyphens
	query = strings.Trim(query, "- ")

	return query
}
