package relay

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"audiosort/internal/release"
)

// Titles are accented, and \b, \w and \d are ASCII-only in Go: with them "Août
// 14" would contain the volume "t 14". The patterns are built from these classes
// instead. A neighbour that must not be removed is captured, see blank.
const (
	nonWord = `[^\pL\pN_]`
	before  = `(?:^|` + nonWord + `)`
	after   = `(?:` + nonWord + `|$)`
	digit   = `\p{Nd}`
)

// The noise of the catalogue titles, which no release name repeats. These
// patterns expect single spaces, or runs of them.
var (
	// "(French Edition)", "[Unabridged]"
	bracketed = regexp.MustCompile(` *[(\[][^)\]]{0,80}[)\]]`)
	// "Jane Doe - translator"
	credit = regexp.MustCompile(`(?i)( *)[-–—] *(?:translator|traducteur|traductrice|traduction|editor|éditeur|` +
		`übersetzer(?:in)?|traductora?|traduttore|traduttrice|tradutora?|vertaler)(` + nonWord + `|$)`)
	// "The title: A Novel". The author often comes next, and is kept.
	genre = regexp.MustCompile(`(?i)( *)[-–—:] +(?:a novel|a thriller|ein roman|ein thriller|una novela|un romanzo|um romance|een roman|een thriller)` +
		`(` + nonWord + `|$)`)
	// " - Prix Goncourt 2026", " : Un roman de..."
	tagline = regexp.MustCompile(`(?i) +[-–—:] +(?:prix|spin[ -]?off|un thriller|une enqu[êe]te|un roman|par l'aut|adapt[ée]|le roman|la s[ée]rie)` +
		`(?:` + nonWord + `.*)?$`)
	// "The title. 22 rules to...", but not after an initial ("R.R. Martin").
	firstSentence = regexp.MustCompile(`^(.+?\pL{3})\. +[` + digit + `A-ZÉÈÀ]`)

	// "The title Vol. 3": this point ends an abbreviation, not a sentence.
	abbreviation = regexp.MustCompile(`(?i)` + before + `(?:tome|vol|part|teil|band|deel|parte|tomo|libro|livro)\. +` + digit + `$`)

	// "Tome 01", "- T.1", "(Vol. 3)", "Band 2"
	volume = regexp.MustCompile(`(?i)(?: *[-–—:,(] *| +|(^|` + nonWord + `))` +
		`(?:tome|t|vol(?:ume)?|livre|book|partie|part|episode|ep|n°|no|bk|band|bd|teil|folge|libro|livro|tomo|parte|deel|boek)\.? *0*` + digit + `{1,3}(?:\)|(` + nonWord + `|$))`)
	loneNumber = regexp.MustCompile(`(^|[^\pL\pN_'])0*` + digit + `{1,3}([^\pL\pN_']|$)`)

	spaces       = regexp.MustCompile(`[\s\v\x{85}\pZ]+`)
	danglingMark = regexp.MustCompile(`[-–—:,](?: |$)`)
	realWord     = regexp.MustCompile(`\pL{3,}`)
)

// What the name of a release tells about its content.
var (
	audioHint = regexp.MustCompile(`(?i)mp3|m4b|m4a|(?:^|\PL)aac(?:\PL|$)|flac|ogg|opus|kbps|audio|h(?:ö|oe)rbuch|luisterboek|` + before + `lu par` + after)
	// Whole words only: "l'immobilier" is not a mobi, nor "republique" an epub. For
	// the same reason "Isaac" is no AAC above.
	notAudio = regexp.MustCompile(`(?i)\[bd\]|` + before + `(?:cb[rz]|comics?|kindle)` + after +
		`|(?:^|[^\pL\pN])(?:epubs?|pdfs?|mobi|azw|ebooks?)[0-9]?(?:[^\pL\pN]|$)`)
)

