package metadata

import (
	"slices"
	"testing"
)

func TestGoogleBooksPutsThePreferredLanguageFirst(t *testing.T) {
	srv := newJSONServer(t, map[string]string{"/volumes": `{"items": [
		{"volumeInfo": {"title": "A", "language": "en"}},
		{"volumeInfo": {"title": "B", "language": "fr"}},
		{"volumeInfo": {"title": "C"}},
		{"volumeInfo": {"title": "D", "language": "fr-CA"}}]}`})
	for lang, want := range map[string][]string{
		"":       {"A", "B", "C", "D"},
		"French": {"B", "D", "A", "C"}, // the others stay: a book may only exist in English
		"de":     {"A", "B", "C", "D"},
	} {
		g := NewGoogleBooks(srv.Client()).WithPreferredLanguage(lang)
		g.baseURL = srv.URL
		books, err := g.Search(t.Context(), "anything")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, b := range books {
			got = append(got, b.Title)
		}
		if !slices.Equal(got, want) {
			t.Errorf("language %q: order %v, want %v", lang, got, want)
		}
	}
}

func TestOpenLibraryLanguageOfAWork(t *testing.T) {
	srv := newJSONServer(t, map[string]string{"/search.json": `{"docs": [
		{"title": "Translated", "language": ["wel", "eng", "fre"]},
		{"title": "Only one", "language": ["spa"]},
		{"title": "None"}]}`})
	for lang, want := range map[string][]string{
		"fr": {"fr", "es", ""},
		"de": {"", "es", ""}, // not "cy", the first of the list
		"":   {"", "es", ""},
	} {
		o := NewOpenLibrary(srv.Client()).WithPreferredLanguage(lang)
		o.baseURL = srv.URL
		books, err := o.Search(t.Context(), "anything")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, b := range books {
			got = append(got, b.Language)
		}
		if !slices.Equal(got, want) {
			t.Errorf("language %q: %q, want %q", lang, got, want)
		}
	}
}
