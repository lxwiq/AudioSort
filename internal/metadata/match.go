package metadata

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"audiosort/pkg/models"
)

// candidate is one book returned by one source, with its ranking inputs.
type candidate struct {
	book    models.BookMetadata
	matched int // number of distinct query words found in the book
	source  int // index of the source in the fetcher's preference order
	rank    int // position in the source's own result list
}

// betterThan reports whether c should be preferred over o: more query words
// matched first, then the earlier (preferred) source, then the source's own
// ranking.
func (c candidate) betterThan(o candidate) bool {
	if c.matched != o.matched {
		return c.matched > o.matched
	}
	if c.source != o.source {
		return c.source < o.source
	}
	return c.rank < o.rank
}

// matchedWords counts how many of the query words appear in the book's title,
// authors, narrators, series or year. Queries are built from "author title"
// tags or folder names, so this is a cheap but robust relevance signal.
func matchedWords(queryWords []string, book models.BookMetadata) int {
	fields := []string{book.Title, book.Series, book.PublishYear}
	fields = append(fields, book.Authors...)
	fields = append(fields, book.Narrators...)

	have := make(map[string]bool)
	for _, f := range fields {
		for _, w := range words(f) {
			have[w] = true
		}
	}

	n := 0
	for _, w := range queryWords {
		if have[w] {
			n++
		}
	}
	return n
}

// uniqueWords returns the distinct words of s, in order.
func uniqueWords(s string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, w := range words(s) {
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// ligatures are expanded before accent folding.
var ligatures = strings.NewReplacer("œ", "oe", "æ", "ae", "ß", "ss")

// words lower-cases s, folds common Latin accents ("Étranger" matches
// "etranger"), splits on anything that is not a letter or digit and drops
// single letters (elided articles such as the "l" of "l'étranger"). Numbers
// lose leading zeros so "01" matches "1".
func words(s string) []string {
	s = strings.Map(foldAccent, ligatures.Replace(strings.ToLower(s)))
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})

	out := fields[:0]
	for _, f := range fields {
		if isASCIIDigits(f) {
			if f = strings.TrimLeft(f, "0"); f == "" {
				f = "0"
			}
			out = append(out, f)
			continue
		}
		if utf8.RuneCountInString(f) < 2 {
			continue
		}
		out = append(out, f)
	}
	return out
}

func isASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// foldAccent maps common accented Latin lower-case letters to their base letter.
func foldAccent(r rune) rune {
	switch r {
	case 'à', 'á', 'â', 'ã', 'ä', 'å', 'ā', 'ă', 'ą':
		return 'a'
	case 'ç', 'ć', 'č':
		return 'c'
	case 'ď', 'đ':
		return 'd'
	case 'è', 'é', 'ê', 'ë', 'ē', 'ė', 'ę', 'ě':
		return 'e'
	case 'ğ':
		return 'g'
	case 'ì', 'í', 'î', 'ï', 'ī', 'į', 'ı':
		return 'i'
	case 'ł':
		return 'l'
	case 'ñ', 'ń', 'ň':
		return 'n'
	case 'ò', 'ó', 'ô', 'õ', 'ö', 'ø', 'ō', 'ő':
		return 'o'
	case 'ř':
		return 'r'
	case 'ś', 'š', 'ş':
		return 's'
	case 'ť', 'ţ':
		return 't'
	case 'ù', 'ú', 'û', 'ü', 'ū', 'ů', 'ű', 'ų':
		return 'u'
	case 'ý', 'ÿ':
		return 'y'
	case 'ź', 'ż', 'ž':
		return 'z'
	}
	return r
}
