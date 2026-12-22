package release

import "testing"

// Releases that look like the book and are not, or the opposite.
func TestBestIsSafe(t *testing.T) {
	const minutes = 900
	gardiens := []string{"La Nuit des corbeaux", "Le Dernier Rempart"}
	dome := Book{Title: "Le Dôme - Tome 2", Author: "Ana Morel", Language: "fr"}
	domeTwo := Book{Title: "Le Dôme 2", Author: "Ana Morel", Language: "fr"}
	domeOne := Book{Title: "Le Dôme", Author: "Ana Morel", Language: "fr"}
	fall := Book{Title: "La Chute d'Orion 2", Author: "Ana Morel", Language: "fr", SeriesASIN: "S1", SeriesPart: "4"}
	fallLabelled := Book{Title: "La Chute d'Orion - Tome 2", Author: "Ana Morel", Language: "fr", SeriesASIN: "S1", SeriesPart: "4"}
	phare := Book{Title: "Le Phare des brumes", Author: "Ana Morel", Language: "fr", SeriesASIN: "S1", SeriesPart: "1"}
	games := Book{Title: "The Salt Games", Author: "Ana Morel", Language: "en", SeriesASIN: "S1", SeriesPart: "1"}
	english := Book{Title: "Inferno", Author: "Ana Morel", Language: "english"}
	german := Book{Title: "Inferno", Author: "Ana Morel", Language: "german"}
	french := Book{Title: "Inferno", Author: "Ana Morel", Language: "Français"}
	rose := Book{Title: "Le Nom de la ronce", Author: "Ana Morel", Language: "fr"}
	orion := []string{"Orion 1", "Orion 2", "La Chute d'Orion 1"}

	tests := []struct {
		name     string
		book     Book
		series   string
		siblings []string
		release  string
		want     bool
	}{
		{"number of the title, other one", dome, "", nil, "Ana Morel - Le Dome - Tome 1 FR", false},
		{"number of the title, right one", dome, "", nil, "Ana Morel - Le Dome - Tome 2 FR", true},
		{"number of the title, without its label", dome, "", nil, "Ana.Morel.Le.Dome.02.FR.MP3", true},
		{"number of the title, missing", dome, "", nil, "Ana Morel - Le Dome FR", false},
		{"number of the title, called a part", dome, "", nil, "Ana Morel - Le Dome, Partie 2", true},
		{"trailing number, other one", domeTwo, "", nil, "Ana Morel - Le Dome 1 FR", false},
		{"trailing number, right one", domeTwo, "", nil, "Ana Morel - Le Dome T2 FR", true},
		{"no number in the title", domeOne, "", nil, "Ana Morel - Le Dome 2 FR", false},
		{"a bitrate is not a number", domeOne, "", nil, "Ana Morel - Le Dome 64 kbps", true},
		{"a duration is not a number", domeOne, "", nil, "Ana Morel - Le Dome 15h", true},
		{"a year is not a number", domeOne, "", nil, "Ana Morel - Le Dome 2013 FR", true},

		{"number unlike the volume, other one", fall, "Les Chants d'Orion", orion, "Ana Morel - La Chute d'Orion 1", false},
		{"number unlike the volume, right one", fall, "Les Chants d'Orion", orion, "Ana Morel - La Chute d'Orion 2", true},
		{"number after the volume", fall, "Les Chants d'Orion", orion, "Ana Morel - Les Chants T4 - La Chute d'Orion 2", true},
		{"labelled number, right one", fallLabelled, "Les Chants d'Orion", []string{"La Chute d'Orion - Tome 1"}, "Ana Morel - La Chute d'Orion Tome 2", true},
		{"labelled number, other one", fallLabelled, "Les Chants d'Orion", []string{"La Chute d'Orion - Tome 1"}, "Ana Morel - La Chute d'Orion 1", false},

		{"range of volumes", phare, "Les Gardiens", gardiens, "Ana Morel - Le Phare des Brumes Tomes 1-3", false},
		{"trilogy", phare, "Les Gardiens", gardiens, "Ana Morel - Le Phare des Brumes - Trilogie", false},
		{"trilogy in English", games, "Panem", nil, "Ana Morel - The Salt Games Trilogy M4B", false},
		{"box set", phare, "Les Gardiens", gardiens, "Ana Morel - Coffret Le Phare des Brumes", false},
		{"complete series", phare, "Les Gardiens", gardiens, "Ana Morel - Le Phare des Brumes - La série complète", false},
		{"audio drama in one book", Book{Title: "Le Phare des brumes - Série complète", Author: "Ana Morel", Language: "fr"}, "", nil, "Le.Phare.Des.Brumes.La.Serie.Complete.Ana.Morel.FR", true},
		{"part number in the title", Book{Title: "Le Phare des brumes 2", Author: "Ana Morel", Language: "fr", SeriesASIN: "S1", SeriesPart: "9.2"}, "Les Gardiens", gardiens, "Ana Morel - Le Phare des Brumes 2 - Les Gardiens 9.2", true},
		{"other part number in the title", Book{Title: "Le Phare des brumes 2", Author: "Ana Morel", Language: "fr", SeriesASIN: "S1", SeriesPart: "9.2"}, "Les Gardiens", gardiens, "Ana Morel - Le Phare des Brumes 1 - Les Gardiens 9.1", false},
		{"volume of a trilogy", phare, "Les Gardiens", gardiens, "Ana Morel - Trilogie des Gardiens T1 - Le Phare des Brumes", true},
		{"half of the book, with a bitrate", domeOne, "", nil, "Ana Morel - Le Dome - Partie 2 64 kbps", false},
		{"one of three", domeOne, "", nil, "Ana Morel - Le Dome (2 sur 3)", false},
		{"volume one of three", phare, "Les Gardiens", gardiens, "Ana Morel - Le Phare des Brumes (Tome 1 sur 3)", true},
		{"unabridged", domeOne, "", nil, "Ana Morel - Le Dome (texte intégral) FR", true},

		{"particle of a name", Book{Title: "Terror", Author: "Ferdinand von Morel", Language: "de"}, "", nil, "Tom Roy - Terror - gelesen von Jan Beck", false},
		{"another author with the same first name", english, "", nil, "Ana Beck - Inferno", false},
		{"last name only", english, "", nil, "Morel - Inferno", true},
		{"no author to check", Book{Title: "Central Parc", Language: "fr"}, "", nil, "Central Parc - Tom Roy", false},
		{"series word in the title", Book{Title: "Les Ombres de la nuit", Author: "Ana Morel", Language: "fr", SeriesASIN: "S1"}, "La Nuit", nil, "Tom Roy - Les Ombres de la Nuit", false},
		{"long title without its author", Book{Title: "Mila Sorel et la coupe des ombres", Author: "Ana Morel", Language: "fr", SeriesASIN: "S1"}, "Mila Sorel", nil, "Mila.Sorel.Et.La.Coupe.Des.Ombres.FR", true},
		{"foreign article", Book{Title: "Die Zwerge", Author: "Ana Morel", Language: "German", SeriesASIN: "S1", SeriesPart: "1"}, "Zwerge", nil, "Ana Morel - Die Zwerge Band 4", false},
		{"longer title with a short word", Book{Title: "Le Prince", Author: "Ana Morel", Language: "fr", SeriesASIN: "S1", SeriesPart: "1"}, "Les Gardiens", []string{"Le Prince fou"}, "Ana Morel - Les Gardiens T2 - Le Prince Fou", false},

		{"abridged", english, "", nil, "Ana Morel - Inferno (Abridged)", false},
		{"abridged in German", german, "", nil, "Ana Morel - Inferno (gekürzte Lesung)", false},
		{"unabridged in English", english, "", nil, "Ana Morel - Inferno (Unabridged)", true},
		{"unabridged in French", french, "", nil, "Ana Morel - Inferno (version non abrégée)", true},

		{"in another language, said in it", english, "", nil, "Ana Morel - Inferno [en español]", false},
		{"in French, for an English book", english, "", nil, "Ana Morel - Inferno [en français]", false},
		{"a sentence, then the language", english, "", nil, "Ana Morel - Inferno (livre audio en MP3) FRENCH", false},
		{"the same for a German book", german, "", nil, "Inferno 2013 de Ana Morel FRENCH", false},
		{"a sentence only", french, "", nil, "Ana Morel - Inferno (livre audio en MP3)", true},
		{"code before the year", french, "", nil, "Ana_Morel-Inferno-AUDIOBOOK-WEB-DE-2013-GROUP", false},
		{"code before the bitrate", french, "", nil, "Ana.Morel.Inferno.ITA.64kbps.MP3", false},
		{"Spanish code", french, "", nil, "Ana Morel - Inferno [ESP] MP3", false},
		{"less common language", french, "", nil, "Ana Morel - Inferno [Norwegian]", false},
		{"code that is also in the title", rose, "", nil, "Ana.Morel.Le.Nom.De.La.Ronce.DE.2013", false},
		{"word of the title before the year", rose, "", nil, "Le.Nom.De.La.Ronce.Ana.Morel.2013.FR", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.book.DurationMinutes = minutes
			m, ok := NewMatcher(tt.book, tt.series, tt.siblings)
			if ok {
				_, ok = Best([]Release{{Title: tt.release, Size: 410 * mib, Seeders: 9}}, m, tt.book, 3, nil)
			}
			if ok != tt.want {
				t.Errorf("Best(%q) for %q = %v, want %v", tt.release, tt.book.Title, ok, tt.want)
			}
		})
	}
}

// What Identify knows about the series must still count when the release is chosen
// later, with the matcher alone.
func TestBestAfterIdentify(t *testing.T) {
	b := Book{ASIN: "B1", Title: "Le Phare des brumes", Author: "Ana Morel", SeriesASIN: "S1", SeriesPart: "1"}
	other := Release{Title: "Les Gardiens T02 - Le Phare des Brumes - Ana Morel", Seeders: 9}
	right := Release{Title: "Les Gardiens T01 - Le Phare des Brumes - Ana Morel", Seeders: 3}
	m, ok := Identify(right, b, &Series{ASIN: "S1"}) // no volume listed
	if !ok {
		t.Fatal("the right release is refused")
	}
	if got, ok := Best([]Release{other, right}, m, b, 2, nil); !ok || got.Title != right.Title {
		t.Errorf("Best() = %q, %v, want %q", got.Title, ok, right.Title)
	}
}
