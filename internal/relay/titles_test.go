package relay

import (
	"slices"
	"testing"
)

func TestVariants(t *testing.T) {
	tests := []struct {
		query string
		want  []string // after the query itself
	}{
		{"Les Lanternes Jeanne Ardent", nil},
		{"Les Lanternes - Tome 01 Jeanne Ardent", []string{"Les Lanternes Jeanne Ardent"}},
		{"Les Lanternes (Tome 2) Jeanne Ardent", []string{"Les Lanternes Jeanne Ardent"}},
		{"Les Lanternes, vol 12 : La Brume", []string{"Les Lanternes La Brume"}},
		{"Les Lanternes T3 T4", []string{"Les Lanternes"}},
		{"Les Lanternes n°5 Jeanne Ardent", []string{"Les Lanternes Jeanne Ardent"}},
		{"Les Lanternes 7 Jeanne Ardent", []string{"Les Lanternes Jeanne Ardent"}},
		// Both the noise and the volume.
		{"La Brume (French Edition) - Tome 2 Jeanne Ardent", []string{"La Brume Tome 2 Jeanne Ardent", "La Brume Jeanne Ardent"}},
		{"La Brume - Prix des Lanternes 2026", []string{"La Brume"}},
		{"La Brume - une enquête de Paul Ardent", []string{"La Brume"}},
		{"La Brume des lanternes. 22 veillées pour dormir", []string{"La Brume des lanternes"}},
		{"La Brume Jeanne Ardent - traductrice", []string{"La Brume Jeanne Ardent"}},
		{"La Brume Jeanne Ardent - Éditeur, Paul", []string{"La Brume Jeanne Ardent Paul"}},
		// No-break spaces, as French titles have before a colon.
		{"La Brume\u00a0: Tome\u00a02\u202f: Le Phare", []string{"La Brume Le Phare"}},
		// The volumes of other languages.
		{"Die Laternen, Band 2 Johanna Glut", []string{"Die Laternen Johanna Glut"}},
		{"Die Laternen (Bd. 02) Johanna Glut", []string{"Die Laternen Johanna Glut"}},
		{"Die Laternen - Teil 3 : Der Nebel", []string{"Die Laternen Der Nebel"}},
		{"Die Laternen Folge 12", []string{"Die Laternen"}},
		{"Los faroles, Libro 1 Juana Brasa", []string{"Los faroles Juana Brasa"}},
		{"Los faroles - Tomo 4 Juana Brasa", []string{"Los faroles Juana Brasa"}},
		{"Le lanterne, parte 2 Gianna Brace", []string{"Le lanterne Gianna Brace"}},
		{"As lanternas, Livro 2 Joana Brasa", []string{"As lanternas Joana Brasa"}},
		{"De lantaarns - Deel 3 Johanna Gloed", []string{"De lantaarns Johanna Gloed"}},
		{"De lantaarns Boek 3 Johanna Gloed", []string{"De lantaarns Johanna Gloed"}},
		{"Das Band der Laternen Johanna Glut", nil},
		// Their noise. The author after the genre is kept.
		{"The Lanterns: A Novel Jane Ember", []string{"The Lanterns Jane Ember"}},
		{"Die Laternen: Ein Roman (Ungekürzt) Johanna Glut", []string{"Die Laternen Johanna Glut"}},
		{"Los faroles - Una novela Juana Brasa", []string{"Los faroles Juana Brasa"}},
		{"Die Laternen Johanna Glut, Paul Glut - Übersetzer", []string{"Die Laternen Johanna Glut Paul Glut"}},
		{"The Lanterns of a Novelist", nil},
		// Accented letters are letters: neither "t 14" nor "t 3" is a volume, and
		// "2ème" is not a number.
		{"Forêt 3 Jeanne Ardent", []string{"Forêt Jeanne Ardent"}},
		{"La 2ème Brume", nil},
		// Initials do not end a sentence, and one word is not a title.
		{"La Brume J.R. Ardent", nil},
		{"Brume. Une histoire", nil},
		// Years and other long numbers belong to the title.
		{"Brume 1984 Jeanne Ardent", nil},
		{"L'an '14' de la brume", nil},
		{"Les Lanternes, Vol. 12 Jeanne Ardent", []string{"Les Lanternes Jeanne Ardent"}},
		// Only the punctuation would change.
		{"La Brume - Le Phare", nil},
		// Nothing would be left to search.
		{"Tome 2", nil},
		{"22", nil},
		{"", nil},
		{"  ", nil},
	}
	for _, tt := range tests {
		if got, want := variants(tt.query), append([]string{tt.query}, tt.want...); !slices.Equal(got, want) {
			t.Errorf("variants(%q) = %q, want %q", tt.query, got, want)
		}
	}
}

