package release

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestNewMatcher(t *testing.T) {
	b := Book{Title: "Le Phare des brumes", Author: "Ana Morel, Tom Roy - traducteur", SeriesPart: "2.1"}
	got, ok := NewMatcher(b, "Les Gardiens [French Edition]", []string{"La Nuit du phare", "Les Gardiens de l'aube", "Le Roi nu"})
	want := Matcher{
		Required:  []string{"phare", "brumes"},
		Anchors:   []string{"morel", "gardiens"},
		Forbidden: []string{"aube", "nuit"}, // "phare" and "gardiens" are ours, "roi" and "nu" too short
		Part:      1,
		LastWord:  "brumes",
		Volume:    2,

		CheckVolume: true, // the book has no SeriesASIN
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("NewMatcher() = %+v, %v, want %+v", got, ok, want)
	}

	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var back Matcher
	if err := json.Unmarshal(data, &back); err != nil || !reflect.DeepEqual(back, got) {
		t.Errorf("after JSON: %+v, %v, want %+v", back, err, got)
	}
}

func TestNewMatcherNeedsADistinctiveTitle(t *testing.T) {
	for _, title := range []string{"Les Gardiens", "Les Gardiens - Tome 1", "Tome 1", ""} {
		if m, ok := NewMatcher(Book{Title: title, Author: "Ana Morel"}, "Les Gardiens", nil); ok {
			t.Errorf("NewMatcher(%q) = %+v, want none: any volume would match", title, m)
		}
	}
}

func TestMatch(t *testing.T) {
	siblings := []string{"La Nuit des corbeaux", "Le Dernier Rempart"}
	whole := Book{Title: "Le Phare des brumes", Author: "Ana Morel"}
	tenth := Book{Title: "Le Phare des brumes, Partie 10", Author: "Ana Morel"}
	split := Book{Title: "Le Phare des brumes", Author: "Ana Morel", SeriesPart: "9.1"}
	tests := []struct {
		name  string
		book  Book
		title string
		want  bool
	}{
		{"author", whole, "Le.Phare.Des.Brumes.Ana.Morel.2024.FR.[MP3]-GRP", true},
		{"series instead of author", whole, "Les Gardiens T3 - Le Phare des Brumes", true},
		{"neither", whole, "Le Phare des Brumes [MP3]", false},
		{"missing word", whole, "Ana Morel - Le Phare", false},
		{"part of a longer word", whole, "Ana Morel - Les Phares des Brumes", false},
		{"other volume named after", whole, "Ana Morel - Le Phare des Brumes, La Nuit des Corbeaux", false},
		{"other volume named before", whole, "La Nuit des Corbeaux + Le Phare des Brumes - Ana Morel", false},
		{"story box", whole, "[Lunii] Le Phare des Brumes - Ana Morel", false},

		{"part spelled out", split, "Ana Morel - Le Phare des Brumes - Partie 1", true},
		{"zero-padded part", split, "Ana Morel - Le Phare des Brumes - Part 01", true},
		{"volume then part", split, "Les.Gardiens.T9.1.Le.Phare.Des.Brumes", true},
		{"part after the title", split, "Ana Morel - Le Phare des Brumes 1", true},
		{"no part", split, "Ana Morel - Le Phare des Brumes", false},
		{"other part", split, "Ana Morel - Le Phare des Brumes - Partie 2", false},
		{"both parts", split, "Ana Morel - Le Phare des Brumes - Partie 1 Partie 2", false},
		{"part as an ordinal", split, "Ana Morel - Le Phare des Brumes, 1re partie", true},
		{"other part as an ordinal", split, "Ana Morel - Le Phare des Brumes, seconde partie", false},
		{"half of a whole book", whole, "Ana Morel - Le Phare des Brumes - Partie 2", false},
		{"first half of a whole book", whole, "Ana Morel - Le Phare des Brumes - Part One", false},
		{"part 10", tenth, "Ana Morel - Le Phare des Brumes - Partie 10", true},
		{"part 11 for part 10", tenth, "Ana Morel - Le Phare des Brumes - Partie 11", false},
		{"year is not a volume", split, "Ana Morel - Le Phare des Brumes - 2021 1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, ok := NewMatcher(tt.book, "Les Gardiens", siblings)
			if !ok {
				t.Fatal("no matcher")
			}
			if got := m.Match(tt.title); got != tt.want {
				t.Errorf("Match(%q) = %v, want %v", tt.title, got, tt.want)
			}
		})
	}
}

