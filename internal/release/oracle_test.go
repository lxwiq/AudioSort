package release

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// oracle holds reference decisions computed by the scripts this package was
// ported from, on a real library. That data is private, so the file stays out of
// the repository and is named by AUDIOSORT_ORACLE.
//
// "want" and "fixed" are the scripts with two corrections, which this package
// must reproduce exactly: a word of another volume disqualifies a release
// wherever it stands (the scripts missed it before the first title word), and
// typographic punctuation separates words (the scripts glued them). On top of
// that, this package accepts a few releases thanks to their volume number, and
// refuses more of them: every decision that differs must have one of the reasons
// given by stricter. "search" and "match" are the scripts without any correction
// and with the first one only, to count what each changes.
type oracle struct {
	Titles  []string `json:"titles"`
	Books   []Book   `json:"books"`
	Series  []Series `json:"series"`
	Strings []struct {
		In         string   `json:"in"`
		Normalized string   `json:"normalized"`
		Words      []string `json:"words"`
		Series     string   `json:"series"`
		Clean      []string `json:"clean"`
		Pack       bool     `json:"pack"`
		Original   bool     `json:"original"` // same without the corrections
	} `json:"strings"`
	BookFuncs []struct {
		Part         int      `json:"part"`
		Authors      []string `json:"authors"`
		SearchAuthor string   `json:"searchAuthor"`
		SearchTitle  string   `json:"searchTitle"`
	} `json:"bookFuncs"`
	Modes map[string]struct {
		Matchers []*Matcher `json:"matchers"`
		// Indexes of the titles accepted for each book.
		Search [][]int `json:"search"`
		Match  [][]int `json:"match"`
		Fixed  [][]int `json:"fixed"`
		// FixedSearch has the second correction only: a wider net than Fixed.
		FixedSearch [][]int `json:"fixedSearch"`
	} `json:"modes"`
	Grid        [][2]int64 `json:"grid"`     // size, minutes
	Duration    []string   `json:"duration"` // per title, a 0 or 1 per grid entry
	VolumeBooks []int      `json:"volumeBooks"`
	Volume      []string   `json:"volume"` // per volume book, a 0 or 1 per title
	Identify    []struct {
		Book   int   `json:"book"`
		Title  int   `json:"title"`
		Size   int64 `json:"size"`
		Want   bool  `json:"want"`
		Search bool  `json:"search"`
		Match  bool  `json:"match"`
	} `json:"identify"`
	Best []struct {
		Book     int       `json:"book"`
		Releases []Release `json:"releases"`
		Taken    []string  `json:"taken"`
		Want     int       `json:"want"` // index in Releases, -1 for none
		Search   int       `json:"search"`
		Match    int       `json:"match"`
	} `json:"best"`

	seriesByASIN map[string]*Series
}

