package config

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLoadFile_AcquireDefaults(t *testing.T) {
	isolateHome(t)
	want := Acquire{
		MinSeeders:         3,
		MinDurationMinutes: 45,
		MaxSeriesVolumes:   40,
		SearchPause:        12 * time.Second,
		MaxActive:          24,
		MaxActiveMP3:       12,
		FeedCategory:       3030,
	}

	for name, content := range map[string]string{
		"file written before the section existed": "copy_mode: true\nparallel_workers: 2\n",
		"empty section": "acquire:\n",
		"empty map":     "acquire: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := LoadFile(writeConfig(t, content))
			if err != nil {
				t.Fatalf("LoadFile() error = %v", err)
			}
			if !reflect.DeepEqual(cfg.Acquire, want) {
				t.Errorf("Acquire = %+v, want %+v", cfg.Acquire, want)
			}
		})
	}
}

func TestLoadFile_AcquirePartialSection(t *testing.T) {
	home := isolateHome(t)
	cfg, err := LoadFile(writeConfig(t, `
acquire:
  audiobookshelf_url: " https://books.example.com/audiobookshelf/ "
  library_path: " ~/Library/Books/ "
  readmeabook_url: http://[::1]:3030
  search_pause: 1m30s
  feed_indexers: [2, 7]
  exclude: [b0example1, " B0EXAMPLE1 ", 0123456789, 12345678E9, ""]
`))
	if err != nil {
		t.Fatalf("LoadFile() error = %v", err)
	}

	want := defaultAcquire()
	want.AudiobookshelfURL = "https://books.example.com/audiobookshelf" // a sub-path is valid
	want.LibraryPath = filepath.Join(home, "Library", "Books")
	want.ReadMeABookURL = "http://[::1]:3030"
	want.SearchPause = 90 * time.Second
	want.FeedIndexers = []int{2, 7}
	// ASINs made of digits must not be read as numbers.
	want.Exclude = []string{"B0EXAMPLE1", "0123456789", "12345678E9"}
	if !reflect.DeepEqual(cfg.Acquire, want) {
		t.Errorf("Acquire = %+v\nwant      %+v", cfg.Acquire, want)
	}
}

func TestLoadFile_AcquireBadValues(t *testing.T) {
	isolateHome(t)
	tests := []struct {
		name    string
		content string
		want    []string
	}{
		{
			name:    "typo in key",
			content: "acquire:\n  min_seders: 2\n",
			want:    []string{"min_seders", "line 2"},
		},
		{
			name:    "secret in the file",
			content: "acquire:\n  token: abc\n",
			want:    []string{"token", "line 2"},
		},
		{
			name:    "pause without a unit",
			content: "acquire:\n  search_pause: 12\n",
			want:    []string{"line 2", "a number with a unit, such as 12s"},
		},
		{
			name:    "pause with an unknown unit",
			content: "acquire:\n  search_pause: 12 seconds\n",
			want:    []string{"line 2", "a number with a unit, such as 12s"},
		},
		{
			name: "every problem at once",
			content: `
parallel_workers: 0
acquire:
  audiobookshelf_url: books.example.com
  readmeabook_url: ftp://example.com
  prowlarr_url: "http://"
  library_path: books/audio
  min_seeders: 0
  min_duration_minutes: -1
  max_series_volumes: 0
  search_pause: 1s
  max_active: 0
  max_active_mp3: -2
  feed_indexers: [1, 0]
  feed_category: 0
  exclude: [nope]
`,
			want: []string{
				"parallel_workers",
				"acquire.audiobookshelf_url: must be an http:// or https:// URL",
				"acquire.readmeabook_url: must be an http:// or https:// URL",
				"acquire.prowlarr_url: must be an http:// or https:// URL",
				`acquire.library_path must be an absolute path (got "books/audio")`,
				"acquire.min_seeders must be at least 1 (got 0)",
				"acquire.min_duration_minutes must be at least 0 (got -1)",
				"acquire.max_series_volumes must be at least 1 (got 0)",
				"acquire.search_pause must be at least 5s (got 1s): trackers limit the request rate",
				"acquire.max_active must be at least 1 (got 0)",
				"acquire.max_active_mp3 must be at least 1 (got -2)",
				"acquire.feed_indexers: 0 is not a Prowlarr indexer ID",
				"acquire.feed_category must be at least 1 (got 0)",
				`acquire.exclude: "NOPE" is not an ASIN`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadFile(writeConfig(t, tt.content))
			if err == nil {
				t.Fatal("LoadFile() should fail")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error should contain %q:\n%v", w, err)
				}
			}
		})
	}
}

// Whatever is wrong with a URL, its password must not end up in a terminal or
// a cron mail.
func TestCheckServerURL_NeverRepeatsThePassword(t *testing.T) {
	const password = "hunter2"
	for name, raw := range map[string]string{
		"credentials":         "https://admin:" + password + "@books.example.com",
		"invalid escape":      "https://admin:" + password + "%zz@books.example.com",
		"password as port":    "https://admin:" + password,
		"unsupported scheme":  "ftp://admin:" + password + "@books.example.com",
		"key in query string": "https://books.example.com?apikey=" + password,
		"key in fragment":     "https://books.example.com#" + password,
	} {
		t.Run(name, func(t *testing.T) {
			err := checkServerURL(raw)
			if err == nil {
				t.Fatalf("checkServerURL(%q) = nil, want an error", raw)
			}
			if strings.Contains(err.Error(), password) {
				t.Errorf("the error repeats the password: %v", err)
			}
		})
	}
}

func TestSaveFile_KeepsAcquireSection(t *testing.T) {
	isolateHome(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := DefaultConfig()
	cfg.Acquire.ProwlarrURL = "https://indexers.example.com"
	cfg.Acquire.LibraryPath = filepath.Join(t.TempDir(), "books")
	cfg.Acquire.SearchPause = 90 * time.Second
	cfg.Acquire.FeedIndexers = []int{4}
	cfg.Acquire.Exclude = []string{"0123456789"}

	if err := cfg.SaveFile(path); err != nil {
		t.Fatalf("SaveFile() error = %v", err)
	}
	loaded, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile() error = %v", err)
	}
	if !reflect.DeepEqual(loaded.Acquire, cfg.Acquire) {
		t.Errorf("Acquire = %+v, want %+v", loaded.Acquire, cfg.Acquire)
	}
}

func TestStateDir(t *testing.T) {
	home := isolateHome(t)
	got, err := StateDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".local", "state", "audiosort"); got != want {
		t.Errorf("StateDir() = %q, want %q", got, want)
	}
}
