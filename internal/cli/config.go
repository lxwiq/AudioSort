package cli

import (
	"audiosort/internal/tui"

	"github.com/spf13/cobra"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Manage configuration",
	Long: `View and manage AudioSort configuration.

This command launches an interactive TUI where you can:
- View current settings
- Save configuration
- Reset to defaults

Settings are saved to ~/.config/audiosort/config.yaml, or to the file given
with --config (which is created on save if it does not exist yet). The acquire
section (servers and rules of complete, latest, queue, chapters and relay) is
kept as it is: edit it in the file.`,
	Args: cobra.NoArgs,
	RunE: runConfig,
}

func init() {
	rootCmd.AddCommand(configCmd)
}

func runConfig(cmd *cobra.Command, args []string) error {
	cfg, err := loadConfig(cmd.ErrOrStderr(), true)
	if err != nil {
		return err
	}

	return tui.RunConfig(cfg)
}
