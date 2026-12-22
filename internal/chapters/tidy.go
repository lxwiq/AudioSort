package chapters

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// style is what the titles of one list say about each other.
type style struct {
	loud           bool            // most titles are in capitals, so they say nothing
	fifty, hundred bool            // "L" and "C" are numerals here, not letters
	counts         map[string]bool // words that number the chapters
	titles         bool            // titles, not file names
}

func (l *language) styleOf(names []string, v vocabulary) style {
	st := style{counts: v.counts, titles: v.titles}
	st.read(names)
	return st
}

func (st *style) read(names []string) {
	least := 3 // letters of a word that tells
	if st.titles {
		least = 5 // more than most initials: "FBI", "WWII"
	}
	loud, long := 0, 0
	for _, s := range names {
		if longest(s, isLetter) >= least {
			long++
			if shouting(s) && longest(s, unicode.IsUpper) >= least {
				loud++
			}
		}
		for _, m := range romanLabel.FindAllStringSubmatch(s, -1) {
			switch n := roman(m[1]); {
			case n >= 45 && n <= 55:
				st.fifty = true
			case n >= 95 && n <= 105:
				st.hundred = true
			}
		}
	}
	st.loud = 2*loud > long
}

// longest returns the length of the longest word that only has such letters. Roman
// numerals do not count.
func longest(s string, is func(rune) bool) int {
	most := 0
	for _, w := range words(s) {
		if n := utf8.RuneCountInString(w); n > most && roman(w) == 0 && !strings.ContainsFunc(w, func(r rune) bool { return !is(r) }) {
			most = n
		}
	}
	return most
}

// numeral reads a Roman numeral in this list.
func (st style) numeral(s string) int {
	switch {
	case st.fifty && strings.EqualFold(s, "l"):
		return 50
	case st.hundred && strings.EqualFold(s, "c"):
		return 100
	}
	return roman(s)
}

var (
	romanLabel     = compile(`(?i)(?:` + anyChapter + `|` + anyPart + `|ch|chap)\.?\s+([ivxlc]+)(?:\z|[^\p{L}\p{N}_'’])`)
	lostApostrophe = compile(`^(?i)([ldjnmstc]|qu|jusqu|lorsqu|puisqu) [aeiouyhéèêàâîôû]`)
	openingCredits = compile(`^(?i)(?:opening credits|cr[ée]dits d['’]ouverture|g[ée]n[ée]rique d['’]ouverture)$`)
	closingCredits = compile(`^(?i)(?:end credits|closing credits|cr[ée]dits de (?:fin|cl[ôo]ture))$`)
	englishChapter = compile(`^(?i)(chapter)(?:\z|[^\p{L}\p{N}_])`)
	uselessChapter = compile(`^(?i)(?:ch|chap)\.?\s+(\l{3})`)
	romanWord      = compile(`^(?i)[ivxlc]+(?:\z|[^\p{L}\p{N}_])`)
	shortRoman     = compile(`^(?i)((?:ch|chap)(?:\. ?| )([ivxlc]+))(?:\z|[^\p{L}\p{N}_'’])`)
	firstShort     = compile(`^(?i)(?:ch|chap)\.? ?(\d+)`)
	shortChapter   = compile(`^(?i)((?:ch|chap)\.? ?(\d+))`)
	englishPart    = compile(`^(?i)part \d`)
	firstPart      = compile(`^(?i)(?:p|pt) ?(\d+)(?:\s*[-–]\s*|\s+(\w+)|\z)`)
	chapterLater   = compile(`(?i)(?:^|[^\p{L}\p{N}])(?:ch|chap|` + anyChapter + `)\.? ?\d`)
	longRoman      = compile(`^(?i)((chapitre|partie|livre|acte) ([ivxlc]+))(?:\z|[^\p{L}\p{N}_'’])`)
	leadingZeros   = compile(`^(0+(\d))`)
	longDash       = compile(`\s*([–—])\s*`)
	numberedTitle  = compile(`^(?i)((?:partie \d+ – )?chapitre \d+)\s+(\l)`)
)

// tidy gives a title its final form: case, apostrophes, "Ch IV" as "Chapter 4",
// spaced dashes.
func (l *language) tidy(s string, st style) string {
	if st.loud && !l.capitals && shouting(s) {
		s = strings.ToLower(s)
	}
	if l.french() {
		s = l.tidyFrench(s, st)
	} else {
		if l.opening != "" {
			s = openingCredits.ReplaceAllString(s, l.opening)
			s = closingCredits.ReplaceAllString(s, l.closing)
		}
		s = l.labels(dropUselessChapter(s), st)
	}
	s = replaceAt(s, func(s string, i int) (int, string) { return l.dropZeros(s, i, st) })
	s = strings.Trim(longDash.ReplaceAllString(s, " $1 "), " –—")
	if m := numberedTitle.FindStringSubmatchIndex(s); m != nil && l.french() && !linked.MatchString(s[m[4]:]) {
		s = s[:m[3]] + " – " + strings.ToUpper(s[m[4]:m[5]]) + s[m[5]:]
	}
	return upperFirst(s)
}

func upperFirst(s string) string {
	_, size := utf8.DecodeRuneInString(s)
	return strings.ToUpper(s[:size]) + s[size:]
}

