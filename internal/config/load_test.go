package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// isolateHome points the home directory at a temp dir so tests never touch
// the real ~/.config or ~/.cache, and resets any SetPath override.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	SetPath("")
	t.Cleanup(func() { SetPath("") })
	return home
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefaultConfig_IsValid(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("DefaultConfig().Validate() = %v", err)
	}
}

func TestLoadFile_MissingOrEmptyFileYieldsDefaults(t *testing.T) {
	isolateHome(t)
	want := DefaultConfig()

	for name, path := range map[string]string{
		"missing":       filepath.Join(t.TempDir(), "nope.yaml"),
		"empty":         writeConfig(t, ""),
		"comments only": writeConfig(t, "# nothing here\n"),
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := LoadFile(path)
			if err != nil {
				t.Fatalf("LoadFile() error = %v", err)
			}
			if cfg.ParallelWorkers != want.ParallelWorkers || cfg.OutputFormat != want.OutputFormat ||
				cfg.DefaultOutput != want.DefaultOutput || !slices.Equal(cfg.Sources, want.Sources) {
				t.Errorf("LoadFile() = %+v, want defaults %+v", cfg, want)
			}
		})
	}
}

func TestLoadFile_NormalizesValues(t *testing.T) {
	home := isolateHome(t)
	path := writeConfig(t, `
sources: [" Audible ", GoogleBooks, audible]
outputs: [OPF, json, opf]
output_format: " Plex "
default_output: ~/Books
preferred_language: " en-GB "
`)

	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile() error = %v", err)
	}
	if want := []string{"audible", "googlebooks"}; !slices.Equal(cfg.Sources, want) {
		t.Errorf("Sources = %q, want %q", cfg.Sources, want)
	}
	if want := []string{"opf", "json"}; !slices.Equal(cfg.Outputs, want) {
		t.Errorf("Outputs = %q, want %q", cfg.Outputs, want)
	}
	if cfg.OutputFormat != "plex" {
		t.Errorf("OutputFormat = %q, want plex", cfg.OutputFormat)
	}
	if want := filepath.Join(home, "Books"); cfg.DefaultOutput != want {
		t.Errorf("DefaultOutput = %q, want %q (~ expanded)", cfg.DefaultOutput, want)
	}
	if cfg.PreferredLanguage != "en-GB" {
		t.Errorf("PreferredLanguage = %q, want en-GB", cfg.PreferredLanguage)
	}
	// Untouched keys keep their defaults.
	if cfg.ParallelWorkers != 4 || !cfg.SkipExisting {
		t.Errorf("defaults not preserved: workers=%d skip=%v", cfg.ParallelWorkers, cfg.SkipExisting)
	}
}

