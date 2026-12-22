package chapters

import (
	"maps"
	"regexp"
	"strconv"
	"strings"

	"audiosort/internal/release"
)

// language is how one language writes the parts of a book.
type language struct {
	chapter, part    string // as in "Chapter 3" and "Part 3"
	of               string // as in "1 of 3", for file names
	opening, closing string // credits; empty keeps the title as it is
	short            string // what "chapter" is shortened to
	divisions        string // other words that take a Roman numeral, as in "Book IV"
	words            string // more words that give a chapter its place, see structural
	articles         string // more words that mean nothing alone, see fillers

	// capitals means that lower case would be a mistake: German nouns.
	capitals bool
	// foreign means that the labels of the other languages are not translated,
	// because "Kapitel" may well be right in a language we do not know.
	foreign bool

	structural, fillers map[string]bool
	patterns            languagePatterns
}

// languages are those with chapter names of their own. French follows its own
// rules, which came first; see tidyFrench.
var languages = map[string]*language{
	"fr": newLanguage(language{chapter: "Chapitre", part: "Partie", of: "sur", opening: "Générique de début", closing: "Générique de fin",
		divisions: "livre|acte"}),
	"en": newLanguage(language{chapter: "Chapter", part: "Part", of: "of", divisions: "book|act",
		words:    "chapters foreword afterword acknowledgments acknowledgements dedication appendix",
		articles: "and"}),
	"de": newLanguage(language{chapter: "Kapitel", part: "Teil", of: "von", opening: "Vorspann", closing: "Abspann",
		short: "kap", divisions: "buch|akt", capitals: true,
		words:    "kapitel kap teil teile prolog epilog vorwort nachwort einleitung zwischenspiel danksagung anhang vorspann abspann",
		articles: "der die das den dem des ein eine und von vom"}),
	"es": newLanguage(language{chapter: "Capítulo", part: "Parte", of: "de", opening: "Créditos iniciales", closing: "Créditos finales",
		short: "cap", divisions: "libro|acto",
		words:    "capitulo capitulos cap parte partes prologo epilogo introduccion prefacio posfacio agradecimientos apendice nota notas creditos",
		articles: "el los las del al y"}),
	"it": newLanguage(language{chapter: "Capitolo", part: "Parte", of: "di", opening: "Titoli di testa", closing: "Titoli di coda",
		short: "cap", divisions: "libro|atto",
		words:    "capitolo capitoli cap parte parti prologo epilogo introduzione prefazione postfazione ringraziamenti appendice nota",
		articles: "il lo gli uno di del della dei delle degli e"}),
	"pt": newLanguage(language{chapter: "Capítulo", part: "Parte", of: "de", opening: "Créditos iniciais", closing: "Créditos finais",
		short: "cap", divisions: "livro|ato|acto",
		words:    "capitulo capitulos cap parte partes prologo epilogo introducao prefacio posfacio agradecimentos apendice nota notas creditos",
		articles: "o os as do da dos das um uma e"}),
	"nl": newLanguage(language{chapter: "Hoofdstuk", part: "Deel", of: "van", opening: "Openingstitels", closing: "Aftiteling",
		short: "hfst|hst", divisions: "boek|akte",
		words:    "hoofdstuk hoofdstukken hfst deel delen proloog epiloog inleiding voorwoord nawoord dankwoord bijlage aftiteling",
		articles: "het een van der den"}),
}

// otherLanguage serves the languages without an entry: what has to be written is
// in English, and the names already there stay.
var otherLanguage = newLanguage(language{chapter: "Chapter", part: "Part", of: "of", divisions: "book|act", foreign: true})

// The words for chapter and part in every language above.
const (
	anyChapter = `chapitre|chapter|kapitel|cap[ií]tulo|capitolo|hoofdstuk`
	anyPart    = `partie|part|teil|parte|deel`
	wordEnd    = `(?:\z|[^\p{L}\p{N}_'’])`
)

// languagePatterns read the labels of a title. All are anchored; the first group
// is the text to replace.
type languagePatterns struct {
	chapterLabel, partLabel, division, numbered *regexp.Regexp
	own                                         *regexp.Regexp // "Kapitel 3" in German, not anchored
}

