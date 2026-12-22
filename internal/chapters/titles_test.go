package chapters

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Titles that look like something to clean, and are not. Somebody chose them, and
// they are lost if they are rewritten: nil means that nothing may change.
func TestTitlesAreLeftAlone(t *testing.T) {
	tests := []struct {
		name            string
		known, language string
		titles, want    []string
	}{
		// Numbers.
		{"numbers after the credits", "", "en", []string{"Opening Credits", "1", "2"}, []string{"Opening Credits", "Part 1", "Part 2"}},
		{"numbers after a foreword", "", "en", []string{"Foreword", "3", "4"}, []string{"Foreword", "Part 3", "Part 4"}},
		{"years", "", "en", []string{"Introduction", "1914", "1915"}, nil},
		{"only years", "", "en", []string{"1914", "1915", "1916", "1917"}, nil},
		{"times", "", "en", []string{"9:15", "10:04", "11:30"}, nil},
		{"a time in a title", "", "fr", []string{"Le train de 10:04", "007", "Le dossier 007"}, nil},
		{"quantities", "", "en", []string{"10 Years Later", "The Return"}, nil},
		{"quantities in French", "", "fr", []string{"Le départ", "10 ans plus tard"}, nil},
		{"quantities in German", "", "de", []string{"Der Aufbruch", "3 Tage später"}, nil},
		{"countdown of days", "", "en", []string{"12 Days Before", "7 Days Before", "2 Days Before", "The Day", "1 Day After"}, nil},
		{"ordinals", "", "en", []string{"1st Movement", "2nd Movement", "3rd Movement", "4th Movement"}, nil},
		{"glued letters", "", "en", []string{"3D Printing", "4K Screens", "5G Networks"}, nil},
		{"ordinals in French", "", "fr", []string{"1ère partie", "2ème partie", "3e partie"}, nil},
		{"track numbers", "", "en", []string{"01 - The Harbour", "02 - The Lighthouse", "03 - The Dune"},
			[]string{"The Harbour", "The Lighthouse", "The Dune"}},
		{"two numbers for one chapter", "", "fr", []string{"Chapitre 1 et 2", "Chapitre 3 et 4"}, nil},
		{"two numbers in English", "", "en", []string{"Chapter 1 and 2", "Chapter 3 and 4"}, nil},
		{"lists that start far from 1", "", "en", []string{"Chapter 21", "Chapter 22", "Chapter 23"}, nil},
		{"part headings", "", "en", []string{"Part 1", "Chapter 1", "Chapter 2", "Part 2", "Chapter 3"}, nil},
		{"parts of one chapter", "", "fr", []string{"Chapitre 1 (1/2)", "Chapitre 1 (2/2)", "Chapitre 2"}, nil},
		{"the same title twice", "", "fr", []string{"Partie 2", "Partie 2", "Partie 4", "Partie 4"}, nil},

		// Letters that are not numerals, and numerals that stay.
		{"single letters", "", "en", []string{"Plan A", "Vitamin A", "Vitamin C", "Part A", "Part B"}, nil},
		{"German pronouns", "", "de", []string{"Ich und du", "Was ist das", "Es war einmal"}, nil},
		{"French pronouns", "", "fr", []string{"Il y en a un", "Où en est-on"}, nil},
		{"capitals", "", "en", []string{"The FBI", "WWII", "John XXIII", "III"}, nil},
		{"only capitals", "", "fr", []string{"LE PORT", "LE PHARE", "LA TEMPÊTE"}, []string{"Le port", "Le phare", "La tempête"}},
		{"only initials", "", "en", []string{"WWII", "The FBI", "SOS"}, nil},
		{"a capital is not an article", "", "fr", []string{"Le jour J à Omaha", "Plan C à exécuter"}, nil},
		{"Chinese words", "", "fr", []string{"Tai Chi", "Le Chi", "Chapitre du Chi"}, nil},
		{"Italian pronoun", "", "it", []string{"Ogni parte ci appartiene", "Il porto"}, nil},
		{"Portuguese verb", "", "pt", []string{"O livro li ontem", "O porto"}, nil},
		{"one title in capitals", "", "fr", []string{"Le port", "SOS", "ALERTE ROUGE", "Le phare"}, nil},

		// Words that release names have too.
		{"French as a word", "", "en", []string{"The French Revolution", "Fr. Brown's Secret", "French"}, nil},
		{"brackets", "", "en", []string{"[Redacted]", "The File [Redacted]", "The End"}, nil},
		{"read by somebody", "", "fr", []string{"Le testament lu par le notaire", "Le port"}, nil},

		// The title of the book.
		{"possessive", "Harbour King", "en", []string{"Harbour King's Birthday", "Harbour King's Return", "The Storm"}, nil},
		{"book title in a sentence", "The King", "en", []string{"The King's Arrival", "The King's Departure"}, nil},
		{"words that repeat", "", "en", []string{"The Black Cat", "The Black Dog", "The Black Bird"}, nil},
		{"many words that repeat", "", "en",
			[]string{"The Black Cat", "The Black Dog", "The Black Bird", "The Black Fish", "The Black Wolf", "The Black Bear"}, nil},
		{"book title before each chapter", "Blue Dune", "en",
			[]string{"Blue Dune - The Harbour", "Blue Dune - The Lighthouse", "Blue Dune - The Storm", "Blue Dune - The Calm", "Blue Dune - The End"},
			[]string{"The Harbour", "The Lighthouse", "The Storm", "The Calm", "The End"}},
		{"a name at the end", "", "fr", []string{"Rencontre avec Ana et Joey D", "Rencontre avec Joey et Ana D"}, nil},

		// Nothing that a reader would see.
		{"ellipsis and spaces", "", "fr", []string{"Et puis...", "Où\u00a0?", "«\u202fAdieu\u202f»", "Fin."}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.want == nil {
				tt.want = tt.titles
			}
			opts := Options{Known: tt.known, Language: tt.language, Titles: true}
			got := Names(tt.titles, opts)
			check(t, "titles", got, tt.want)
			check(t, "cleaned twice", Names(got, opts), got)
		})
	}
}

