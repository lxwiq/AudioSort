package chapters

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// book makes a draft of files of 100 s with one title each.
func book(language string, files, titles []string) draft {
	d := draft{item: Item{Title: "Blue Dune", Language: language}, taken: make(map[string]bool)}
	for i, name := range files {
		d.files = append(d.files, AudioFile{Index: i + 1, Path: name, Duration: 100})
		d.taken[nameKey(name)] = true
	}
	d.item.AudioFiles, d.item.Duration = d.files, totalDuration(d.files)
	for i, title := range titles {
		d.item.Chapters = append(d.item.Chapters, Chapter{ID: i, Start: float64(100 * i), End: float64(100 * (i + 1)), Title: title})
	}
	return d
}

func numbered3(format string) []string {
	return []string{fmt.Sprintf(format, 1), fmt.Sprintf(format, 2), fmt.Sprintf(format, 3)}
}

func TestDecide(t *testing.T) {
	raw := numbered3("Blue Dune - %02d.mp3")
	port := []string{"The Harbour", "The Lighthouse", "The Dune"}
	portFiles := []string{"01 - The Harbour.mp3", "02 - The Lighthouse.mp3", "03 - The Dune.mp3"}
	tests := []struct {
		name          string
		language      string
		files, titles []string
		official      []string // of 100 s each, nil when there are none
		want          []string // nil: the titles stay
		targets       []string // nil: the names of the files stay
	}{
		// The titles against the names of the files.
		{"titles that say something are kept", "en", numbered3("%02d.mp3"), port, nil, nil, portFiles},
		{"titles made from the files", "en", portFiles, []string{"01 - The Harbour", "02 - The Lighthouse", "03 - The Dune"}, nil, port, nil},
		{"files say more than numbers", "en", portFiles, numbered3("Chapter %d"), nil, port, nil},
		{"files say more than track names", "en", portFiles, numbered3("Track %d"), nil, port, nil},
		{"one title typed by hand", "en", raw, []string{"Blue Dune - 01", "The Lighthouse", "Blue Dune - 03"}, nil,
			[]string{"Part 1", "The Lighthouse", "Part 3"}, []string{"01 - Part 1.mp3", "02 - The Lighthouse.mp3", "03 - Part 3.mp3"}},
		{"names in another order", "en", []string{"b.mp3", "a.mp3"}, []string{"a", "b"}, nil, []string{"B", "A"}, []string{"01 - B.mp3", "02 - A.mp3"}},
		{"no chapters at all", "en", raw, nil, nil, numbered3("Part %d"), numbered3("%02[1]d - Part %[1]d.mp3")},
		{"files named by an earlier run", "fr", []string{"01 - Chapitre 1 (1 sur 2).mp3", "02 - Chapitre 1 (2 sur 2).mp3", "03 - Chapitre 2.mp3"},
			numbered3("Chapitre %d"), nil, nil, nil},
		{"numbers that jump", "fr", numbered3("%02[1]d - Partie %[1]d.mp3"), []string{"Partie 2", "Partie 2", "Partie 4"}, nil, nil, nil},

		// The titles against the official chapters.
		{"official titles where there are only numbers", "en", raw, numbered3("Part %d"), port, port, portFiles},
		{"official numbers where there are track names", "en", raw, numbered3("Piste %d"), numbered3("Chapter %d"),
			numbered3("Chapter %d"), numbered3("%02[1]d - Chapter %[1]d.mp3")},
		{"official numbers never replace titles", "en", portFiles, port, numbered3("Chapter %d"), nil, nil},
		{"numbers that disagree", "en", nil, []string{"Chapter 1", "Chapter 1", "Chapter 2"}, numbered3("Chapter %d"), nil, nil},
		{"a part before its chapters", "en", nil, []string{"Part 1", "Chapter 1", "Chapter 2", "Part 2", "Chapter 3"},
			[]string{"Part 1", "Chapter 1", "Chapter 2", "Part 2", "Chapter 3"}, nil, nil},
		{"a part in the title of its first chapter", "fr", nil, []string{"Première partie - Chapitre 1", "Chapitre 2", "Chapitre 3"},
			[]string{"Première partie - Chapitre 1", "Chapitre 2", "Chapitre 3"}, nil, nil},
		{"a list that starts far from 1", "en", nil, []string{"Chapter 21", "Chapter 22", "Chapter 23"}, numbered3("Chapter %d"), nil, nil},
		{"Roman numerals around 50", "fr", nil, nil, []string{"Chapitre XLIX", "Chapitre L", "Chapitre LI"},
			[]string{"Chapitre 49", "Chapitre 50", "Chapitre 51"}, nil},
		{"credits counted as chapters", "en", nil, numbered3("Chapter %d"), []string{"Foreword", "Chapter 2", "Chapter 3"},
			[]string{"Foreword", "Chapter 1", "Chapter 2"}, nil},

		// The language of the entry, and that of the titles.
		{"official chapters of another edition", "fr", raw, nil, []string{"Vorspann", "Kapitel 1", "Kapitel 2"},
			[]string{"Générique de début", "Chapitre 1", "Chapitre 2"},
			[]string{"01 - Générique de début.mp3", "02 - Chapitre 1.mp3", "03 - Chapitre 2.mp3"}},
		{"titles in the preferred language", "German", nil, numbered3("Partie %d"), []string{"Vorspann", "Kapitel 1", "Kapitel 2"},
			[]string{"Générique de début", "Chapitre 1", "Chapitre 2"}, nil},
		{"titles in the preferred language, nothing official", "German", numbered3("%02[1]d - Partie %[1]d.mp3"), numbered3("Partie %d"), nil, nil, nil},
		{"titles in the language of the entry", "German", nil, numbered3("Kapitel %d"), nil, nil, nil},
		{"nothing written yet", "German", raw, nil, nil, numbered3("Teil %d"), numbered3("%02[1]d - Teil %[1]d.mp3")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := book(tt.language, tt.files, tt.titles)
			if tt.files == nil {
				d.taken, d.item.Duration = nil, float64(100*max(len(tt.titles), len(tt.official)))
			}
			if tt.official != nil {
				o := official(0, 0, 100, tt.official...)
				d.official = &o
			}
			got := d.decide()
			if tt.want == nil {
				tt.want = tt.titles
			}
			check(t, "titles", titlesOf(got.chapters), tt.want)
			if tt.targets == nil && tt.files != nil {
				tt.targets = tt.files
			}
			check(t, "files", got.targets, tt.targets)
		})
	}
}

