package cli

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"audiosort/internal/chapters"
)

func exampleReport() chapters.Report {
	return chapters.Report{
		Checked: 5, Unchanged: 2,
		Repairs: []chapters.Repair{
			{ID: "item-9", Title: "Copper Storm", Action: chapters.RescanFiles, Outcome: chapters.Proposed, Reason: "10 files listed, 12 on the disk"},
		},
		Books: []chapters.BookReport{
			{
				ID: "item-1", Title: "The First Spark", Outcome: chapters.Proposed, Official: true, Before: 1, After: 2, Changed: 2,
				Samples: []chapters.Sample{{Before: "01_track", After: "Chapter 1"}, {After: "Chapter 2"}},
			},
			{
				ID: "item-22", Title: "Silent Gears", Outcome: chapters.Proposed, Before: 2, After: 1, Changed: 1, FilesRenamed: 1,
				Samples:     []chapters.Sample{{Before: "advert"}},
				FileSamples: []chapters.Sample{{Before: "gears_01.mp3", After: "01 - Chapter 1.mp3"}},
			},
			{ID: "item-3", Title: "Lonely", Outcome: chapters.Skipped, Reason: "still being copied"},
		},
	}
}

func TestPrintChapters(t *testing.T) {
	var out bytes.Buffer
	c := newConsole(&out, &out)
	c.printChapters(exampleReport(), true)
	checkOutput(t, out.String(), `
RESULT    ITEM_ID  BOOK          REPAIR        DETAILS
proposed  item-9   Copper Storm  rescan files  10 files listed, 12 on the disk

RESULT    ITEM_ID  BOOK             CHAPTERS  NEW TITLES  NEW FILE NAMES  DETAILS
proposed  item-1   The First Spark  1 -> 2    2           0               official Audible chapters
proposed  item-22  Silent Gears     2 -> 1    1           1
skipped   item-3   Lonely           0 -> 0    0           0               still being copied

The First Spark (item-1), examples:
  01_track -> Chapter 1
  (new) -> Chapter 2

Silent Gears (item-22), examples:
  advert -> (removed)
  file gears_01.mp3 -> 01 - Chapter 1.mp3

5 books checked, 2 already in order. 2 proposed. 1 skipped. 1 repair.
`)

	out.Reset()
	c.printChapters(exampleReport(), false)
	if strings.Contains(out.String(), "examples") {
		t.Errorf("examples should be left out:\n%s", out.String())
	}
}

// fakeServer holds one book whose chapters are named after release files. The
// methods it does not implement must not be called.
type fakeServer struct {
	chapters.Server
	item   chapters.Item
	setErr error
}

func (s *fakeServer) Items(context.Context) ([]chapters.ItemSummary, error) {
	return []chapters.ItemSummary{{ID: s.item.ID, Title: s.item.Title, NumAudioFiles: 1, NumChapters: len(s.item.Chapters)}}, nil
}

func (s *fakeServer) Item(context.Context, string) (chapters.Item, error) { return s.item, nil }

func (s *fakeServer) SetChapters(_ context.Context, _ string, list []chapters.Chapter) error {
	if s.setErr == nil {
		s.item.Chapters = list
	}
	return s.setErr
}

func newFakeChapters(t *testing.T) (*chapters.Service, *fakeServer) {
	t.Helper()
	server := &fakeServer{item: chapters.Item{
		ID: "item-1", Title: "The First Spark", Author: "Ada Example", Language: "english", Duration: 200,
		AudioFiles: []chapters.AudioFile{{Index: 1, Path: "book.m4b", Duration: 200, HasChapters: true}},
		Chapters: []chapters.Chapter{
			{ID: 0, Start: 0, End: 100, Title: "The First Spark - Chapter 1 [MP3 128 kbps]"},
			{ID: 1, Start: 100, End: 200, Title: "The First Spark - Chapter 2 [MP3 128 kbps]"},
		},
	}}
	return &chapters.Service{Server: server, StateDir: t.TempDir(), Region: "us"}, server
}

