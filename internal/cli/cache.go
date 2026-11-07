package cli

import (
	"audiosort/internal/config"
	"audiosort/internal/tui"

	"github.com/spf13/cobra"
)

var cacheCmd = &cobra.Command{
	Use:   "cache",
	Short: "Manage metadata cache",
	Long: `View and manage the metadata cache (~/.cache/audiosort/metadata.db).

This command launches an interactive TUI where you can:
- View cache statistics
- Clear cached metadata`,
	Args: cobra.NoArgs,
	RunE: runCache,
}

func init() {
	rootCmd.AddCommand(cacheCmd)
}

func runCache(cmd *cobra.Command, args []string) error {
	if err := config.EnsureCacheDir(); err != nil {
		return err
	}
	cachePath := config.CachePath()
	return tui.RunCache(cachePath)
}
