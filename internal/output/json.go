package output

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"audiosort/pkg/models"
)

// JSONFileName is the name of the JSON sidecar written next to each book.
const JSONFileName = "metadata.json"

// JSONWriter writes metadata.json files.
//
// The file is a single JSON object holding the book's models.BookMetadata,
// with keys in this fixed order: title, authors, narrators, series,
// series_position, summary, publisher, publish_year, language, genres, isbn,
// asin, cover_url, source_url, source. "title", "authors", "narrators" and
// "source" are always present (authors/narrators as arrays, possibly empty);
// the other keys are omitted when empty. The output is UTF-8, indented with
// two spaces, does not HTML-escape <, > or &, and ends with a newline.
type JSONWriter struct {
	basePath string

	// SkipExisting leaves an existing metadata.json untouched instead of
	// replacing it. It mirrors the skip_existing config setting.
	SkipExisting bool
}

// NewJSONWriter creates a new JSON metadata writer
func NewJSONWriter(basePath string) *JSONWriter {
	return &JSONWriter{basePath: basePath}
}

// Write generates and writes a JSON metadata file
func (w *JSONWriter) Write(ctx context.Context, book *models.Audiobook, destPath string) error {
	// Check context
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	// Validate input
	if book == nil || book.Metadata == nil {
		return fmt.Errorf("book or metadata is nil")
	}

	jsonData, err := marshalMetadataJSON(book.Metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal JSON: %w", err)
	}

	dir, err := targetDir(w.basePath, destPath)
	if err != nil {
		return err
	}

	jsonPath := filepath.Join(dir, JSONFileName)
	if w.SkipExisting && fileExists(jsonPath) {
		return nil
	}

	if err := writeFileAtomic(jsonPath, jsonData, sidecarPerm); err != nil {
		return fmt.Errorf("failed to write JSON file: %w", err)
	}

	return nil
}

// marshalMetadataJSON renders metadata in the documented metadata.json format.
func marshalMetadataJSON(metadata *models.BookMetadata) ([]byte, error) {
	m := *metadata
	// Always emit arrays for the list fields consumers iterate over, never null.
	if m.Authors == nil {
		m.Authors = []string{}
	}
	if m.Narrators == nil {
		m.Narrators = []string{}
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil { // Encode appends the trailing newline
		return nil, err
	}
	return buf.Bytes(), nil
}
