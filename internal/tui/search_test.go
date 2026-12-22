package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"audiosort/internal/metadata"
	"audiosort/pkg/models"
)

// fakeSource answers every query with n books named after it, or with err.
type fakeSource struct {
	name string
	n    int
	err  error
}

func (s fakeSource) Name() string { return s.name }

func (s fakeSource) Search(context.Context, string) ([]models.BookMetadata, error) {
	var books []models.BookMetadata
	for i := range s.n {
		books = append(books, models.BookMetadata{Title: fmt.Sprintf("%s %d", s.name, i+1)})
	}
	return books, s.err
}

func TestSearchSources(t *testing.T) {
	down := errors.New("source is down")
	tests := []struct {
		name    string
		sources []metadata.MetadataSource
		want    []string
		wantErr error
	}{
		{
			// Audible alone returns 10 books, the whole list: the other
			// sources were queried, then never shown.
			name:    "a source that fills the list leaves room for the others",
			sources: []metadata.MetadataSource{fakeSource{name: "a", n: 10}, fakeSource{name: "b", n: 1}, fakeSource{name: "c", n: 2}},
			want:    []string{"a 1", "b 1", "c 1", "a 2", "c 2", "a 3", "a 4", "a 5", "a 6", "a 7"},
		},
		{
			name:    "a failing source does not hide the others",
			sources: []metadata.MetadataSource{fakeSource{name: "a", err: down}, fakeSource{name: "b", n: 1}},
			want:    []string{"b 1"},
		},
		{
			name:    "nothing found and a source failed",
			sources: []metadata.MetadataSource{fakeSource{name: "a", err: down}, fakeSource{name: "b"}},
			wantErr: down,
		},
		{
			name:    "nothing found",
			sources: []metadata.MetadataSource{fakeSource{name: "a"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			books, err := searchSources(context.Background(), tt.sources, "query")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			var got []string
			for _, b := range books {
				got = append(got, b.Title)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("results = %q, want %q", got, tt.want)
			}
		})
	}
}
