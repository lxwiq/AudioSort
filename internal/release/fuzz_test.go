package release

import (
	"strings"
	"testing"
)

// FuzzFits checks that no release title makes the rules crash, and that a release
// is still accepted when Best is asked again with the matcher Identify returned.
func FuzzFits(f *testing.F) {
	f.Add("Le Phare des brumes 2", "9.2", "Ana.Morel.T9.2.Le.Phare.Des.Brumes.2.2024.FR.[MP3.128.kbps]-GRP")
	f.Add("Le Dôme - Tome 2", "", "Ana Morel - Le Dome T1-3 [EN/FR]")
	f.Add("Inferno", "1-2", "Morel - Inferno (2 sur 3) en français, 1re partie")
	f.Fuzz(func(t *testing.T, title, part, release string) {
		b := Book{ASIN: "B1", Title: title, Author: "Ana Morel", SeriesPart: part, Language: "fr"}
		r := Release{Title: release, Seeders: 9}
		m, ok := Identify(r, b, nil)
		if !ok {
			return
		}
		if _, again := Best([]Release{r}, m, b, 1, nil); !again {
			t.Errorf("Identify accepts %q for %q, Best refuses it", release, title)
		}
		normalized := " " + Normalize(release) + " "
		for _, w := range m.Required {
			if !strings.Contains(normalized, " "+w+" ") {
				t.Errorf("%q is accepted for %q without %q", release, title, w)
			}
		}
	})
}
