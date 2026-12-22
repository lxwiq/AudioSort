package chapters

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Options tells Names what the names are and what they repeat.
type Options struct {
	// Known holds the title, subtitle and series of the book. Those words say
	// nothing about a chapter and are removed when they repeat.
	Known string
	// Language of the book, as a code or a name. Empty means French.
	Language string
	// Titles means that the names are chapter titles already, not file names.
	// They are trusted more, because somebody may have typed them: nothing is a
	// path or an extension, and what looks like junk in one title only stays.
	Titles bool
}

// Names returns one clean chapter name for each file name, given in playing
// order. It removes what the names repeat (book title, track numbers, release
// tags) and falls back to "Part N", in the language of the book, when nothing
// else is left. Names that are clean already come back as they are.
func Names(files []string, opts Options) []string {
	return languageOf(opts.Language).names(files, opts.Known, opts.Titles)
}

// maxPasses is how often a list is cleaned again before giving up. Two passes do
// for nearly all of them: removing one thing can reveal another.
const maxPasses = 5

// names cleans a list until another pass would change nothing, so that a later
// run finds nothing to do. Titles that never settle are left as they are.
func (l *language) names(names []string, known string, titles bool) []string {
	if titles {
		out := names
		for range maxPasses {
			next := l.clean(out, known, true)
			if slices.Equal(next, out) {
				return out
			}
			out = next
		}
		return names
	}
	out := l.clean(names, known, false)
	for range maxPasses {
		// What a later run sees once the files are renamed.
		files := make([]string, len(out))
		for i, name := range out {
			files[i] = fmt.Sprintf("%03d - %s.x", i+1, l.unmark(name))
		}
		next := l.clean(files, known, false)
		if slices.Equal(next, out) {
			break
		}
		out = next
	}
	return out
}

// clean is one pass over a list.
func (l *language) clean(in []string, known string, titles bool) []string {
	names := slices.Clone(in)
	if l.french() {
		for i, s := range names {
			names[i] = replaceAt(s, underscoredApostrophe)
		}
	}
	if !titles {
		for i, s := range names {
			names[i] = stem(s)
		}
	}
	junk := findTags(names, titles)
	parts := make([]string, len(names)) // "(1/2)", taken off until the end
	for i, s := range names {
		names[i], parts[i] = cutMark(prepare(s, junk))
	}
	v := newVocabulary(l, names, known, titles)
	tracks := make(tracks, len(names))
	bases := tracks.drop(names, titles)
	stripped := make([]string, len(names))
	for i, base := range bases {
		stripped[i] = v.strip(base)
	}
	stripped = tracks.drop(stripped, titles)

	shapes, sameBase := make(map[string]int), make(map[string]bool)
	for _, base := range bases {
		shapes[shape(fold(base))]++
		sameBase[fold(base)] = true
	}
	// Every name is the same: nothing in it tells one chapter from another. Two
	// titles can be the same by chance, unless they are the title of the book.
	allSame := len(sameBase) == 1 && (len(names) >= 5 || len(names) >= 2 && (!titles || v.isKnown(bases[0])))

	st := l.styleOf(stripped, v)
	codes := 0
	for _, s := range in {
		if trackCode.MatchString(s) {
			codes++
		}
	}
	out := make([]string, len(names))
	var nameless []int
	for i, title := range stripped {
		switch {
		case !allSame && hasLetter(title):
			out[i] = l.tidy(title, st) + parts[i]
		case titles && !hasLetter(in[i]) && hasNumber(in[i]) && (codes < 2 || !trackCode.MatchString(in[i])):
			out[i] = in[i] // a year, a time: the title is this number
		case !titles && !allSame && year.MatchString(bases[i]) && !v.known[strings.Trim(bases[i], edges)]:
			out[i] = strings.Trim(bases[i], edges) + parts[i]
		case !allSame && shapes[shape(fold(bases[i]))] == 1 && hasLetter(bases[i]):
			// Nothing is left once the book title is gone. A name found only once
			// is a chapter named after the book; a repeated one says nothing.
			out[i] = l.tidy(bases[i], st) + parts[i]
		default:
			nameless = append(nameless, i)
			stripped[i] = strings.TrimSpace(stripped[i] + parts[i])
		}
	}
	l.number(out, nameless, stripped, tracks)
	for i := range out {
		switch {
		case !titles:
			out[i] = mark(out[i])
		case sameText(in[i], out[i]):
			out[i] = in[i]
		}
	}
	if !titles {
		numberCopies(out)
	}
	return out
}