// What tells a pack of several volumes. ReadMeABook ranks the results by itself,
// so a doubtful release is shown: a pack among the results costs less than the
// right book missing from them. Ranges are checked with release.Ascends.
var (
	// The words that always mean a pack. Not release.IsPack: it also refuses parts
	// of one book and story boxes, which this relay does not judge.
	packWord = regexp.MustCompile(`(?i)int[ée]grales?(?:\PL|$)|\[TO[0-9]+[ ._]TO[0-9]+\]|` + before + `(?:pack|` +
		`box[ ._-]?set|omnibus|collected[ ._-]+works|gesamtausgabe|sammelband|obras?[ ._-]+completas?|` +
		`opere[ ._-]+complete|verzameld[ ._-]+werk|` +
		`[0-9]{1,2}[ ._-]?(?:books|b(?:ä|ae|a)nde|libros|libri|livros|boeken)` +
		`)` + after)
	// "Version intégrale" is one unabridged book.
	unabridged = regexp.MustCompile(`(?i)` + before + `(?:versione?|lecture|lettura|text[eo]|testo|[ée]dition|edizione|audiolibro|livre[ ._-]?audio)` +
		`[ ._(\[-]*int[ée]grale?`)

	volumeRanges = []*regexp.Regexp{
		// "Tomes 1 à 5", "Tomes 1-5"
		regexp.MustCompile(`(?i)` + before + `tomes[ ._-]*([0-9]{1,2})[ ._-]*(?:à|au?|-)[ ._-]*([0-9]{1,2})(?:[^0-9]|$)`),
		// "Tome 1 à 5", "Tome 1-5", but the 12 of "Tome 1 - 12 ..." may start a title.
		regexp.MustCompile(`(?i)` + before + `tome[ ._-]*([0-9]{1,2})(?:[ ._-]*(?:à|au?)[ ._-]*|-)([0-9]{1,2})(?:[^0-9]|$)`),
		// "T01-T05"
		regexp.MustCompile(`(?i)` + before + `TO?([0-9]{1,2})[ ._-]*(?:-|à|a)[ ._-]*TO?([0-9]{1,2})(?:[^0-9]|$)`),
		// "Books 1-5", "Bände 1 bis 3"
		regexp.MustCompile(`(?i)` + before + `(?:books|vols|b(?:ä|ae|a)nde|teile|folgen|libros|libri|livros|tomos|boeken|delen)[ ._-]*` +
			`([0-9]{1,2})[^0-9]{1,5}([0-9]{1,2})` + after),
		// "Band 1-3", "Teil 1 und 2"
		regexp.MustCompile(`(?i)` + before + `(?:band|teil|folge)[ ._-]*([0-9]{1,2})(?:-|[ ._]*(?:bis|und)[ ._]*)([0-9]{1,2})` + after),
	}

	// "La série complète" is a pack, or one audio drama in several episodes.
	wholeSeries = regexp.MustCompile(`(?i)` + before + `(?:s[ée]rie[ ._-]+compl[èe]te|complete[ ._-]+(?:series|saga|collection|works))` + after)

	packWanted = regexp.MustCompile(`(?i)int[ée]grale|` + before + `(?:tomes|pack)` + after)
)

// variants returns the searches to make for a query: the query itself, then
// without the noise of catalogue titles, then without the volume number, which
// releases write in many ways ("Tome 01", "T1", "1"). ReadMeABook recognises the
// right volume in the results by itself.
//
// Trackers limit the number of searches per minute, so a variant that would only
// change the punctuation is left out.
func variants(query string) []string {
	base := withoutNoise(query)
	out := []string{query}
	for _, v := range []string{base, blank(loneNumber, blank(volume, base))} {
		v = strings.Trim(singleSpaces(danglingMark.ReplaceAllString(v, " ")), " -–—:,")
		// Variants are made by removing text only: two of them are the same search
		// when they have the same number of letters and digits.
		if realWord.MatchString(v) && countWordRunes(v) < countWordRunes(out[len(out)-1]) {
			out = append(out, v)
		}
	}
	return out
}

func withoutNoise(query string) string {
	s := blank(genre, blank(credit, singleSpaces(query)))
	s = bracketed.ReplaceAllString(s, " ")
	s = tagline.ReplaceAllString(s, "")
	if m := firstSentence.FindStringSubmatch(s); m != nil && !abbreviation.MatchString(m[0]) && len(realWord.FindAllString(m[1], 2)) == 2 {
		s = m[1]
	}
	return strings.Trim(singleSpaces(s), " -–—:,.")
}

// blank replaces every match of re with a space, but keeps the neighbours of the
// removed text, captured by group 1 on its left and group 2 on its right: RE2
// cannot look around without consuming. The search resumes at the right
// neighbour, which may also be the left one of the next match.
func blank(re *regexp.Regexp, s string) string {
	var b strings.Builder
	for {
		m := re.FindStringSubmatchIndex(s)
		if m == nil {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:m[0]])
		if m[2] >= 0 {
			b.WriteString(s[m[2]:m[3]])
		}
		b.WriteByte(' ')
		if m[4] >= 0 {
			s = s[m[4]:]
		} else {
			s = s[m[1]:]
		}
	}
}

// singleSpaces also turns the no-break spaces of French titles into plain ones.
func singleSpaces(s string) string { return spaces.ReplaceAllString(s, " ") }

func countWordRunes(s string) int {
	n := 0
	for _, r := range s {
		if r == '_' || unicode.In(r, unicode.L, unicode.N) {
			n++
		}
	}
	return n
}

// isPack reports whether a release holds several volumes.
func isPack(title string) bool {
	return packWord.MatchString(unabridged.ReplaceAllString(title, " ")) ||
		slices.ContainsFunc(volumeRanges, func(re *regexp.Regexp) bool { return release.Ascends(re, title) })
}

// isWholeSeries reports whether a release may hold all the volumes of a series.
// Only a search for one of the volumes makes it a pack.
func isWholeSeries(title string) bool {
	return wholeSeries.MatchString(title) && !namesVolume(title)
}

// wantsPack reports whether a query asks for several volumes: with one of the
// words, or because the book itself has the name of a pack ("Tome 1-2").
func wantsPack(query string) bool {
	return packWanted.MatchString(query) || wholeSeries.MatchString(query) || isPack(query)
}

// namesVolume reports whether a title or a query has a volume number with its
// label.
func namesVolume(s string) bool { return volume.MatchString(singleSpaces(s)) }

// minAudioBytes is well under the size of an audiobook and above that of most
// e-books, whatever their name says.
const minAudioBytes = 20_000_000

// isAudio reports whether a release found among the books of all kinds is an
// audiobook.
func isAudio(title string, size float64) bool {
	return size >= minAudioBytes && audioHint.MatchString(title) && !notAudio.MatchString(title)
}