// Chapters that do not follow the files were chosen by somebody.
func TestDecideKeepsAnotherLayout(t *testing.T) {
	d := book("en", numbered3("%02d.mp3"), nil)
	d.item.Chapters = until(300, at(0, "The Harbour"), at(30, "Chapter 2"), at(250, "The End"))
	if got := d.decide(); !sameChapters(got.chapters, d.item.Chapters) {
		t.Errorf("got %+v", got.chapters)
	}
	d.item.Chapters = until(150, at(0, "The Harbour"), at(30, "Chapter 2")) // made when a file was not there yet
	check(t, "too short", titlesOf(d.decide().chapters), numbered3("Part %d"))
}

// Whatever a book looks like, deciding again on the result changes nothing: with
// the original names or without them, with the official chapters or without them.
func TestDecidingTwiceChangesNothing(t *testing.T) {
	const books = 20 // for each language; 1500 are fine too
	for at, code := range languageCodes {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			gaveUp := 0
			for seed := range uint64(books) {
				d := randomBook(rand.New(rand.NewPCG(seed, uint64(at))), code) //nolint:gosec // a test that can be repeated
				first := d.decide()
				if first.official == officialRefused || first.equal(decision{chapters: d.item.Chapters, targets: d.paths()}) {
					gaveUp++
				}
				for _, again := range d.after(first) {
					if second := again.decide(); !second.equal(first) {
						t.Fatalf("seed %d, preferred %s: files %q, before %q, titles %q, official %v\nfirst  %q %q\nsecond %q %q",
							seed, d.fallback, d.paths(), d.originals, titlesOf(d.item.Chapters), d.official,
							titlesOf(first.chapters), first.targets, titlesOf(second.chapters), second.targets)
					}
				}
			}
			if t.Logf("no result for %d of %d books", gaveUp, books); gaveUp > 1+books/50 {
				t.Error("that is too many")
			}
		})
	}
}