// numberCopies tells apart the files of one chapter: "Chapter 1 (1/2)". Only those
// that follow each other are parts of one: two interludes far apart are not, and
// neither are the first chapters of two parts of the book.
func numberCopies(names []string) {
	for from := 0; from < len(names); {
		to := from + 1
		for to < len(names) && fold(names[to]) == fold(names[from]) {
			to++
		}
		for i := from; i < to && to-from > 1; i++ {
			names[i] = fmt.Sprintf("%s (%d/%d)", names[i], i-from+1, to-from)
		}
		from = to
	}
}

// sameText reports whether two titles only differ by things that a reader does
// not see or care about: the kind of spaces, the punctuation at both ends.
func sameText(a, b string) bool {
	p := plain(a)
	return p != "" && p == plain(b)
}

func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		if isSpace(r) {
			return -1
		}
		return r
	}, norm.NFC.String(s))
	return strings.Trim(s, edges+"…")
}

// edges is the punctuation that means nothing at the start or the end of a name.
const edges = " -–—,:;.'"

var (
	// structural words give a chapter its place in the book. They are kept even
	// when every name has them. Each language adds its own to both lists.
	structural = set(`chapitre chapitres chap ch p pt partie part parties livre prologue epilogue
		interlude introduction intro preface postface remerciements note notes
		auteur annexe glossaire credits generique tome acte episode section cd disque
		chapter opening end ouverture cloture`)
	// volumeWords are structural, but their number is that of the book.
	volumeWords = set(`tome t cd disque`)
	fillers     = set(`de du des la le les l d et à a au aux en of the un une par vol tome t`)
)

// stem returns the file name without its folder and extension. A leading dot
// does not start an extension.
func stem(file string) string {
	base := file[strings.LastIndexByte(file, '/')+1:]
	name := strings.TrimSuffix(base, path.Ext(base))
	if strings.Trim(name, ".") == "" {
		return base
	}
	return name
}

// A mark tells the parts of one chapter apart: "(1/2)", or "(1 of 2)" in a file
// name, which cannot hold a slash.
var (
	lastMark    = compile(`\s*\([0-9]+(?:/| (?:` + anyOf + `) )[0-9]+\)\z`)
	partOfParts = regexp.MustCompile(`\(([0-9]+)/([0-9]+)\)`)
	partInName  = regexp.MustCompile(`\(([0-9]+) (?:` + anyOf + `) ([0-9]+)\)`)
)

const anyOf = `sur|of|von|de|di|van`

// cutMark takes the mark off the end of a name, so that it is never cleaned.
func cutMark(s string) (name, mark string) {
	at := lastMark.FindStringIndex(s)
	if at == nil {
		return s, ""
	}
	return s[:at[0]], " " + strings.TrimSpace(s[at[0]:])
}

// unmark writes the marks the way of file names, and mark writes them back.
func (l *language) unmark(s string) string {
	return partOfParts.ReplaceAllString(s, "($1 "+l.of+" $2)")
}

func mark(s string) string { return partInName.ReplaceAllString(s, "($1/$2)") }

