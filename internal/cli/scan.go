package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"audiosort/internal/config"
	"audiosort/internal/tui"

	"github.com/spf13/cobra"
)

var scanCmd = &cobra.Command{
	Use:   "scan <path>",
	Short: "Scan and organize audiobooks",
	Long: `Scan a directory for audiobooks, fetch metadata from multiple sources,
and organize them into a structured format.

This command launches an interactive TUI where you can:
- Review detected audiobooks
- Select which ones to process
- Toggle dry-run with 'd' to simulate without moving or copying files
- Monitor progress in real-time

Flags override the matching config file settings for this run only.`,
	Args: scanArgs,
	RunE: runScan,
}

func init() {
	rootCmd.AddCommand(scanCmd)
	addScanFlags(scanCmd)
}

// addScanFlags declares the scan flags. Their zero defaults mean "use the
// config file value"; only flags given on the command line override it.
func addScanFlags(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringP("output", "o", "", "destination directory (default: default_output from the config)")
	f.String("format", "", "folder layout preset: "+strings.Join(config.AvailableFormats, "|")+" (default: output_format from the config)")
	f.Bool("copy", false, "copy files instead of moving them; --copy=false forces a move (default: copy_mode from the config)")
	f.Int("workers", 0, fmt.Sprintf("number of parallel workers, %d-%d (default: parallel_workers from the config)",
		config.MinParallelWorkers, config.MaxParallelWorkers))
}

// scanArgs requires exactly one source directory, with a clearer message than
// cobra's generic "accepts 1 arg(s)".
func scanArgs(cmd *cobra.Command, args []string) error {
	switch len(args) {
	case 1:
		return nil
	case 0:
		return fmt.Errorf("missing source directory\nusage: %s", cmd.UseLine())
	default:
		return fmt.Errorf("expected one source directory, got %d arguments (quote paths containing spaces)\nusage: %s",
			len(args), cmd.UseLine())
	}
}

func runScan(cmd *cobra.Command, args []string) error {
	sourcePath, cfg, err := resolveScan(cmd, args)
	if err != nil {
		return err
	}
	reportSettings(cmd.ErrOrStderr(), cfg, [2]string{"source", sourcePath})
	prepareCache(cmd)

	// Launch TUI
	return tui.Run(sourcePath, cfg)
}

// resolveScan validates the source directory, loads the config and applies
// the flags that were explicitly set. It returns the absolute source path and
// the effective config.
func resolveScan(cmd *cobra.Command, args []string) (string, *config.Config, error) {
	// filepath.Abs("") is the current directory: an empty argument (e.g. an
	// unset shell variable) must not silently scan, and move, the cwd.
	if strings.TrimSpace(args[0]) == "" {
		return "", nil, errors.New("source directory must not be empty")
	}
	sourcePath, err := absPath(args[0])
	if err != nil {
		return "", nil, fmt.Errorf("invalid source path %q: %w", args[0], err)
	}
	info, err := os.Stat(sourcePath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil, fmt.Errorf("source directory %s does not exist", sourcePath)
	case err != nil:
		return "", nil, fmt.Errorf("cannot access source directory: %w", err)
	case !info.IsDir():
		return "", nil, fmt.Errorf("source %s is not a directory", sourcePath)
	}

	cfg, err := loadConfig(false)
	if err != nil {
		return "", nil, err
	}

	flags := cmd.Flags()
	output := cfg.DefaultOutput
	if flags.Changed("output") {
		output, _ = flags.GetString("output")
		if strings.TrimSpace(output) == "" {
			return "", nil, errors.New("--output must not be empty")
		}
	}
	if cfg.DefaultOutput, err = absPath(output); err != nil {
		return "", nil, fmt.Errorf("invalid destination %q: %w", output, err)
	}
	if flags.Changed("format") {
		format, _ := flags.GetString("format")
		format = strings.ToLower(strings.TrimSpace(format))
		if !slices.Contains(config.AvailableFormats, format) {
			msg := fmt.Sprintf("invalid --format %q: valid layouts are %s", format, strings.Join(config.AvailableFormats, ", "))
			if format == "json" || format == "all" {
				msg += `; sidecar files (opf, cover, json) are chosen with the "outputs" config key`
			}
			return "", nil, errors.New(msg)
		}
		cfg.OutputFormat = format
	}
	if flags.Changed("copy") {
		cfg.CopyMode, _ = flags.GetBool("copy")
	}
	if flags.Changed("workers") {
		workers, _ := flags.GetInt("workers")
		if workers < config.MinParallelWorkers || workers > config.MaxParallelWorkers {
			return "", nil, fmt.Errorf("invalid --workers %d: must be between %d and %d",
				workers, config.MinParallelWorkers, config.MaxParallelWorkers)
		}
		cfg.ParallelWorkers = workers
	}

	if info, err := os.Stat(cfg.DefaultOutput); err == nil && !info.IsDir() {
		return "", nil, fmt.Errorf("destination %s exists and is not a directory", cfg.DefaultOutput)
	}

	return sourcePath, cfg, nil
}