func TestPacks(t *testing.T) {
	tests := []struct {
		title         string
		pack, request bool // as the title of a release, as a query
	}{
		{"Les.Lanternes.Integrale.FR.[MP3]", true, true},
		{"Les Lanternes L'INTÉGRALE", true, true},
		{"Les Lanternes (Intégrale 5 tomes)", true, true},
		{"Les Lanternes [Pack]", true, true},
		{"Les.Lanternes.Tomes.1.a.5.MP3", true, true},
		{"Les Lanternes Tomes 1 - 5", true, true},
		{"Les Lanternes tome 1 à 5", true, true},
		{"Les.Lanternes.Tome.1-5.MP3", true, true},
		{"Les.Lanternes.T01-T05", true, true},
		{"Les Lanternes T01 - T05", true, true},
		{"Les Lanternes [TO1 TO12]", true, true},
		{"Les Lanternes, les tomes perdus", false, true},
		// Shown, as the relay always did: only a dash or "à" makes a range in French.
		{"Les Lanternes Tomes 1 & 2", false, true},
		{"Les Lanternes Tome 1 et 2", false, false},
		{"The Lanterns Box Set", true, true},
		{"The.Lanterns.Books.1-3.Jane.Ember", true, true},
		{"Die Laternen Gesamtausgabe", true, true},
		{"Die.Laternen.Band.1-3", true, true},
		{"Die Laternen Bände 1 bis 3", true, true},
		{"Los faroles - Libros 1 a 3", true, true},
		{"De lantaarns 3 boeken", true, true},
		// One volume.
		{"Les.Lanternes.T01.La.Brume", false, false},
		{"Les Lanternes Tome 1/2 MP3", false, false},
		{"Les Lanternes tome 1 - 2026", false, false},
		{"Die Laternen Band 2 - 1984", false, false},
		{"The Lanterns Book 2", false, false},
		{"Los faroles, Libro 1", false, false},
		// The number after the volume is a bitrate, a duration or part of the title.
		{"Serie Tome 3 - 64kbps mp3", false, false},
		{"Serie Tome 3 - 64 kbps", false, false},
		{"Serie.Tome.3-64kbps.mp3", false, false},
		{"Serie T01-64kbps", false, false},
		{"Serie Tome 01 - 12 hommes en colere [MP3]", false, false},
		{"Serie Tome 4 - 5 jours", false, false},
		{"Serie T3 a 12 heures", false, false},
		{"Serie Tome 3 a 12 heures", false, false},
		{"Serie T02 - 01 Prologue", false, false},
		{"Serie Band 3 - 64kbps", false, false},
		{"Serie Band 1-64 kbps", false, false},
		{"Serie Book 3 - 12 rules", false, false},
		// Known limit: a title that starts like the end of a range.
		{"Serie Tome 2 au 21 rue", true, true},
		// Unabridged books. A query with the word gets packs too, to hide less.
		{"Le Titre - version intégrale - MP3", false, true},
		{"Le.Titre.Version.Integrale.MP3", false, true},
		{"Le Titre (texte intégral) MP3", false, false},
		{"Le Titre [Texte Integrale]", false, true},
		{"Lecture intégrale mp3", false, true},
		{"Le Titre lu intégralement", false, true},
		{"Il titolo - edizione integrale", false, true},
		// Inside a word.
		{"Unpacked Lanterns", false, false},
		{"Épack T1", false, false},
	}
	for _, tt := range tests {
		if got := isPack(tt.title); got != tt.pack {
			t.Errorf("isPack(%q) = %v", tt.title, got)
		}
		if got := wantsPack(tt.title); got != tt.request {
			t.Errorf("wantsPack(%q) = %v", tt.title, got)
		}
	}
}

func TestIsWholeSeries(t *testing.T) {
	tests := []struct {
		title string
		want  bool
	}{
		{"Les.Lanternes.La.Serie.Complete.FR.[M4B]", true},
		{"Les Lanternes - Série complète", true},
		{"The Lanterns: The Complete Series", true},
		{"Les Lanternes T02 La série complète", false}, // one volume of it
		{"Les Lanternes, l'histoire complète", false},
		{"Les Lanternes Intégrale", false}, // see isPack
	}
	for _, tt := range tests {
		if got := isWholeSeries(tt.title); got != tt.want {
			t.Errorf("isWholeSeries(%q) = %v", tt.title, got)
		}
		if tt.want && (isPack(tt.title) || !wantsPack(tt.title)) {
			t.Errorf("%q: isPack = %v, wantsPack = %v", tt.title, isPack(tt.title), wantsPack(tt.title))
		}
	}
}

func TestIsAudio(t *testing.T) {
	tests := []struct {
		title string
		size  float64
		want  bool
	}{
		{"La.Brume.Jeanne.Ardent.FR.[MP3.64kbps]", 3e8, true},
		{"La Brume lu par Paul Ardent", 3e8, true},
		{"La Brume Livre-Audio", minAudioBytes, true},
		{"Der Nebel Hörbuch", 3e8, true},
		{"De Mist Luisterboek", 3e8, true},
		{"La Brume [MP3]", minAudioBytes - 1, false},
		{"La.Brume.Jeanne.Ardent.FR", 3e8, false},
		{"Le Brûlé par la brume", 3e8, false},
		{"La Brume EPUB + MP3", 3e8, false},
		{"La Brume [BD] audio", 3e8, false},
		{"La Brume CBZ audio", 3e8, false},
		{"Les Écomics de la brume audio", 3e8, true},
		{"Investir dans l'immobilier [MP3 128kbps]", 3e8, true},
		{"L'automobile francaise mp3", 3e8, true},
		{"La.Republique.Des.Brumes.FR.[MP3]", 3e8, true}, // r-epub-lique
		{"The Casebook of the Mist mp3", 3e8, true},      // cas-ebook
		{"La_Brume_EPUB_MP3", 3e8, false},
		{"Isaac Ardent - La Brume", 3e8, false}, // no AAC there
		{"Isaac.Ardent.La.Brume.[AAC.64]", 3e8, true},
		{"La_Brume_AAC", 3e8, true},
		{"La Brume [EPUB3+PDF] mp3", 3e8, false},
		{"La Brume AZW3 mp3", 3e8, false},
		{"La Brume ebooks mobi mp3", 3e8, false},
	}
	for _, tt := range tests {
		if got := isAudio(tt.title, tt.size); got != tt.want {
			t.Errorf("isAudio(%q, %.0f) = %v", tt.title, tt.size, got)
		}
	}
}