var (
	dottedWords = compile(`\l{2}\.\l{2}`)
	timestamp   = compile(`^\s*-?\s*(\d{1,2}:\d{2}:\d{2})(?:\z|[^\p{L}\p{N}_])`)
	junkGroup   = compile(`^(?i)(?:\((?:mp3|m4b|aac|vbr|cbr|\d+ ?kbps)[^)]*\)|\[(?:mp3|m4b|aac|vbr|cbr|\d+ ?kbps)[^\]]*\])`)
	junkWord    = compile(`^(?i)(mp3|m4b|aac|vbr|cbr|\d{2,3} ?kbps|notag|audiobook|livre ?audio)(?:\z|[^\p{L}\p{N}_])`)
	// These can also be part of a title, so they are junk only when they repeat.
	likelyGroup  = compile(`^(?i)(?:\[[^\]]*\]|\((?:fr|french)[^)]*\))`)
	likelyWord   = compile(`^(?i)(\d{2,3}k|french|vf|fr)(?:\z|[^\p{L}\p{N}_])`)
	likelyReader = compile(`^(?i)lu par [^\n]*\w`)
)

// tags are the release tags of a list.
type tags struct {
	titles   bool
	repeated map[string]bool
}

// findTags looks for the tags that most names have.
func findTags(names []string, titles bool) tags {
	t := tags{titles: titles, repeated: make(map[string]bool)}
	count := make(map[string]int)
	for _, s := range names {
		once := make(map[string]bool)
		_ = replaceAt(strings.ReplaceAll(s, "_", " "), func(s string, i int) (int, string) {
			end, key := t.likely(s, i)
			if end > i && !once[key] {
				once[key] = true
				count[key]++
			}
			return end, ""
		})
	}
	least := max(2, 0.5*float64(len(names)))
	if titles {
		least = max(3, 0.9*float64(len(names)))
	}
	for key, n := range count {
		t.repeated[key] = float64(n) >= least
	}
	return t
}

// likely finds a tag that has to repeat, at byte i of s.
func (t tags) likely(s string, i int) (end int, key string) {
	if m := likelyGroup.FindStringIndex(s[i:]); m != nil {
		return i + m[1], shape(fold(s[i : i+m[1]]))
	}
	if t.titles {
		if m := timestamp.FindStringSubmatchIndex(s[i:]); m != nil && boundary(s, i+m[2]) {
			return i + m[3], "time"
		}
	}
	if !boundary(s, i) {
		return -1, ""
	}
	if m := likelyReader.FindStringIndex(s[i:]); m != nil {
		return i + m[1], "reader"
	}
	// In a title, "French" is more likely a word.
	if m := likelyWord.FindStringSubmatchIndex(s[i:]); m != nil && !t.titles {
		return i + m[3], shape(fold(s[i : i+m[3]]))
	}
	return -1, ""
}

func (t tags) match(s string, i int) (int, string) {
	if m := junkGroup.FindStringIndex(s[i:]); m != nil {
		return i + m[1], " "
	}
	if end, key := t.likely(s, i); end > i && t.repeated[key] {
		return end, " "
	}
	if !boundary(s, i) {
		return -1, ""
	}
	if m := junkWord.FindStringSubmatchIndex(s[i:]); m != nil {
		return i + m[3], " "
	}
	return -1, ""
}

// prepare turns separators into spaces and removes what is never part of a
// title: hashes, timestamps, release tags.
func prepare(s string, junk tags) string {
	if !strings.Contains(s, " ") && strings.Count(s, ".") >= 2 && dottedWords.MatchString(s) {
		s = strings.ReplaceAll(s, ".", " ") // "Une.Longue.Route", but not "S.O.S."
	}
	s = replaceAt(s, matchHash)
	if !junk.titles {
		s = replaceAt(s, matchTimestamp)
	}
	s = replaceAt(strings.ReplaceAll(s, "_", " "), junk.match)
	return strings.Trim(collapseSpaces(s), " -–—.,")
}

func matchHash(s string, i int) (int, string) {
	if !boundary(s, i) {
		return -1, ""
	}
	n := 0
	for _, r := range s[i:] {
		if !isWord(r) {
			break
		}
		if !unicode.Is(unicode.ASCII_Hex_Digit, r) {
			return -1, ""
		}
		n++
	}
	if n < 16 {
		return -1, ""
	}
	return i + n, " "
}

func matchTimestamp(s string, i int) (int, string) {
	m := timestamp.FindStringSubmatchIndex(s[i:])
	if m == nil || !boundary(s, i+m[2]) {
		return -1, ""
	}
	return i + m[3], " "
}

