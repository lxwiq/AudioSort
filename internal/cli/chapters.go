package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"audiosort/internal/abs"
	"audiosort/internal/chapters"
	"audiosort/internal/release"

	"github.com/spf13/cobra"
)

type chaptersOptions struct {
	item    string
	apply   bool
	restore string
	rename  bool
	repair  bool
}

func newChaptersCmd() *cobra.Command {
	var opts chaptersOptions
	cmd := &cobra.Command{
		Use:   "chapters [ITEM_ID]",
		Short: "Clean the chapter titles of your Audiobookshelf library",
		Long: `Show the chapter titles that would change in Audiobookshelf, for the whole
library or for one book (ITEM_ID is the last part of its address in
Audiobookshelf). Titles are cleaned from file names and release tags, or replaced
by the official ones when the recording is the same.

Two more jobs can be added. --rename-files gives the files of the books made of
several files the names of their chapters. --repair removes from Audiobookshelf
the duplicate entries of a same folder that have no files, scans the incomplete
books again and drops the tracks listed twice. --restore does not undo repairs.

Without --apply, nothing changes: every job only shows what it would do. With
--apply, the chapters are written to Audiobookshelf. What audio files contain
never changes, and only --rename-files gives them another name. The previous
chapters and file names are kept, and --restore puts them back.

Needs acquire.audiobookshelf_url in the config file and AUDIOSORT_ABS_TOKEN in
the environment. --rename-files and --repair also need acquire.library_path, the
library folder as this machine sees it.`,
		Example: `  audiosort chapters
  audiosort chapters --apply
  audiosort chapters --rename-files --repair
  audiosort chapters --restore all`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				if opts.item = strings.TrimSpace(args[0]); opts.item == "" {
					return errors.New("ITEM_ID must not be empty")
				}
			}
			if cmd.Flags().Changed("restore") {
				opts.restore = strings.TrimSpace(opts.restore)
				switch {
				case opts.restore == "":
					return errors.New("--restore must not be empty: give an item ID or all")
				case opts.item != "":
					return errors.New("--restore takes the item ID itself: do not also give ITEM_ID")
				case opts.apply:
					return errors.New("--restore writes to Audiobookshelf on its own: do not also give --apply")
				case opts.rename || opts.repair:
					return errors.New("--restore only puts chapters back: do not also give --rename-files or --repair")
				}
			}
			return runChapters(cmd, opts)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&opts.apply, "apply", false, "make the changes instead of only showing them")
	f.BoolVar(&opts.rename, "rename-files", false, "also rename the files of the books made of several files")
	f.BoolVar(&opts.repair, "repair", false, "also remove duplicate entries without files, rescan incomplete books and drop repeated tracks")
	f.StringVar(&opts.restore, "restore", "", "put back the previous chapters and file names of `ITEM_ID`, or of every book with \"all\"")
	return cmd
}

func runChapters(cmd *cobra.Command, opts chaptersOptions) error {
	needs := []requirement{audiobookshelf}
	if opts.rename || opts.repair {
		needs = append(needs, libraryFolder)
	}
	s, err := startSession(cmd, needs...)
	if err != nil {
		return err
	}
	a := s.cfg.Acquire
	if opts.rename || opts.repair {
		if err := checkLibraryFolder(a.LibraryPath); err != nil {
			return err
		}
	}
	client, err := abs.New(a.AudiobookshelfURL, credential(envAudiobookshelfToken), nil)
	if err != nil {
		return s.safeError(err)
	}
	svc := &chapters.Service{
		Server:     client,
		StateDir:   s.stateDir,
		Region:     audibleRegion(s.cfg.PreferredLanguage),
		Language:   s.cfg.PreferredLanguage,
		LibraryDir: a.LibraryPath,
		Log:        s.logf,
	}
	err = withSignals(cmd.Context(), func(ctx context.Context) error { return s.chapters(ctx, svc, opts) })
	if errors.Is(err, chapters.ErrBusy) {
		return fmt.Errorf("%w, try again when it has finished", chapters.ErrBusy)
	}
	return s.safeError(err)
}

// checkLibraryFolder refuses a missing or empty folder. When a disk is not
// mounted every book looks deleted, which is no time to repair a library.
func checkLibraryFolder(path string) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return fmt.Errorf("acquire.library_path: %w", err)
	}
	if len(entries) == 0 {
		return fmt.Errorf("acquire.library_path: %s is empty, is the disk mounted?", path)
	}
	return nil
}

