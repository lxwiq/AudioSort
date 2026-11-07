package core

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"audiosort/pkg/models"
)

// Pattern represents an organization pattern for audiobook folders
type Pattern string

const (
	PatternAuthorTitle       Pattern = "author/title"
	PatternAuthorSeriesTitle Pattern = "author/series/title"
	PatternTitle             Pattern = "title"
	PatternSeriesTitle       Pattern = "series/title"
)

// Detector analyzes destination folders to detect organization patterns
type Detector struct{}

// NewDetector creates a new pattern detector
func NewDetector() *Detector {
	return &Detector{}
}

// Detect analyzes the destination path to determine the existing organization pattern
// Returns the detected pattern or a default pattern if none can be determined
func (d *Detector) Detect(destPath string) Pattern {
	// Check if destination exists
	info, err := os.Stat(destPath)
	if err != nil || !info.IsDir() {
		// Default to author/title pattern for new directories
		return PatternAuthorTitle
	}

	// Analyze existing structure
	entries, err := os.ReadDir(destPath)
	if err != nil {
		return PatternAuthorTitle
	}

	// Track pattern votes
	patterns := make(map[Pattern]int)

	// Analyze up to 20 directories to determine pattern
	analyzed := 0
	for _, entry := range entries {
		if analyzed >= 20 {
			break
		}
		if !entry.IsDir() || isIgnoredName(entry.Name()) {
			continue
		}

		authorPath := filepath.Join(destPath, entry.Name())
		pattern := d.analyzeAuthorFolder(authorPath)
		if pattern != "" {
			patterns[pattern]++
			analyzed++
		}
	}

	// Return the most common pattern. Ties are broken in a fixed order (the
	// default first) so the result does not depend on map iteration order.
	detectedPattern := PatternAuthorTitle
	maxVotes := 0
	for _, pattern := range []Pattern{PatternAuthorTitle, PatternAuthorSeriesTitle, PatternTitle, PatternSeriesTitle} {
		if votes := patterns[pattern]; votes > maxVotes {
			maxVotes = votes
			detectedPattern = pattern
		}
	}

	return detectedPattern
}

// analyzeAuthorFolder examines a folder to determine its pattern. Disc
// sub-folders ("CD1", "Disc 2"...) belong to the book folder that holds them,
// and hidden/system folders are ignored.
func (d *Detector) analyzeAuthorFolder(authorPath string) Pattern {
	entries, err := os.ReadDir(authorPath)
	if err != nil {
		return ""
	}

	// Check if there are subdirectories
	var subdirs []string
	for _, entry := range entries {
		if entry.IsDir() && !isIgnoredName(entry.Name()) && !isDiscDir(entry.Name()) {
			subdirs = append(subdirs, entry.Name())
		}
	}

	if len(subdirs) == 0 {
		// No subdirectories - could be title-only pattern
		if d.hasAudioFiles(authorPath) {
			return PatternTitle
		}
		return ""
	}

	// Check first subdirectory for pattern
	firstSubdir := filepath.Join(authorPath, subdirs[0])
	entries, err = os.ReadDir(firstSubdir)
	if err != nil {
		return PatternAuthorTitle
	}

	// Check if this is a series folder (contains title subfolders) or a title folder (contains audio)
	hasSubdirs := false
	hasAudio := false

	for _, entry := range entries {
		name := entry.Name()
		if isIgnoredName(name) {
			continue
		}
		if entry.IsDir() {
			if isDiscDir(name) {
				hasAudio = hasAudio || d.hasAudioFiles(filepath.Join(firstSubdir, name))
			} else {
				hasSubdirs = true
			}
			continue
		}
		if isAudioFile(name) {
			hasAudio = true
		}
	}

	if hasSubdirs && !hasAudio {
		// Series folder pattern: author/series/title
		return PatternAuthorSeriesTitle
	}

	// Title folder pattern: author/title
	return PatternAuthorTitle
}

