package chapters

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// answeredItem is GET /api/items/ID?expanded=1, as saved from a real server.
type answeredItem struct {
	ID       string
	FolderID string
	RelPath  string
	Missing  bool `json:"isMissing"`
	Media    struct {
		Metadata struct {
			Title, Subtitle, AuthorName, SeriesName, Language, ASIN string
		}
		Duration   float64
		AudioFiles []struct {
			Index    int
			Metadata struct{ RelPath string }
			Duration float64
			Chapters []any
			Exclude  bool
		}
		Chapters []Chapter
	}
}

type answeredChapters struct {
	Error      string
	IsAccurate *bool
	Chapters   []struct {
		Title                   string
		StartOffsetMs, LengthMs int64
	}
	RuntimeLengthMs, BrandIntroDurationMs, BrandOutroDurationMs int64
}

func readAnswer(t *testing.T, file string, v any) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(data, v)
	}
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
}

// loadAnswers makes a server, and its library of empty files, from saved answers:
// item-ID.json and chapters-ASIN.json.
func loadAnswers(t *testing.T, dir string) *harness {
	t.Helper()
	h := newHarness(t)
	h.rebuilds = true
	files, _ := filepath.Glob(filepath.Join(dir, "item-*.json"))
	for _, file := range files {
		var a answeredItem
		readAnswer(t, file, &a)
		m := a.Media.Metadata
		it := &Item{ID: a.ID, Title: m.Title, Subtitle: m.Subtitle, Author: m.AuthorName, Series: m.SeriesName,
			Language: m.Language, ASIN: strings.ToUpper(m.ASIN), Missing: a.Missing, RelPath: a.RelPath,
			Duration: a.Media.Duration, Chapters: a.Media.Chapters}
		for _, f := range a.Media.AudioFiles {
			name := a.RelPath + "/" + f.Metadata.RelPath
			full := filepath.Join(h.dir, filepath.FromSlash(name))
			if _, err := os.Stat(full); err != nil {
				h.writeFile(t, name, "")
			}
			info, err := os.Stat(full)
			if err != nil {
				t.Fatal(err)
			}
			ino := h.inode(info)
			h.seconds[ino] = f.Duration
			it.AudioFiles = append(it.AudioFiles, AudioFile{Index: f.Index, Path: f.Metadata.RelPath, Ino: ino,
				Duration: f.Duration, HasChapters: len(f.Chapters) > 0, Excluded: f.Exclude})
		}
		h.items[a.ID], h.folders[a.ID] = it, a.FolderID
	}
	h.age(t)
	answers, _ := filepath.Glob(filepath.Join(dir, "chapters-*.json"))
	h.lookup = func(asin string) (OfficialChapters, error) {
		file := filepath.Join(dir, "chapters-"+asin+".json")
		if !slices.Contains(answers, file) {
			return OfficialChapters{}, errors.New("no saved answer")
		}
		var a answeredChapters
		readAnswer(t, file, &a)
		o := OfficialChapters{RuntimeMs: a.RuntimeLengthMs, BrandIntroMs: a.BrandIntroDurationMs,
			BrandOutroMs: a.BrandOutroDurationMs, Inaccurate: a.IsAccurate != nil && !*a.IsAccurate}
		for _, c := range a.Chapters {
			o.Chapters = append(o.Chapters, OfficialChapter{Title: c.Title, StartMs: c.StartOffsetMs, LengthMs: c.LengthMs})
		}
		return o, nil
	}
	return h
}

// TestAnswers plays the answers of a real server: what a first run would change is
// logged for a human to read, and nothing may be left to change after it, not even
// for a run that knows nothing of the first one. Such answers are private, so they
// stay out of the repository.
func TestAnswers(t *testing.T) {
	dir := os.Getenv("AUDIOSORT_CHAPTERS_ANSWERS")
	if dir == "" {
		t.Skip("AUDIOSORT_CHAPTERS_ANSWERS is not set")
	}
	h := loadAnswers(t, dir)
	h.Log = nil
	unanswered := func(b BookReport) bool { return strings.Contains(b.Reason, "no saved answer") }
	all := RunOptions{RenameFiles: true, Repair: true}
	r := h.run(t, all)
	count := make(map[Outcome]int)
	for _, b := range r.Books {
		if b.Outcome == Failed && unanswered(b) {
			count["without an answer"]++
			continue
		}
		count[b.Outcome]++
		t.Logf("%s %s | %s | %s | chapters %d -> %d, %d titles %q | %d files %q",
			b.Outcome, b.ID, b.Title, b.Reason, b.Before, b.After, b.Changed, b.Samples, b.FilesRenamed, b.FileSamples)
	}
	for _, rep := range r.Repairs {
		count[Outcome(rep.Action)]++
		t.Logf("%s %s | %s | %s", rep.Action, rep.ID, rep.Title, rep.Reason)
	}
	t.Logf("%d books, %d in order, %v", r.Checked, r.Unchanged, count)

	all.Apply = true
	h.run(t, all)
	h.age(t)
	for _, state := range []string{h.StateDir, filepath.Join(t.TempDir(), "forgotten")} {
		h.StateDir = state
		r := h.run(t, RunOptions{RenameFiles: true, Repair: true})
		for _, b := range r.Books {
			if b.Outcome != Unchanged && !unanswered(b) {
				t.Errorf("%s: a second run is not quiet (%s, %s), %d titles %q and %d files %q",
					b.Title, b.Outcome, b.Reason, b.Changed, b.Samples, b.FilesRenamed, b.FileSamples)
			}
		}
		for _, rep := range r.Repairs {
			t.Errorf("%s: a second run still has to %s (%s)", rep.Title, rep.Action, rep.Reason)
		}
	}
	if slices.ContainsFunc(h.calls, func(c string) bool { return strings.HasPrefix(c, "SetChapters") }) {
		t.Error("a dry run changed chapters")
	}
}
