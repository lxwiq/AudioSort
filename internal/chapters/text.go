package chapters

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Go regular expressions know neither lookarounds nor Unicode word boundaries,
// and \w, \d and \s are ASCII-only. Titles are full of accents and non-breaking
// spaces, so the patterns of this package are built from these classes, and
// boundaries are checked by hand (see boundary and replaceAt).
const (
	wordClass   = `[\p{L}\p{N}_]`
	letterClass = `[\p{L}\p{Nl}\p{No}]` // a word character that is neither a digit nor "_"
	digitClass  = `\p{Nd}`
	spaceClass  = `[\s\x0b\x1c-\x1f\x{85}\p{Z}]`
)

// compile expands \w, \l (letter), \d and \s to the classes above.
func compile(pattern string) *regexp.Regexp {
	return regexp.MustCompile(strings.NewReplacer(
		`\\`, `\\`, `\w`, wordClass, `\l`, letterClass, `\d`, digitClass, `\s`, spaceClass,
	).Replace(pattern))
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

func isLetter(r rune) bool { return isWord(r) && r != '_' && !unicode.IsDigit(r) }

func isSpace(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f }

func hasLetter(s string) bool { return strings.ContainsFunc(s, isLetter) }

// boundary reports whether a word starts or ends at byte i of s.
func boundary(s string, i int) bool {
	before, _ := utf8.DecodeLastRuneInString(s[:i])
	after, _ := utf8.DecodeRuneInString(s[i:])
	return (i > 0 && isWord(before)) != (i < len(s) && isWord(after))
}

// words cuts s into its runs of word characters, "_" included.
func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !isWord(r) })
}

// replaceAt rewrites s from left to right. At each position match returns the
// end of the text to replace, or a negative number when there is nothing there.
// It sees the whole of s, so it can look around the position.
func replaceAt(s string, match func(s string, i int) (end int, with string)) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if end, with := match(s, i); end > i {
			b.WriteString(with)
			i = end
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		b.WriteString(s[i : i+size])
		i += size
	}
	return b.String()
}

// replaceWord is replaceAt for a pattern that must start on a word boundary.
// The pattern is anchored with ^ and its first group is the text to replace.
func replaceWord(s string, re *regexp.Regexp, with func(groups []string) string) string {
	return replaceAt(s, func(s string, i int) (int, string) {
		if !boundary(s, i) {
			return -1, ""
		}
		m := re.FindStringSubmatch(s[i:])
		if m == nil {
			return -1, ""
		}
		return i + len(m[1]), with(m)
	})
}

var spaces = compile(`\s+`)

func collapseSpaces(s string) string { return spaces.ReplaceAllString(s, " ") }

// fold is the comparison key of a word: lower case, without accents. The Latin
// letters with no ASCII form are dropped, the other alphabets are kept.
func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(s) {
		if r < utf8.RuneSelf || isWord(r) && !unicode.Is(unicode.Latin, r) {
			b.WriteRune(r)
		}
	}
	return strings.ToLower(b.String())
}

// isNumber works on folded text, where every digit is ASCII.
func isNumber(key string) bool {
	return key != "" && strings.Trim(key, "0123456789") == ""
}

// token is a word, or the separator between two words.
type token struct {
	text string
	key  string // folded text
	word bool
}

func tokenize(s string) []token {
	var out []token
	class := func(r rune) int {
		switch {
		case r == '_':
			return 0
		case isWord(r):
			return 1
		}
		return 2
	}
	start, last := 0, -1
	add := func(end int) {
		if end > start {
			text := s[start:end]
			out = append(out, token{text: text, key: fold(text), word: last != 2})
		}
		start = end
	}
	for i, r := range s {
		if c := class(r); c != last || c == 0 {
			add(i)
			last = c
		}
	}
	add(len(s))
	return out
}

var (
	romanValues  = map[byte]int{'i': 1, 'v': 5, 'x': 10, 'l': 50, 'c': 100}
	romanNumeral = regexp.MustCompile(`^c{0,3}(?:xc|xl|l?x{0,3})(?:ix|iv|v?i{0,4})$`)
)

// roman reads a Roman numeral up to the hundreds, and returns 0 for anything
// else. It is strict because "chic" and "il" are words, not the numbers 99 and 49,
// and "Part C" comes after "Part B".
func roman(s string) int {
	s = strings.ToLower(s)
	if s == "l" || s == "c" || !romanNumeral.MatchString(s) {
		return 0
	}
	total := 0
	for i := range len(s) {
		v := romanValues[s[i]]
		if i+1 < len(s) && romanValues[s[i+1]] > v {
			v = -v
		}
		total += v
	}
	return total
}

func set(list string) map[string]bool {
	m := make(map[string]bool)
	for _, w := range strings.Fields(list) {
		m[w] = true
	}
	return m
}
