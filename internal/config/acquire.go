package config

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Acquire holds the settings of the commands that find missing books and
// maintain an Audiobookshelf library. An empty URL means the server is not
// used. Credentials are deliberately not part of it: config files get shared
// and committed, so secrets only come from environment variables.
type Acquire struct {
	AudiobookshelfURL string `yaml:"audiobookshelf_url"`
	// LibraryPath is where this machine sees the library folder of
	// Audiobookshelf. Only the commands that touch files need it.
	LibraryPath        string        `yaml:"library_path"`
	ReadMeABookURL     string        `yaml:"readmeabook_url"`
	ProwlarrURL        string        `yaml:"prowlarr_url"`
	MinSeeders         int           `yaml:"min_seeders"`
	MinDurationMinutes int           `yaml:"min_duration_minutes"`
	MaxSeriesVolumes   int           `yaml:"max_series_volumes"`
	SearchPause        time.Duration `yaml:"search_pause"`
	MaxActive          int           `yaml:"max_active"`
	MaxActiveMP3       int           `yaml:"max_active_mp3"`
	FeedIndexers       []int         `yaml:"feed_indexers"`
	FeedCategory       int           `yaml:"feed_category"`
	Exclude            []string      `yaml:"exclude"`
}

// MinSearchPause is the shortest pause accepted between two tracker searches.
const MinSearchPause = 5 * time.Second

func defaultAcquire() Acquire {
	return Acquire{
		// Releases announced with fewer seeders often turn out to be dead.
		MinSeeders: 3,
		// Shorter entries are mostly excerpts and podcast episodes.
		MinDurationMinutes: 45,
		// Longer "series" are usually magazines or publisher collections.
		MaxSeriesVolumes: 40,
		SearchPause:      12 * time.Second,
		MaxActive:        24,
		// MP3 releases are merged after the download, which is slow.
		MaxActiveMP3: 12,
		FeedCategory: 3030, // Newznab category "Audio/Audiobook"
	}
}

// asinPattern matches an Audible identifier, once upper-cased.
var asinPattern = regexp.MustCompile(`^[A-Z0-9]{10}$`)

// NormalizeASIN returns the canonical spelling of an Audible identifier and
// whether it is one.
func NormalizeASIN(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	return s, asinPattern.MatchString(s)
}

func (a *Acquire) normalize() {
	if a.LibraryPath = strings.TrimSpace(a.LibraryPath); a.LibraryPath != "" {
		a.LibraryPath = filepath.Clean(ExpandHome(a.LibraryPath))
	}
	for _, u := range []*string{&a.AudiobookshelfURL, &a.ReadMeABookURL, &a.ProwlarrURL} {
		*u = strings.TrimRight(strings.TrimSpace(*u), "/")
	}

	var exclude []string
	for _, s := range a.Exclude {
		if asin, _ := NormalizeASIN(s); asin != "" && !slices.Contains(exclude, asin) {
			exclude = append(exclude, asin)
		}
	}
	a.Exclude = exclude
}

func (a *Acquire) validate() []error {
	var errs []error

	for _, u := range []struct{ key, value string }{
		{"audiobookshelf_url", a.AudiobookshelfURL},
		{"readmeabook_url", a.ReadMeABookURL},
		{"prowlarr_url", a.ProwlarrURL},
	} {
		if err := checkServerURL(u.value); err != nil {
			errs = append(errs, fmt.Errorf("acquire.%s: %w", u.key, err))
		}
	}

	// A relative path would depend on where cron starts the command.
	if a.LibraryPath != "" && !filepath.IsAbs(a.LibraryPath) {
		errs = append(errs, fmt.Errorf("acquire.library_path must be an absolute path (got %q)", a.LibraryPath))
	}

	for _, n := range []struct {
		key        string
		value, min int
	}{
		{"min_seeders", a.MinSeeders, 1},
		{"min_duration_minutes", a.MinDurationMinutes, 0},
		{"max_series_volumes", a.MaxSeriesVolumes, 1},
		{"max_active", a.MaxActive, 1},
		{"max_active_mp3", a.MaxActiveMP3, 1},
		{"feed_category", a.FeedCategory, 1},
	} {
		if n.value < n.min {
			errs = append(errs, fmt.Errorf("acquire.%s must be at least %d (got %d)", n.key, n.min, n.value))
		}
	}

	if a.SearchPause < MinSearchPause {
		errs = append(errs, fmt.Errorf("acquire.search_pause must be at least %s (got %s): trackers limit the request rate "+
			"and may ban an account that searches faster", MinSearchPause, a.SearchPause))
	}

	for _, id := range a.FeedIndexers {
		if id < 1 {
			errs = append(errs, fmt.Errorf("acquire.feed_indexers: %d is not a Prowlarr indexer ID (a positive number)", id))
		}
	}

	for _, s := range a.Exclude {
		if _, ok := NormalizeASIN(s); !ok {
			errs = append(errs, fmt.Errorf("acquire.exclude: %q is not an ASIN (10 letters and digits)", s))
		}
	}

	return errs
}

// checkServerURL accepts an empty value or the base URL of a server. Its
// errors never repeat the value, nor the url.Parse error that quotes it: a
// rejected URL may well contain a password.
func checkServerURL(s string) error {
	if s == "" {
		return nil
	}
	u, err := url.Parse(s)
	switch {
	case err != nil, u.Scheme != "http" && u.Scheme != "https", u.Hostname() == "":
		return errors.New("must be an http:// or https:// URL with a host, such as https://books.example.com")
	case u.User != nil:
		return errors.New("must not contain a user name or password, credentials are read from environment variables")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return errors.New(`must be the base URL of the server, without "?" or "#"`)
	}
	return nil
}
