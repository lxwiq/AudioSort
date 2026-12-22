package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"audiosort/internal/release"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	Sources           []string `yaml:"sources"`
	Outputs           []string `yaml:"outputs"`
	DefaultOutput     string   `yaml:"default_output"`
	CopyMode          bool     `yaml:"copy_mode"`
	ParallelWorkers   int      `yaml:"parallel_workers"`
	SkipExisting      bool     `yaml:"skip_existing"`
	PreferredLanguage string   `yaml:"preferred_language"`
	Acquire           Acquire  `yaml:"acquire"`

	// Warnings tells what LoadFile accepted but ignored, for the user to see. It
	// is not a setting.
	Warnings []string `yaml:"-"`
}

// Bounds accepted for parallel_workers.
const (
	MinParallelWorkers = 1
	MaxParallelWorkers = 32
)

// AvailableSources is the canonical list of metadata sources, in the default
// query order (audiobook-specific sources first for richer metadata). It is the
// single source of truth shared by the config defaults and the TUI editor.
var AvailableSources = []string{"audible", "bookinfo", "googlebooks", "openlibrary"}

// AvailableOutputs is the canonical list of sidecar files the pipeline can emit
// next to each organized book.
var AvailableOutputs = []string{"opf", "cover", "json"}

func DefaultConfig() *Config {
	home, _ := os.UserHomeDir()
	defaultOutput := filepath.Join(home, "Audiobooks-organized")

	return &Config{
		Sources:           append([]string(nil), AvailableSources...),
		Outputs:           []string{"opf", "cover"},
		DefaultOutput:     defaultOutput,
		CopyMode:          false,
		ParallelWorkers:   4,
		SkipExisting:      true,
		PreferredLanguage: "fr",
		Acquire:           defaultAcquire(),
	}
}

// CachePath returns the single canonical path to the on-disk metadata cache.
func CachePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".cache", "audiosort", "metadata.db")
	}
	return filepath.Join(home, ".cache", "audiosort", "metadata.db")
}

// EnsureCacheDir creates the directory holding CachePath() if it is missing.
// The cache store does not create it, so without this the cache stays
// disabled until the directory exists.
func EnsureCacheDir() error {
	if err := os.MkdirAll(filepath.Dir(CachePath()), 0o755); err != nil {
		return fmt.Errorf("failed to create cache directory: %w", err)
	}
	return nil
}

// StateDir returns the directory holding what the commands remember between
// runs (search history, queue, original chapters). Unlike CachePath it has no
// fallback: with a state kept somewhere else, a scheduled run would forget
// what it has already requested.
func StateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to locate the state directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", "audiosort"), nil
}

// ExpandHome replaces a leading "~" or "~/" in path with the user's home
// directory. Any other path (including "~user/...") is returned unchanged, as
// is path when the home directory cannot be determined.
func ExpandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, "~"+string(filepath.Separator)) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}

// languageTag matches a language code such as "fr", "en-GB", "pt_BR" or a
// plain language name such as "french".
var languageTag = regexp.MustCompile(`^[A-Za-z]{2,8}([-_][A-Za-z0-9]{1,8})*$`)

// Validate checks every setting and reports all problems at once, naming the
// offending config keys.
func (c *Config) Validate() error {
	var errs []error

	for _, s := range c.Sources {
		if !slices.Contains(AvailableSources, s) {
			errs = append(errs, fmt.Errorf("sources: unknown source %q (valid: %s)", s, strings.Join(AvailableSources, ", ")))
		}
	}

	for _, o := range c.Outputs {
		if !slices.Contains(AvailableOutputs, o) {
			errs = append(errs, fmt.Errorf("outputs: unknown output %q (valid: %s)", o, strings.Join(AvailableOutputs, ", ")))
		}
	}

	if c.DefaultOutput == "" {
		errs = append(errs, errors.New("default_output must not be empty"))
	}

	if c.ParallelWorkers < MinParallelWorkers || c.ParallelWorkers > MaxParallelWorkers {
		errs = append(errs, fmt.Errorf("parallel_workers must be between %d and %d (got %d)",
			MinParallelWorkers, MaxParallelWorkers, c.ParallelWorkers))
	}

	switch {
	case c.PreferredLanguage == "":
		errs = append(errs, errors.New("preferred_language must not be empty"))
	case !languageTag.MatchString(c.PreferredLanguage):
		errs = append(errs, fmt.Errorf("preferred_language %q is not a language code (e.g. en, fr, en-GB)", c.PreferredLanguage))
	}

	errs = append(errs, c.Acquire.validate()...)

	return errors.Join(errs...)
}

