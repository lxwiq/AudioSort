package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"audiosort/internal/config"

	"github.com/spf13/cobra"
)

// loadConfig loads the file named by --config, or the default config file,
// and validates it. Errors are returned rather than replaced by the defaults:
// silently ignoring a broken config could, for instance, move files that the
// user asked to copy. An explicitly named file must exist unless allowMissing
// is set (the config command may be about to create it).
func loadConfig(allowMissing bool) (*config.Config, error) {
	if cfgFile != "" {
		path, err := absPath(cfgFile)
		if err != nil {
			return nil, fmt.Errorf("invalid --config %q: %w", cfgFile, err)
		}
		if !allowMissing {
			if _, err := os.Stat(path); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil, fmt.Errorf("config file %s does not exist", path)
				}
				return nil, fmt.Errorf("cannot read config file: %w", err)
			}
		}
		// Load and every later Save (e.g. from the config editor) use it.
		config.SetPath(path)
	}
	return config.Load()
}

// prepareCache creates the metadata cache directory, which the cache store
// does not do itself, so caching works on the very first run. A failure only
// disables the cache, so it is a warning rather than an error.
func prepareCache(cmd *cobra.Command) {
	if err := config.EnsureCacheDir(); err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: metadata cache disabled: %v\n", err)
	}
}

// absPath expands a leading ~ and makes path absolute.
func absPath(path string) (string, error) {
	return filepath.Abs(config.ExpandHome(path))
}

// flagError adds a pointer to the command's help to flag parsing errors
// (usage is otherwise silenced).
func flagError(cmd *cobra.Command, err error) error {
	return fmt.Errorf("%w\nrun '%s --help' for usage", err, cmd.CommandPath())
}

// reportSettings prints the effective settings to w when --verbose is set.
// It runs before the TUI takes over the screen, so the summary is visible
// again once the TUI exits.
func reportSettings(w io.Writer, cfg *config.Config, extra ...[2]string) {
	if !verbose {
		return
	}
	path, err := config.Path()
	if err != nil {
		path = "(unknown: " + err.Error() + ")"
	}
	mode := "move"
	if cfg.CopyMode {
		mode = "copy"
	}
	rows := append([][2]string{{"config file", path}}, extra...)
	rows = append(rows,
		[2]string{"destination", cfg.DefaultOutput},
		[2]string{"mode", mode},
		[2]string{"skip existing", fmt.Sprintf("%t", cfg.SkipExisting)},
		[2]string{"workers", fmt.Sprintf("%d", cfg.ParallelWorkers)},
		[2]string{"layout", cfg.OutputFormat},
		[2]string{"sources", listOrNone(cfg.Sources, "all")},
		[2]string{"outputs", listOrNone(cfg.Outputs, "none")},
		[2]string{"language", cfg.PreferredLanguage},
		[2]string{"cache", config.CachePath()},
	)
	for _, r := range rows {
		fmt.Fprintf(w, "%-14s %s\n", r[0]+":", r[1])
	}
}

func listOrNone(items []string, empty string) string {
	if len(items) == 0 {
		return empty
	}
	return strings.Join(items, ", ")
}