// hasAudioFiles checks if a directory contains audio files, directly or in
// disc sub-folders
func (d *Detector) hasAudioFiles(dirPath string) bool {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return false
	}

	for _, entry := range entries {
		name := entry.Name()
		if isIgnoredName(name) {
			continue
		}
		if entry.IsDir() {
			if isDiscDir(name) && d.hasAudioFiles(filepath.Join(dirPath, name)) {
				return true
			}
			continue
		}
		if isAudioFile(name) {
			return true
		}
	}
	return false
}

// BuildPath constructs the destination path based on the pattern and metadata
func (d *Detector) BuildPath(pattern Pattern, metadata *models.BookMetadata) string {
	if metadata == nil {
		return ""
	}

	// Sanitize strings for filesystem paths
	author := sanitizePath(metadata.PrimaryAuthor())
	title := sanitizePath(metadata.Title)
	series := sanitizePath(metadata.Series)

	switch pattern {
	case PatternAuthorSeriesTitle:
		if series != "" {
			return filepath.Join(author, series, title)
		}
		// Fallback to author/title if no series
		return filepath.Join(author, title)

	case PatternSeriesTitle:
		if series != "" {
			return filepath.Join(series, title)
		}
		// Fallback to title if no series
		return title

	case PatternTitle:
		return title

	case PatternAuthorTitle:
		fallthrough
	default:
		return filepath.Join(author, title)
	}
}

// maxNameBytes caps a sanitized folder name. Most filesystems reject names
// over 255 bytes; the margin leaves room for normalization (HFS+ stores
// decomposed accents, which are longer) and encrypted filesystems.
const maxNameBytes = 200

// windowsReserved are device names Windows refuses as file or folder names,
// with or without an extension ("CON", "nul.txt"), in any case.
var windowsReserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM0": true, "COM1": true, "COM2": true, "COM3": true, "COM4": true,
	"COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"COM¹": true, "COM²": true, "COM³": true,
	"LPT0": true, "LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true,
	"LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
	"LPT¹": true, "LPT²": true, "LPT³": true,
}

// sanitizePath turns a metadata value (author, series, title) into a single
// folder name that is valid on every common filesystem, so a library built on
// one OS stays usable from another (e.g. a NAS shared with Windows):
//   - separators / and \ and ':' become '-', and * ? " < > | are removed, so
//     a value can never add path levels or escape the destination;
//   - control characters (newlines, tabs, NUL...) become spaces;
//   - leading/trailing spaces and dots are trimmed (no hidden folders, and
//     Windows strips them);
//   - Windows reserved device names get a '_' suffix ("CON" -> "CON_");
//   - the name is truncated to maxNameBytes on a UTF-8 boundary.
//
// An empty result becomes "Unknown".
func sanitizePath(s string) string {
	var result strings.Builder
	for _, r := range s {
		switch {
		case r == '/' || r == '\\' || r == ':':
			result.WriteByte('-')
		case strings.ContainsRune(`*?"<>|`, r):
			// dropped
		case unicode.IsControl(r):
			result.WriteByte(' ')
		default:
			result.WriteRune(r)
		}
	}

	cleaned := trimSpacesAndDots(result.String())
	if len(cleaned) > maxNameBytes {
		cleaned = trimSpacesAndDots(truncateUTF8(cleaned, maxNameBytes))
	}

	if cleaned == "" {
		return "Unknown"
	}

	// Windows checks the part before the first dot, ignoring trailing spaces.
	stem, rest, hasExt := strings.Cut(cleaned, ".")
	if windowsReserved[strings.ToUpper(strings.TrimRightFunc(stem, unicode.IsSpace))] {
		cleaned = stem + "_"
		if hasExt {
			cleaned += "." + rest
		}
	}

	return cleaned
}

// trimSpacesAndDots removes leading and trailing whitespace and dots, in any
// interleaving (". Title ." -> "Title").
func trimSpacesAndDots(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r == '.' || unicode.IsSpace(r)
	})
}

// truncateUTF8 shortens s to at most n bytes without splitting a character.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