func loadOracle(t *testing.T) *oracle {
	t.Helper()
	path := os.Getenv("AUDIOSORT_ORACLE")
	if path == "" {
		t.Skip("AUDIOSORT_ORACLE is not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	o := &oracle{seriesByASIN: map[string]*Series{}}
	if err := json.Unmarshal(data, o); err != nil {
		t.Fatal(err)
	}
	for i := range o.Series {
		o.seriesByASIN[o.Series[i].ASIN] = &o.Series[i]
	}
	return o
}

// matcher builds the matcher of a book the way each command does: "complete"
// compares it with the French volumes only, "latest" with every volume.
func (o *oracle) matcher(b Book, mode string) (Matcher, bool) {
	s := o.seriesByASIN[b.SeriesASIN]
	if s == nil {
		return NewMatcher(b, "", nil)
	}
	var siblings []string
	for _, other := range s.Books {
		french := slices.Contains([]string{"français", "francais", "french", "fr"}, strings.ToLower(other.Language))
		if other.ASIN != b.ASIN && (french || mode == "latest") {
			siblings = append(siblings, other.Title)
		}
	}
	return NewMatcher(b, SeriesName(s.Title), siblings)
}

// otherLanguages finds the words this package knows and the scripts did not: they
// were written for French releases.
var otherLanguages = regexp.MustCompile(`(?i)\bbook ?\d|\bcomplete (collection|series|saga|works)\b`)

// ordinalPart finds the parts that the scripts did not read in a book title.
var ordinalPart = regexp.MustCompile(`(?i)(premi[èe]re|seconde|deuxi[èe]me|troisi[èe]me) partie`)

// ported gives m the words of the scripts and turns off what they did not have.
func ported(m Matcher, ref *Matcher) Matcher {
	m.Volume, m.Number, m.CheckVolume = 0, 0, false
	m.Anchors, m.Forbidden = ref.Anchors, ref.Forbidden
	return m
}

// portedPack is the IsPack of the scripts.
var portedPack = regexp.MustCompile(`\bintegrale?s?\b|\bpack\b|\btomes? \d+ (a|au) \d+\b|\bt\d+ (a |au )?t\d+\b|` +
	`\b\d+ tomes\b|\b\d+ volumes\b|\blunii\b|\bconteuse\b`)

// stricter says why this package refuses a release that the scripts accepted, ""
// when it has no reason to.
func stricter(m Matcher, ref *Matcher, r Release, b Book) string {
	normalized := Normalize(r.Title)
	words := strings.Fields(normalized)
	named := func(list []string) bool {
		return slices.ContainsFunc(list, func(w string) bool { return slices.Contains(words, w) })
	}
	switch {
	case len(m.Required) == 0:
		return "title too short to be confirmed"
	case !named(m.Anchors):
		return "author or series not confirmed"
	case !named(ref.Forbidden) && named(m.Forbidden):
		return "short word of another volume"
	case len(partsNamed(normalized)) > 0 && !m.matchPart(words):
		return "part"
	case IsPack(r.Title) && !portedPack.MatchString(normalized):
		return "several volumes"
	case isCollectionFor(r, b):
		return "collection"
	case isAbridgedFor(r, b):
		return "abridged"
	case isPartOfTotal(normalized):
		return "one of several"
	case !m.VolumeOK(r, b):
		return "volume number"
	}
	return ""
}

// tally counts the decisions that differ, by reason, and shows one of each.
type tally struct {
	mu      sync.Mutex
	count   map[string]int
	example map[string]string
}

func (c *tally) add(reason, book, release string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.count == nil {
		c.count, c.example = map[string]int{}, map[string]string{}
	}
	c.count[reason]++
	c.example[reason] += fmt.Sprintf("\n      %q <- %q", book, release)
}

func (c *tally) log(t *testing.T) {
	for reason, n := range c.count {
		t.Logf("%d by %s", n, reason)
		if os.Getenv("AUDIOSORT_ORACLE_EXAMPLES") != "" {
			t.Log(c.example[reason])
		}
	}
}

func TestOracle(t *testing.T) {
	o := loadOracle(t)
	t.Run("strings", o.testStrings)
	t.Run("books", o.testBooks)
	for mode := range o.Modes {
		t.Run("match "+mode, func(t *testing.T) { o.testMatch(t, mode) })
	}
	t.Run("duration", o.testDuration)
	t.Run("volume", o.testVolume)
	t.Run("identify", o.testIdentify)
	t.Run("best", o.testBest)
}

func (o *oracle) testStrings(t *testing.T) {
	changed := 0
	var packs tally
	defer packs.log(t)
	for _, s := range o.Strings {
		if otherLanguages.MatchString(s.In) {
			continue
		}
		withVolume, withoutVolume := CleanTitle(s.In)
		if got := Normalize(s.In); got != s.Normalized {
			t.Errorf("Normalize(%q) = %q, want %q", s.In, got, s.Normalized)
		}
		if got := Words(s.In); !slices.Equal(got, s.Words) {
			t.Errorf("Words(%q) = %q, want %q", s.In, got, s.Words)
		}
		if got := SeriesName(s.In); got != s.Series {
			t.Errorf("SeriesName(%q) = %q, want %q", s.In, got, s.Series)
		}
		if got := []string{withVolume, withoutVolume}; !slices.Equal(got, s.Clean) {
			t.Errorf("CleanTitle(%q) = %q, want %q", s.In, got, s.Clean)
		}
		if got := portedPack.MatchString(Normalize(s.In)); got != s.Pack {
			t.Errorf("IsPack(%q) = %v, want %v", s.In, got, s.Pack)
		}
		if got := IsPack(s.In); got != s.Pack {
			packs.add(fmt.Sprintf("pack %v", got), "", s.In)
		}
		if !s.Original {
			changed++
		}
	}
	t.Logf("%d strings, %d read differently because of their punctuation", len(o.Strings), changed)
}

func (o *oracle) testBooks(t *testing.T) {
	for i, want := range o.BookFuncs {
		b := o.Books[i]
		if got := partNumber(b); got != want.Part && !strings.Contains(b.SeriesPart, ".5") && !ordinalPart.MatchString(b.Title) {
			t.Errorf("partNumber(%q, volume %q) = %d, want %d", b.Title, b.SeriesPart, got, want.Part)
		}
		if got := authorWords(b); !slices.Equal(got, want.Authors) {
			t.Errorf("authorWords(%q) = %q, want %q", b.Author, got, want.Authors)
		}
		if got := SearchAuthor(b); got != want.SearchAuthor {
			t.Errorf("SearchAuthor(%q) = %q, want %q", b.Author, got, want.SearchAuthor)
		}
		if got := SearchTitle(b); got != want.SearchTitle {
			t.Errorf("SearchTitle(%q) = %q, want %q", b.Title, got, want.SearchTitle)
		}
	}
}

func (o *oracle) testMatch(t *testing.T, mode string) {
	want := o.Modes[mode]
	titles := make([][]string, len(o.Titles)) // normalized once: millions of pairs
	for i, title := range o.Titles {
		titles[i] = strings.Fields(Normalize(title))
	}
	got := make([][]int, len(o.Books))
	var wg sync.WaitGroup
	var changes tally
	for worker := range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := worker; i < len(o.Books); i += runtime.GOMAXPROCS(0) {
				b, ref := o.Books[i], want.Matchers[i]
				m, ok := o.matcher(b, mode)
				if ref == nil {
					if ok {
						t.Errorf("NewMatcher(%q) = %+v, want none", b.Title, m)
					}
					continue
				}
				if ok && !sameMatcher(m, *ref) && !ordinalPart.MatchString(b.Title) {
					t.Errorf("NewMatcher(%q) = %+v, want %+v", b.Title, m, ref)
				}
				old := *ref
				if ok {
					old = ported(m, ref)
				}
				for j, words := range titles {
					if ref.Part == 0 && len(partsNamed(strings.Join(words, " "))) > 0 {
						old.Number = partsNamed(strings.Join(words, " "))[0] // the scripts ignored the part
					} else {
						old.Number = 0
					}
					match := old.matchWords(words)
					if match {
						got[i] = append(got[i], j)
					}
					now := ok && m.matchWords(words)
					if now == match {
						continue
					}
					reason := "volume number, accepted"
					if match {
						reason = stricter(m, ref, Release{Title: o.Titles[j]}, b)
					} else if !slices.Contains(want.FixedSearch[i], j) {
						reason = ""
					}
					if reason == "" {
						t.Errorf("%q: %q goes from %v to %v", b.Title, o.Titles[j], match, now)
					}
					changes.add(reason, b.Title, o.Titles[j])
				}
			}
		})
	}
	wg.Wait()
	changes.log(t)

	var accepted, misplaced, punctuation int
	for i := range o.Books {
		accepted += len(got[i])
		if !slices.Equal(got[i], want.Fixed[i]) {
			t.Errorf("%q matches titles %v, want %v", o.Books[i].Title, got[i], want.Fixed[i])
		}
		misplaced += countDiff(want.Search[i], want.Match[i])
		punctuation += countDiff(want.Match[i], want.Fixed[i])
	}
	t.Logf("%d decisions, %d accepted; the scripts differ on %d for a misplaced word, %d for punctuation",
		len(o.Books)*len(o.Titles), accepted, misplaced, punctuation)
}