func TestLoadFile_ReportsBadFilesClearly(t *testing.T) {
	isolateHome(t)
	tests := []struct {
		name    string
		content string
		want    []string // substrings the error must contain
	}{
		{
			name:    "syntax error",
			content: "parallel_workers: 4\nsources: [audible\n",
			want:    []string{"invalid config file", "line"},
		},
		{
			name:    "typo in key",
			content: "copy_mod: true\n",
			want:    []string{"copy_mod", "line 1"},
		},
		{
			name:    "wrong type",
			content: "parallel_workers: four\n",
			want:    []string{"four", "line 1"},
		},
		{
			name:    "workers out of range",
			content: "parallel_workers: 0\n",
			want:    []string{"parallel_workers must be between 1 and 32 (got 0)"},
		},
		{
			name:    "unknown source and output",
			content: "sources: [audibel]\noutputs: [nfo]\n",
			want:    []string{`unknown source "audibel"`, "audible, bookinfo", `unknown output "nfo"`},
		},
		{
			// Legacy json/all are migrated (TestLoadFile_MigratesLegacyValues);
			// anything else is still rejected.
			name:    "unknown output_format",
			content: "output_format: epub\n",
			want:    []string{`unknown format "epub"`, "audiobookshelf, plex"},
		},
		{
			name:    "bad language",
			content: "preferred_language: \"fr fr\"\n",
			want:    []string{`preferred_language "fr fr"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.content)
			_, err := LoadFile(path)
			if err == nil {
				t.Fatal("LoadFile() should fail")
			}
			msg := err.Error()
			if !strings.Contains(msg, path) {
				t.Errorf("error %q should name the file %s", msg, path)
			}
			for _, w := range tt.want {
				if !strings.Contains(msg, w) {
					t.Errorf("error %q should contain %q", msg, w)
				}
			}
		})
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{"defaults", func(*Config) {}, ""},
		{"min workers", func(c *Config) { c.ParallelWorkers = MinParallelWorkers }, ""},
		{"max workers", func(c *Config) { c.ParallelWorkers = MaxParallelWorkers }, ""},
		{"too many workers", func(c *Config) { c.ParallelWorkers = MaxParallelWorkers + 1 }, "parallel_workers"},
		{"negative workers", func(c *Config) { c.ParallelWorkers = -1 }, "parallel_workers"},
		{"no sources means all", func(c *Config) { c.Sources = nil }, ""},
		{"no outputs", func(c *Config) { c.Outputs = []string{} }, ""},
		{"unknown source", func(c *Config) { c.Sources = []string{"goodreads"} }, "goodreads"},
		{"unknown format", func(c *Config) { c.OutputFormat = "kindle" }, "kindle"},
		{"empty output dir", func(c *Config) { c.DefaultOutput = "" }, "default_output"},
		{"empty language", func(c *Config) { c.PreferredLanguage = "" }, "preferred_language must not be empty"},
		{"language name", func(c *Config) { c.PreferredLanguage = "french" }, ""},
		{"language with region", func(c *Config) { c.PreferredLanguage = "pt_BR" }, ""},
		{"single letter language", func(c *Config) { c.PreferredLanguage = "f" }, "preferred_language"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tt.mutate(cfg)
			err := cfg.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidate_ReportsAllProblems(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ParallelWorkers = 0
	cfg.Sources = []string{"nope"}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "parallel_workers") || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("Validate() = %v, want both problems reported", err)
	}
}

func TestSaveFile_CreatesParentsAndRoundTrips(t *testing.T) {
	isolateHome(t)
	dir := filepath.Join(t.TempDir(), "nested", "audiosort")
	path := filepath.Join(dir, "config.yaml")

	cfg := DefaultConfig()
	cfg.Sources = []string{"openlibrary", "audible"}
	cfg.Outputs = []string{"json"}
	cfg.OutputFormat = "plex"
	cfg.DefaultOutput = "/srv/audiobooks"
	cfg.CopyMode = true
	cfg.ParallelWorkers = 8
	cfg.SkipExisting = false
	cfg.PreferredLanguage = "de"

	if err := cfg.SaveFile(path); err != nil {
		t.Fatalf("SaveFile() error = %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("config file should exist: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Errorf("new config file mode = %v, want 0644", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("directory should only hold config.yaml, got %d entries (temp file left?)", len(entries))
	}

	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile() error = %v", err)
	}
	if !slices.Equal(loaded.Sources, cfg.Sources) || !slices.Equal(loaded.Outputs, cfg.Outputs) ||
		loaded.OutputFormat != "plex" || loaded.DefaultOutput != "/srv/audiobooks" || !loaded.CopyMode ||
		loaded.ParallelWorkers != 8 || loaded.SkipExisting || loaded.PreferredLanguage != "de" {
		t.Errorf("round trip mismatch: saved %+v, loaded %+v", cfg, loaded)
	}
}

func TestSaveFile_KeepsExistingPermissions(t *testing.T) {
	isolateHome(t)
	path := writeConfig(t, "parallel_workers: 2\n")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := DefaultConfig().SaveFile(path); err != nil {
		t.Fatalf("SaveFile() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("mode = %v, want the existing 0600 preserved", got)
	}
}

func TestSaveFile_FollowsSymlink(t *testing.T) {
	isolateHome(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "audiosort.yaml")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("parallel_workers: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}

	cfg := DefaultConfig()
	cfg.ParallelWorkers = 7
	if err := cfg.SaveFile(link); err != nil {
		t.Fatalf("SaveFile() error = %v", err)
	}

	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Error("SaveFile() replaced the symlink with a regular file")
	}
	loaded, err := LoadFile(target)
	if err != nil {
		t.Fatalf("LoadFile(target) error = %v", err)
	}
	if loaded.ParallelWorkers != 7 {
		t.Errorf("symlink target not updated: workers = %d, want 7", loaded.ParallelWorkers)
	}
	fi, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Errorf("target mode = %v, want the existing 0600 preserved", got)
	}
}

func TestSaveFile_InvalidConfigLeavesFileUntouched(t *testing.T) {
	isolateHome(t)
	path := writeConfig(t, "parallel_workers: 2\n")

	cfg := DefaultConfig()
	cfg.ParallelWorkers = 0
	if err := cfg.SaveFile(path); err == nil {
		t.Fatal("SaveFile() should reject an invalid config")
	}
	if data, _ := os.ReadFile(path); string(data) != "parallel_workers: 2\n" {
		t.Errorf("config file changed to %q", data)
	}
}

func TestPath_DefaultAndOverride(t *testing.T) {
	home := isolateHome(t)

	got, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".config", "audiosort", "config.yaml"); got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}

	custom := filepath.Join(t.TempDir(), "custom.yaml")
	SetPath(custom)
	if got, _ := Path(); got != custom {
		t.Errorf("Path() with override = %q, want %q", got, custom)
	}

	cfg := DefaultConfig()
	cfg.ParallelWorkers = 3
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if _, err := os.Stat(custom); err != nil {
		t.Errorf("Save() should write the override path: %v", err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.ParallelWorkers != 3 {
		t.Errorf("Load() did not read the override path (workers = %d)", loaded.ParallelWorkers)
	}
	if _, err := os.Stat(filepath.Join(home, ".config")); !os.IsNotExist(err) {
		t.Error("the default location must not be touched while an override is set")
	}

	SetPath("")
	if got, _ := Path(); got == custom {
		t.Error("SetPath(\"\") should restore the default path")
	}
}

func TestExpandHome(t *testing.T) {
	home := isolateHome(t)
	tests := map[string]string{
		"~":              home,
		"~/Audiobooks":   filepath.Join(home, "Audiobooks"),
		"/abs/path":      "/abs/path",
		"relative/path":  "relative/path",
		"~otheruser/x":   "~otheruser/x",
		"dir/~/not-home": "dir/~/not-home",
		"":               "",
	}
	for in, want := range tests {
		if got := ExpandHome(in); got != want {
			t.Errorf("ExpandHome(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEnsureCacheDir(t *testing.T) {
	home := isolateHome(t)
	if err := EnsureCacheDir(); err != nil {
		t.Fatalf("EnsureCacheDir() error = %v", err)
	}
	if info, err := os.Stat(filepath.Dir(CachePath())); err != nil || !info.IsDir() {
		t.Fatalf("cache directory not created: %v", err)
	}
	if !strings.HasPrefix(CachePath(), home) {
		t.Errorf("CachePath() = %q, want it under %q", CachePath(), home)
	}
}
