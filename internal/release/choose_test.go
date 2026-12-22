package release

import "testing"

func TestIsPack(t *testing.T) {
	tests := map[string]bool{
		"Les Gardiens - L'Intégrale":            true,
		"Les.Gardiens.Tomes.1.a.5":              true,
		"Les Gardiens T01-T05":                  true,
		"Les Gardiens T01 à T05":                true,
		"Les Gardiens (12 tomes)":               true,
		"Pack Ana Morel":                        true,
		"[Lunii] Le Phare des Brumes":           true,
		"Le Phare des Brumes Tomes 1-3 FR":      true,
		"Le.Phare.Des.Brumes.T1-3.FR.MP3":       true,
		"Le Phare des Brumes T1 à 3":            true,
		"Le Phare des Brumes Tomes 1 et 2":      true,
		"Le Phare des Brumes, tome 1 & 2":       true,
		"Le Phare des Brumes Partie 1-3":        true,
		"Trilogie complète des Gardiens":        true,
		"Les Gardiens Tome 1/2":                 false, // the first of two
		"Les Gardiens - Saga complète":          true,
		"Les.Gardiens.T01.Le.Phare.Ana.Morel":   false,
		"Les Gardiens Tome 1":                   false,
		"Les.Gardiens.T01-64.kbps":              false,
		"Les Gardiens T1 64 kbps":               false,
		"Les Gardiens T1 - 13 heures":           false,
		"Les.Gardiens.T9.1.Le.Phare":            false,
		"Les Gardiens T1 - 12 Corbeaux":         false,
		"Le Phare des Brumes (texte intégral)":  false,
		"Le Phare des Brumes, version complète": false,
	}
	for title, want := range tests {
		if got := IsPack(title); got != want {
			t.Errorf("IsPack(%q) = %v, want %v", title, got, want)
		}
	}
}

func TestDurationOK(t *testing.T) {
	const minutes = 600
	// At 128 kbit/s, 10 hours weigh 562.5 MiB.
	tests := []struct {
		name  string
		title string
		mib   float64
		want  bool
	}{
		{"plausible", "Le Phare", 300, true},
		{"extract", "Le Phare", 80, false},
		{"collection", "Le Phare", 1900, false},
		{"advertised bitrate", "Le Phare [MP3.128.kbps]", 562.5, true},
		{"abridged", "Le Phare [MP3.128.kbps]", 200, false},
		{"mislabelled, really twice that", "Le Phare 64Kb/s", 562.5, true},
		{"bitrate without unit", "Le Phare [M4B-128]", 200, false},
		{"unit after an accented letter", "Le Phareé128kbps", 200, false},
		{"format inside a word is no bitrate", "Le Phare émp3 128", 200, true},
		{"unlikely bitrate ignored", "Le Phare 999 kbps", 200, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Release{Title: tt.title, Size: int64(tt.mib * mib)}
			if got := DurationOK(r, minutes); got != tt.want {
				t.Errorf("DurationOK(%q, %v MiB) = %v, want %v", tt.title, tt.mib, got, tt.want)
			}
		})
	}
	if !DurationOK(Release{Title: "Le Phare"}, 0) {
		t.Error("a book of unknown duration must accept any size")
	}
}

func TestVolumeOK(t *testing.T) {
	tests := []struct {
		release, volume string
		want            bool
	}{
		{"Les Gardiens T03", "3", true},
		{"Les Gardiens Tome 3", "4", false},
		{"Les Gardiens Vol3", "3.5", true},
		{"Les Gardiens T01", "1-2", true},
		{"Les Gardiens T04", "1-2", false},
		{"Les Gardiens T01", "1 - 4", true},
		{"Les Gardiens T03", "II", true}, // not comparable
		{"Les Gardiens", "3", true},
		{"Les Gardiens T01", "", true},
		{"Les Gardiens T03", "", false},
	}
	for _, tt := range tests {
		r, b := Release{Title: tt.release}, Book{SeriesPart: tt.volume}
		if got := (Matcher{CheckVolume: true}).VolumeOK(r, b); got != tt.want {
			t.Errorf("VolumeOK(%q, volume %q) = %v, want %v", tt.release, tt.volume, got, tt.want)
		}
		if !(Matcher{}).VolumeOK(r, b) {
			t.Errorf("VolumeOK(%q, volume %q) must ignore the number of a distinctive title", tt.release, tt.volume)
		}
	}
}