var languageCodes = []string{"fr", "en", "de", "es", "it", "pt", "nl", "sv"}

// randomBook mixes ways to name files and titles in several languages, with or
// without original names and official chapters.
func randomBook(rng *rand.Rand, code string) draft {
	some := func() *language { return languageOf(languageCodes[rng.IntN(len(languageCodes))]) }
	pick := func(l *language, n int) []string { // most of one kind
		kinds := len(labelsOf(l, 1))
		usual, other := rng.IntN(kinds), rng.IntN(kinds)
		out := make([]string, n)
		for i := range out {
			kind := usual
			if rng.IntN(5) == 0 {
				kind = other
			}
			out[i] = labelsOf(l, i%10+1)[kind]
		}
		return out
	}
	n := 2 + rng.IntN(9)
	files := pick(languageOf(code), n)
	for i, name := range files {
		files[i] = fmt.Sprintf("%s %c.mp3", strings.ReplaceAll(name, "/", "-"), 'a'+i)
	}
	d := book(code, files, pick(some(), []int{n, n, n, 3, 0}[rng.IntN(5)]))
	d.fallback = languageCodes[rng.IntN(len(languageCodes))]
	if rng.IntN(3) == 0 {
		d.originals = pick(languageOf(code), n)
	}
	if rng.IntN(2) == 0 {
		o := official(0, 0, 100, pick(some(), []int{n, n, n + 2}[rng.IntN(3)])...)
		o.RuntimeMs = int64(d.item.Duration * 1000)
		d.official = &o
	}
	return d
}

// The same through the whole service, with a server that makes its own chapters
// after a rescan, and a state that gets lost.
func TestRunningTwiceChangesNothing(t *testing.T) {
	for code, l := range languages {
		for _, withOfficial := range []bool{false, true} {
			t.Run(fmt.Sprint(code, withOfficial), func(t *testing.T) {
				t.Parallel()
				h := newHarness(t)
				h.rebuilds = true
				h.Language = code
				books := map[string][]string{
					"numbers": numbered3("%02d.mp3"), "chapters": numbered3("%02d_BLUE_DUNE_CH_%[1]d.mp3"), "titles": {"01 A.mp3", "02 The Harbour.mp3", "03 Fin.mp3"},
					"parts": {"01 " + l.chapterN(1) + ".mp3", "02 " + l.chapterN(1) + ".mp3", "03 " + l.chapterN(2) + ".mp3"},
				}
				for title, files := range books {
					it := h.addBook(t, title, title, files...)
					it.Language = code
					if withOfficial {
						it.ASIN = "B0" + strings.ToUpper((title + "XXXXXXXX")[:8])
						h.official[it.ASIN] = official(0, 0, 100, "Opening Credits", "Chapter 1", "Chapter 2")
					}
				}
				if r := h.run(t, renaming); len(r.Books) != len(books) {
					t.Errorf("got %+v", r.Books)
				}
				h.age(t)
				h.quiet(t, renaming)
				h.StateDir = filepath.Join(t.TempDir(), "forgotten")
				h.quiet(t, renaming)
				h.StateDir = filepath.Join(t.TempDir(), "forgotten too")
				h.official = nil
				h.quiet(t, renaming)
				for id := range books {
					names := fileNames(h.files(t, id))
					if slices.ContainsFunc(names, func(s string) bool { return !strings.Contains(s, " - ") }) {
						t.Errorf("%s: %q", id, names)
					}
				}
			})
		}
	}
}
