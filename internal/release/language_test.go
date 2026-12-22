package release

import "testing"

func TestLanguageCode(t *testing.T) {
	for in, want := range map[string]string{
		"fr": "fr", "fr-FR": "fr", "French": "fr", "Français": "fr", "Französisch": "fr", "francese": "fr",
		"en-GB": "en", "Anglais": "en", "Englisch": "en", "Inglés": "en",
		"pt_BR": "pt", "Português": "pt", "Deutsch": "de", "allemand": "de", "Español": "es", "Nederlands": "nl",
		"Klingon": "klingon", "": "",
	} {
		if got := LanguageCode(in); got != want {
			t.Errorf("LanguageCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLanguageOK(t *testing.T) {
	french := Book{Title: "Le Phare des brumes", Author: "Ana Morel", Language: "Français"}
	english := Book{Title: "The Salt Road", Author: "Tana French", Language: "english"}
	tests := []struct {
		name  string
		book  Book
		title string
		want  bool
	}{
		{"same", french, "Le.Phare.Des.Brumes.Ana.Morel.2024.FR.[MP3]-GRP", true},
		{"same, spelled out", french, "Ana Morel - Le Phare des Brumes [FRENCH]", true},
		{"mark before the year", french, "Ana.Morel.Le.Phare.Des.Brumes.FR.2012.[mp3]-russe", true},
		{"no mark", french, "Ana Morel - Le Phare des Brumes [MP3]", true},
		{"other", french, "Le.Phare.Des.Brumes.Ana.Morel.2024.EN.[MP3]-GRP", false},
		{"other in brackets", french, "Ana Morel - Le Phare des Brumes [ENG / M4B]", false},
		{"other before the format", french, "Ana.Morel.Le.Phare.Des.Brumes.GER.MP3-GRP", false},
		{"other after a year in parentheses", french, "Ana Morel - Le Phare des Brumes (2024) (DE)", false},
		{"other, spelled out", french, "Ana Morel - Le Phare des Brumes - English", false},
		{"several", french, "Ana Morel - Le Phare des Brumes [EN/FR]", true},
		{"several, without the right one", french, "Ana Morel - Le Phare des Brumes [EN+DE]", false},
		{"common words are not codes", french, "En.Route.Es.Tu.De.Retour.Le.Phare.Des.Brumes.Ana.Morel", true},

		{"English book", english, "Tana.French.The.Salt.Road.2019.ENG.[M4B]", true},
		{"author called French", english, "Tana French - The Salt Road", true},
		{"French release of it", english, "Tana.French.The.Salt.Road.2019.FR.[M4B]", false},

		{"title with a language", Book{Title: "Le Patient anglais", Language: "fr"}, "Le Patient anglais [M4B]", true},
		{"title ending with a code", Book{Title: "Où tu vas, tu es", Language: "fr"}, "Ou.Tu.Vas.Tu.Es.[MP3]", true},
		{"book of an unknown language", Book{Title: "The Salt Road"}, "The Salt Road [FRENCH]", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LanguageOK(Release{Title: tt.title}, tt.book); got != tt.want {
				t.Errorf("LanguageOK(%q) = %v, want %v", tt.title, got, tt.want)
			}
		})
	}
}

// The words for a volume, a part or a collection in the languages other than
// French and English.
func TestOtherLanguages(t *testing.T) {
	for title, want := range map[string]bool{
		"The Salt Road Trilogy Box Set":         true,
		"The Guardians: Books 1-3":              true,
		"The Complete Series - Ana Morel":       true,
		"Die Wächter Band 1 bis 3":              true,
		"Die Wächter - Gesamtausgabe":           true,
		"Los Guardianes - Libros 1 al 3":        true,
		"The Guardians, Book 3 - The Salt Road": false,
		"Die Wächter Band 3 - Die Salzstraße":   false,
		"Los Guardianes, Libro 3":               false,
		"The Salt Road - Vol 1-3":               true,
		"The Salt Road Book 1-3 M4B":            true,
		"Die Salzstraße Band 1-3":               true,
		"Die Wächter Teil 1 und 2":              true,
		"The Complete Trilogy - Ana Morel":      true,
	} {
		if got := IsPack(title); got != want {
			t.Errorf("IsPack(%q) = %v, want %v", title, got, want)
		}
	}

	for _, title := range []string{"Guardians Book 3", "Wächter Band 03", "Guardianes Libro 3", "Wachters Boek 3"} {
		r, m := Release{Title: title}, Matcher{CheckVolume: true}
		if !m.VolumeOK(r, Book{SeriesPart: "3"}) || m.VolumeOK(r, Book{SeriesPart: "2"}) {
			t.Errorf("volume 3 is not read in %q", title)
		}
	}

	b := Book{Title: "Die Salzstraße, Teil 2", Author: "Ana Morel"}
	m, ok := NewMatcher(b, "", nil)
	if !ok || !m.Match("Ana Morel - Die Salzstraße Teil 2") || m.Match("Ana Morel - Die Salzstraße Teil 1") {
		t.Errorf("the part is not recognized: %+v, %v", m, ok)
	}
}
