package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"audiosort/internal/acquire"
	"audiosort/internal/release"

	"github.com/spf13/cobra"
)

// completeSources are the places "complete" can look for missing books, in
// order of priority.
var completeSources = []string{acquire.SourceLibrary, acquire.SourcePopular, acquire.SourceNew, acquire.SourceCategories}

type completeOptions struct {
	search  bool
	sources []string
	max     int
	pages   int
}

func newCompleteCmd() *cobra.Command {
	var opts completeOptions
	cmd := &cobra.Command{
		Use:   "complete",
		Short: "Find the missing volumes and books of your library",
		Long: `List the books missing from your Audiobookshelf library: the other volumes of
the series you own, then the popular and new books of the catalogue and of the
categories chosen in ReadMeABook. A book belonging to a series brings the whole
series.

Without --search, no tracker is queried and nothing changes. With --search, the
missing books are looked up on the trackers and the safe matches are put in the
queue. Nothing is downloaded before "audiosort queue --send". Books searched
without success are not searched again for two weeks.

Needs acquire.audiobookshelf_url and acquire.readmeabook_url in the config file,
and AUDIOSORT_ABS_TOKEN, AUDIOSORT_RMAB_USER and AUDIOSORT_RMAB_PASSWORD in the
environment.`,
		Example: `  audiosort complete
  audiosort complete --sources library
  audiosort complete --search --max 30`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.normalize(); err != nil {
				return err
			}
			return runComplete(cmd, opts)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&opts.search, "search", false, "search the trackers and put the safe matches in the queue")
	f.StringSliceVar(&opts.sources, "sources", completeSources, "where to look for missing books")
	f.IntVar(&opts.max, "max", 120, "number of books searched per run, with --search")
	f.IntVar(&opts.pages, "pages", 3, "catalogue pages read per shelf")
	return cmd
}

// normalize canonicalizes and checks the flag values.
func (o *completeOptions) normalize() error {
	var sources []string
	for _, s := range o.sources {
		s = strings.ToLower(strings.TrimSpace(s))
		if !slices.Contains(completeSources, s) {
			return fmt.Errorf("invalid --sources %q: valid sources are %s", s, strings.Join(completeSources, ", "))
		}
		if !slices.Contains(sources, s) {
			sources = append(sources, s)
		}
	}
	if len(sources) == 0 {
		return fmt.Errorf("--sources must not be empty: valid sources are %s", strings.Join(completeSources, ", "))
	}
	o.sources = sources

	if o.max < 1 {
		return fmt.Errorf("invalid --max %d: must be at least 1", o.max)
	}
	if o.pages < 1 {
		return fmt.Errorf("invalid --pages %d: must be at least 1", o.pages)
	}
	return nil
}

func runComplete(cmd *cobra.Command, opts completeOptions) error {
	s, err := startSession(cmd, audiobookshelf, readMeABook)
	if err != nil {
		return err
	}
	return s.withService(cmd.Context(), false, func(ctx context.Context, svc *acquire.Service) error {
		return s.complete(ctx, svc, opts)
	})
}

func (c *console) complete(ctx context.Context, svc *acquire.Service, opts completeOptions) error {
	plan, err := svc.Missing(ctx, acquire.MissingOptions{Sources: opts.sources, Pages: opts.pages})
	if err != nil {
		return err
	}
	if !opts.search {
		c.printMissing(plan)
		c.printPlanSummary(plan)
		if len(plan.Missing) > 0 {
			c.printf("No tracker was searched. Add --search to look for these books and put the safe matches in the queue.")
		}
		return nil
	}

	c.logf("searching %s of %d, at least %s between two tracker searches",
		count(min(len(plan.Missing), opts.max), "book", "books"), len(plan.Missing), svc.Options.SearchPause)
	report, err := svc.Search(ctx, plan.Missing, opts.max)
	c.printLines(report.Lines)
	c.printPlanSummary(plan)
	c.printf("%s searched: %d queued, %d not found, %d with a title too vague to search, %s.",
		count(report.Searched, "book", "books"), report.Queued, report.NotFound, report.Unsafe,
		count(report.Errors, "error", "errors"))
	if err != nil {
		return err
	}
	c.printQueueHint(svc.State)
	return nil
}

func (c *console) printMissing(plan acquire.Plan) {
	rows := make([][]string, 0, len(plan.Missing))
	for _, m := range plan.Missing {
		volume := m.Book.SeriesPart
		if m.Series == "" {
			volume = ""
		}
		rows = append(rows, []string{m.Book.ASIN, m.Book.Title, release.SearchAuthor(m.Book), m.Series, volume, m.Source})
	}
	c.table([]column{{"ASIN", 0}, {"BOOK", 40}, {"AUTHOR", 20}, {"SERIES", 26}, {"VOL", 6}, {"FOUND IN", 0}}, rows)
	c.blankLine(len(rows))
}

// printPlanSummary prints what the plan leaves out, then the counts.
func (c *console) printPlanSummary(plan acquire.Plan) {
	rows := make([][]string, 0, len(plan.SkippedSeries))
	for _, skipped := range plan.SkippedSeries {
		rows = append(rows, []string{skipped.Title, skipped.Reason})
	}
	c.table([]column{{"SKIPPED SERIES", 40}, {"REASON", 0}}, rows)
	c.blankLine(len(rows))

	c.printf("%s, not counting %d already in the queue and %d searched recently without success. %s skipped.",
		count(len(plan.Missing), "missing book", "missing books"), plan.Queued, plan.RecentlySearched,
		count(len(plan.SkippedSeries), "series", "series"))
	if len(plan.Errors) > 0 {
		c.warnf("%s could not be examined (see the messages above), the list may be incomplete",
			count(len(plan.Errors), "item", "items"))
	}
}
