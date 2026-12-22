package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"audiosort/internal/config"

	"github.com/spf13/cobra"
)

// isolate points HOME at a temp dir and resets the package/global state the
// commands depend on, so tests never read or write the real config or cache.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	reset := func() {
		cfgFile = ""
		verbose = false
		config.SetPath("")
	}
	reset()
	t.Cleanup(reset)
	return home
}

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// runScanFlags parses args with a scan command carrying the real scan flags
// and argument validation, and returns what resolveScan produced. The TUI is
// never started.
func runScanFlags(t *testing.T, args ...string) (string, *config.Config, error) {
	t.Helper()
	var (
		source string
		cfg    *config.Config
	)
	cmd := &cobra.Command{
		Use:           "scan <path>",
		Args:          scanArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			source, cfg, err = resolveScan(cmd, args)
			return err
		},
	}
	addScanFlags(cmd)
	cmd.SetArgs(args)
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	err := cmd.Execute()
	return source, cfg, err
}

func TestResolveScan_KeepsConfigValuesWhenFlagsAreNotGiven(t *testing.T) {
	home := isolate(t)
	src := t.TempDir()
	cfgFile = writeFile(t, filepath.Join(home, "custom.yaml"), `
parallel_workers: 8
copy_mode: true
default_output: ~/Library
`)

	gotSrc, cfg, err := runScanFlags(t, src)
	if err != nil {
		t.Fatalf("scan error = %v", err)
	}
	if gotSrc != src {
		t.Errorf("source = %q, want %q", gotSrc, src)
	}
	// The flag default used to clobber this with 4.
	if cfg.ParallelWorkers != 8 {
		t.Errorf("ParallelWorkers = %d, want 8 from the config file", cfg.ParallelWorkers)
	}
	if !cfg.CopyMode {
		t.Error("CopyMode should stay true from the config file")
	}
	if want := filepath.Join(home, "Library"); cfg.DefaultOutput != want {
		t.Errorf("DefaultOutput = %q, want %q", cfg.DefaultOutput, want)
	}
}

func TestResolveScan_FlagsOverrideConfig(t *testing.T) {
	home := isolate(t)
	src := t.TempDir()
	cfgFile = writeFile(t, filepath.Join(home, "c.yaml"), "copy_mode: true\nparallel_workers: 8\n")

	_, cfg, err := runScanFlags(t, src, "-o", "~/Out", "--copy=false", "--workers", "2")
	if err != nil {
		t.Fatalf("scan error = %v", err)
	}
	if want := filepath.Join(home, "Out"); cfg.DefaultOutput != want {
		t.Errorf("DefaultOutput = %q, want %q", cfg.DefaultOutput, want)
	}
	if cfg.CopyMode {
		t.Error("--copy=false should force move mode over copy_mode: true")
	}
	if cfg.ParallelWorkers != 2 {
		t.Errorf("ParallelWorkers = %d, want 2", cfg.ParallelWorkers)
	}
}

func TestResolveScan_RelativePathsBecomeAbsolute(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "books"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	src, cfg, err := runScanFlags(t, "books", "-o", "organized")
	if err != nil {
		t.Fatalf("scan error = %v", err)
	}
	if !filepath.IsAbs(src) || filepath.Base(src) != "books" {
		t.Errorf("source = %q, want an absolute path to books", src)
	}
	if !filepath.IsAbs(cfg.DefaultOutput) || filepath.Base(cfg.DefaultOutput) != "organized" {
		t.Errorf("destination = %q, want an absolute path to organized", cfg.DefaultOutput)
	}

	// The same applies to a relative default_output and --config path.
	writeFile(t, filepath.Join(dir, "rel.yaml"), "default_output: library\n")
	cfgFile = "rel.yaml"
	_, cfg, err = runScanFlags(t, "books")
	if err != nil {
		t.Fatalf("scan error = %v", err)
	}
	if !filepath.IsAbs(cfg.DefaultOutput) || filepath.Base(cfg.DefaultOutput) != "library" {
		t.Errorf("destination = %q, want an absolute path to library", cfg.DefaultOutput)
	}
	if p, _ := config.Path(); !filepath.IsAbs(p) {
		t.Errorf("config path = %q, want it made absolute", p)
	}
}