func TestChapters_ShowApplyRestore(t *testing.T) {
	t.Parallel()
	svc, server := newFakeChapters(t)
	original := server.item.Chapters
	var out bytes.Buffer
	c := newConsole(&out, &out)

	if err := c.chapters(t.Context(), svc, chaptersOptions{}); err != nil {
		t.Fatalf("chapters() error = %v", err)
	}
	for _, want := range []string{
		"proposed  item-1   The First Spark  2 -> 2",
		"The First Spark - Chapter 1 [MP3 128 kbps] -> ",
		"1 book checked, 0 already in order. 1 proposed.",
		"Nothing was changed. Add --apply to make these changes.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout should contain %q:\n%s", want, out.String())
		}
	}
	if !reflect.DeepEqual(server.item.Chapters, original) {
		t.Fatal("the chapters were changed without --apply")
	}

	out.Reset()
	if err := c.chapters(t.Context(), svc, chaptersOptions{apply: true}); err != nil {
		t.Fatalf("chapters() with apply error = %v", err)
	}
	if !strings.Contains(out.String(), "1 applied.") || strings.Contains(out.String(), "Nothing was changed") {
		t.Errorf("stdout =\n%s", out.String())
	}
	if reflect.DeepEqual(server.item.Chapters, original) {
		t.Fatal("--apply did not change the chapters")
	}

	out.Reset()
	if err := c.chapters(t.Context(), svc, chaptersOptions{restore: "all"}); err != nil {
		t.Fatalf("chapters() with restore error = %v", err)
	}
	if !strings.Contains(out.String(), "1 restored.") || !reflect.DeepEqual(server.item.Chapters, original) {
		t.Errorf("the original chapters should be back:\n%s", out.String())
	}
}

func TestChapters_Failures(t *testing.T) {
	t.Parallel()
	svc, server := newFakeChapters(t)
	server.setErr = errors.New("server is full")
	var out bytes.Buffer
	c := newConsole(&out, &out)

	err := c.chapters(t.Context(), svc, chaptersOptions{apply: true})
	if err == nil || !strings.Contains(err.Error(), "1 change failed") || !strings.Contains(out.String(), "server is full") {
		t.Errorf("chapters() = %v, want the failure reported:\n%s", err, out.String())
	}

	out.Reset()
	err = c.chapters(t.Context(), svc, chaptersOptions{item: "nope"})
	if err == nil || !strings.Contains(err.Error(), `no book "nope"`) || out.Len() != 0 {
		t.Errorf("chapters() = %v, want only an error:\n%s", err, out.String())
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.chapters(ctx, svc, chaptersOptions{}); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Errorf("chapters() = %v, want it to say interrupted", err)
	}
}

// An unmounted disk leaves an empty folder: a repair must not start.
func TestCheckLibraryFolder(t *testing.T) {
	empty := t.TempDir()
	mounted := t.TempDir()
	writeFile(t, filepath.Join(mounted, "Ada Example", "book.m4b"), "")
	tests := []struct{ name, path, want string }{
		{"mounted", mounted, ""},
		{"empty", empty, "is the disk mounted?"},
		{"missing", filepath.Join(empty, "nope"), "acquire.library_path"},
		{"a file", filepath.Join(mounted, "Ada Example", "book.m4b"), "acquire.library_path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkLibraryFolder(tt.path)
			if tt.want == "" {
				if err != nil {
					t.Errorf("checkLibraryFolder() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("checkLibraryFolder() = %v, want an error containing %q", err, tt.want)
			}
		})
	}
}

func TestAudibleRegion(t *testing.T) {
	tests := map[string]string{
		"fr": "fr", "fr_FR": "fr", "french": "fr", "en": "us", "en-GB": "uk", "en_AU": "au", "en-CA": "ca", "en_IN": "in",
		"fr-CA": "fr", "de-AT": "de",
		"es": "es", "italian": "it", "ja": "jp", "jp": "jp", "Français": "fr", "allemand": "de", "nl": "us", "uk": "uk",
	}
	for language, want := range tests {
		if got := audibleRegion(language); got != want {
			t.Errorf("audibleRegion(%q) = %q, want %q", language, got, want)
		}
	}
}
