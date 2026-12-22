package release

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Raw titles are accented, and \b, \w, \W and \s are ASCII-only in Go: with
// them "Forêt 12" would contain the volume marker "t 12". The patterns
// applied to raw text are built from these classes instead.
const (
	wordChar = `\pL\pN_`
	nonWord  = `[^` + wordChar + `]`
	space    = `[\s\pZ]`
	brackets = `[(\[][^)\]]*[)\]]`

	// volumeLabels are the words in front of a volume number. "part" and its
	// translations are not among them: they number the parts of one volume.
	volumeLabels = `t|tome|vol|volume|livre|book|bk|band|bd|folge|libro|livro|tomo|deel|boek`
)

var (
	ligatures = strings.NewReplacer("œ", "oe", "Œ", "OE", "æ", "ae")

	bracketed      = regexp.MustCompile(brackets)
	spacedBrackets = regexp.MustCompile(space + `*` + brackets)
	languageSuffix = regexp.MustCompile(`(?i)` + space + `*[\[(](?:french|fr|édition française|edition francaise)[^\])]*[\])]`)
	translatorMark = regexp.MustCompile(`(?i)[-—–]` + space + `*(?:tradu|transl).*$`)
	otherRole      = regexp.MustCompile(`(?i)tradu|transl|editor|publish|product`)
	releaseGroup   = regexp.MustCompile(`-[A-Za-z0-9]{2,12}$`)
	dotsAndUnders  = strings.NewReplacer(".", " ", "_", " ")
	numberedWord   = wholeWords(`(?:` + volumeLabels + `|partie|part|teil|parte|n)` + space + `*\p{Nd}+`)
	volumeMark     = wholeWords(`(?:` + volumeLabels + `)` + space + `?\p{Nd}+`)
	year           = wholeWords(`(?:19|20)[0-9]{2}`)
	releaseJunk    = wholeWords(`fr|french|truefrench|vf|vff|mp3|m4b|m4a|aac|flac|ogg|opus|cbr|vbr|[0-9]{2,3} ?kbps|kbps|kb|s|notag|audiobook|livre ?audio|lu par|integrale|unabridged|web|ebook|` +
		`eng|ger|ita|h(?:ö|oe)rbuch|ungek(?:ü|ue)rzt|audiolibro|luisterboek`)
	uninformative = wordSet(`le la les l un une des de du d et a au aux en the of and tome t vol volume livre partie
		part french edition version francaise integrale roman saga cycle serie episode chapitre dans pour par sur avec
		qui que est son ses mon ton nos vos leur leurs ce cet cette il elle s n ou ne pas plus to in on an is book
		unabridged`)
)

// foreignArticles are the articles and small words that uninformative lacks, by
// language. They stay in the titles, because "die" or "as" are real words in other
// languages, but they do not make a title say more than the name of its series.
var foreignArticles = map[string]map[string]bool{
	"de": wordSet("die der das dem den ein eine einer eines einem einen und von vom zu zum zur im am"),
	"es": wordSet("el los las una uno unos unas del al y con por para lo"),
	"it": wordSet("il lo gli uno una di del dello della dei degli delle nel nella per con ed"),
	"pt": wordSet("os as um uma uns umas do da dos das em no na nos nas com por"),
	"nl": wordSet("de het een van der den en op met te"),
}

func isForeignArticle(w string) bool {
	for _, articles := range foreignArticles {
		if articles[w] {
			return true
		}
	}
	return false
}

// particles are the small words of family names, too common to name an author.
var particles = wordSet("von van der den dem des del della dello dei degli dos das les los las zur zum ter ten vom and und")

// nameSuffixes follow a last name.
var nameSuffixes = wordSet("junior senior iii phd")

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
}

