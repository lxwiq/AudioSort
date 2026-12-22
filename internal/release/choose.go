package release

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Plausible size of a minute of audio, in MiB. Outside of it the release is an
// extract, or a collection of several books.
const (
	minMiBPerMinute = 0.15
	maxMiBPerMinute = 3.0
	mib             = 1 << 20
)

const formatM4B = "M4B"

var (
	// Applied to normalized text.
	pack = regexp.MustCompile(`\bintegrale?s?\b|\bpack\b|\btomes? \d+ (a|au) \d+\b|\bt\d+ (a |au )?t\d+\b|` +
		`\b\d+ tomes\b|\b\d+ volumes\b|\blunii\b|\bconteuse\b|` +
		// The same in the other languages: "Box Set", "Books 1-5", "Band 1 bis 3"...
		`\bbox ?set\b|\bomnibus\b|\bcomplete (series|saga|collection|works|trilogy)\b|\bcollected works\b|` +
		`\b(saga|collection|cycle|trilogie) complete\b|` +
		`\bgesamtausgabe\b|\bsammelband\b|\bobras? completas?\b|\bopere complete\b|\bverzameld werk\b|` +
		`\b\d+ (books|bande|baende|libros|libri|livros|boeken)\b`)

	// "Texte intégral" is an unabridged book, not a complete series.
	fullText = regexp.MustCompile(`\b(?:texte|lecture) integrale?\b`)

	// These also stand in the name of a series ("Trilogie des Gardiens, Tome 1") or
	// of a single book ("Coffret", "La série complète" of an audio drama).
	collection = regexp.MustCompile(`\b(?:coffret|serie complete|trilogie|trilogy|trilogia|tetralogie|tetralogy|quadrilogie|pentalogie|duologie|duology|dilogie)\b`)

	notAbridged = regexp.MustCompile(`\b(?:non|not|nicht|no|niet) \w+`)
	abridged    = regexp.MustCompile(`\b(?:abridged|abregee?|gek(?:u|ue)rzte?[mnrs]?|abreviad[oa]|resumid[oa]|ridott[oa]|ingekort|verkorte?)\b`)

	// Bitrate in a raw title: "[MP3.128.kbps]" or "64Kb/s", else "M4B-96".
	bitrateWithUnit = regexp.MustCompile(`(?i)([0-9]{2,3})` + nonWord + `?k(?:bps|b(?:` + nonWord + `|$)|b/s|bits?)`)
	bitrateOfFormat = regexp.MustCompile(`(?i)(?:^|` + nonWord + `)(?:mp3|m4b|aac)` + nonWord + `{0,2}([0-9]{2,3})(?:` + nonWord + `|$)`)

	// Ratios between the real and the advertised bitrate that only mean a
	// mislabelled file.
	usualBitrateRatios = []float64{0.5, 0.75, 1, 4.0 / 3, 1.5, 2}
)

// IsPack reports whether a release holds several books, or is meant for a
// children's story box.
func IsPack(title string) bool {
	return pack.MatchString(fullText.ReplaceAllString(Normalize(title), " ")) || namesSeveralVolumes(title)
}

// isCollectionFor reports whether r is a whole trilogy, or the like, instead of
// b: nothing says which volume it is, and b is not called that itself.
func isCollectionFor(r Release, b Book) bool {
	normalized := Normalize(r.Title)
	word := collection.FindString(normalized)
	if word == "" || strings.Contains(Normalize(b.Title+" "+b.Series), word) {
		return false
	}
	_, numbered := releaseVolume(normalized)
	return !numbered
}

// isAbridgedFor reports whether r is marked as shortened while b is not.
func isAbridgedFor(r Release, b Book) bool {
	word := abridged.FindString(notAbridged.ReplaceAllString(Normalize(r.Title), " "))
	return word != "" && b.FormatType != "abridged" && !slices.Contains(ownWords(b), word)
}

// ownWords are the words that a release of b holds because of b itself.
func ownWords(b Book) []string {
	return strings.Fields(Normalize(b.Title + " " + b.Author + " " + b.Series))
}

// DurationOK reports whether the size of r is plausible for a book of that many
// minutes. When the title gives a bitrate the check is finer: the bitrate implied
// by the size must be the advertised one or a usual mislabelling of it. Any other
// ratio means other content, typically an abridged version.
func DurationOK(r Release, minutes int) bool {
	if minutes <= 0 {
		return true
	}
	size := float64(r.Size) / mib
	if perMinute := size / float64(minutes); perMinute < minMiBPerMinute || perMinute > maxMiBPerMinute {
		return false
	}
	advertised := advertisedBitrate(r.Title)
	if advertised < 24 || advertised > 320 {
		return true
	}
	ratio := size * 8 * 1024 / float64(minutes*60) / float64(advertised)
	return slices.ContainsFunc(usualBitrateRatios, func(usual float64) bool {
		return math.Abs(ratio-usual)/usual < 0.15
	})
}

