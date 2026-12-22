package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()

	if cfg == nil {
		t.Fatal("DefaultConfig() returned nil")
	}

	// Check default sources (audiobook-specific source first)
	expectedSources := []string{"audible", "bookinfo", "googlebooks", "openlibrary"}
	if len(cfg.Sources) != len(expectedSources) {
		t.Errorf("Sources length = %d, want %d", len(cfg.Sources), len(expectedSources))
	}
	for i, src := range expectedSources {
		if cfg.Sources[i] != src {
			t.Errorf("Sources[%d] = %q, want %q", i, cfg.Sources[i], src)
		}
	}

	// Check other defaults

	// DefaultOutput should be ~/Audiobooks-organized
	home, _ := os.UserHomeDir()
	expectedOutput := filepath.Join(home, "Audiobooks-organized")
	if cfg.DefaultOutput != expectedOutput {
		t.Errorf("DefaultOutput = %q, want %q", cfg.DefaultOutput, expectedOutput)
	}

	if cfg.CopyMode != false {
		t.Errorf("CopyMode = %v, want false", cfg.CopyMode)
	}
	if cfg.ParallelWorkers != 4 {
		t.Errorf("ParallelWorkers = %d, want 4", cfg.ParallelWorkers)
	}
	if cfg.SkipExisting != true {
		t.Errorf("SkipExisting = %v, want true", cfg.SkipExisting)
	}
	if cfg.PreferredLanguage != "fr" {
		t.Errorf("PreferredLanguage = %q, want %q", cfg.PreferredLanguage, "fr")
	}
}

func TestConfig_YAMLSerialization(t *testing.T) {
	cfg := &Config{
		Sources:           []string{"source1", "source2"},
		DefaultOutput:     "/tmp/output",
		CopyMode:          true,
		ParallelWorkers:   8,
		SkipExisting:      false,
		PreferredLanguage: "fr",
	}

	// Marshal to YAML
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("yaml.Marshal() error = %v", err)
	}

	// Unmarshal back
	var loaded Config
	if err := yaml.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}

	// Verify all fields
	if len(loaded.Sources) != 2 {
		t.Errorf("Sources length = %d, want 2", len(loaded.Sources))
	}
	if loaded.DefaultOutput != "/tmp/output" {
		t.Errorf("DefaultOutput = %q, want %q", loaded.DefaultOutput, "/tmp/output")
	}
	if loaded.CopyMode != true {
		t.Errorf("CopyMode = %v, want true", loaded.CopyMode)
	}
	if loaded.ParallelWorkers != 8 {
		t.Errorf("ParallelWorkers = %d, want 8", loaded.ParallelWorkers)
	}
	if loaded.SkipExisting != false {
		t.Errorf("SkipExisting = %v, want false", loaded.SkipExisting)
	}
	if loaded.PreferredLanguage != "fr" {
		t.Errorf("PreferredLanguage = %q, want %q", loaded.PreferredLanguage, "fr")
	}
}

func TestConfig_SaveAndLoad(t *testing.T) {
	// Create a temp directory for testing
	tempDir := t.TempDir()
	configFile := filepath.Join(tempDir, "config.yaml")

	cfg := &Config{
		Sources:           []string{"test1", "test2"},
		DefaultOutput:     "/test/output",
		CopyMode:          true,
		ParallelWorkers:   2,
		SkipExisting:      false,
		PreferredLanguage: "de",
	}

	// Save to file
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("yaml.Marshal() error = %v", err)
	}
	if err := os.WriteFile(configFile, data, 0644); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}

	// Load from file
	loadedData, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatalf("os.ReadFile() error = %v", err)
	}

	var loaded Config
	if err := yaml.Unmarshal(loadedData, &loaded); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}

	// Verify
	if loaded.DefaultOutput != "/test/output" {
		t.Errorf("DefaultOutput = %q, want %q", loaded.DefaultOutput, "/test/output")
	}
	if loaded.ParallelWorkers != 2 {
		t.Errorf("ParallelWorkers = %d, want 2", loaded.ParallelWorkers)
	}
}