// normalize canonicalizes user-entered values before validation: names are
// trimmed and lower-cased, duplicate list entries dropped, and a leading "~"
// in default_output expanded.
func (c *Config) normalize() {
	c.Sources = normalizeNames(c.Sources)
	c.Outputs = normalizeNames(c.Outputs)
	c.PreferredLanguage = strings.TrimSpace(c.PreferredLanguage)
	// "Français" is "fr". A code is kept as written: its region counts.
	if code := release.LanguageCode(c.PreferredLanguage); len(code) == 2 && !strings.ContainsAny(c.PreferredLanguage, "-_ ") {
		c.PreferredLanguage = code
	}
	c.DefaultOutput = ExpandHome(strings.TrimSpace(c.DefaultOutput))
	c.Acquire.normalize()
}

// legacySources are source names that earlier AudioSort versions wrote into
// config files but that never had an implementation; they were ignored then.
var legacySources = []string{"bnf"}

// migrateLegacy rewrites values saved by earlier versions so their config
// files keep loading with the behavior they had, instead of failing
// validation. It runs after normalize, on lower-cased names.
func (c *Config) migrateLegacy() {
	if c.Sources != nil {
		c.Sources = slices.DeleteFunc(c.Sources, func(s string) bool {
			return slices.Contains(legacySources, s)
		})
	}
}

func normalizeNames(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// pathOverride, when set, replaces the default config file location.
var pathOverride string

// SetPath makes Load and Save use the given config file instead of the
// default location (the --config flag). An empty path restores the default.
func SetPath(path string) {
	pathOverride = path
}

// Path returns the config file used by Load and Save: the SetPath override if
// any, otherwise ~/.config/audiosort/config.yaml on every platform.
func Path() (string, error) {
	if pathOverride != "" {
		return pathOverride, nil
	}
	return configPath()
}

func configPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to get user home directory: %w", err)
	}
	return filepath.Join(home, ".config", "audiosort", "config.yaml"), nil
}

// Load reads and validates the config file at Path(). A missing file is not
// an error: the defaults are returned.
func Load() (*Config, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	return LoadFile(path)
}

// configFile is a config with the keys that no longer exist. They are declared
// here so that old files keep loading, and only here so that a save drops them.
type configFile struct {
	*Config      `yaml:",inline"`
	OutputFormat yaml.Node `yaml:"output_format"`
}

// LoadFile reads the YAML config file at path on top of the defaults, so keys
// absent from the file keep their default value. A missing file yields the
// defaults. Malformed YAML, unknown keys (usually typos) and invalid values are
// reported with the file path and, for YAML errors, the line number.
func LoadFile(path string) (*Config, error) {
	cfg := DefaultConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return cfg, nil
		}
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	file := configFile{Config: cfg}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil && !errors.Is(err, io.EOF) { // io.EOF: empty file
		if strings.Contains(err.Error(), "into time.Duration") {
			err = fmt.Errorf("%w\n(a duration is a number with a unit, such as 12s or 1m30s)", err)
		}
		return nil, fmt.Errorf("invalid config file %s: %w", path, err)
	}

	if !file.OutputFormat.IsZero() {
		cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("%s: output_format is ignored and can be removed, "+
			"the folder layout is always detected", path))
	}

	cfg.normalize()
	cfg.migrateLegacy()
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config file %s:\n%w", path, err)
	}

	return cfg, nil
}

// Save validates the config and writes it to Path().
func (c *Config) Save() error {
	path, err := Path()
	if err != nil {
		return err
	}
	return c.SaveFile(path)
}

// SaveFile normalizes and validates the config, then writes it to path,
// creating parent directories (0755) as needed. The file is replaced
// atomically, keeping its permissions if it already exists (0644 otherwise),
// so an interrupted save never leaves a truncated config behind.
func (c *Config) SaveFile(path string) error {
	c.normalize()
	if err := c.Validate(); err != nil {
		return err
	}

	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}

	// A symlinked config (e.g. kept in a dotfiles repo) must be updated in
	// place: renaming over the link would replace it with a regular file and
	// leave the real file stale.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	perm := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}

	if err := writeFileAtomic(path, data, perm); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}
	return nil
}

// writeFileAtomic writes data to a temporary file next to path and renames it
// over path, removing the temporary file on any failure.
func writeFileAtomic(path string, data []byte, perm fs.FileMode) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Chmod(perm); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
