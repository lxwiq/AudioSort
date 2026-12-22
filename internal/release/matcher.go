package release

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	maxRequired     = 6 // long titles are often shortened by uploaders
	maxAnchorWords  = 3 // taken from the authors, and as many from the series
	minForbiddenLen = 4 // shorter words are too common to identify a volume
	maxOtherPart    = 4 // books are rarely split into more parts than this
	longTitle       = 4 // words, from which a title is unlikely to be used twice
)

var (
	// "9.2" is part 2 of volume 9, but "2.5" is a story between two volumes.
	partInVolume = regexp.MustCompile(`^\s*[0-9]+[.,]([1-4])\s*$`)

	// alwaysForbidden marks files made for children's story boxes: they hold
	// extracts or retold versions, never the audiobook.
	alwaysForbidden = []string{"lunii", "conteuse"}
)

// Matcher recognises the releases of one book by their title. It holds plain
// data, so that a queued book can be checked again later without its series.
type Matcher struct {
	Required  []string `json:"required"`            // title words, all needed
	Anchors   []string `json:"anchors,omitempty"`   // author and series words, one needed
	Forbidden []string `json:"forbidden,omitempty"` // words of the other volumes
	Part      int      `json:"part,omitempty"`      // part number of a split book, 0 if whole
	LastWord  string   `json:"lastWord,omitempty"`  // of the title, uploaders put a number after it
	Volume    int      `json:"volume,omitempty"`    // number in the series, 0 if unknown
	Number    int      `json:"number,omitempty"`    // number written in the title itself, 0 if none
	// CheckVolume is set when the title is not enough to recognise the book, for
	// example because another volume has the same: the number written in the
	// release then has to be the right one.
	CheckVolume bool `json:"checkVolume,omitempty"`
}

// NewMatcher builds the matcher of b. siblingTitles are the titles of the other
// volumes of its series, without b itself.
//
// It returns false when the title says nothing more than the series name: only a
// volume number could tell such a book from its siblings, and uploaders do not
// number volumes the way the catalogue does. It also returns false when neither
// an author nor a series is there to confirm a short title.
func NewMatcher(b Book, seriesName string, siblingTitles []string) (Matcher, bool) {
	title, series := Words(b.Title), Words(SeriesName(seriesName))
	articles := foreignArticles[LanguageCode(b.Language)]
	if !slices.ContainsFunc(title, func(w string) bool { return !slices.Contains(series, w) && !articles[w] }) {
		return Matcher{}, false
	}

	m := Matcher{Required: firstN(title, maxRequired), LastWord: title[len(title)-1], Part: partNumber(b)}
	// Two authors may share a short title and a first name, and a word of the title
	// confirms nothing. A long title is another matter.
	short := len(title) < longTitle
	for _, w := range slices.Concat(firstN(nameWords(b, short), maxAnchorWords), firstN(series, maxAnchorWords)) {
		if !slices.Contains(m.Anchors, w) && (!short || !slices.Contains(title, w)) {
			m.Anchors = append(m.Anchors, w)
		}
	}
	if len(m.Anchors) == 0 {
		return Matcher{}, false
	}

	m.Volume, _ = bookVolume(b)
	number, labelled := titleNumber(b.Title)
	if m.Part == 0 || labelled { // else it is the part: "Title 2" is volume 9.2
		m.Number = number
	}
	m.CheckVolume = b.SeriesASIN == "" || m.Number != 0 && !labelled
	for _, sibling := range siblingTitles {
		words := Words(sibling)
		if slices.Equal(words, title) { // "Title" and "Title, Tome 2"
			m.CheckVolume = true
		}
		m.Forbidden = append(m.Forbidden, wordsOfSibling(words, title, series)...)
	}
	slices.Sort(m.Forbidden)
	m.Forbidden = slices.Compact(m.Forbidden)
	return m, true
}

