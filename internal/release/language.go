package release

import (
	"regexp"
	"slices"
	"strings"
)

// languageNames lists how catalogues and uploaders write a language, in the
// form given by Normalize: its codes, its own name, and its name in the
// languages of the Audible stores.
var languageNames = map[string]string{
	"fr": "fr fra fre french francais franzosisch frances francese truefrench vf vff vfq vfi",
	"en": "en eng english anglais englisch ingles inglese",
	"de": "de deu ger german deutsch allemand aleman tedesco",
	"es": "es spa esp spanish espanol castellano espagnol spanisch spagnolo",
	"it": "it ita italian italiano italien italienisch",
	"pt": "pt por portuguese portugues portugais portugiesisch portoghese",
	"nl": "nl nld dut dutch nederlands neerlandais niederlandisch",
	"ja": "ja jpn japanese japonais japanisch",
	"sv": "sv swe swedish svenska suedois schwedisch",
	"da": "da dan danish dansk danois danisch",
	"pl": "pl pol polish polski polonais polnisch",
	"ru": "ru rus russian russe russisch",
	"hi": "hi hin hindi",
	"no": "no nor nob norwegian norsk norvegien norwegisch",
	"fi": "fi fin finnish suomi finnois finnisch",
	"cs": "cs cze ces czech cesky cestina tcheque tschechisch",
	"hu": "hu hun hungarian magyar hongrois ungarisch",
	"tr": "tr tur turkish turkce turc turkisch",
	"el": "el gre ell greek grec griechisch",
	"ro": "ro rum ron romanian romana roumain rumanisch",
	"uk": "uk ukr ukrainian ukrainien ukrainisch",
	"ar": "ar ara arabic arabe arabisch",
	"he": "he heb hebrew hebreu hebraisch",
	"zh": "zh chi zho chinese mandarin chinois chinesisch",
	"ko": "ko kor korean coreen koreanisch",
	"ca": "ca cat catalan catala katalanisch",
}

var languageCodes = func() map[string]string {
	codes := map[string]string{}
	for code, names := range languageNames {
		for _, name := range strings.Fields(names) {
			codes[name] = code
		}
	}
	return codes
}()

// plainCodes are the short codes that are no word in any language, so that they
// count wherever they stand.
var plainCodes = wordSet("fr vf vff vfq vfi fre eng deu ger ita nld jpn")

// languageMark finds the other short codes, on a raw title. "de", "en" or "es"
// are common words, so they only count where uploaders put them: in brackets, in
// front of the year or of the format, or after the year.
var (
	bracketedMark = regexp.MustCompile(`[\[(] ?([A-Za-z]{2,3})(?:` + nonWord + `|$)`)
	markAfterYear = regexp.MustCompile(`(?:19|20)[0-9]{2}[\])]?[ ._-]+[\[(]?([A-Za-z]{2,3})(?:` + nonWord + `|$)`)
	markBefore    = regexp.MustCompile(nonWord + `([A-Za-z]{2,3})[ ._-]*[\[(]?(?i:mp3|m4b|m4a|aac|flac|[0-9]{2,3} ?kb|(?:19|20)[0-9]{2})`)
	followingCode = regexp.MustCompile(`^ ?[/+&,|-] ?([A-Za-z]{2,3})(?:` + nonWord + `|$)`)
	// Behind a lowercase code: a sentence goes on, or not.
	endOfMark = regexp.MustCompile(`(?i)^ ?(?:$|[\])/+&,|]|[ ._\-\[(]*(?:mp3|m4b|m4a|aac|flac)(?:` + nonWord + `|$))`)
)

// LanguageCode returns the ISO 639-1 code of a language written as a code or a
// name, region aside: "fr" for "fr-FR", "French" or "Français". A name it does
// not know is returned normalized, so that it still equals itself.
func LanguageCode(language string) string {
	name, _, _ := strings.Cut(Normalize(language), " ") // "pt_BR" normalizes to "pt br"
	if code, ok := languageCodes[name]; ok {
		return code
	}
	return name
}

// LanguageOK reports whether the languages written in the release, if any,
// include that of the book. Most releases without a mark are in the language of
// the tracker, so a missing mark says nothing.
func LanguageOK(r Release, b Book) bool {
	want := LanguageCode(b.Language)
	if want == "" {
		return true
	}
	marked := false
	for _, code := range markedLanguages(r.Title, b) {
		if code == want {
			return true
		}
		marked = true
	}
	return !marked
}

// markedLanguages returns the languages written in a release title. Words of the
// book itself are left out: "Le Patient anglais", or the author Tana French.
//
// A name such as "French" settles the matter: next to it, "en" or "de" is more
// likely a word than a code, as in "[en français]".
func markedLanguages(title string, b Book) []string {
	own := ownWords(b)
	words := strings.Fields(Normalize(title))
	var names, codes []string
	for _, w := range words {
		if code, ok := languageCodes[w]; ok && (len(w) > 3 || plainCodes[w]) && !slices.Contains(own, w) {
			names = append(names, code)
		}
	}
	for _, w := range shortCodes(title) {
		// The title of the book may hold the same word, and the mark comes on top.
		if code, ok := languageCodes[w]; ok && count(words, w) > count(own, w) {
			codes = append(codes, code)
		}
	}
	if len(names) > 0 && !slices.ContainsFunc(codes, func(code string) bool { return slices.Contains(names, code) }) {
		return names
	}
	return append(names, codes...)
}

// shortCodes returns the words of a raw title that stand where uploaders put a
// language code, in lowercase.
func shortCodes(title string) []string {
	var found []string
	for i, re := range []*regexp.Regexp{bracketedMark, markAfterYear, markBefore} {
		for _, loc := range re.FindAllStringSubmatchIndex(title, -1) {
			word, rest := title[loc[2]:loc[3]], title[loc[3]:]
			// "Inferno en MP3" is a sentence, "Inferno.EN.MP3" is not.
			sentence := i == 2 || !endOfMark.MatchString(rest)
			if word != strings.ToUpper(word) && sentence {
				continue
			}
			found = append(found, strings.ToLower(word))
			// "[FR/EN]": the next code follows another one instead of a bracket.
			for next := followingCode.FindStringSubmatchIndex(rest); next != nil; next = followingCode.FindStringSubmatchIndex(rest) {
				found = append(found, strings.ToLower(rest[next[2]:next[3]]))
				rest = rest[next[3]:]
			}
		}
	}
	return found
}

func count(words []string, word string) int {
	n := 0
	for _, w := range words {
		if w == word {
			n++
		}
	}
	return n
}
