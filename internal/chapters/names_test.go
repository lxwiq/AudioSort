package chapters

import (
	"slices"
	"strings"
	"testing"
)

func TestNames(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		opts  Options
		want  []string
	}{
		{"none", nil, Options{}, []string{}},
		{"book title and track numbers",
			[]string{"01 - La Dune bleue.mp3", "02 - La Dune bleue.mp3", "03 - La Dune bleue.mp3"},
			Options{Known: "La Dune bleue"}, []string{"Partie 1", "Partie 2", "Partie 3"}},
		{"release tags and underscores",
			[]string{"01_CH_1_LE_PORT_[mp3]_64kbps.mp3", "02_CH_2_L_HORIZON_[mp3]_64kbps.mp3"},
			Options{Known: "La Dune bleue"}, []string{"Chapitre 1 – Le port", "Chapitre 2 – L'horizon"}},
		{"title around the useful words",
			[]string{"La Dune bleue - 01 - Prologue.mp3", "La Dune bleue - 02 - Le vent se lève.mp3", "La Dune bleue - 03 - Épilogue.mp3"},
			Options{Known: "La Dune bleue"}, []string{"Prologue", "Le vent se lève", "Épilogue"}},
		{"a chapter named after the book keeps its name",
			[]string{"01 - Le Départ.mp3", "02 - La Dune bleue.mp3", "03 - Le Retour.mp3"},
			Options{Known: "La Dune bleue"}, []string{"Le Départ", "La Dune bleue", "Le Retour"}},
		{"counted words stay",
			[]string{"La Dune bleue Jour 1.mp3", "La Dune bleue Jour 2.mp3", "La Dune bleue Jour 3.mp3"},
			Options{Known: "La Dune bleue"}, []string{"Jour 1", "Jour 2", "Jour 3"}},
		{"roman numerals", []string{"Chapitre IV.mp3", "Chapitre IX.mp3", "Ch XII Le port.mp3"},
			Options{}, []string{"Chapitre 4", "Chapitre 9", "Chapitre 12 – Le port"}},
		{"words that look like roman numerals", []string{"01 Un type chic.mp3", "02 Elle est partie il pleut.mp3", "03 Le livre l'attend.mp3"},
			Options{}, []string{"Un type chic", "Elle est partie il pleut", "Le livre l'attend"}},
		{"no-break spaces", []string{"01\u00a0-\u00a0Où\u202f?.mp3", "02\u00a0-\u00a0Là-bas.mp3"},
			Options{}, []string{"Où ?", "Là-bas"}},
		{"accented words are not cut", []string{"01 Étéfr.mp3", "02 Mp3é.mp3"}, Options{}, []string{"Étéfr", "Mp3é"}},
		{"credits", []string{"01 Opening Credits.mp3", "02 Chapter 1.mp3", "03 End Credits.mp3"},
			Options{}, []string{"Générique de début", "Chapitre 1", "Générique de fin"}},
		{"English book", []string{"01 Opening Credits.mp3", "02 Chapter 1.mp3"}, Options{Language: "en"}, []string{"Opening Credits", "Chapter 1"}},
		{"same name twice", []string{"01 - Le port.mp3", "02 - Le port.mp3", "03 - Le phare.mp3", "04 - La dune.mp3"},
			Options{}, []string{"Le port (1/2)", "Le port (2/2)", "Le phare", "La dune"}},
		{"hashes and timestamps say nothing", []string{"0123456789abcdef0123.mp3", "02 - Le port - 01:02:03.mp3"},
			Options{}, []string{"Partie 1", "Le port"}},
		{"same titles stay the same", []string{"Le port", "Le port", "Le phare"},
			Options{Titles: true}, []string{"Le port", "Le port", "Le phare"}},
		{"titles are not paths", []string{"Chapitre 1 (1/2)", "Aller/Retour", "", "Fin v1.5"},
			Options{Titles: true}, []string{"Chapitre 1 (1/2)", "Aller/Retour", "Partie 3", "Fin v1.5"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Names(tt.files, tt.opts)
			if !slices.Equal(got, tt.want) {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestStem(t *testing.T) {
	for in, want := range map[string]string{
		"CD1/01 - Le port.mp3": "01 - Le port", "S.O.S.": "S.O.S", ".mp3": ".mp3", "a/.x": ".x", "sans": "sans", "": "",
	} {
		if got := stem(in); got != want {
			t.Errorf("stem(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRoman(t *testing.T) {
	for in, want := range map[string]int{
		"iv": 4, "XIV": 14, "xcix": 99, "ccc": 300, "viiii": 9, "": 0, "il": 0, "ic": 0, "ill": 0, "mx": 0, "é": 0,
	} {
		if got := roman(in); got != want {
			t.Errorf("roman(%q) = %d, want %d", in, got, want)
		}
	}
}

// Titles and file names come from anywhere, invalid UTF-8 included.
func FuzzNames(f *testing.F) {
	f.Add("01 - Le port.mp3|02 - CH IV.mp3|(1/2) [x|\xff lu par ", "Le port", "fr", true)
	f.Add("ch.|kap. ii|1:02:03|0123456789abcdef", "", "de", false)
	f.Fuzz(func(t *testing.T, list, known, language string, titles bool) {
		in := strings.Split(list, "|")
		out := Names(in, Options{Known: known, Language: language, Titles: titles})
		if len(out) != len(in) {
			t.Fatalf("%d names for %d files", len(out), len(in))
		}
		for i, name := range out {
			if name == "" {
				t.Errorf("no name for %q", in[i])
			}
			if title := languageOf(language).fileTitle(name); strings.ContainsAny(title, `/\:`) {
				t.Errorf("unsafe file name %q", title)
			}
		}
	})
}