// audibleRegion returns the Audible store of a preferred_language, under the
// name Audiobookshelf gives it.
func audibleRegion(language string) string {
	switch strings.ReplaceAll(strings.ToLower(language), "_", "-") {
	case "en-gb", "uk":
		return "uk"
	case "en-au":
		return "au"
	case "en-ca":
		return "ca"
	case "en-in":
		return "in"
	}
	switch code := release.LanguageCode(language); code {
	case "fr", "de", "es", "it":
		return code
	case "ja", "jp":
		return "jp"
	default:
		return "us"
	}
}

func (c *console) chapters(ctx context.Context, svc *chapters.Service, opts chaptersOptions) error {
	var report chapters.Report
	var err error
	if opts.restore != "" {
		report, err = svc.Restore(ctx, opts.restore)
	} else {
		report, err = svc.Run(ctx, chapters.RunOptions{
			ItemID: opts.item, Apply: opts.apply, RenameFiles: opts.rename, Repair: opts.repair,
		})
	}
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("interrupted: %w", err)
	}
	rows := len(report.Books) + len(report.Repairs)
	if err != nil && rows+report.Checked == 0 {
		return err
	}

	// The examples help to decide, or to look at one book. A scheduled --apply
	// run only needs the outcome.
	c.printChapters(report, !report.Applied || opts.item != "")
	if err == nil && countChanges(report, chapters.Proposed) > 0 {
		c.printf("Nothing was changed. Add --apply to make these changes.")
	}
	if failed := countChanges(report, chapters.Failed); failed > 0 {
		err = errors.Join(err, fmt.Errorf("%s failed, see the table above", count(failed, "change", "changes")))
	}
	return err
}

// countChanges counts the books and repairs with this outcome.
func countChanges(report chapters.Report, outcome chapters.Outcome) int {
	n := 0
	for _, b := range report.Books {
		if b.Outcome == outcome {
			n++
		}
	}
	for _, r := range report.Repairs {
		if r.Outcome == outcome {
			n++
		}
	}
	return n
}

func (c *console) printChapters(report chapters.Report, examples bool) {
	repairs := make([][]string, 0, len(report.Repairs))
	for _, r := range report.Repairs {
		repairs = append(repairs, []string{string(r.Outcome), r.ID, r.Title, string(r.Action), r.Reason})
	}
	c.table([]column{{"RESULT", 0}, {"ITEM_ID", 0}, {"BOOK", 40}, {"REPAIR", 0}, {"DETAILS", 0}}, repairs)
	c.blankLine(len(repairs))

	books := make([][]string, 0, len(report.Books))
	outcomes := make(map[chapters.Outcome]int)
	for _, b := range report.Books {
		outcomes[b.Outcome]++
		books = append(books, []string{
			string(b.Outcome), b.ID, b.Title, fmt.Sprintf("%d -> %d", b.Before, b.After),
			fmt.Sprint(b.Changed), fmt.Sprint(b.FilesRenamed), chapterDetails(b),
		})
	}
	c.table([]column{{"RESULT", 0}, {"ITEM_ID", 0}, {"BOOK", 40}, {"CHAPTERS", 0}, {"NEW TITLES", 0}, {"NEW FILE NAMES", 0}, {"DETAILS", 0}}, books)
	c.blankLine(len(books))
	if examples {
		c.printSamples(report.Books)
	}

	summary := fmt.Sprintf("%s checked, %d already in order.", count(report.Checked, "book", "books"), report.Unchanged)
	for _, outcome := range []chapters.Outcome{chapters.Proposed, chapters.Applied, chapters.Restored, chapters.Skipped, chapters.Failed} {
		if n := outcomes[outcome]; n > 0 {
			summary += fmt.Sprintf(" %d %s.", n, outcome)
		}
	}
	if len(repairs) > 0 {
		summary += fmt.Sprintf(" %s.", count(len(repairs), "repair", "repairs"))
	}
	c.printf("%s", summary)
}

func chapterDetails(b chapters.BookReport) string {
	if b.Official && b.Outcome != chapters.Failed {
		return "official Audible chapters"
	}
	return b.Reason
}

// printSamples shows some of the changes of each book, before and after.
func (c *console) printSamples(books []chapters.BookReport) {
	for _, b := range books {
		if len(b.Samples)+len(b.FileSamples) == 0 {
			continue
		}
		c.printf("%s (%s), examples:", c.cell(b.Title, 0), b.ID)
		for _, s := range b.Samples {
			c.printf("  %s -> %s", c.cell(orDefault(s.Before, "(new)"), 60), c.cell(orDefault(s.After, "(removed)"), 60))
		}
		for _, s := range b.FileSamples {
			c.printf("  file %s -> %s", c.cell(s.Before, 0), c.cell(s.After, 0))
		}
		c.blankLine(1)
	}
}

func orDefault(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
