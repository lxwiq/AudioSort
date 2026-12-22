package cli

import (
	"audiosort/internal/tui"
	"audiosort/internal/version"

	"github.com/spf13/cobra"
)

var (
	cfgFile string
	verbose bool
)

var rootCmd = &cobra.Command{
	Use:   "audiosort",
	Short: "Organize audiobook collections with automatic metadata",
	Long: `AudioSort scans audiobook folders, fetches metadata from multiple sources,
and organizes files into structured formats compatible with popular players
like AudiobookShelf and SmartAudioBookPlayer.

It also looks after an Audiobookshelf library: complete and latest find the
books it lacks, queue sends the chosen releases to ReadMeABook, and chapters
cleans the chapter titles. These four print plain text and suit cron. relay runs
in front of Prowlarr to improve the searches of ReadMeABook.

Run without arguments to launch the interactive menu.`,
	SilenceUsage:  true,
	SilenceErrors: true,
	Version:       version.String(),
	RunE:          runRoot,
}

func runRoot(cmd *cobra.Command, args []string) error {
	// Load config
	cfg, err := loadConfig(cmd.ErrOrStderr(), false)
	if err != nil {
		return err
	}
	reportSettings(cmd.ErrOrStderr(), cfg)
	prepareCache(cmd)

	// Launch main menu TUI
	return tui.RunMenuWithAction(cfg)
}

// Execute runs the CLI. main prints the returned error to stderr and exits
// with status 1.
func Execute() error {
	return rootCmd.Execute()
}

func init() {
	// Global flags
	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default ~/.config/audiosort/config.yaml)")
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "print the effective settings to stderr before starting")
	rootCmd.SetFlagErrorFunc(flagError)
	rootCmd.AddCommand(newCompleteCmd(), newLatestCmd(), newQueueCmd(), newChaptersCmd(), newRelayCmd())
}
