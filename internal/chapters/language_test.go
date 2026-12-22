package chapters

import (
	"slices"
	"strings"
	"testing"
)

func TestNamesInTheLanguageOfTheBook(t *testing.T) {
	tests := []struct {
		name, language string
		in, want       []string
	}{
		{"English labels", "English",
			[]string{"Ch 1", "ch. IV", "CHAPTER 03", "Chapter 5 The Harbour", "P2 - Chapter 6", "Epilogue"},
			[]string{"Chapter 1", "Chapter 4", "Chapter 3", "Chapter 5 – The Harbour", "Part 2 – Chapter 6", "Epilogue"}},
		{"French labels in an English book", "en-GB",
			[]string{"Chapitre 1", "Partie 2", "Chapitre 3 (1/2)", "Prologue"},
			[]string{"Chapter 1", "Part 2", "Chapter 3 (1/2)", "Prologue"}},
		{"English words that look like numbers", "en",
			[]string{"The Part I Play", "Part C", "Part III", "Book II", "Chapter 1 of 12", "A Chic Hotel", "Chi"},
			[]string{"The Part I Play", "Part C", "Part 3", "Book 2", "Chapter 1 of 12", "A Chic Hotel", "Chi"}},
		{"German", "Deutsch",
			[]string{"Opening Credits", "Kapitel IV", "Chapter 5", "Kap. 6 Der Hafen", "Teil 2", "Nachwort", "DAS ALTE HAUS", "End Credits"},
			[]string{"Vorspann", "Kapitel 4", "Kapitel 5", "Kapitel 6 – Der Hafen", "Teil 2", "Nachwort", "DAS ALTE HAUS", "Abspann"}},
		{"Spanish", "es",
			[]string{"Capitulo 1", "Cap. II", "Capítulo 3: el puerto", "Part 4", "Epílogo", "Closing Credits"},
			[]string{"Capítulo 1", "Capítulo 2", "Capítulo 3: el puerto", "Parte 4", "Epílogo", "Créditos finales"}},
		{"Italian", "italiano",
			[]string{"Capitolo 1", "Cap 2 il porto", "Chi sei", "I capi", "Parte II", "Cap Horn"},
			[]string{"Capitolo 1", "Capitolo 2 – Il porto", "Chi sei", "I capi", "Parte 2", "Cap Horn"}},
		{"Portuguese", "pt-BR",
			[]string{"Capítulo 1", "cap.2", "Prólogo", "Livro III", "Opening Credits"},
			[]string{"Capítulo 1", "Capítulo 2", "Prólogo", "Livro 3", "Créditos iniciais"}},
		{"Dutch", "nl",
			[]string{"Hoofdstuk 1", "hfst. 2 De haven", "Deel IV", "Chapter 5", "Nawoord"},
			[]string{"Hoofdstuk 1", "Hoofdstuk 2 – De haven", "Deel 4", "Hoofdstuk 5", "Nawoord"}},
		{"a language without an entry", "Svenska",
			[]string{"Kapitel 1", "Kapitel 2", "Opening Credits", "Ch 4", "Hamnen"},
			[]string{"Kapitel 1", "Kapitel 2", "Opening Credits", "Chapter 4", "Hamnen"}},
		{"another alphabet", "ru",
			[]string{"Глава 1", "Глава 2", "Гавань", "Маяк"}, []string{"Глава 1", "Глава 2", "Гавань", "Маяк"}},
		{"French stays the default", "", []string{"Ch 1", "Chapter 2", "Kapitel 3"}, []string{"Chapitre 1", "Chapitre 2", "Kapitel 3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Names(tt.in, Options{Language: tt.language, Titles: true})
			check(t, "titles", got, tt.want)
			check(t, "titles cleaned twice", Names(got, Options{Language: tt.language, Titles: true}), tt.want)
		})
	}
}

// The files say nothing but the title of the book: the names are all ours.
func TestNamesOfLastResort(t *testing.T) {
	for language, want := range map[string]string{
		"fr": "Partie 2", "en": "Part 2", "de": "Teil 2", "es": "Parte 2", "it": "Parte 2", "pt": "Parte 2",
		"nl": "Deel 2", "Klingon": "Part 2", "": "Partie 2",
	} {
		files := []string{"Blue Dune - 01.mp3", "Blue Dune - 02.mp3", "Blue Dune - 03.mp3"}
		if got := Names(files, Options{Known: "Blue Dune", Language: language}); got[1] != want {
			t.Errorf("%q: got %q, want %q", language, got[1], want)
		}
	}
}

func TestOfficialInTheLanguageOfTheBook(t *testing.T) {
	for language, want := range map[string]string{
		"fr": "Chapitre", "en": "Chapter", "de": "Kapitel", "es": "Capítulo", "it": "Capitolo", "pt": "Capítulo", "nl": "Hoofdstuk", "sv": "Chapter",
	} {
		l := languageOf(language)
		// The placeholders of any language are numbered again, in that of the book.
		current := until(3000, at(0, "Teil 1"), at(1000, "Deel 2"), at(2000, "Parte 3"))
		got, status := mergeOfficial(official(0, 0, 1000, "Chapter 1", "Chapter 2", " "), 3000, current, "", l)
		if titles := []string{want + " 1", want + " 2", want + " 3"}; !slices.Equal(titlesOf(got), titles) {
			t.Errorf("%s: got %q (%s), want %q", language, titlesOf(got), status, titles)
		}
	}
}

func TestLanguageTable(t *testing.T) {
	for code, l := range languages {
		if l.chapter == "" || l.part == "" || l.of == "" || l.divisions == "" {
			t.Errorf("%s: a word is missing", code)
		}
		for _, name := range []string{l.chapterN(7), l.partN(7)} {
			if informative(name) {
				t.Errorf("%s: %q is taken for a real title", code, name)
			}
			if got := l.tidy(name, style{}); got != name {
				t.Errorf("%s: %q becomes %q", code, name, got)
			}
		}
		if !partNumber.MatchString(l.partN(7) + " – X") {
			t.Errorf("%s: the number of %q is not read", code, l.partN(7))
		}
		if name := "(1 " + l.of + " 2)"; mark(name) != "(1/2)" {
			t.Errorf("%s: %q is not read back", code, name)
		}
		for _, word := range []string{l.chapter, l.part} {
			if !l.structural[strings.ToLower(fold(word))] {
				t.Errorf("%s: %q is not structural", code, word)
			}
		}
	}
}

func TestRunFollowsTheLanguage(t *testing.T) {
	h := newHarness(t)
	files := []string{"Blue Dune - 01.mp3", "Blue Dune - 02.mp3"}
	english := h.addBook(t, "b1", "Blue Dune", files...)
	english.Language = "English"
	unset := h.addBook(t, "b2", "Blue Dune 2", files...)
	unset.Language = ""
	h.Language = "de-DE"
	h.run(t, renaming)
	check(t, "its own language", titlesOf(english.Chapters), []string{"Part 1", "Part 2"})
	check(t, "the preferred language", titlesOf(unset.Chapters), []string{"Teil 1", "Teil 2"})
	check(t, "files", fileNames(h.files(t, "b2")), []string{"01 - Teil 1.mp3", "02 - Teil 2.mp3"})
	h.quiet(t, renaming)
}
