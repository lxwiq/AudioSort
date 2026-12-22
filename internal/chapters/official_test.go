package chapters

import (
	"math"
	"slices"
	"strings"
	"testing"
)

// official builds a list of chapters of n seconds each, end to end.
func official(intro, outro int64, n int64, titles ...string) OfficialChapters {
	o := OfficialChapters{BrandIntroMs: intro * 1000, BrandOutroMs: outro * 1000}
	for i, title := range titles {
		o.Chapters = append(o.Chapters, OfficialChapter{Title: title, StartMs: int64(i) * n * 1000, LengthMs: n * 1000})
	}
	o.RuntimeMs = int64(len(titles)) * n * 1000
	return o
}

var french = languages["fr"]

func at(start float64, title string) Chapter { return Chapter{Start: start, Title: title} }

// until gives each chapter the end it has in a book of so many seconds.
func until(duration float64, list ...Chapter) []Chapter {
	for i := range list {
		list[i].ID, list[i].End = i, duration
		if i > 0 {
			list[i-1].End = list[i].Start
		}
	}
	return list
}

func TestMergeOfficial(t *testing.T) {
	three := official(0, 0, 1000, "Chapitre 1", "Chapitre 2", "Chapitre 3")
	named := official(0, 0, 1000, "Le port", "Le phare", "La dune", "Le vent")
	tests := []struct {
		name     string
		official OfficialChapters
		duration float64
		current  []Chapter
		want     []string
		status   string
	}{
		{"same recording", three, 3040, nil, []string{"Chapitre 1", "Chapitre 2", "Chapitre 3"}, officialApplied},
		{"another recording", three, 3100, nil, nil, "another recording (+100 s)"},
		{"long books get 0.2 %", official(0, 0, 50000, "a", "b"), 100150, nil, []string{"A", "B"}, officialApplied},
		{"jingles cut", official(100, 80, 1000, "Chapitre 1", "Chapitre 2"), 1820, nil, []string{"Chapitre 1", "Chapitre 2"}, officialApplied},
		{"none", OfficialChapters{}, 3000, nil, nil, officialNone},
		{"inaccurate", OfficialChapters{Inaccurate: true, Chapters: three.Chapters, RuntimeMs: three.RuntimeMs}, 3000, nil, nil, officialNone},
		{"only one", official(0, 0, 1000, "Chapitre 1"), 1000, nil, nil, officialNone},
		{"more informative titles, other layout", three, 3000,
			until(3000, at(0, "Le port"), at(700, "Le phare"), at(1500, "La dune"), at(2600, "Chapitre 4")), nil, officialKept},
		{"titles that say something win over numbers", three, 3000,
			until(3000, at(0, "Partie 1"), at(100, "Partie 2"), at(200, "Partie 3"), at(1030, "Le phare")), nil, officialKept},
		{"titles move to the chapter they share the most time with", named, 4000,
			until(4000, at(0, "Chapitre 1"), at(960, "Fin du port"), at(1030, "La tour"), at(2046, "Trop loin")),
			[]string{"Le port", "La tour", "La dune", "Le vent"}, officialApplied},
		{"numbers start after the foreword", official(0, 0, 1000, "Avant-propos", "Chapitre 2", "Chapitre 3"), 3000, nil,
			[]string{"Avant-propos", "Chapitre 1", "Chapitre 2"}, officialApplied},
		{"numbers stay with their titles", three, 3000, until(3000, at(0, "Chapitre 7 – Le port"), at(500, "Partie 2"), at(600, "Partie 3")),
			nil, officialKept},
		{"empty titles", official(0, 0, 1000, "Chapitre 1", " "), 2000, nil, []string{"Chapitre 1", "Chapitre 2"}, officialApplied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, status := mergeOfficial(tt.official, tt.duration, tt.current, "", french)
			if status != tt.status || !slices.Equal(titlesOf(got), tt.want) {
				t.Fatalf("got %q (%s), want %q (%s)", titlesOf(got), status, tt.want, tt.status)
			}
			if len(got) == 0 {
				return
			}
			if got[0].Start != 0 || got[len(got)-1].End != tt.duration {
				t.Errorf("the chapters cover %v to %v, want 0 to %v", got[0].Start, got[len(got)-1].End, tt.duration)
			}
			for i := 1; i < len(got); i++ {
				if got[i].ID != i || got[i].Start != got[i-1].End {
					t.Errorf("chapter %d: ID %d, start %v after end %v", i, got[i].ID, got[i].Start, got[i-1].End)
				}
			}
			again, _ := mergeOfficial(tt.official, tt.duration, got, "", french)
			if !sameChapters(got, again) {
				t.Errorf("a second merge changes %q to %q", titlesOf(got), titlesOf(again))
			}
		})
	}
}

