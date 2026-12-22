package cli

import (
	"strings"

	"audiosort/internal/tui"

	"github.com/spf13/cobra"
)

var searchCmd = &cobra.Command{
	Use:   "search [query...]",
	Short: "Search for book metadata",
	Long: `Search for audiobook metadata across multiple sources.

This command launches an interactive TUI where you can:
- Enter search queries
- Browse results from Audible, BookInfo, Google Books and Open Library
- View detailed book information

The query may be given as several words without quotes.`,
	Args: cobra.ArbitraryArgs,
	RunE: runSearch,
}

func init() {
	rootCmd.AddCommand(searchCmd)
}

func runSearch(cmd *cobra.Command, args []string) error {
	query := searchQuery(args)

	// Load config
	cfg, err := loadConfig(cmd.ErrOrStderr(), false)
	if err != nil {
		return err
	}
	reportSettings(cmd.ErrOrStderr(), cfg)
	prepareCache(cmd)

	// Launch search TUI
	return tui.RunSearch(query, cfg)
}

// searchQuery joins the words of an unquoted query (audiosort search harry
// potter) into a single query string.
func searchQuery(args []string) string {
	return strings.TrimSpace(strings.Join(args, " "))
}