// advertisedBitrate returns the kbit/s written in a raw release title, or 0.
func advertisedBitrate(title string) int {
	found := bitrateWithUnit.FindStringSubmatch(title)
	if found == nil {
		found = bitrateOfFormat.FindStringSubmatch(title)
	}
	if found == nil {
		return 0
	}
	n, _ := strconv.Atoi(found[1]) // two or three digits
	return n
}

// VolumeOK reports whether the volume number written in the release, if any, is
// that of the book. Uploaders and the catalogue often number the same series
// differently, so it is only checked when the title is not enough to recognise
// the book (see CheckVolume).
//
// The number that the title of the book holds comes first, and has to be there:
// "Title" alone may be another volume, or all of them. Without it the number is
// that of the catalogue, or 1 for a book that has none.
func (m Matcher) VolumeOK(r Release, b Book) bool {
	if !m.CheckVolume {
		return true
	}
	want := m.Number
	if want == 0 && b.SeriesPart == "" {
		want = 1
	} else if want == 0 {
		volume, ok := bookVolume(b)
		if !ok {
			return true // free text such as "II": nothing to compare
		}
		want = volume
	}

	normalized := Normalize(r.Title)
	if m.Part == 0 { // else the number after the title is that of the part
		if n, ok := m.numberAfterTitle(strings.Fields(normalized)); ok {
			return n == want
		}
	}
	if n, ok := releaseVolume(normalized); ok {
		return n == want
	}
	return m.Number == 0 || len(partsNamed(normalized)) > 0 // Match has checked the part
}

// bookVolume reads the volume number of b: 3 for "3", 9 for "9.1" (volume 9,
// part 1), 1 for "1-2" (starts at volume 1).
func bookVolume(b Book) (int, bool) {
	first, _, _ := strings.Cut(strings.ReplaceAll(b.SeriesPart, ",", "."), "-")
	volume, err := strconv.ParseFloat(strings.TrimSpace(first), 64)
	return int(volume), err == nil
}

// fits reports whether r is a safe choice for b.
func (m Matcher) fits(r Release, b Book) bool {
	return m.Match(r.Title) && !IsPack(r.Title) && !isCollectionFor(r, b) && !isAbridgedFor(r, b) &&
		(isPartOfTotal(Normalize(b.Title)) || !isPartOfTotal(Normalize(r.Title))) &&
		LanguageOK(r, b) && DurationOK(r, b.DurationMinutes) && m.VolumeOK(r, b)
}

// Best picks the release to download among search results: those of the right
// book, alive, single and of a plausible size, preferring M4B (a single file with
// chapters, nothing to merge) and then the most seeders. taken holds the titles
// already chosen for other books.
func Best(rs []Release, m Matcher, b Book, minSeeders int, taken map[string]bool) (Release, bool) {
	var best Release
	found := false
	for _, r := range rs {
		if taken[r.Title] || r.Seeders < minSeeders || !m.fits(r, b) {
			continue
		}
		if !found || better(r, best) {
			best, found = r, true
		}
	}
	return best, found
}

func better(a, b Release) bool {
	if (a.Format == formatM4B) != (b.Format == formatM4B) {
		return a.Format == formatM4B
	}
	return a.Seeders > b.Seeders
}

// Identify reports whether r is a release of b, and returns the matcher that
// proves it. Unlike Best it starts from a release and guesses the book.
//
// s is the series of b, nil for a standalone book. When b belongs to a series, a
// nil s is never a match, because its other volumes must be known. When the
// catalogue lists no volume at all, the volume number is checked instead.
func Identify(r Release, b Book, s *Series) (Matcher, bool) {
	var name string
	var siblings []string
	if b.SeriesASIN != "" {
		if s == nil {
			return Matcher{}, false
		}
		name = s.Title
		for _, other := range s.Books {
			if other.ASIN != b.ASIN {
				siblings = append(siblings, other.Title)
			}
		}
	}
	m, ok := NewMatcher(b, name, siblings)
	if s != nil && len(s.Books) == 0 {
		m.CheckVolume = true
	}
	if !ok || !m.fits(r, b) {
		return Matcher{}, false
	}
	return m, true
}