// The number of a file is kept, so that what comes before chapter 1 does not shift
// the others.
func TestFileNumbersAreKept(t *testing.T) {
	tests := []struct {
		name        string
		files, want []string
	}{
		{"prologue numbered 0", []string{"00 Prologue.mp3", "01.mp3", "02.mp3"}, []string{"Prologue", "Partie 1", "Partie 2"}},
		{"numbers at the end", []string{"La Dune bleue - 05.mp3", "La Dune bleue - 06.mp3"}, []string{"Partie 5", "Partie 6"}},
		{"counted from 0", []string{"00.mp3", "01.mp3", "02.mp3"}, []string{"Partie 1", "Partie 2", "Partie 3"}},
		{"discs", []string{"1-01.mp3", "1-02.mp3", "2-01.mp3", "2-02.mp3"}, []string{"Partie 1", "Partie 2", "Partie 3", "Partie 4"}},
		{"years", []string{"01 - 1914.mp3", "02 - 1915.mp3", "03 - 1918.mp3"}, []string{"1914", "1915", "1918"}},
		{"four figures for the tracks", []string{"0001.mp3", "0002.mp3"}, []string{"Partie 1", "Partie 2"}},
		{"parts of the same chapter", []string{"01 - Le port.mp3", "02 - Le port.mp3", "03 - Le phare.mp3"},
			[]string{"Le port (1/2)", "Le port (2/2)", "Le phare"}},
		{"the same name far apart", []string{"01 - Interlude.mp3", "02 - Le port.mp3", "03 - Interlude.mp3", "04 - Le phare.mp3", "05 - Le phare.mp3"},
			[]string{"Interlude", "Le port", "Interlude", "Le phare (1/2)", "Le phare (2/2)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check(t, "names", Names(tt.files, Options{Known: "La Dune bleue"}), tt.want)
		})
	}
	files := []string{"01 - 1984.mp3", "02 - 1984.mp3", "03 - Fin.mp3"}
	check(t, "a book named after a year", Names(files, Options{Known: "1984"}), []string{"Partie 1", "Partie 2", "Fin"})
}