// sameMatcher compares a matcher with that of the scripts, which confirmed titles
// with more words and refused fewer.
func sameMatcher(m, ref Matcher) bool {
	in := func(list []string) func(string) bool {
		return func(w string) bool { return !slices.Contains(list, w) }
	}
	return slices.Equal(m.Required, ref.Required) && !slices.ContainsFunc(ref.Forbidden, in(m.Forbidden)) &&
		(m.Part == ref.Part && (ref.Part == 0 || m.LastWord == ref.LastWord) || ref.Part > maxOtherPart)
}

// countDiff counts the values that are in only one of two lists.
func countDiff(a, b []int) int {
	n := 0
	for _, v := range a {
		if !slices.Contains(b, v) {
			n++
		}
	}
	for _, v := range b {
		if !slices.Contains(a, v) {
			n++
		}
	}
	return n
}

func (o *oracle) testDuration(t *testing.T) {
	for i, want := range o.Duration {
		for j, g := range o.Grid {
			r := Release{Title: o.Titles[i], Size: g[0]}
			if got := DurationOK(r, int(g[1])); got != (want[j] == '1') {
				t.Errorf("DurationOK(%q, %d bytes, %d min) = %v", r.Title, g[0], g[1], got)
			}
		}
	}
	t.Logf("%d decisions", len(o.Duration)*len(o.Grid))
}

