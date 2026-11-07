package metadata

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

// normalizeISBN returns raw as a canonical ISBN-13 (digits only). Hyphens and
// spaces are ignored and a valid ISBN-10 is converted to its ISBN-13 form, so
// every source reports the same identifier for the same edition. Anything that
// is not a checksum-valid ISBN yields "".
func normalizeISBN(raw string) string {
	isbn, _ := parseISBN(raw)
	return isbn
}

// parseISBN returns the canonical ISBN-13 for raw and the length of the input
// form (10 or 13), or ("", 0) when raw is not a valid ISBN.
func parseISBN(raw string) (string, int) {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == 'x' || r == 'X':
			b.WriteByte('X')
		case r == '-' || r == ' ' || (r >= '‐' && r <= '―'):
			// separator
		default:
			return "", 0
		}
	}
	s := b.String()

	switch len(s) {
	case 13:
		if validISBN13(s) {
			return s, 13
		}
	case 10:
		if validISBN10(s) {
			isbn13 := "978" + s[:9]
			return isbn13 + string(rune('0'+isbn13CheckDigit(isbn13))), 10
		}
	}
	return "", 0
}

// pickISBN returns the first valid ISBN-13 among candidates, else the first
// valid ISBN-10 (converted to ISBN-13), else "".
func pickISBN(candidates ...string) string {
	fallback := ""
	for _, c := range candidates {
		isbn, form := parseISBN(c)
		switch {
		case form == 13:
			return isbn
		case form == 10 && fallback == "":
			fallback = isbn
		}
	}
	return fallback
}

func validISBN10(s string) bool {
	sum := 0
	for i := 0; i < 10; i++ {
		var d int
		switch {
		case s[i] >= '0' && s[i] <= '9':
			d = int(s[i] - '0')
		case s[i] == 'X' && i == 9:
			d = 10
		default:
			return false
		}
		sum += (10 - i) * d
	}
	return sum%11 == 0
}

func validISBN13(s string) bool {
	for i := 0; i < 13; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return isbn13CheckDigit(s[:12]) == int(s[12]-'0')
}

// isbn13CheckDigit computes the check digit for the first 12 digits of s.
func isbn13CheckDigit(s string) int {
	sum := 0
	for i := 0; i < 12; i++ {
		d := int(s[i] - '0')
		if i%2 == 1 {
			d *= 3
		}
		sum += d
	}
	return (10 - sum%10) % 10
}

// languageAliases maps the language spellings returned by the APIs (ISO 639-2
// bibliographic/terminology codes from Open Library and BookInfo, English names
// from Audible) to ISO 639-1, the form expected by OPF's dc:language.
var languageAliases = map[string]string{
	"eng": "en", "english": "en",
	"fre": "fr", "fra": "fr", "french": "fr", "français": "fr", "francais": "fr",
	"ger": "de", "deu": "de", "german": "de", "deutsch": "de",
	"spa": "es", "spanish": "es", "español": "es", "espanol": "es",
	"ita": "it", "italian": "it", "italiano": "it",
	"por": "pt", "portuguese": "pt",
	"dut": "nl", "nld": "nl", "dutch": "nl",
	"jpn": "ja", "japanese": "ja",
	"chi": "zh", "zho": "zh", "chinese": "zh",
	"rus": "ru", "russian": "ru",
	"swe": "sv", "swedish": "sv",
	"dan": "da", "danish": "da",
	"nor": "no", "norwegian": "no",
	"fin": "fi", "finnish": "fi",
	"pol": "pl", "polish": "pl",
	"kor": "ko", "korean": "ko",
	"ara": "ar", "arabic": "ar",
	"heb": "he", "hebrew": "he",
	"tur": "tr", "turkish": "tr",
	"cat": "ca", "catalan": "ca",
	"lat": "la", "latin": "la",
	"gre": "el", "ell": "el", "greek": "el",
	"cze": "cs", "ces": "cs", "czech": "cs",
	"hun": "hu", "hungarian": "hu",
}

// normalizeLanguage lower-cases a language value and maps known ISO 639-2 codes
// and English language names to ISO 639-1. Unknown values are returned
// lower-cased and trimmed rather than dropped.
func normalizeLanguage(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "_", "-")
	if code, ok := languageAliases[s]; ok {
		return code
	}
	return s
}

// cleanNames trims and collapses whitespace in each name and drops empty and
// duplicate (case-insensitive) entries, preserving order. An empty result is
// nil so an absent list stays absent.
func cleanNames(in []string) []string {
	var out []string
	seen := make(map[string]bool, len(in))
	for _, n := range in {
		n = strings.Join(strings.Fields(n), " ")
		if n == "" {
			continue
		}
		key := strings.ToLower(n)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, n)
	}
	return out
}

// firstNonEmpty returns the first value that is not blank, trimmed.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// googleImageURL upgrades a Google Books image link to https (the API still
// hands out http:// links, which covers then fetch in clear text or fail on
// strict clients) and drops the "edge=curl" page-curl effect.
func googleImageURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	if u.Scheme == "http" {
		u.Scheme = "https"
	}
	if q := u.Query(); q.Get("edge") == "curl" {
		q.Del("edge")
		u.RawQuery = q.Encode()
	}
	return u.String()
}

var (
	// htmlTagRegex matches markup tags and comments only: a "<" must be
	// followed by a letter or "/" so plain-text comparisons such as "a < b"
	// survive.
	htmlTagRegex = regexp.MustCompile(`</?[a-zA-Z][^>]*>|<!--[\s\S]*?-->`)
	// htmlBreakRegex matches tags that end a line or a block of text.
	htmlBreakRegex = regexp.MustCompile(`(?i)<br\s*/?>|</(?:p|div|li|h[1-6])\s*>`)
)

// stripHTML turns an HTML description into plain text: line and block breaks
// become newlines (so paragraphs no longer run together), other tags are
// removed, entities are unescaped and runs of whitespace are collapsed.
func stripHTML(s string) string {
	if s == "" {
		return ""
	}
	s = htmlBreakRegex.ReplaceAllString(s, "\n")
	s = htmlTagRegex.ReplaceAllString(s, "")
	s = html.UnescapeString(s)

	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, line := range lines {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
