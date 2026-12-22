package httpjson

import (
	"bytes"
	"cmp"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxExcerptRunes = 200
	redacted        = "[redacted]"
)

// errorDetail describes an answer whose status is an error.
func errorDetail(resp *http.Response, secrets []string) string {
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		if to, err := resp.Location(); err == nil {
			return "redirected to " + excerpt(to.String(), secrets) + ", check the server URL"
		}
	}
	// A partial read is fine, this is only an excerpt.
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	return excerpt(string(body), secrets)
}

// excerpt makes one short printable line out of any text that does not come from
// this program: an answer, or an error that may quote one. What must stay secret
// goes first, while it is still whole, and the cut comes last.
func excerpt(text string, secrets []string) string {
	s := strings.ToValidUTF8(text[:min(len(text), int(maxErrorBytes))], "")
	s = redact(s, secrets) // as the server escaped them
	s = unescape(s)
	s = redact(s, secrets) // and in plain
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1 // no escape sequence from a server reaches the terminal
		}
		return r
	}, s)
	s = mask(s)
	if runes := []rune(s); len(runes) > maxExcerptRunes {
		return string(runes[:maxExcerptRunes]) + "..."
	}
	return s
}

var (
	escapedSlash = regexp.MustCompile(`\\+/`)
	escapedRune  = regexp.MustCompile(`\\+u([0-9a-fA-F]{4})`)
)

// unescape undoes the escapes of JSON (even JSON inside JSON) and HTML that would
// hide a link or its parameters from mask: "https:\/\/", "\u0026", "&#x2F;".
func unescape(s string) string {
	s = escapedSlash.ReplaceAllString(s, "/")
	s = escapedRune.ReplaceAllStringFunc(s, func(m string) string {
		code, err := strconv.ParseUint(m[len(m)-4:], 16, 32)
		if err != nil {
			return m
		}
		return string(rune(code))
	})
	return html.UnescapeString(s)
}

// These find what gives access to a tracker or to a server without being known
// in advance. They prefer hiding too much: this only shortens an error message.
var (
	magnetLink = regexp.MustCompile(`(?i)magnet(?::|%(?:25)*3a)[^\s"<>]*`)
	// encodedLink is a link inside the parameter of another one.
	encodedLink = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*%(?:25)*3a%(?:25)*2f[^\s"<>]*`)
	plainLink   = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s"<>]*`)
	// parameters are those of a relative link, or what follows a space or a
	// quote in the parameters of a link.
	parameters = regexp.MustCompile(`([?&])[^\s"<>?&=]*=[^\s"<>]*`)
	// credential is a named value: apikey=x, "passkey": "x", Authorization: Bearer x.
	credential = regexp.MustCompile(`(?i)([\w.-]*(?:api[_-]?key|pass[_-]?key|password|passwd|passphrase|token|secret|` +
		`auth[_-]?key|authorization|torrent[_-]?pass|rss[_-]?key|credential|cookie|session)[\w-]*|\b(?:pass|pwd|key|auth|sid))` +
		`(\\*["']?\s*(?:[:=]|%3a|%3d)\s*)` +
		`(?:\[redacted\]|\\+"[^"\\]*|"(?:\\.|[^"\\])*"?|'[^']*'?|(?:(?:bearer|basic|token)\s+)?[^\s"'&,;}\])<>]+)`)
	bearer    = regexp.MustCompile(`(?i)\b(bearer\s+)[^\s"'&,;<>]+`)
	longToken = regexp.MustCompile(`[A-Za-z0-9_-]{20,}`)

	plainHost    = regexp.MustCompile(`(?i)^(?:[a-z0-9.-]+|\[[0-9a-f:.]+\])(?::\d{1,5})?$`)
	plainSegment = regexp.MustCompile(`^(?:[a-z_-]{1,16}|v?\d{1,9})?$`)
)

// mask hides the parameters, credentials and tokens of the links in s, and the
// values named like a credential. The download links of a tracker carry the
// passkey of the user, and those of Prowlarr its API key.
func mask(s string) string {
	s = magnetLink.ReplaceAllString(s, "magnet:"+redacted)
	s = encodedLink.ReplaceAllString(s, redacted)
	s = plainLink.ReplaceAllStringFunc(s, maskLink)
	s = parameters.ReplaceAllString(s, "${1}"+redacted)
	s = credential.ReplaceAllString(s, "${1}${2}"+redacted)
	s = bearer.ReplaceAllString(s, "${1}"+redacted)
	return longToken.ReplaceAllStringFunc(s, func(token string) string {
		if !strings.ContainsAny(token, "0123456789") {
			return token // a long identifier in an error message, not a random token
		}
		return redacted
	})
}

// maskLink keeps the scheme, the host and the plain words and numbers of the
// path, which are enough to recognize a link.
func maskLink(link string) string {
	kept := strings.TrimRight(link, `'),.;:`) // punctuation of the sentence
	tail := link[len(kept):]
	scheme, rest, _ := strings.Cut(kept, "://")

	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	host, rest := rest[:end], rest[end:]
	host = host[strings.LastIndex(host, "@")+1:]
	if host != "" && !plainHost.MatchString(host) || strings.Contains(rest, "@") {
		host = redacted // maybe the start of a password with a slash in it
	}

	path, query := rest, ""
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		path, query = rest[:i], rest[i:i+1]+redacted
	}
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if !plainSegment.MatchString(segment) {
			segments[i] = redacted
		}
	}
	return scheme + "://" + host + strings.Join(segments, "/") + query + tail
}

// redact removes the known secrets from s, also in the forms a server may echo
// them: inside JSON, HTML or a URL.
func redact(s string, secrets []string) string {
	var forms []string
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		forms = append(forms, secret, html.EscapeString(secret), url.QueryEscape(secret), url.PathEscape(secret),
			jsonEscape(secret, false), jsonEscape(secret, true))
	}
	// Longest first: a user name must not cut in two the password it starts.
	slices.SortStableFunc(forms, func(a, b string) int { return cmp.Compare(len(b), len(a)) })

	pairs := make([]string, 0, 2*len(forms))
	for _, form := range forms {
		pairs = append(pairs, form, redacted)
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

// jsonEscape returns s as it appears between the quotes of a JSON string.
func jsonEscape(s string, escapeHTML bool) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(escapeHTML)
	if err := enc.Encode(s); err != nil {
		return s
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(buf.String()), `"`), `"`)
}
