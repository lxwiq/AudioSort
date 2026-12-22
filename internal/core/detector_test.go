package core

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"audiosort/pkg/models"
)

func TestSanitizePath_Hardening(t *testing.T) {
	tests := []struct {
		name, input, expected string
	}{
		{"dots and spaces interleaved", ". Hello .", "Hello"},
		{"trailing space after dots", "Hello. ", "Hello"},
		{"only dots", "..", "Unknown"},
		{"traversal", "../../etc", "-..-etc"},
		{"newline and tab", "Line one\nLine\ttwo", "Line one Line two"},
		{"NUL byte", "Bad\x00Name", "Bad Name"},
		{"trailing control char", "Title\r\n", "Title"},
		{"non-breaking spaces trimmed", "\u00a0Title\u00a0", "Title"},
		{"unicode kept", "Le Petit Prince — Édition", "Le Petit Prince — Édition"},
		{"reserved name", "CON", "CON_"},
		{"reserved name any case", "nul", "nul_"},
		{"reserved name with extension", "Aux.Book", "Aux_.Book"},
		{"reserved name with trailing space before dot", "COM1 .x", "COM1 _.x"},
		{"reserved serial port", "LPT9", "LPT9_"},
		{"not reserved: longer word", "Console", "Console"},
		{"not reserved: more words", "Con Air", "Con Air"},
		{"not reserved: COM10", "COM10", "COM10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizePath(tt.input); got != tt.expected {
				t.Errorf("sanitizePath(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestSanitizePath_LongNames(t *testing.T) {
	for _, input := range []string{
		strings.Repeat("a", 1000),
		strings.Repeat("é", 300),         // 2-byte runes
		strings.Repeat("日本語", 200),       // 3-byte runes
		strings.Repeat("🎧", 100),         // 4-byte runes
		strings.Repeat("a", 199) + " .b", // truncation exposes a trailing space
	} {
		got := sanitizePath(input)
		if len(got) > maxNameBytes {
			t.Errorf("len(sanitizePath(%.20q...)) = %d bytes, want <= %d", input, len(got), maxNameBytes)
		}
		if !utf8.ValidString(got) {
			t.Errorf("sanitizePath(%.20q...) split a character: %q", input, got)
		}
		if got != strings.TrimSpace(got) || strings.HasSuffix(got, ".") {
			t.Errorf("sanitizePath(%.20q...) = %q ends with a space or dot", input, got)
		}
		if got == "" || got == "Unknown" {
			t.Errorf("sanitizePath(%.20q...) = %q, want a truncated name", input, got)
		}
	}
}

func TestDetector_BuildPath_StaysInsideDestination(t *testing.T) {
	hostile := []string{"..", "../..", "/etc", `..\..\Windows`, "a/../../b", "C:", " ", "\x00", "CON"}
	patterns := []Pattern{PatternAuthorTitle, PatternAuthorSeriesTitle, PatternTitle, PatternSeriesTitle}
	wantDepth := map[Pattern]int{
		PatternAuthorTitle: 2, PatternAuthorSeriesTitle: 3, PatternTitle: 1, PatternSeriesTitle: 2,
	}

	d := NewDetector()
	for _, value := range hostile {
		meta := &models.BookMetadata{Title: value, Authors: []string{value}, Series: value}
		for _, pattern := range patterns {
			rel := d.BuildPath(pattern, meta)
			if !filepath.IsLocal(rel) {
				t.Errorf("BuildPath(%q, %q) = %q escapes the destination", pattern, value, rel)
			}
			if got := len(strings.Split(rel, string(filepath.Separator))); got != wantDepth[pattern] {
				t.Errorf("BuildPath(%q, %q) = %q has %d levels, want %d", pattern, value, rel, got, wantDepth[pattern])
			}
		}
	}
}
