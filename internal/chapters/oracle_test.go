package chapters

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// oracle holds the answers of the original implementation. It is made from a
// real library, so it stays out of the repository.
type oracle struct {
	Calls []struct {
		Kind   string
		Files  []string
		Known  string
		French bool // the original wrote French names in English books
		Suffix bool // numbered copies: the names of files
		Out    []string
	}
	Fold    [][2]string
	Roman   [][2]any
	Classes map[string][][2]rune
}

func readOracle(t *testing.T) oracle {
	t.Helper()
	file := os.Getenv("AUDIOSORT_CHAPTERS_ORACLE")
	if file == "" {
		t.Skip("AUDIOSORT_CHAPTERS_ORACLE is not set")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var o oracle
	if err := json.Unmarshal(data, &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestOracleWords(t *testing.T) {
	o := readOracle(t)
	for name, is := range map[string]func(rune) bool{"word": isWord, "digit": unicode.IsDigit, "space": isSpace} {
		re := compile(`^\` + name[:1] + `$`)
		want := make(map[rune]bool)
		for _, r := range o.Classes[name] {
			for c := r[0]; c <= r[1]; c++ {
				want[c] = true
			}
		}
		for c := rune(0); c <= unicode.MaxRune; c++ {
			if c >= 0xD800 && c < 0xE000 {
				continue
			}
			if is(c) != want[c] || re.MatchString(string(c)) != want[c] {
				t.Fatalf("%s %U: got %v and %v, want %v", name, c, is(c), re.MatchString(string(c)), want[c])
			}
		}
	}
	for _, c := range o.Fold {
		if got := fold(c[0]); got != c[1] {
			t.Fatalf("fold(%q) = %q, want %q", c[0], got, c[1])
		}
	}
	for _, c := range o.Roman {
		if got := roman(c[0].(string)); got != int(c[1].(float64)) {
			t.Fatalf("roman(%q) = %d, want %v", c[0], got, c[1])
		}
	}
}

// TestOracleNames compares whole lists. The original has rules that damage names,
// so every difference must have one of the reasons of stricter, and they are
// counted: a change that touches many names shows.
func TestOracleNames(t *testing.T) {
	o := readOracle(t)
	differences := &tally{count: make(map[string]int), example: make(map[string]string)}
	names, unexplained := 0, 0
	compare := func(kind, known string, in, got, want []string) {
		for i := range got {
			names++
			want := mark(want[i]) // it read "(1 sur 2)" in a file name as two words
			if got[i] == want {
				continue
			}
			example := kind + ", known " + known + ": " + in[i] + " gives " + got[i] + ", not " + want
			reason := stricter(in[i], got[i], want, known, kind == "titles")
			if reason == "" {
				if unexplained++; unexplained <= 25 {
					t.Errorf("no reason: %s", example)
				}
				continue
			}
			differences.add(kind+": "+reason, example)
		}
	}
	for _, c := range o.Calls {
		if !c.French || !c.Suffix {
			continue
		}
		// The original passed titles off as file names ("title.x"), which loses what
		// is before a slash.
		titles, plain := make([]string, len(c.Files)), true
		for i, f := range c.Files {
			titles[i] = strings.TrimSuffix(f, ".x")
			plain = plain && !strings.Contains(f, "/") && strings.Trim(titles[i], ".") != ""
		}
		switch {
		case c.Kind != "real-titles":
			compare("files", c.Known, c.Files, Names(c.Files, Options{Known: c.Known}), c.Out)
		case plain:
			compare("titles", c.Known, titles, Names(titles, Options{Known: c.Known, Titles: true}), c.Out)
		}
	}
	t.Logf("%d names, %d differences without a reason", names, unexplained)
	differences.log(t)
}

// TestOracleTwice cleans the names of a real library twice, as titles and as files,
// in every language: the second pass must find nothing to do. What a first run
// writes is read again as a title, and as the name of a file.
func TestOracleTwice(t *testing.T) {
	o := readOracle(t)
	for at, code := range []string{"fr", "en", "de", "es", "it", "pt", "nl"} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			lists := 0
			for i, c := range o.Calls {
				if i%7 != at || slices.ContainsFunc(c.Files, func(f string) bool { return strings.Contains(f, "/") }) {
					continue
				}
				titles := make([]string, len(c.Files))
				for i, f := range c.Files {
					titles[i] = strings.TrimSuffix(f, ".x")
				}
				stable(t, languages[code], titles, c.Known, code)
				lists++
			}
			t.Logf("%d lists", lists)
		})
	}
}

// tally counts the differences by reason, with one example of each.
type tally struct {
	count   map[string]int
	example map[string]string
}

func (a *tally) add(reason, example string) {
	if a.count[reason]++; a.count[reason] == 1 {
		a.example[reason] = example
	}
}

// log shows the counts. The examples are private, so they need another variable.
func (a *tally) log(t *testing.T) {
	t.Helper()
	reasons := make([]string, 0, len(a.count))
	for reason := range a.count {
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	for _, reason := range reasons {
		t.Logf("%6d %s", a.count[reason], reason)
		if os.Getenv("AUDIOSORT_CHAPTERS_EXAMPLES") != "" {
			t.Logf("       %s", a.example[reason])
		}
	}
}

var (
	partLabelOf     = regexp.MustCompile(`^Partie ([0-9]+)$`)
	numbersOf       = regexp.MustCompile(`[0-9]+`)
	gluedLetter     = regexp.MustCompile(`^[0-9]+[A-Za-z](?:[^A-Za-z]|$)`)
	letterAndNumber = regexp.MustCompile(`^P ?[0-9]`)
	englishPartOf   = regexp.MustCompile(`(?i)^p(?:ar)?t [0-9]`)
)

// stricter returns why a name is not what the original made of it, or nothing.
func stricter(in, got, want, known string, title bool) string {
	in = strings.TrimSpace(in)
	if title && sameText(in, got) {
		return "a title stays as it is when in doubt"
	}
	if title { // titles that are the same stay the same
		if want = lastMark.ReplaceAllString(want, ""); want == got {
			return "titles that are the same stay the same"
		}
	}
	if lastMark.MatchString(want) && !lastMark.MatchString(stem(in)) {
		want, got = lastMark.ReplaceAllString(want, ""), lastMark.ReplaceAllString(got, "")
		if want == got {
			return "only files that follow each other are parts of one chapter"
		}
	}
	gotWords, wantWords := foldedWords(got), foldedWords(want)
	ours, theirs := partLabelOf.FindStringSubmatch(got), partLabelOf.FindStringSubmatch(want)
	switch {
	case lastMark.MatchString(got) && lastMark.MatchString(stem(in)):
		return "the mark of a part stays whole"
	case ours != nil && theirs != nil && slices.ContainsFunc(numbersOf.FindAllString(in, -1), func(n string) bool {
		return strings.TrimLeft(n, "0") == ours[1]
	}):
		return "a part keeps its own number"
	case ours != nil && theirs != nil:
		return "a position that has moved, or a number that another part has"
	case englishPartOf.MatchString(want) && strings.HasPrefix(got, "Partie"):
		return "the English label of a part is translated"
	case strings.Join(gotWords, "") == strings.Join(wantWords, ""):
		return "only the case, the punctuation or an apostrophe"
	case gluedLetter.MatchString(stem(in)):
		return "a letter right after a number belongs to it"
	case strings.HasPrefix(want, "Partie") && letterAndNumber.MatchString(got):
		return "P 53 is not always part 53"
	case theirs != nil:
		return "a name that says something is not replaced by a number"
	case subsequence(wantWords, gotWords):
		return "a word that may belong to the title is kept"
	}
	return ""
}

func foldedWords(s string) []string {
	var out []string
	for _, t := range tokenize(s) {
		if t.word && t.key != "_" {
			out = append(out, strings.TrimLeft(t.key, "0"))
		}
	}
	return out
}

// subsequence reports whether all of short is in long, in the same order.
func subsequence(short, long []string) bool {
	for _, w := range long {
		if len(short) > 0 && w == short[0] {
			short = short[1:]
		}
	}
	return len(short) == 0
}