// A title that no other has gets a number that no other has.
func TestNumbersDoNotCollide(t *testing.T) {
	got := Names([]string{"", "Part 1", "", "Part 3", "Track 9"}, Options{Language: "en", Titles: true})
	seen := make(map[string]bool)
	for _, name := range got {
		if seen[name] {
			t.Errorf("%q twice in %q", name, got)
		}
		seen[name] = true
	}
}

// labelsOf are ways to write the names of chapters in one language.
func labelsOf(l *language, i int) []string {
	roman := []string{"I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX", "X"}
	return []string{
		l.chapterN(i), l.partN(i), fmt.Sprintf("%s %02d", l.chapter, i), fmt.Sprintf("%s %s", l.chapter, roman[i-1]),
		strings.ToUpper(l.chapterN(i)), fmt.Sprintf("%02d - %s", i, l.chapterN(i)), fmt.Sprintf("%02d. The Harbour %d", i, i),
		fmt.Sprintf("Blue Dune - %02d", i), fmt.Sprintf("%02d_BLUE_DUNE_CH_%02d_LE_PORT", i, i), fmt.Sprintf("P%d - CH %d", 1+i/4, i),
		fmt.Sprintf("%s – Le port", l.chapterN(i)), fmt.Sprintf("%s (%d/2)", l.chapterN((i+1)/2), 2-i%2),
		fmt.Sprintf("%s (%d %s 2)", l.chapterN((i+1)/2), 2-i%2, l.of), fmt.Sprintf("%s (%d of 2)", l.partN((i+1)/2), 2-i%2),
		"Track " + fmt.Sprint(i), fmt.Sprintf("CD 1 - %02d", i), fmt.Sprint(i), "Le port…", "L honneur", "Opening Credits", "End Credits",
		l.opening, l.closing, "", "1914", "Où\u00a0? ", "[x] French FR 64k", "Ch.IV", "Blue Dune",
	}
}

// Cleaning what was cleaned changes nothing, whatever it was made from. The state
// of the first run can be lost, and the names of the files are all that is left.
func TestCleaningTwiceChangesNothing(t *testing.T) {
	const step = 5 // 1 mixes every kind with every other, which is fine too
	for code, l := range languages {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			kinds := len(labelsOf(l, 1))
			for first := range kinds {
				for second := first % step; second < kinds; second += step {
					var names []string
					for i := 1; i <= 7; i++ {
						kind := first
						if i%3 == 0 {
							kind = second
						}
						names = append(names, labelsOf(l, i)[kind])
					}
					stable(t, l, names, []string{"", "Blue Dune"}[(first+second)%2], code)
				}
			}
		})
	}
}

// stable checks a list as titles and as file names.
func stable(t *testing.T, l *language, names []string, known, what string) {
	t.Helper()
	titles := l.names(names, known, true)
	if again := l.names(titles, known, true); !slices.Equal(again, titles) {
		t.Errorf("%s, titles (known %q): %s", what, known, firstChange(names, titles, again))
	}
	files := make([]AudioFile, len(names))
	named := l.names(names, known, false)
	for i, name := range names {
		files[i].Path = name + ".mp3"
	}
	d := draft{item: Item{Title: known, Chapters: nil}, fallback: what, files: files, taken: map[string]bool{}}
	for i := range files {
		files[i].Path = l.targetNames(files, named, nil)[i]
	}
	if again := d.targets(l, fileTitles(d.item, l, d.paths()), nil); !slices.Equal(again, d.paths()) {
		t.Errorf("%s, files (known %q): %s", what, known, firstChange(names, d.paths(), again))
	}
}

func firstChange(names, once, twice []string) string {
	for i := range once {
		if once[i] != twice[i] {
			return fmt.Sprintf("number %d of %d: %q gives %q, then %q", i+1, len(names), names[i], once[i], twice[i])
		}
	}
	return "nothing"
}
