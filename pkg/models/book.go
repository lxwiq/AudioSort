package models

import (
	"strings"
	"time"
)

const UnknownAuthor = "_unknown_"

type BookMetadata struct {
	Title          string   `json:"title"`
	Authors        []string `json:"authors"`
	Narrators      []string `json:"narrators"`
	Series         string   `json:"series,omitempty"`
	SeriesPosition string   `json:"series_position,omitempty"`
	Summary        string   `json:"summary,omitempty"`
	Publisher      string   `json:"publisher,omitempty"`
	PublishYear    string   `json:"publish_year,omitempty"`
	Language       string   `json:"language,omitempty"`
	Genres         []string `json:"genres,omitempty"`
	ISBN           string   `json:"isbn,omitempty"`
	ASIN           string   `json:"asin,omitempty"`
	CoverURL       string   `json:"cover_url,omitempty"`
	SourceURL      string   `json:"source_url,omitempty"`
	Source         string   `json:"source"`
}

// PrimaryAuthor returns the first non-blank author (trimmed), or UnknownAuthor
// when there is none. Blank entries, as some metadata sources return, are
// skipped so they cannot turn into an empty folder name.
func (b BookMetadata) PrimaryAuthor() string {
	if author := firstNonBlank(b.Authors); author != "" {
		return author
	}
	return UnknownAuthor
}

// PrimaryNarrator returns the first non-blank narrator (trimmed), or "".
func (b BookMetadata) PrimaryNarrator() string {
	return firstNonBlank(b.Narrators)
}

func firstNonBlank(values []string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

type Audiobook struct {
	Path     string        `json:"path"`
	Files    []AudioFile   `json:"files"`
	Metadata *BookMetadata `json:"metadata,omitempty"`
	Probe    *Probe        `json:"probe,omitempty"`
	Status   Status        `json:"status"`
	Error    string        `json:"error,omitempty"`
}

// Probe holds hints read from the embedded tags of an audiobook's files
// (ID3/MP4/FLAC...). It is used to build a better metadata-search query than
// guessing from the folder name, and to display the detected title.
type Probe struct {
	Title  string `json:"title,omitempty"`
	Author string `json:"author,omitempty"`
	Year   string `json:"year,omitempty"`
}

type AudioFile struct {
	Path     string        `json:"path"`
	Size     int64         `json:"size"`
	Duration time.Duration `json:"duration"`
}

type Status string

const (
	StatusPending    Status = "pending"
	StatusProcessing Status = "processing"
	StatusDone       Status = "done"
	StatusError      Status = "error"
	StatusSkipped    Status = "skipped"
)
