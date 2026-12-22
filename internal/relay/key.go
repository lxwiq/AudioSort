package relay

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	hidden = "[redacted]"

	// maxKeyRunes is far above the 32 characters of the keys of Prowlarr. It bounds
	// the pattern that hideKey builds.
	maxKeyRunes = 200
)

// hideKey removes the API key of a request from a text about it. A service that
// is not Prowlarr may send the request back, and Go quotes in its errors the
// answers that it cannot read.
func hideKey(text string, r *http.Request) string {
	for _, key := range apiKeys(r) {
		pattern, err := keyPattern(key)
		if err != nil {
			return hidden
		}
		text = pattern.ReplaceAllString(text, hidden)
	}
	return text
}

// apiKeys returns the credentials that a request holds, in every place where
// Prowlarr looks for one.
func apiKeys(r *http.Request) []string {
	var keys []string
	add := func(key string) {
		if key != "" {
			keys = append(keys, key)
		}
	}
	// Not url.ParseQuery, which drops what it cannot read.
	for param := range strings.FieldsFuncSeq(r.URL.RawQuery, func(c rune) bool { return c == '&' || c == ';' }) {
		name, value, _ := strings.Cut(param, "=")
		if name = strings.ToLower(unescape(name)); name == "apikey" || name == "access_token" {
			add(unescape(value))
		}
	}
	for _, value := range r.Header["X-Api-Key"] {
		add(value)
	}
	for _, value := range r.Header["Authorization"] {
		if _, token, ok := strings.Cut(value, " "); ok { // "Bearer x"
			value = token
		}
		add(value)
	}
	return keys
}

func unescape(s string) string {
	if plain, err := url.QueryUnescape(s); err == nil {
		return plain
	}
	return s
}

// keyPattern matches a key whatever the way each of its characters is escaped:
// in a URL (twice, even), in JSON, in a quoted Go string or in HTML.
func keyPattern(key string) (*regexp.Regexp, error) {
	if len([]rune(key)) > maxKeyRunes {
		return nil, fmt.Errorf("key longer than %d characters", maxKeyRunes)
	}
	var b strings.Builder
	b.WriteString(`(?i)`)
	for _, c := range key {
		fmt.Fprintf(&b, `(?:\\*%s|\\+u%04x|\\+x%02x|&#0*%d;|&#x0*%x;|%s|`,
			regexp.QuoteMeta(string(c)), c, c, c, c, regexp.QuoteMeta(html.EscapeString(string(c))))
		if c == ' ' {
			b.WriteString(`\+|%(?:25)*2b|`)
		}
		for _, octet := range []byte(string(c)) {
			fmt.Fprintf(&b, `%%(?:25)*%02x`, octet)
		}
		b.WriteString(`)`)
	}
	return regexp.Compile(b.String())
}