// A queued matcher that failed to decode must not accept the first release.
func TestZeroMatcherMatchesNothing(t *testing.T) {
	if (Matcher{}).Match("Le Phare des Brumes") {
		t.Error("the zero Matcher matched a release")
	}
}

func TestNamesPart(t *testing.T) {
	tests := []struct {
		title string
		want  bool // names part 2 of "... brumes"
	}{
		{"phare brumes partie 2", true},
		{"phare brumes partie2", true},
		{"phare brumes part 02", true},
		{"phare brumes p2", true},
		{"phare brumes 2", true},
		{"phare brumes 02", true},
		{"phare brumes2", true},
		{"t9 2 phare brumes", true},
		{"9 2 phare brumes", true},
		{"2021 2 phare brumes", false},
		{"t9 02 phare brumes", false},
		{"phare brumes 21", false},
		{"phare brumes 1", false},
		{"2 phare brumes", false},
	}
	for _, tt := range tests {
		if got := namesPart(strings.Fields(tt.title), 2, "brumes"); got != tt.want {
			t.Errorf("namesPart(%q) = %v, want %v", tt.title, got, tt.want)
		}
	}
}

func TestPartNumber(t *testing.T) {
	tests := []struct {
		title, volume string
		want          int
	}{
		{"Le Phare des brumes", "", 0},
		{"Le Phare des brumes", "9", 0},
		{"Le Phare des brumes", "9.1", 1},
		{"Le Phare des brumes", "9,2", 2},
		{"Le Phare des brumes", "1-2", 0},
		{"Le Phare des brumes, Partie 2", "9", 2},
		{"Le Phare des brumes, Partie 2", "9.1", 2}, // the title wins
		{"Le Phare des brumes, Partie 12", "", 12},
		{"Le Phare des brumes, deuxième partie", "", 2},
		{"Le Phare des brumes", "2.5", 0}, // a story between two volumes
	}
	for _, tt := range tests {
		if got := partNumber(Book{Title: tt.title, SeriesPart: tt.volume}); got != tt.want {
			t.Errorf("partNumber(%q, volume %q) = %d, want %d", tt.title, tt.volume, got, tt.want)
		}
	}
}

// A series is often called after its first volume, whose words are then found in
// front of the title of every other one.
func TestMatchWithTheVolumeNumber(t *testing.T) {
	siblings := []string{"Le Trône de sel", "La Couronne d'hiver"}
	numbered := Book{Title: "La Reine des ronces", Author: "Ana Morel", SeriesPart: "3"}
	unnumbered := Book{Title: "La Reine des ronces", Author: "Ana Morel"}
	tests := []struct {
		name  string
		book  Book
		title string
		want  bool
	}{
		{"right number", numbered, "Le.Trone.De.Sel.T3.La.Reine.Des.Ronces.Ana.Morel", true},
		{"other number", numbered, "Le.Trone.De.Sel.T2.La.Reine.Des.Ronces.Ana.Morel", false},
		{"no number", numbered, "Le.Trone.De.Sel.La.Reine.Des.Ronces.Ana.Morel", false},
		{"book without a number", unnumbered, "Le.Trone.De.Sel.T3.La.Reine.Des.Ronces.Ana.Morel", false},
		{"other volume after the title", numbered, "Ana.Morel.T3.La.Reine.Des.Ronces.Le.Trone.De.Sel", false},
		{"other volumes on both sides", numbered, "Le.Trone.De.Sel.T3.La.Reine.Des.Ronces.Ana.Morel.La.Couronne", false},
		{"story box", numbered, "Lunii.Le.Trone.De.Sel.T3.La.Reine.Des.Ronces.Ana.Morel", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, ok := NewMatcher(tt.book, "Les Gardiens", siblings)
			if !ok {
				t.Fatal("no matcher")
			}
			if got := m.Match(tt.title); got != tt.want {
				t.Errorf("Match(%q) = %v, want %v", tt.title, got, tt.want)
			}
		})
	}
}
