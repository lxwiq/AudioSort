package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"audiosort/internal/acquire"
	"audiosort/internal/config"
	"audiosort/internal/release"

	"github.com/spf13/cobra"
)

type queueOptions struct {
	send   bool
	remove string
}

func newQueueCmd() *cobra.Command {
	var opts queueOptions
	cmd := &cobra.Command{
		Use:   "queue",
		Short: "Show, send or edit the books waiting to be downloaded",
		Long: `Show the books put in the queue by "complete --search" and "latest --queue".

With --send, the books are handed to ReadMeABook as long as it has fewer than
acquire.max_active downloads in progress (acquire.max_active_mp3 for MP3
releases, which have to be merged), then the command exits without waiting. Run
it from cron: what did not fit stays in the queue for the next run. A book that
ReadMeABook does not confirm stays too, and is dropped after 3 failed attempts.

Showing the queue and --remove need no configuration. --send needs
acquire.audiobookshelf_url and acquire.readmeabook_url in the config file, and
AUDIOSORT_ABS_TOKEN, AUDIOSORT_RMAB_USER and AUDIOSORT_RMAB_PASSWORD in the
environment.`,
		Example: `  audiosort queue
  audiosort queue --send
  audiosort queue --remove B0EXAMPLE1`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			remove := cmd.Flags().Changed("remove")
			if remove {
				if opts.send {
					return errors.New("--send and --remove cannot be used together")
				}
				asin, ok := config.NormalizeASIN(opts.remove)
				if !ok {
					return fmt.Errorf("invalid --remove %q: expected an ASIN (10 letters and digits)", opts.remove)
				}
				return runQueueRemove(cmd, asin)
			}
			if opts.send {
				return runQueueSend(cmd)
			}
			return runQueueShow(cmd)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&opts.send, "send", false, "send what fits in the current capacity, then exit")
	f.StringVar(&opts.remove, "remove", "", "take the book with this `ASIN` out of the queue")
	return cmd
}

// runQueueShow does not lock the state: the queue can be looked at while a long
// search is filling it.
func runQueueShow(cmd *cobra.Command) error {
	s, err := startSession(cmd)
	if err != nil {
		return err
	}
	pending, err := acquire.ReadQueue(s.stateDir)
	if err != nil {
		return s.safeError(err)
	}
	s.printQueue(pending)
	return nil
}

func runQueueRemove(cmd *cobra.Command, asin string) error {
	s, err := startSession(cmd)
	if err != nil {
		return err
	}
	return s.withState(func(state *acquire.State) error { return s.removeFromQueue(state, asin) })
}

func runQueueSend(cmd *cobra.Command) error {
	s, err := startSession(cmd, audiobookshelf, readMeABook)
	if err != nil {
		return err
	}
	return s.withService(cmd.Context(), false, s.sendQueue)
}

func (c *console) printQueue(pending []acquire.Pending) {
	if len(pending) == 0 {
		c.printf(`The queue is empty. Fill it with "audiosort complete --search" or "audiosort latest --queue".`)
		return
	}
	rows := make([][]string, 0, len(pending))
	unconfirmed := 0
	for _, p := range pending {
		status := "waiting"
		if !p.UncertainSince.IsZero() {
			status = "unconfirmed"
			unconfirmed++
		}
		rows = append(rows, []string{
			p.Book.ASIN, p.Book.Title, status, p.FoundAt.Local().Format("2006-01-02"), describeRelease(p.Release),
		})
	}
	c.table([]column{{"ASIN", 0}, {"BOOK", 40}, {"STATUS", 0}, {"FOUND", 0}, {"RELEASE", 0}}, rows)
	c.blankLine(len(rows))
	c.printf("%s in the queue.", count(len(pending), "book", "books"))
	if unconfirmed > 0 {
		c.printf("Unconfirmed: sent, but ReadMeABook gave no clear answer. The next --send checks whether the request exists " +
			"before trying again, and drops the book after 3 failed attempts.")
	}
	c.printf("Nothing was sent. Add --send to hand them to ReadMeABook.")
}

func (c *console) removeFromQueue(state *acquire.State, asin string) error {
	i := slices.IndexFunc(state.Pending(), func(p acquire.Pending) bool { return strings.EqualFold(p.Book.ASIN, asin) })
	if i < 0 {
		return fmt.Errorf("%s is not in the queue", asin)
	}
	title := state.Pending()[i].Book.Title
	if _, err := state.Remove(asin); err != nil {
		return err
	}
	c.printf("Removed %s (%s) from the queue.", title, asin)
	c.printf("Add %s to acquire.exclude in the config file if it must never come back.", asin)
	return nil
}

func (c *console) sendQueue(ctx context.Context, svc *acquire.Service) error {
	report, err := svc.SendQueue(ctx)
	if err != nil && len(report.Lines) == 0 {
		return err
	}
	c.printLines(report.Lines)
	c.printf("%d sent, %d unconfirmed, %d dropped, %s, %d still waiting. %s in progress (limit %d, %d for MP3).",
		report.Sent, report.Uncertain, report.Dropped, count(report.Errors, "error", "errors"), report.Waiting,
		count(report.Active, "download", "downloads"), svc.Options.MaxActive, svc.Options.MaxActiveMP3)
	if err == nil && report.Waiting > 0 {
		c.printf("Run the command again later to send the rest.")
	}
	return err
}

// printQueueHint tells how to act on a queue that was just filled.
func (c *console) printQueueHint(state *acquire.State) {
	if waiting := len(state.Pending()); waiting > 0 {
		c.printf(`%s in the queue, nothing downloaded yet. Run "audiosort queue --send" to send them.`,
			count(waiting, "book", "books"))
	}
}

// outcomeOrder puts what the user can act upon at the top of a report.
var outcomeOrder = []acquire.Outcome{
	acquire.OutcomeSent, acquire.OutcomeQueued, acquire.OutcomeMatched, acquire.OutcomeUncertain, acquire.OutcomeError,
	acquire.OutcomeUnsafe, acquire.OutcomeNotFound, acquire.OutcomeOwned, acquire.OutcomeSkipped,
}

// printLines prints one row per book, grouped by outcome.
func (c *console) printLines(lines []acquire.Line) {
	lines = slices.Clone(lines)
	slices.SortStableFunc(lines, func(a, b acquire.Line) int {
		return slices.Index(outcomeOrder, a.Outcome) - slices.Index(outcomeOrder, b.Outcome)
	})
	rows := make([][]string, 0, len(lines))
	for _, l := range lines {
		author := ""
		if l.Book.ASIN != "" {
			author = release.SearchAuthor(l.Book)
		}
		details := l.Reason
		if l.Release.Title != "" {
			details = describeRelease(l.Release)
			if l.Reason != "" {
				details += " (" + l.Reason + ")"
			}
		}
		rows = append(rows, []string{string(l.Outcome), l.Book.ASIN, l.Book.Title, author, details})
	}
	c.table([]column{{"RESULT", 0}, {"ASIN", 0}, {"BOOK", 40}, {"AUTHOR", 20}, {"RELEASE OR REASON", 0}}, rows)
	c.blankLine(len(rows))
}

// describeRelease returns what matters when judging a release: its format, its
// size and its full title.
func describeRelease(r release.Release) string {
	var parts []string
	if r.Format != "" {
		parts = append(parts, r.Format)
	}
	if r.Size > 0 {
		parts = append(parts, fmt.Sprintf("%d MB", r.Size>>20))
	}
	return strings.Join(append(parts, r.Title), " ")
}
