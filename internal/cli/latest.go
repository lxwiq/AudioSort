package cli

import (
	"context"
	"slices"

	"audiosort/internal/acquire"

	"github.com/spf13/cobra"
)

type latestOptions struct {
	queue bool
	all   bool
}

func newLatestCmd() *cobra.Command {
	var opts latestOptions
	cmd := &cobra.Command{
		Use:   "latest",
		Short: "Match the newest tracker releases to books you do not have",
		Long: `Read the newest audiobook releases of your trackers through Prowlarr, find the
catalogue entry of each one and list those missing from your library.

Without --queue, nothing changes and the same releases are examined again next
time. With --queue, the matches are put in the queue and the releases seen are
remembered, except those still short of seeders. Nothing is downloaded before
"audiosort queue --send".

Needs acquire.audiobookshelf_url, acquire.readmeabook_url, acquire.prowlarr_url
and acquire.feed_indexers in the config file, and AUDIOSORT_ABS_TOKEN,
AUDIOSORT_RMAB_USER, AUDIOSORT_RMAB_PASSWORD and AUDIOSORT_PROWLARR_KEY in the
environment.`,
		Example: `  audiosort latest
  audiosort latest --queue`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runLatest(cmd, opts)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&opts.queue, "queue", false, "put the matches in the queue and remember the releases seen")
	f.BoolVar(&opts.all, "all", false, "examine again the releases already seen")
	return cmd
}

func runLatest(cmd *cobra.Command, opts latestOptions) error {
	s, err := startSession(cmd, audiobookshelf, readMeABook, prowlarrFeed)
	if err != nil {
		return err
	}
	return s.withService(cmd.Context(), true, func(ctx context.Context, svc *acquire.Service) error {
		return s.latest(ctx, svc, opts)
	})
}

func (c *console) latest(ctx context.Context, svc *acquire.Service, opts latestOptions) error {
	report, err := svc.Latest(ctx, acquire.LatestOptions{Queue: opts.queue, All: opts.all})
	if err != nil && report.Listed == 0 {
		return err
	}
	// Most releases are books already there: they are only counted here, and
	// named in the progress messages.
	c.printLines(slices.DeleteFunc(slices.Clone(report.Lines), func(l acquire.Line) bool {
		return l.Outcome == acquire.OutcomeOwned || l.Outcome == acquire.OutcomeNotFound || l.Outcome == acquire.OutcomeSkipped
	}))
	c.printf("%s listed, %d to examine: %d matched, %d already there, %d not in the catalogue, %d skipped, %s.",
		count(report.Listed, "release", "releases"), report.New, report.Matched, report.Owned, report.NotFound,
		report.Skipped, count(report.Errors, "error", "errors"))
	switch {
	case err != nil:
		return err
	case !opts.queue && report.Matched > 0:
		c.printf("Nothing was changed. Add --queue to put the matches in the queue.")
	case opts.queue:
		c.printQueueHint(svc.State)
	}
	return nil
}