func TestBest(t *testing.T) {
	b := Book{Title: "Le Phare des brumes", Author: "Ana Morel", DurationMinutes: 600}
	m, _ := NewMatcher(b, "", nil)
	rel := func(title, format string, seeders int, mebibytes int64) Release {
		return Release{Title: "Ana Morel - Le Phare des Brumes " + title, Format: format, Seeders: seeders, Size: mebibytes * mib}
	}
	tests := []struct {
		name string
		rs   []Release
		want string // suffix of the title, empty for none
	}{
		{"most seeders", []Release{rel("a", "MP3", 5, 300), rel("b", "MP3", 9, 300)}, "b"},
		{"M4B first", []Release{rel("a", "MP3", 50, 300), rel("b", "M4B", 3, 300)}, "b"},
		{"first of equals", []Release{rel("a", "MP3", 5, 300), rel("b", "", 5, 300)}, "a"},
		{"too few seeders", []Release{rel("a", "M4B", 2, 300)}, ""},
		{"already taken", []Release{rel("taken", "M4B", 9, 300), rel("b", "MP3", 4, 300)}, "b"},
		{"wrong size", []Release{rel("a", "M4B", 9, 20)}, ""},
		{"pack", []Release{rel("Pack", "M4B", 9, 300)}, ""},
		{"volume of a standalone book", []Release{rel("Tome 4", "M4B", 9, 300)}, ""},
		{"other book", []Release{{Title: "Ana Morel - Autre chose", Format: "M4B", Seeders: 9, Size: 300 * mib}}, ""},
		{"no result", nil, ""},
	}
	taken := map[string]bool{rel("taken", "", 0, 0).Title: true}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Best(tt.rs, m, b, 3, taken)
			want := ""
			if tt.want != "" {
				want = rel(tt.want, "", 0, 0).Title
			}
			if ok != (tt.want != "") || got.Title != want {
				t.Errorf("Best() = %q, %v, want %q", got.Title, ok, want)
			}
		})
	}
}

func TestBestOfASharedTitle(t *testing.T) {
	b := Book{Title: "Le Dialogue", Author: "Ana Morel", SeriesASIN: "S1", SeriesPart: "4"}
	other := Release{Title: "Ana Morel - Le Dialogue - Tome 3", Seeders: 50}
	right := Release{Title: "Ana Morel - Le Dialogue - Tome 4", Seeders: 5}

	m, _ := NewMatcher(b, "Les Gardiens", []string{"Le dialogue", "Le Verger"})
	if got, ok := Best([]Release{other, right}, m, b, 3, nil); !ok || got.Title != right.Title {
		t.Errorf("shared title: Best() = %q, %v, want %q", got.Title, ok, right.Title)
	}
	m, _ = NewMatcher(b, "Les Gardiens", []string{"Le Dialogue, tome 3", "Le Verger"})
	if got, ok := Best([]Release{other, right}, m, b, 3, nil); !ok || got.Title != right.Title {
		t.Errorf("shared title with a number: Best() = %q, %v, want %q", got.Title, ok, right.Title)
	}
	m, _ = NewMatcher(b, "Les Gardiens", []string{"Le Verger"}) // numbered differently by uploaders
	if got, ok := Best([]Release{other, right}, m, b, 3, nil); !ok || got.Title != other.Title {
		t.Errorf("distinctive title: Best() = %q, %v, want %q", got.Title, ok, other.Title)
	}
}

func TestIdentify(t *testing.T) {
	series := &Series{ASIN: "S1", Title: "Les Gardiens", Books: []Book{
		{ASIN: "B1", Title: "Le Phare des brumes"},
		{ASIN: "B2", Title: "La Nuit des corbeaux"},
		{ASIN: "B3", Title: "Le Dialogue"},
		{ASIN: "B4", Title: "Le Dialogue"},
	}}
	phare := Book{ASIN: "B1", Title: "Le Phare des brumes", Author: "Ana Morel", SeriesASIN: "S1", SeriesPart: "1"}
	dialogue := Book{ASIN: "B3", Title: "Le Dialogue", Author: "Ana Morel", SeriesASIN: "S1", SeriesPart: "3"}
	alone := Book{ASIN: "B9", Title: "Le Verger", Author: "Ana Morel"}
	tests := []struct {
		name   string
		title  string
		book   Book
		series *Series
		want   bool
	}{
		{"distinctive title, numbered differently", "Les Gardiens T02 - Le Phare des Brumes", phare, series, true},
		{"other volume", "Les Gardiens T02 - La Nuit des Corbeaux", phare, series, false},
		{"shared title, right volume", "Ana Morel - Les Gardiens T03 - Le Dialogue", dialogue, series, true},
		{"shared title, wrong volume", "Ana Morel - Les Gardiens T04 - Le Dialogue", dialogue, series, false},
		{"pack", "Les Gardiens - Le Phare des Brumes - Intégrale", phare, series, false},
		{"unknown series", "Les Gardiens T01 - Le Phare des Brumes - Ana Morel", phare, nil, false},
		{"empty series, right volume", "Les Gardiens T01 - Le Phare des Brumes - Ana Morel", phare, &Series{ASIN: "S1"}, true},
		{"empty series, wrong volume", "Les Gardiens T02 - Le Phare des Brumes - Ana Morel", phare, &Series{ASIN: "S1"}, false},
		{"standalone", "Ana Morel - Le Verger", alone, nil, true},
		{"standalone, numbered release", "Ana Morel - Le Verger T05", alone, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, got := Identify(Release{Title: tt.title}, tt.book, tt.series)
			if got != tt.want {
				t.Fatalf("Identify(%q) = %v, want %v", tt.title, got, tt.want)
			}
			if got && !m.Match(tt.title) {
				t.Error("the returned matcher does not match the release")
			}
		})
	}
}
