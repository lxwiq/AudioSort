package acquire

import (
	"regexp"
	"strings"

	"audiosort/internal/release"
)

// asinKey gives an ASIN the case of the catalogue: people type them in the
// library by hand.
func asinKey(asin string) string {
	return strings.ToUpper(strings.TrimSpace(asin))
}

// titleKey identifies a title whatever its case, accents and punctuation. Titles
// without any Latin letter normalize to nothing, so they are compared as they are.
func titleKey(title string) string {
	if key := release.Normalize(title); key != "" {
		return key
	}
	return strings.ToLower(strings.TrimSpace(title))
}

// sameBook reports whether a and b are one book, possibly in two editions: they
// have the same title and are not known to be two volumes of a series.
func sameBook(a, b release.Book) bool {
	if a.ASIN != "" && a.ASIN == b.ASIN {
		return true
	}
	key := titleKey(a.Title)
	return key != "" && key == titleKey(b.Title) && !differentVolumes(a, b)
}

// differentVolumes reports whether a and b have two different places in the same
// series, whatever their titles. A whole volume is not different from its parts.
// When one of the places is unknown the answer is no: missing a book costs less
// than acquiring it twice.
func differentVolumes(a, b release.Book) bool {
	if a.SeriesASIN == "" || a.SeriesASIN != b.SeriesASIN {
		return false
	}
	volumeA, partA := place(a)
	volumeB, partB := place(b)
	if volumeA == "" || volumeB == "" {
		return false
	}
	return volumeA != volumeB || partA != "" && partB != "" && partA != partB
}

var volumeAndPart = regexp.MustCompile(`^0*([0-9]+)(?:[.,]0*([0-9]*))?$`)

// place reads the number of b in its series: "9.2" is part 2 of volume 9, and
// "3.0" the whole volume 3. Both are empty for anything else, such as "1-3".
func place(b release.Book) (volume, part string) {
	found := volumeAndPart.FindStringSubmatch(strings.TrimSpace(b.SeriesPart))
	if found == nil {
		return "", ""
	}
	return found[1], found[2]
}