func newLanguage(l language) *language {
	l.structural, l.fillers = maps.Clone(structural), maps.Clone(fillers)
	maps.Copy(l.structural, set(l.words))
	maps.Copy(l.fillers, set(l.articles))

	chapters, parts := anyChapter, anyPart
	if l.foreign {
		chapters, parts = "chapter", "part"
	}
	short := strings.Trim("ch|chap|"+l.short, "|")
	const number = `(\d+|[ivxlc]+)`
	l.patterns = languagePatterns{
		// A Roman numeral needs a space or a dot in front: "chi" and "capi" are words.
		chapterLabel: compile(`^(?i)((?:(?:` + chapters + `) |(?:` + short + `)(?:\. ?| ))` + number +
			`|(?:` + short + `)(\d+))` + wordEnd),
		partLabel: compile(`^(?i)((?:` + parts + `) ` + number + `)` + wordEnd),
		division:  compile(`^(?i)((` + l.divisions + `) ([ivxlc]+))` + wordEnd),
		numbered:  compile(`^((?:` + l.part + ` \d+ – )?` + l.chapter + ` \d+)\s+(\l)`),
	}
	l.patterns.own = compile(`(?i)(?:^|[^\p{L}\p{N}])(?:` + l.chapter + `|` + l.part + `)[ _]+(?:\d+|[ivxlc]+)` + wordEnd)
	return &l
}

// languageOf returns the language of a book: its own when it is written, else
// the fallback, else French.
func languageOf(names ...string) *language {
	for _, name := range names {
		if code := release.LanguageCode(name); code != "" {
			if l, ok := languages[code]; ok {
				return l
			}
			return otherLanguage
		}
	}
	return languages["fr"]
}

// filler reports whether a word means nothing alone. Accents count: the French
// for "tea" must not be taken for "the".
func (l *language) filler(word string) bool { return l.fillers[strings.ToLower(word)] }

func (l *language) french() bool { return l == languages["fr"] }

// labelled counts the names with a word for "chapter" or "part" of this language.
func (l *language) labelled(names []string) int {
	n := 0
	for _, name := range names {
		if l.patterns.own.MatchString(name) {
			n++
		}
	}
	return n
}

// chapterN and partN are the names of last resort.
func (l *language) chapterN(n int) string { return l.chapter + " " + strconv.Itoa(n) }
func (l *language) partN(n int) string    { return l.part + " " + strconv.Itoa(n) }

// labels writes "ch. IV", "Chapitre 4" and the like the way of this language.
func (l *language) labels(s string, st style) string {
	s = replaceLabel(s, l.patterns.chapterLabel, st, func(g []string) (string, string) { return l.chapter, g[2] + g[3] })
	s = replaceLabel(s, l.patterns.partLabel, st, func(g []string) (string, string) { return l.part, g[2] })
	s = replaceLabel(s, l.patterns.division, st, func(g []string) (string, string) { return g[2], g[3] })
	s = l.partLabel(s)
	if m := l.patterns.numbered.FindStringSubmatchIndex(s); m != nil && !linked.MatchString(s[m[4]:]) {
		s = s[:m[3]] + " – " + strings.ToUpper(s[m[4]:m[5]]) + s[m[5]:]
	}
	return s
}

var (
	// linked follows a number that has more to it: "Chapter 1 of 12", "Chapter 1 and 2".
	linked    = compile(`^(?i)(?:` + anyOf + `|et|ou|à|a|au|and|or|to|und|oder|bis|y|o|e|en|tot|al|&) \d`)
	otherWord = compile(`^ \l`)
	// Numerals that are also common words: "ci appartiene", "li ontem", "vi aspetta".
	wordNumerals = set("i ci li vi")
)

// replaceLabel rewrites the word and the number found by re. A number that turns
// out to be a word is left alone, and so is the pronoun of "the part I like".
func replaceLabel(s string, re *regexp.Regexp, st style, read func(groups []string) (word, number string)) string {
	return replaceAt(s, func(s string, i int) (int, string) {
		if !boundary(s, i) {
			return -1, ""
		}
		m := re.FindStringSubmatch(s[i:])
		if m == nil {
			return -1, ""
		}
		end := i + len(m[1])
		word, number := read(m)
		if n := st.numeral(number); n > 0 {
			if (number == "I" || wordNumerals[number]) && otherWord.MatchString(s[end:]) {
				return -1, ""
			}
			number = strconv.Itoa(n)
		} else if hasLetter(number) {
			return -1, ""
		}
		return end, word + " " + number
	})
}