func TestResolveScan_RejectsInvalidInput(t *testing.T) {
	home := isolate(t)
	src := t.TempDir()
	file := writeFile(t, filepath.Join(home, "file.txt"), "x")
	badConfig := writeFile(t, filepath.Join(home, "bad.yaml"), "paralel_workers: 2\n")

	tests := []struct {
		name    string
		cfgFile string
		args    []string
		want    string
	}{
		{"no source", "", nil, "missing source directory"},
		{"two sources", "", []string{src, src}, "expected one source directory"},
		{"empty source", "", []string{""}, "source directory must not be empty"},
		{"blank source", "", []string{"  "}, "source directory must not be empty"},
		{"missing source", "", []string{filepath.Join(home, "nope")}, "does not exist"},
		{"source is a file", "", []string{file}, "is not a directory"},
		{"zero workers", "", []string{src, "--workers", "0"}, "invalid --workers 0"},
		{"too many workers", "", []string{src, "--workers", "33"}, "between 1 and 32"},
		{"non-numeric workers", "", []string{src, "--workers", "many"}, "many"},
		{"removed --format", "", []string{src, "--format", "plex"}, "unknown flag: --format"},
		{"empty output", "", []string{src, "-o", ""}, "--output must not be empty"},
		{"output is a file", "", []string{src, "-o", file}, "is not a directory"},
		{"missing --config file", filepath.Join(home, "missing.yaml"), []string{src}, "missing.yaml does not exist"},
		{"invalid config file", badConfig, []string{src}, "paralel_workers"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfgFile = tt.cfgFile
			defer func() { cfgFile = ""; config.SetPath("") }()

			_, _, err := runScanFlags(t, tt.args...)
			if err == nil {
				t.Fatal("scan should fail")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestLoadConfig_ExplicitFileIsUsedForSaving(t *testing.T) {
	home := isolate(t)
	custom := filepath.Join(home, "elsewhere", "audiosort.yaml")
	cfgFile = custom

	// The config command may start from a file that does not exist yet...
	cfg, err := loadConfig(io.Discard, true)
	if err != nil {
		t.Fatalf("loadConfig(allowMissing) error = %v", err)
	}
	// ...and saving must then create that file, not the default one.
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if _, err := os.Stat(custom); err != nil {
		t.Errorf("config should be saved to the --config path: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "audiosort", "config.yaml")); !os.IsNotExist(err) {
		t.Error("the default config file must not be written when --config is given")
	}

	// Other commands require the explicit file to exist.
	cfgFile = filepath.Join(home, "typo.yaml")
	if _, err := loadConfig(io.Discard, false); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("loadConfig() error = %v, want a missing-file error", err)
	}
}

func TestLoadConfig_WarnsAboutIgnoredKeys(t *testing.T) {
	home := isolate(t)
	cfgFile = writeFile(t, filepath.Join(home, "old.yaml"), "output_format: plex\n")

	var stderr bytes.Buffer
	if _, err := loadConfig(&stderr, false); err != nil {
		t.Fatalf("loadConfig() error = %v", err)
	}
	if got := stderr.String(); strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, "warning: "+cfgFile+": output_format is ignored") {
		t.Errorf("stderr = %q, want one warning line naming output_format", got)
	}
}

func TestPrepareCache_CreatesCacheDirectory(t *testing.T) {
	home := isolate(t)
	cmd := &cobra.Command{}
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)

	prepareCache(cmd)

	if info, err := os.Stat(filepath.Join(home, ".cache", "audiosort")); err != nil || !info.IsDir() {
		t.Fatalf("cache directory not created: %v", err)
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected warning: %s", stderr.String())
	}
}

func TestReportSettings_OnlyWhenVerbose(t *testing.T) {
	isolate(t)
	cfg := config.DefaultConfig()
	cfg.CopyMode = true
	cfg.Outputs = nil

	var out bytes.Buffer
	reportSettings(&out, cfg, [2]string{"source", "/src"})
	if out.Len() != 0 {
		t.Fatalf("nothing should be printed without --verbose, got %q", out.String())
	}

	verbose = true
	reportSettings(&out, cfg, [2]string{"source", "/src"})
	for _, want := range []string{"config file:", "source:", "/src", "destination:", cfg.DefaultOutput, "mode:", "copy", "outputs:", "none"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("verbose report missing %q:\n%s", want, out.String())
		}
	}
}

func TestSearchQuery_JoinsWords(t *testing.T) {
	tests := map[string][]string{
		"":             nil,
		"harry potter": {"harry", "potter"},
		"dune":         {" dune "},
	}
	for want, args := range tests {
		if got := searchQuery(args); got != want {
			t.Errorf("searchQuery(%q) = %q, want %q", args, got, want)
		}
	}
}

func TestRootCommand_ErrorsAreActionable(t *testing.T) {
	isolate(t)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown flag", []string{"scan", "--wrokers", "2", "/tmp"}, "run 'audiosort scan --help' for usage"},
		{"missing argument", []string{"scan"}, "missing source directory"},
		{"extra argument", []string{"cache", "extra"}, "unknown command"},
		{"unknown command", []string{"sacn"}, "unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rootCmd.SetArgs(tt.args)
			rootCmd.SetOut(&bytes.Buffer{})
			rootCmd.SetErr(&bytes.Buffer{})
			t.Cleanup(func() { rootCmd.SetArgs(nil) })

			err := Execute()
			if err == nil {
				t.Fatal("Execute() should fail")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}