var digits = regexp.MustCompile(`[0-9]+`)

func shape(key string) string { return digits.ReplaceAllString(key, "#") }

func distinct(list []string) int {
	m := make(map[string]bool, len(list))
	for _, s := range list {
		m[s] = true
	}
	return len(m)
}

// vocabulary is what the names of one book have in common.
type vocabulary struct {
	lang   *language
	titles bool
	known  map[string]bool // words of the book title and series
	common map[string]bool // words found in most names
	counts map[string]bool // words that number the chapters: "Chapitre 1", "Jour 2"
	texts  []string        // the folded words of each name
}

func newVocabulary(l *language, names []string, known string, titles bool) vocabulary {
	v := vocabulary{lang: l, titles: titles,
		known: make(map[string]bool), common: make(map[string]bool), counts: make(map[string]bool)}
	for _, t := range tokenize(known) {
		if t.word && t.text != "_" && !l.structural[t.key] {
			v.known[t.key] = true
		}
	}
	freq := make(map[string]int)           // number of names with this word
	followers := make(map[string][]string) // word -> the numbers that follow it
	for _, name := range names {
		var keys []string
		once := make(map[string]bool)
		for _, t := range tokenize(name) {
			if !t.word {
				continue
			}
			if !once[t.key] {
				once[t.key] = true
				freq[t.key]++
			}
			if isNumber(t.key) && len(keys) > 0 {
				last := keys[len(keys)-1]
				followers[last] = append(followers[last], t.key)
			}
			keys = append(keys, t.key)
		}
		v.texts = append(v.texts, strings.Join(keys, " "))
	}

	n := float64(len(names))
	least, numbers := max(min(n, 3), 0.6*n), max(2, 0.9*n)
	if titles { // a few titles can share their words by chance
		least, numbers = max(5, 0.9*n), max(5, 0.9*n)
	}
	for w, c := range freq {
		counting := !v.known[w] && distinct(followers[w]) >= 2
		if isNumber(w) {
			v.common[w] = float64(c) >= numbers
			continue
		}
		v.counts[w] = l.structural[w] || counting
		// "Jour 1, Jour 2" stays, but the book title followed by numbers goes.
		numbered := counting && float64(len(followers[w])) >= 0.5*float64(c)
		v.common[w] = float64(c) >= least && !l.structural[w] && !numbered
	}
	return v
}

// isKnown reports whether a name only has words of the title of the book.
func (v vocabulary) isKnown(name string) bool {
	for _, t := range tokenize(name) {
		if t.word && !v.known[t.key] && !v.filler(t) {
			return false
		}
	}
	return true
}

func (v vocabulary) filler(t token) bool { return v.lang.filler(t.text) }

func (v vocabulary) removable(key string) bool {
	return v.common[key] || v.known[key] && !isNumber(key)
}

// chapterNumber reports whether the word at position i of words numbers a
// chapter: "Chapitre 1" keeps its 1 even when every name contains it.
func (v vocabulary) chapterNumber(toks []token, words []int, i int) bool {
	key := toks[words[i]].key
	if i == 0 || !isNumber(key) && roman(key) == 0 {
		return false
	}
	before := toks[words[i-1]].key
	return v.counts[before] && !volumeWords[before]
}

// strip removes from a name the runs of words that belong to the book.
func (v vocabulary) strip(name string) string {
	toks := tokenize(name)
	var words []int
	for i, t := range toks {
		if t.word {
			words = append(words, i)
		}
	}
	drop := make([]bool, len(toks))
	start := -1        // first word of the current run
	left, cut := 0, -1 // last word kept, last one removed
	for i := 0; i <= len(words); i++ {
		if i < len(words) && !v.chapterNumber(toks, words, i) {
			t := toks[words[i]]
			if v.removable(t.key) || start >= 0 && v.filler(t) {
				if start < 0 {
					start = i
				}
				continue
			}
		}
		if start >= 0 {
			if from, to, ok := v.bookWords(toks, words, start, i-1); ok {
				for k := from; k <= to; k++ {
					drop[k] = true
				}
				cut = to
			}
			start = -1
		}
	}
	if v.titles && cut < 0 {
		return name
	}

	var b strings.Builder
	for i, t := range toks {
		if !drop[i] {
			b.WriteString(t.text)
			if t.word {
				left = i
			}
		}
	}
	return v.lang.trimLeftovers(b.String(), cut > left)
}

