package acquire

import (
	"testing"

	"audiosort/internal/release"
)

func TestSameBook(t *testing.T) {
	numbered := func(asin, title, part string) release.Book {
		return volume(asin, title, part)
	}
	elsewhere := volume("B0B", "Le Grand Hiver", "4")
	elsewhere.SeriesASIN = "S0OTHER"
	for _, tt := range []struct {
		name string
		a, b release.Book
		want bool
	}{
		{"same ASIN", single("B0A", "Le Grand Hiver"), single("B0A", "Renamed"), true},
		{"other edition", single("B0A", "Le Grand Hiver"), single("B0B", "Le grand hiver !"), true},
		{"other title", single("B0A", "Le Grand Hiver"), single("B0B", "Le Petit Hiver"), false},
		{"no title", single("", ""), single("B0B", ""), false},
		{"two parts", numbered("B0A", "Le Grand Hiver", "9.1"), numbered("B0B", "Le Grand Hiver", "9.2"), false},
		{"two spellings of a part", numbered("B0A", "Le Grand Hiver", "9.1"), numbered("B0B", "Le Grand Hiver", "09,1"), true},
		{"two volumes", numbered("B0A", "Le Grand Hiver", "3"), numbered("B0B", "Le Grand Hiver", "4"), false},
		{"two editions of a volume", numbered("B0A", "Le Grand Hiver", "3"), numbered("B0B", "Le Grand Hiver", "3.0"), true},
		{"a volume and its first part", numbered("B0A", "Le Grand Hiver", "9"), numbered("B0B", "Le Grand Hiver", "9.1"), true},
		{"a place unknown", numbered("B0A", "Le Grand Hiver", ""), numbered("B0B", "Le Grand Hiver", "9.2"), true},
		{"a range", numbered("B0A", "Le Grand Hiver", "1-3"), numbered("B0B", "Le Grand Hiver", "2"), true},
		{"numbers of two series", numbered("B0A", "Le Grand Hiver", "3"), elsewhere, true},
	} {
		check(t, tt.name, sameBook(tt.a, tt.b), tt.want)
		check(t, tt.name+", reversed", sameBook(tt.b, tt.a), tt.want)
	}
}

// Two parts of a volume often have the same title in the catalogue.
func TestPartsWithTheSameTitle(t *testing.T) {
	one := volume("B0PARTIE01", "Le Grand Hiver", "9.1")
	two := volume("B0PARTIE02", "Le Grand Hiver", "9.2")
	reissue := volume("B0PARTIE11", "Le Grand Hiver", "9.1")
	for _, tt := range []struct {
		name  string
		setup func(*world)
		want  []string
	}{
		{"none owned", func(*world) {}, asins(one, two)},
		{"first owned", func(w *world) { w.owned = append(w.owned, owns(one)...) }, asins(two)},
		{"another edition of the first owned", func(w *world) { w.owned = append(w.owned, owns(reissue)...) }, asins(two)},
		{"both owned", func(w *world) { w.owned = append(w.owned, owns(one, two)...) }, nil},
		{"only the title known", func(w *world) { w.owned = append(w.owned, OwnedBook{Title: one.Title}) }, nil},
		{"owned, not in the catalogue", func(w *world) {
			w.owned = append(w.owned, OwnedBook{ASIN: "B0INCONNU1", Title: one.Title})
		}, nil},
		{"first requested", func(w *world) {
			w.requests = []Request{{ID: "r1", ASIN: one.ASIN, Title: one.Title, Status: StatusDownloading}}
		}, asins(two)},
		{"first queued", func(w *world) {
			w.State.put(Pending{Book: one, Release: m4b(one, "AAA")})
		}, asins(two)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.addBooks(one, two, reissue)
			// The listing of a series does not always give the places.
			bare := func(b release.Book) release.Book { b.SeriesASIN, b.SeriesPart = "", ""; return b }
			w.seriesByID["S0BRUME"] = release.Series{ASIN: "S0BRUME", Title: saga, Books: []release.Book{phare, bare(one), bare(two)}}
			w.owned = owns(phare)
			tt.setup(w)
			plan, err := w.Missing(t.Context(), MissingOptions{Sources: []string{SourceLibrary}})
			noError(t, err)
			equal(t, "missing", missingASINs(plan), tt.want)
		})
	}

	t.Run("sending the second", func(t *testing.T) {
		w := newWorld(t)
		w.addBooks(one, two)
		w.owned = owns(one)
		w.State.put(Pending{Book: two, Release: m4b(two, "P2"), FoundAt: w.at})
		w.fail = failOn("book " + one.ASIN)
		report := w.send()
		equal(t, "nobody knows whether it is there", outcomes(report.Lines), []Outcome{OutcomeError})
		check(t, "waiting", report.Waiting, 1)

		w.fail = func(string) error { return nil }
		report = w.send()
		equal(t, "it is not", outcomes(report.Lines), []Outcome{OutcomeSent})
	})
}

func TestASINsAreComparedInAnyCase(t *testing.T) {
	w := newWorld(t)
	w.owned = []OwnedBook{{ASIN: " b0jardin01", Title: "Renamed"}}
	w.shelves["popular"] = [][]release.Book{{jardin}}
	plan, err := w.Missing(t.Context(), MissingOptions{Sources: []string{SourcePopular}})
	noError(t, err)
	equal(t, "missing", missingASINs(plan), nil)
}