// dropZeros writes "Chapter 01" as "Chapter 1". In a title, the zeros of another
// number can mean something: "007", "10:04".
func (l *language) dropZeros(s string, i int, st style) (int, string) {
	if !boundary(s, i) {
		return -1, ""
	}
	m := leadingZeros.FindStringSubmatch(s[i:])
	if m == nil {
		return -1, ""
	}
	if st.titles && i > 0 {
		before := words(s[:i])
		if last, _ := utf8.DecodeLastRuneInString(s[:i]); !isSpace(last) || len(before) == 0 {
			return -1, ""
		}
		if w := fold(before[len(before)-1]); !l.structural[w] && !st.counts[w] {
			return -1, ""
		}
	}
	return i + len(m[1]), m[2]
}

// dropUselessChapter turns "Ch epilogue" into "epilogue".
func dropUselessChapter(s string) string {
	if m := uselessChapter.FindStringSubmatchIndex(s); m != nil && !romanWord.MatchString(s[m[2]:]) {
		return s[m[2]:]
	}
	return s
}

// tidyFrench has the rules that name the French part of a real library. Their
// results are compared with a reference, so they stay apart from language.labels.
func (l *language) tidyFrench(s string, st style) string {
	s = replaceAt(s, st.lostApostrophe)
	s = openingCredits.ReplaceAllString(s, l.opening)
	s = closingCredits.ReplaceAllString(s, l.closing)
	s = replaceWord(s, englishChapter, func([]string) string { return "chapitre" })
	s = dropUselessChapter(s)
	s = replaceWord(s, shortRoman, func(g []string) string { return numbered("chapitre", g[2], g[1], st) })
	s = firstShort.ReplaceAllString(s, "Chapitre $1")
	s = replaceWord(s, shortChapter, func(g []string) string { return "chapitre " + g[2] })
	if englishPart.MatchString(s) && !st.titles { // in a title, English was somebody's choice
		if short := "p" + s[len("part"):]; l.partLabel(short) != short {
			s = short
		}
	}
	s = l.partLabel(s)
	return replaceWord(s, longRoman, func(g []string) string { return numbered(g[2], g[3], g[1], st) })
}

// partLabel writes "P1 - CH 2" as "Part 1 – CH 2". "P 53 and Cancer" is not the
// label of a part: a dash must follow, or a chapter further on.
func (l *language) partLabel(s string) string {
	m := firstPart.FindStringSubmatchIndex(s)
	if m == nil {
		return s
	}
	end := m[1]
	if m[4] >= 0 {
		next := fold(s[m[4]:m[5]])
		if !l.structural[strings.TrimRight(next, "0123456789")] && !chapterLater.MatchString(s[m[4]:]) {
			return s
		}
		end = m[4]
	}
	return l.part + " " + s[m[2]:m[3]] + " – " + s[end:]
}

// numbered writes "word 4" for the numeral IV, or returns the original text when
// the numeral is in fact a word.
func numbered(word, numeral, original string, st style) string {
	if n := st.numeral(numeral); n > 0 && numeral != "ci" && numeral != "li" {
		return word + " " + strconv.Itoa(n)
	}
	return original
}

// shouting reports whether the title is in capitals.
func shouting(s string) bool {
	long := false
	for _, w := range words(s) {
		if utf8.RuneCountInString(w) >= 3 && !strings.ContainsFunc(w, func(r rune) bool {
			return !isLetter(r) || r >= 'a' && r <= 'z'
		}) {
			long = true
			break
		}
	}
	if !long {
		return false
	}
	upper, lower, letters := countCase(s)
	return upper > 0 && lower == 0 || float64(upper) > 0.6*float64(letters)
}

func countCase(s string) (upper, lower, letters int) {
	for _, r := range s {
		if unicode.IsUpper(r) || unicode.Is(unicode.Other_Uppercase, r) {
			upper++
		}
		if unicode.IsLower(r) || unicode.IsTitle(r) || unicode.Is(unicode.Other_Lowercase, r) {
			lower++
		}
		if unicode.IsLetter(r) {
			letters++
		}
	}
	return upper, lower, letters
}

var underscored = compile(`^(?i)([ldjnmstc]|qu|jusqu|lorsqu|puisqu)_[aeiouyhéèêàâîôû]`)

// underscoredApostrophe finds "l_honneur" in a name that has spaces: there, the
// underscore can only stand for the apostrophe.
func underscoredApostrophe(s string, i int) (int, string) {
	if before, _ := utf8.DecodeLastRuneInString(s[:i]); i > 0 && isWord(before) || !strings.Contains(s, " ") {
		return -1, ""
	}
	m := underscored.FindStringSubmatchIndex(s[i:])
	if m == nil {
		return -1, ""
	}
	return i + m[3] + 1, s[i:i+m[3]] + "'"
}

// lostApostrophe finds "l honneur", often written so in file names. A single
// capital inside a name is a letter: "Le jour J à Omaha". Only for L and D, an
// article is more likely, and not in a title, which has no reason to lose one.
func (st style) lostApostrophe(s string, i int) (int, string) {
	if before, _ := utf8.DecodeLastRuneInString(s[:i]); i > 0 && (isWord(before) || strings.ContainsRune("'’.", before)) {
		return -1, ""
	}
	m := lostApostrophe.FindStringSubmatchIndex(s[i:])
	if m == nil {
		return -1, ""
	}
	if m[3] == 1 && i > 0 && unicode.IsUpper(rune(s[i])) && (st.titles || s[i] != 'L' && s[i] != 'D') {
		if _, lower, _ := countCase(s); lower > 0 {
			return -1, ""
		}
	}
	return i + m[3] + 1, s[i:i+m[3]] + "'"
}