// bookWords decides whether the run of words from first to last is really the
// title of the book, and returns the tokens to remove.
func (v vocabulary) bookWords(toks []token, words []int, first, last int) (from, to int, ok bool) {
	for last >= first && v.filler(toks[words[last]]) {
		last--
	}
	meaningful, common := 0, false
	var phrase []string
	for i := first; i <= last; i++ {
		t := toks[words[i]]
		phrase = append(phrase, t.key)
		if !v.filler(t) {
			meaningful++
			common = common || v.common[t.key]
		}
	}
	if meaningful == 0 || !common && (meaningful < 2 || v.unique(strings.Join(phrase, " "))) {
		return 0, 0, false
	}
	// The article in front of the title goes with it.
	for first > 0 && v.filler(toks[words[first-1]]) && joined(toks[words[first-1]+1:words[first]]) {
		first--
	}
	if v.titles && (!v.apart(toks, words, first, first-1) || !v.apart(toks, words, last, last+1)) ||
		possessive(toks[words[last]+1:]) {
		return 0, 0, false
	}
	return words[first], words[last], true
}

// apart reports whether the word at position edge, the first or last one of a
// run, does not belong with the next word outside. In a title the words of the
// book can be part of a sentence: "The King's Return" in a book called The King.
func (v vocabulary) apart(toks []token, words []int, edge, outside int) bool {
	if outside < 0 || outside >= len(words) {
		return true
	}
	if key := toks[words[outside]].key; isNumber(key) || v.lang.structural[key] {
		return true
	}
	return !joined(toks[min(words[edge], words[outside])+1 : max(words[edge], words[outside])])
}

// possessive reports whether what follows a word is "'s".
func possessive(next []token) bool {
	return len(next) >= 2 && (next[0].text == "'" || next[0].text == "’") && next[1].key == "s"
}

// unique reports whether the phrase is in one name only: a chapter that bears
// the title of the book keeps it.
func (v vocabulary) unique(phrase string) bool {
	n := 0
	for _, text := range v.texts {
		if strings.Contains(text, phrase) {
			n++
		}
	}
	return n <= 1
}

// joined reports whether only spaces or apostrophes are between two words.
func joined(between []token) bool {
	for _, t := range between {
		if strings.ContainsFunc(t.text, func(r rune) bool { return !isSpace(r) && r != '\'' && r != '’' }) {
			return false
		}
	}
	return true
}

var (
	emptyRound    = compile(`\(\s*\)`)
	emptySquare   = compile(`\[\s*\]`)
	repeatedMarks = compile(`\s*([-–—,:;.])(?:\s*[-–—,:;.])+`)
	lastWord      = compile(`\s+(\w+)\z`)
)

// trimLeftovers removes what stripping words leaves behind: empty or unbalanced
// brackets, repeated punctuation and, when words were cut at the end, the article
// that came before them.
func (l *language) trimLeftovers(s string, cutEnd bool) string {
	s = collapseSpaces(s)
	s = dropBrackets(s, "(", ")", emptyRound)
	s = dropBrackets(s, "[", "]", emptySquare)
	s = collapseSpaces(s)
	s = strings.Trim(repeatedMarks.ReplaceAllString(s, "$1"), edges)
	for cutEnd {
		m := lastWord.FindStringSubmatchIndex(s)
		if m == nil || !l.filler(s[m[2]:m[3]]) {
			break
		}
		s = strings.TrimRight(s[:m[0]], " -–—,:;.")
	}
	return s
}

func dropBrackets(s, open, closing string, empty *regexp.Regexp) string {
	if strings.Count(s, open) == strings.Count(s, closing) && !empty.MatchString(s) {
		return s
	}
	return strings.NewReplacer(open, " ", closing, " ").Replace(s)
}