func TestConfig_PartialYAML(t *testing.T) {
	// Test that partial YAML only overrides specified fields
	cfg := DefaultConfig()

	partialYAML := `
default_output: /elsewhere
copy_mode: true
`
	if err := yaml.Unmarshal([]byte(partialYAML), cfg); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}

	// Overridden fields
	if cfg.DefaultOutput != "/elsewhere" {
		t.Errorf("DefaultOutput = %q, want %q", cfg.DefaultOutput, "/elsewhere")
	}
	if cfg.CopyMode != true {
		t.Errorf("CopyMode = %v, want true", cfg.CopyMode)
	}

	// Preserved defaults
	if cfg.ParallelWorkers != 4 {
		t.Errorf("ParallelWorkers = %d, want 4 (should be preserved)", cfg.ParallelWorkers)
	}
	if cfg.PreferredLanguage != "fr" {
		t.Errorf("PreferredLanguage = %q, want %q (should be preserved)", cfg.PreferredLanguage, "fr")
	}
}

func TestConfig_EmptyYAML(t *testing.T) {
	cfg := DefaultConfig()

	if err := yaml.Unmarshal([]byte(""), cfg); err != nil {
		t.Fatalf("yaml.Unmarshal() error = %v", err)
	}

	// All defaults should be preserved
	if !cfg.SkipExisting {
		t.Error("SkipExisting = false, want true")
	}
	if cfg.ParallelWorkers != 4 {
		t.Errorf("ParallelWorkers = %d, want 4", cfg.ParallelWorkers)
	}
}

func TestConfig_YAMLTags(t *testing.T) {
	// Verify YAML field names match expected tags
	cfg := &Config{
		Sources:           []string{"test"},
		DefaultOutput:     "test",
		CopyMode:          true,
		ParallelWorkers:   1,
		SkipExisting:      true,
		PreferredLanguage: "test",
	}

	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("yaml.Marshal() error = %v", err)
	}

	yamlStr := string(data)

	expectedFields := []string{
		"sources:",
		"default_output:",
		"copy_mode:",
		"parallel_workers:",
		"skip_existing:",
		"preferred_language:",
	}

	for _, field := range expectedFields {
		if !contains(yamlStr, field) {
			t.Errorf("YAML output missing field %q", field)
		}
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsHelper(s, substr))
}

func containsHelper(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// Config files written by earlier versions must keep loading: "bnf" was a
// default source with no implementation (ignored).
func TestLoadFile_DropsLegacySource(t *testing.T) {
	cfg, err := LoadFile(writeConfig(t, "sources: [googlebooks, openlibrary, BNF, audible, bnf]\n"))
	if err != nil {
		t.Fatalf("LoadFile() error = %v, want legacy config to load", err)
	}
	if want := []string{"googlebooks", "openlibrary", "audible"}; !slices.Equal(cfg.Sources, want) {
		t.Errorf("Sources = %v, want %v", cfg.Sources, want)
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("Warnings = %q, want none", cfg.Warnings)
	}
}

// output_format never had any effect: a leftover key is accepted whatever its
// value, reported, and gone after the next save.
func TestLoadFile_IgnoresRemovedOutputFormat(t *testing.T) {
	for _, value := range []string{"plex", "ALL", "[json]", ""} {
		t.Run(value, func(t *testing.T) {
			path := writeConfig(t, "output_format: "+value+"\nparallel_workers: 7\nacquire:\n  min_seeders: 5\n")
			cfg, err := LoadFile(path)
			if err != nil {
				t.Fatalf("LoadFile() error = %v", err)
			}
			if cfg.ParallelWorkers != 7 || cfg.Acquire.MinSeeders != 5 || cfg.Acquire.MaxActive != 24 {
				t.Errorf("the other keys were not read as usual: %+v", cfg)
			}
			if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], path+": output_format is ignored") {
				t.Errorf("Warnings = %q, want one naming the file and the key", cfg.Warnings)
			}

			if err := cfg.SaveFile(path); err != nil {
				t.Fatalf("SaveFile() error = %v", err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "output_format") || strings.Contains(strings.ToLower(string(data)), "warnings") {
				t.Errorf("the saved file should only hold settings:\n%s", data)
			}
			if cfg, err = LoadFile(path); err != nil || len(cfg.Warnings) != 0 {
				t.Errorf("LoadFile() after a save = %v, warnings %q", err, cfg.Warnings)
			}
		})
	}
}

func TestLoadFile_StillRejectsUnknownValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("sources: [goodreads]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(path); err == nil {
		t.Fatal("LoadFile() error = nil, want unknown source rejected")
	}
}
