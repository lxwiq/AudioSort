// Package release decides whether a tracker release is really the audiobook we
// are looking for. It is pure: no network, no disk, no clock.
package release

import (
	"encoding/json"
	"time"
)

// Book is a catalogue (Audible) entry. The JSON names are those of the
// ReadMeABook API, which both returns and accepts this object.
type Book struct {
	ASIN            string  `json:"asin"`
	Title           string  `json:"title"`
	Subtitle        string  `json:"subtitle,omitempty"`
	Author          string  `json:"author,omitempty"` // comma-separated, may include translators
	Narrator        string  `json:"narrator,omitempty"`
	CoverURL        string  `json:"coverArtUrl,omitempty"`
	ReleaseDate     string  `json:"releaseDate,omitempty"`
	Rating          float64 `json:"rating,omitempty"`
	Series          string  `json:"series,omitempty"`
	SeriesPart      string  `json:"seriesPart,omitempty"` // "3", "9.1", "1-2" or empty
	SeriesASIN      string  `json:"seriesAsin,omitempty"`
	Language        string  `json:"language,omitempty"`
	FormatType      string  `json:"formatType,omitempty"` // "unabridged", "abridged" or empty
	DurationMinutes int     `json:"durationMinutes,omitempty"`
	Ignored         bool    `json:"isIgnored,omitempty"`
}

// Series is a catalogue series with its volumes, in every language.
type Series struct {
	ASIN  string `json:"asin"`
	Title string `json:"title"`
	Books []Book `json:"books"`
}

// Release is one search result from a tracker.
type Release struct {
	// GUID is often a link holding the API key of the user: it must be neither
	// shown nor saved.
	GUID        string    `json:"-"`
	Title       string    `json:"title"`
	Indexer     string    `json:"indexer,omitempty"`
	Format      string    `json:"format,omitempty"` // "M4B", "MP3"... or empty
	Size        int64     `json:"size,omitempty"`   // bytes
	Seeders     int       `json:"seeders,omitempty"`
	PublishedAt time.Time `json:"publishedAt,omitzero"`
	// Raw is the untouched search result, sent back as is when the release is
	// requested.
	Raw json.RawMessage `json:"raw,omitempty"`
}