// wholeWords compiles a case-insensitive pattern that only matches between
// word boundaries, for use with blankWords. RE2 has no lookaround, so the
// neighbouring characters are part of the match and group 1 is the word itself.
func wholeWords(pattern string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(?:^|` + nonWord + `)(` + pattern + `)(?:` + nonWord + `|$)`)
}

// blankWords replaces every match of a wholeWords pattern with a space. Each
// search resumes right after the previous word, not after its right neighbour,
// because that neighbour is also the left boundary of the next word.
func blankWords(re *regexp.Regexp, s string) string {
	var b strings.Builder
	for {
		loc := re.FindStringSubmatchIndex(s)
		if loc == nil {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:loc[2]])
		b.WriteByte(' ')
		s = s[loc[3]:]
	}
}

// Normalize reduces s to lowercase ASCII words ([a-z0-9]) separated by single
// spaces, the form in which titles are compared. Accents are removed and
// anything between words, typographic apostrophes and dashes included, is a
// separator: "L’Été" and "L.Ete" are the same title. Letters with no ASCII
// decomposition (such as "ø") are dropped.
func Normalize(s string) string {
	var b strings.Builder
	pending := false
	for _, r := range norm.NFKD.String(ligatures.Replace(s)) {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if pending && b.Len() > 0 {
				b.WriteByte(' ')
			}
			pending = false
			b.WriteRune(r)
		// Modifier letters (Lm) are there for U+02BC, a letter that looks like
		// an apostrophe and is used as one.
		case r < utf8.RuneSelf || unicode.In(r, unicode.P, unicode.S, unicode.Z, unicode.Lm):
			pending = true
		}
	}
	return b.String()
}

// Words returns the distinct words of a title that help recognise it, in order:
// no bracketed text, no volume number, no article or generic word ("volume",
// "saga"...), none of exclude.
func Words(s string, exclude ...string) []string {
	s = bracketed.ReplaceAllString(s, " ")
	s = blankWords(numberedWord, s)
	var words []string
	for _, w := range strings.Fields(Normalize(s)) {
		if len(w) > 1 && !uninformative[w] && !isNumber(w) && !slices.Contains(exclude, w) && !slices.Contains(words, w) {
			words = append(words, w)
		}
	}
	return words
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// SeriesName strips the edition language Audible appends to a series title
// ("The Tower [French Edition]") and capitalises the first letter.
func SeriesName(s string) string {
	s = strings.Trim(languageSuffix.ReplaceAllString(s, ""), " -–")
	first, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return ""
	}
	return string(unicode.ToUpper(first)) + s[size:]
}

// CleanTitle turns a release title into catalogue search queries by removing
// the year, language, format and release group. withoutVolume also loses the
// volume number, which the catalogue often lacks.
func CleanTitle(releaseTitle string) (withVolume, withoutVolume string) {
	s := releaseTitle
	if !strings.Contains(s, " ") { // elsewhere "-Word" may belong to the title
		s = releaseGroup.ReplaceAllString(s, "")
	}
	s = bracketed.ReplaceAllString(s, " ")
	s = dotsAndUnders.Replace(s)
	s = blankWords(year, s)
	s = tidy(blankWords(releaseJunk, s))
	return s, tidy(blankWords(volumeMark, s))
}

// tidy collapses spaces and trims leftover dashes.
func tidy(s string) string {
	return strings.Trim(strings.Join(strings.Fields(s), " "), " -–")
}

// SearchAuthor is the author to send with a tracker search: the first one only,
// without a "- translator" mention.
func SearchAuthor(b Book) string {
	first, _, _ := strings.Cut(b.Author, ",")
	return strings.TrimSpace(translatorMark.ReplaceAllString(first, ""))
}

// SearchTitle is the title to send with a tracker search, without the bracketed
// edition notes that no release repeats.
func SearchTitle(b Book) string {
	return strings.TrimSpace(spacedBrackets.ReplaceAllString(b.Title, ""))
}

// authorWords returns the words of the authors, leaving out the translators and
// publishers listed with them.
func authorWords(b Book) []string {
	var words []string
	for author := range strings.SplitSeq(b.Author, ",") {
		if otherRole.MatchString(author) {
			continue
		}
		for _, w := range strings.Fields(Normalize(author)) {
			if len(w) > 2 {
				words = append(words, w)
			}
		}
	}
	return words
}

// nameWords are the authorWords that can tell an author from another: all but the
// particles, or the last names only.
func nameWords(b Book, lastNames bool) []string {
	var words []string
	for author := range strings.SplitSeq(b.Author, ",") {
		names := slices.DeleteFunc(authorWords(Book{Author: author}), func(w string) bool { return particles[w] || nameSuffixes[w] })
		if lastNames && len(names) > 1 {
			names = names[len(names)-1:]
		}
		words = append(words, names...)
	}
	return words
}