// wordsOfSibling returns the words that tell another volume from the book. Short
// ones are too common to count, unless there is nothing else: "Le Prince" and
// "Le Prince fou".
func wordsOfSibling(sibling, title, series []string) []string {
	var long, short []string
	for _, w := range sibling {
		switch {
		case slices.Contains(title, w) || slices.Contains(series, w):
		case len(w) >= minForbiddenLen:
			long = append(long, w)
		case !isForeignArticle(w):
			short = append(short, w)
		}
	}
	missing := slices.ContainsFunc(title, func(w string) bool { return !slices.Contains(sibling, w) })
	if len(long) > 0 || missing {
		return long
	}
	return short
}

func firstN(words []string, n int) []string {
	return slices.Clone(words[:min(n, len(words))])
}

// partNumber is the part of a book published in several ("Part 2" in the title,
// or volume "9.2"), 0 for a whole book.
func partNumber(b Book) int {
	if parts := partsNamed(Normalize(b.Title)); len(parts) > 0 {
		return parts[0]
	}
	found := partInVolume.FindStringSubmatch(b.SeriesPart)
	if found == nil {
		return 0
	}
	n, _ := strconv.Atoi(found[1]) // a single digit
	return n
}

// Match reports whether releaseTitle names this book: every required word, an
// author or series word, the right part number, and no word belonging to another
// volume. A matcher without required words, such as the zero value, matches
// nothing.
//
// Words of another volume are tolerated in front of the title when the release
// has the volume number of the book: "Saga.T2.Title" often starts with a series
// name that is also the title of volume 1.
func (m Matcher) Match(releaseTitle string) bool {
	return m.matchWords(strings.Fields(Normalize(releaseTitle)))
}

func (m Matcher) matchWords(words []string) bool {
	has := func(w string) bool { return slices.Contains(words, w) }
	if len(m.Required) == 0 {
		return false
	}
	for _, w := range m.Required {
		if !has(w) {
			return false
		}
	}
	if len(m.Anchors) > 0 && !slices.ContainsFunc(m.Anchors, has) || slices.ContainsFunc(alwaysForbidden, has) {
		return false
	}
	if !slices.ContainsFunc(m.Forbidden, has) {
		return m.matchPart(words)
	}
	if volume, ok := releaseVolume(strings.Join(words, " ")); !ok || m.Volume == 0 || volume != m.Volume {
		return false
	}
	for slices.ContainsFunc(m.Forbidden, has) {
		words = words[1:] // has looks at what is left
	}
	m.Forbidden = nil
	return m.matchWords(words)
}

// matchPart wants the part number of a split book, and no other one. A whole book
// is not one of its parts, unless "part" stands for the number of its title.
func (m Matcher) matchPart(words []string) bool {
	named := partsNamed(strings.Join(words, " "))
	want := cmp.Or(m.Part, m.Number)
	if slices.ContainsFunc(named, func(n int) bool { return n != want }) {
		return false
	}
	if m.Part == 0 {
		return true
	}
	for n := 1; n <= maxOtherPart; n++ {
		if n != m.Part && namesPart(words, n, m.LastWord) {
			return false
		}
	}
	return len(named) > 0 || namesPart(words, m.Part, m.LastWord)
}

// namesPart looks for part n in its usual spellings: "part 2", "partie02",
// "p2", "t9 2" or "9 2" (volume then part), and the number after the last title
// word, glued to it or not.
func namesPart(words []string, n int, lastWord string) bool {
	number := strconv.Itoa(n)
	isPart := func(s string) bool { return s == number || s == "0"+number }
	for i, w := range words {
		next := ""
		if i+1 < len(words) {
			next = words[i+1]
		}
		if volume := strings.TrimPrefix(w, "t"); next == number && len(volume) <= 2 && isNumber(volume) {
			return true
		}
		for _, label := range []string{"partie", "part", "p", "teil", "parte", lastWord} {
			rest, ok := strings.CutPrefix(w, label)
			if ok && label != "" && (isPart(rest) || rest == "" && isPart(next)) {
				return true
			}
		}
	}
	return false
}