// A short credits chapter is close enough to the first one to steal its title.
func TestMergeOfficialShortCredits(t *testing.T) {
	o := OfficialChapters{RuntimeMs: 2015_000, Chapters: []OfficialChapter{
		{Title: "Opening Credits", LengthMs: 15_000},
		{Title: "Chapter 1", StartMs: 15_000, LengthMs: 1000_000},
		{Title: "Chapter 2", StartMs: 1015_000, LengthMs: 1000_000},
	}}
	got, _ := mergeOfficial(o, 2015, nil, "", french)
	want := []string{"Générique de début", "Chapitre 1", "Chapitre 2"}
	if !slices.Equal(titlesOf(got), want) {
		t.Fatalf("got %q, want %q", titlesOf(got), want)
	}
	if again, _ := mergeOfficial(o, 2015, got, "", french); !slices.Equal(titlesOf(again), want) {
		t.Errorf("a second merge gives %q", titlesOf(again))
	}
	// A prologue that holds the credits and the foreword stays the prologue.
	foreword := OfficialChapters{RuntimeMs: 2015_000, Chapters: []OfficialChapter{
		{Title: "Opening Credits", LengthMs: 25_000}, {Title: "Avant-propos", StartMs: 25_000, LengthMs: 35_000},
		{Title: "Prologue", StartMs: 60_000, LengthMs: 940_000}, {Title: "Chapitre 1 : Le port", StartMs: 1000_000, LengthMs: 1015_000},
	}}
	got, _ = mergeOfficial(foreword, 2015, until(2015, at(0, "Prologue"), at(1000, "Chapitre 1")), "", french)
	if want := []string{"Générique de début", "Avant-propos", "Prologue", "Chapitre 1 : Le port"}; !slices.Equal(titlesOf(got), want) {
		t.Errorf("got %q, want %q", titlesOf(got), want)
	}
	// Credits that last longer here are not those of the next chapter too.
	quote := OfficialChapters{RuntimeMs: 2015_000, Chapters: []OfficialChapter{
		{Title: "Vorspann", LengthMs: 10_000}, {Title: "Zitat", StartMs: 10_000, LengthMs: 30_000},
		{Title: "Das Meer", StartMs: 40_000, LengthMs: 960_000}, {Title: "Der Wind", StartMs: 1000_000, LengthMs: 1015_000},
	}}
	got, _ = mergeOfficial(quote, 2015, until(2015, at(0, "Vorspann"), at(40, "Kapitel 1")), "", languages["de"])
	if want := []string{"Vorspann", "Zitat", "Das Meer", "Der Wind"}; !slices.Equal(titlesOf(got), want) {
		t.Errorf("got %q, want %q", titlesOf(got), want)
	}
	// The first title belongs to the first chapter, not to the credits before it.
	o.Chapters[2].Title = "Le vent"
	got, _ = mergeOfficial(o, 2015, until(2015, at(0, "Le port"), at(100, "Partie 2"), at(200, "Partie 3")), "", french)
	if want := []string{"Générique de début", "Le port", "Le vent"}; !slices.Equal(titlesOf(got), want) {
		t.Errorf("got %q, want %q", titlesOf(got), want)
	}
}

// Some lists are out of order, have holes, or a part that holds its chapters.
func TestMergeOfficialOddShapes(t *testing.T) {
	list := func(chapters ...OfficialChapter) OfficialChapters {
		return OfficialChapters{RuntimeMs: 300_000, Chapters: chapters}
	}
	for name, o := range map[string]OfficialChapters{
		"in order":     list(OfficialChapter{"Un", 0, 100_000}, OfficialChapter{"Deux", 100_000, 100_000}, OfficialChapter{"Trois", 200_000, 100_000}),
		"out of order": list(OfficialChapter{"Trois", 200_000, 100_000}, OfficialChapter{"Un", 0, 100_000}, OfficialChapter{"Deux", 100_000, 100_000}),
		"with holes":   list(OfficialChapter{"Un", 0, 40_000}, OfficialChapter{"Deux", 100_000, 90_000}, OfficialChapter{"Trois", 200_000, 1_000}),
		"nested": list(OfficialChapter{"Première partie", 0, 300_000}, OfficialChapter{"Un", 0, 100_000}, OfficialChapter{"Deux", 100_000, 100_000},
			OfficialChapter{"Trois", 200_000, 100_000}),
		"past the end": list(OfficialChapter{"Un", 0, 100_000}, OfficialChapter{"Deux", 100_000, 100_000}, OfficialChapter{"Trois", 200_000, 100_000},
			OfficialChapter{"Quatre", 900_000, 100_000}),
	} {
		got, status := mergeOfficial(o, 300, nil, "", french)
		want := until(300, at(0, "Un"), at(100, "Deux"), at(200, "Trois"))
		if !identical(got, want) {
			t.Errorf("%s: got %+v (%s)", name, got, status)
		}
	}
}

func FuzzMergeOfficialIsStable(f *testing.F) {
	f.Add("Chapitre 1|Prologue|Chapitre 2", "Partie 1|Le port", uint16(20), uint16(30))
	f.Add("Opening Credits|Chapitre 3 – Fin|Chapitre 4", "Prologue|", uint16(10), uint16(44))
	f.Fuzz(func(t *testing.T, officialTitles, currentTitles string, length, step uint16) {
		o := official(0, 0, int64(length%2000)+2, strings.Split(officialTitles, "|")...)
		duration := seconds(o.RuntimeMs)
		var current []Chapter
		for i, title := range strings.Split(currentTitles, "|") {
			current = append(current, at(float64(i)*float64(step%3000), title))
		}
		once, _ := mergeOfficial(o, duration, current, "", french)
		if once == nil {
			return
		}
		twice, status := mergeOfficial(o, duration, once, "", french)
		if !sameChapters(once, twice) || math.IsNaN(duration) {
			t.Errorf("%q then %q (%s)", titlesOf(once), titlesOf(twice), status)
		}
	})
}
