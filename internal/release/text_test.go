package release

import (
	"slices"
	"testing"
)

func TestNormalize(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Le.Phare.Des.Brumes.T03.[MP3]-GRP", "le phare des brumes t03 mp3 grp"},
		{"  L'Été  du Cœur ", "l ete du coeur"},
		{"ŒUVRE et Ex Æquo", "oeuvre et ex quo"}, // "Æ" has no decomposition
		{"L’armée d’hiver", "l armee d hiver"},   // U+2019 separates
		{"Nuit—Jour–Soir‑Matin", "nuit jour soir matin"},
		{"lʼaube", "l aube"}, // U+02BC, a letter for Unicode
		{"n°5", "n 5"},
		{"Fore\u0302t", "foret"},   // accents typed as separate marks do not
		{"mi\u00adnuit", "minuit"}, // nor do invisible hyphens
		{"Bjørn", "bjrn"},
		{"", ""},
		{"…", ""},
	}
	for _, tt := range tests {
		if got := Normalize(tt.in); got != tt.want {
			t.Errorf("Normalize(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestWords(t *testing.T) {
	tests := []struct {
		name, in string
		exclude  []string
		want     []string
	}{
		{"no article, volume or number", "Le Phare des brumes - Tome 3", nil, []string{"phare", "brumes"}},
		{"brackets", "Le Phare (Édition 2020) [Livre audio]", nil, []string{"phare"}},
		{"duplicates keep the first position", "Brume, phare et brume", nil, []string{"brume", "phare"}},
		{"exclude", "Le Phare des brumes", []string{"brumes"}, []string{"phare"}},
		{"accented letter before a volume marker", "Forêt 12", nil, []string{"foret"}},
		{"same with a part marker", "Départ 2", nil, []string{"depart"}},
		{"typographic apostrophe", "L’armée d’hiver", nil, []string{"armee", "hiver"}},
		{"adjacent markers", "Phare T1 T2", nil, []string{"phare"}},
		{"numbers written as words stay", "Trois nuits, 12 jours", nil, []string{"trois", "nuits", "jours"}},
		{"nothing left", "Tome 4", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Words(tt.in, tt.exclude...); !slices.Equal(got, tt.want) {
				t.Errorf("Words(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSeriesName(t *testing.T) {
	tests := []struct{ in, want string }{
		{"The Lantern Keepers [French Edition]", "The Lantern Keepers"},
		{"Les Gardiens (Édition française)", "Les Gardiens"},
		{"les gardiens – ", "Les gardiens"},
		{"étoiles", "Étoiles"},
		{"Les Gardiens (Poche)", "Les Gardiens (Poche)"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := SeriesName(tt.in); got != tt.want {
			t.Errorf("SeriesName(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestCleanTitle(t *testing.T) {
	tests := []struct{ in, withVolume, withoutVolume string }{
		{
			"Les.Gardiens.T02.Le.Phare.Des.Brumes.Ana.Morel.2024.FR.[Mp3.128.kbps]-GRP",
			"Les Gardiens T02 Le Phare Des Brumes Ana Morel",
			"Les Gardiens Le Phare Des Brumes Ana Morel",
		},
		{"Ana Morel - Le Phare (2024) 128 kbps", "Ana Morel - Le Phare", "Ana Morel - Le Phare"},
		{"Ana Morel - Mi-Nuit", "Ana Morel - Mi-Nuit", "Ana Morel - Mi-Nuit"}, // not a release group
		{"Après les étés, Livre 2", "Après les étés, Livre 2", "Après les étés,"},
		{"Forêt 2 Ana Morel", "Forêt 2 Ana Morel", "Forêt 2 Ana Morel"},
	}
	for _, tt := range tests {
		withVolume, withoutVolume := CleanTitle(tt.in)
		if withVolume != tt.withVolume || withoutVolume != tt.withoutVolume {
			t.Errorf("CleanTitle(%q) = %q, %q, want %q, %q", tt.in, withVolume, withoutVolume, tt.withVolume, tt.withoutVolume)
		}
	}
}

func TestSearchTerms(t *testing.T) {
	tests := []struct {
		book          Book
		title, author string
	}{
		{Book{Title: "Le Phare (version intégrale)", Author: "Ana Morel, Tom Roy - traducteur"}, "Le Phare", "Ana Morel"},
		{Book{Title: "Le Phare [Poche] des brumes", Author: "Ana Morel – Translator"}, "Le Phare des brumes", "Ana Morel"},
		{Book{Title: "Le Phare", Author: "Jean-Marc Roy"}, "Le Phare", "Jean-Marc Roy"},
		{Book{}, "", ""},
	}
	for _, tt := range tests {
		if got := SearchTitle(tt.book); got != tt.title {
			t.Errorf("SearchTitle(%q) = %q, want %q", tt.book.Title, got, tt.title)
		}
		if got := SearchAuthor(tt.book); got != tt.author {
			t.Errorf("SearchAuthor(%q) = %q, want %q", tt.book.Author, got, tt.author)
		}
	}
}