func (o *oracle) testVolume(t *testing.T) {
	for i, want := range o.Volume {
		b := o.Books[o.VolumeBooks[i]]
		for j, title := range o.Titles {
			if got := (Matcher{CheckVolume: true}).VolumeOK(Release{Title: title}, b); got != (want[j] == '1') {
				t.Errorf("VolumeOK(%q, volume %q) = %v", title, b.SeriesPart, got)
			}
		}
	}
	t.Logf("%d decisions", len(o.Volume)*len(o.Titles))
}

func (o *oracle) testIdentify(t *testing.T) {
	var accepted, misplaced, punctuation int
	var changes tally
	for _, c := range o.Identify {
		b, r := o.Books[c.Book], Release{Title: o.Titles[c.Title], Size: c.Size}
		o.checkLanguage(t, r, b)
		b.Language = "" // the scripts did not read it
		_, got := Identify(r, b, o.seriesByASIN[b.SeriesASIN])
		if got != c.Want {
			reason := ""
			m, _ := o.matcher(b, "latest")
			ref := o.Modes["latest"].Matchers[c.Book]
			if s := o.seriesByASIN[b.SeriesASIN]; s != nil && len(s.Books) == 0 {
				m.CheckVolume = true
			}
			if !got {
				reason = stricter(m, ref, r, b)
			} else if ref != nil && !ported(m, ref).Match(r.Title) {
				reason = "volume number, accepted"
			} else if m.Number != 0 && b.SeriesPart == "" {
				reason = "number of the title, accepted"
			}
			if reason == "" {
				t.Errorf("Identify(%q, %d bytes, %q) = %v, want %v", r.Title, r.Size, b.Title, got, c.Want)
			}
			changes.add(reason, b.Title, r.Title)
		}
		if got {
			accepted++
		}
		if c.Search != c.Match {
			misplaced++
		}
		if c.Match != c.Want {
			punctuation++
		}
	}
	changes.log(t)
	t.Logf("%d decisions, %d accepted; the scripts differ on %d for a misplaced word, %d for punctuation",
		len(o.Identify), accepted, misplaced, punctuation)
}

// checkLanguage relies on the reference releases being all French.
func (o *oracle) checkLanguage(t *testing.T, r Release, b Book) {
	t.Helper()
	if LanguageCode(b.Language) == "fr" && !LanguageOK(r, b) {
		t.Errorf("LanguageOK(%q) = false for the French book %q", r.Title, b.Title)
	}
}

func (o *oracle) testBest(t *testing.T) {
	var found, misplaced, punctuation int
	var changes tally
	for _, c := range o.Best {
		b := o.Books[c.Book]
		m, _ := o.matcher(b, "complete") // the zero matcher matches nothing
		ref := o.Modes["complete"].Matchers[c.Book]
		b.Language = "" // the scripts did not read it
		taken := map[string]bool{}
		for _, title := range c.Taken {
			taken[title] = true
		}
		got, ok := Best(c.Releases, m, b, 3, taken)
		var want Release
		if c.Want >= 0 {
			want = c.Releases[c.Want]
			found++
		}
		if ok != (c.Want >= 0) || got.Title != want.Title || got.Size != want.Size {
			// Either the choice of the scripts is now refused, or a better one is not.
			reason := ""
			if c.Want >= 0 {
				reason = stricter(m, ref, want, b)
			}
			if reason == "" && ok && ref != nil && !ported(m, ref).Match(got.Title) {
				reason = "volume number, accepted"
			} else if reason == "" && ok && m.Number != 0 && b.SeriesPart == "" {
				reason = "number of the title, accepted"
			}
			if reason == "" {
				t.Errorf("Best for %q = %q (%v), want %q", b.Title, got.Title, ok, want.Title)
			}
			changes.add(reason, b.Title, want.Title+" => "+got.Title)
		}
		if c.Search != c.Match {
			misplaced++
		}
		if c.Match != c.Want {
			punctuation++
		}
	}
	changes.log(t)
	t.Logf("%d choices, %d found; the scripts differ on %d for a misplaced word, %d for punctuation",
		len(o.Best), found, misplaced, punctuation)
}
