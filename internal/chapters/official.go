package chapters

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// sameMoment is how close two chapter starts are when nothing really moved.
	sameMoment = 1.5
	// nearby is how far a title may move to an official chapter, in seconds.
	nearby = 45
	// sameRecording is the length difference allowed between two copies of the
	// same recording, in seconds. Long books get 0.2 %.
	sameRecording = 60
)

// What came out of the official chapters of a book, as remembered in the state.
const (
	officialApplied = "official chapters in place"
	officialKept    = "current titles say more than the official ones"
	officialRefused = "official chapters left out, no stable titles come of them"
	officialNone    = "no official chapters"
	officialNoASIN  = "no ASIN"
)

var (
	asinPattern  = regexp.MustCompile(`^(?:B0[0-9A-Z]{8}|[0-9]{9}[0-9X])$`)
	genericTitle = compile(`^(?i)(?:(` + anyChapter + `|section)|` + anyPart + `)\s*(\d+)(?:\s*\(\d+/\d+\))?$`)
	trackTitle   = compile(`^(?i)` + trackWord + `\s*\d+(?:[\s\-–—.:,/]+(?:` + trackWord + `\s*)?\d+)*$`)
	foreignLabel = compile(`^(?i)(?:(` + anyChapter + `)|` + anyPart + `)\s+(\d+|[ivxlc]+)(?:\z|[^\p{L}\p{N}_'’])`)
)

const trackWord = `(?:track|piste|plage|spur|titel|nummer|pista|faixa|traccia|spoor|cd|disc|disk|disque|disco|fichier|file)`

// How much a title says about its chapter.
const (
	saysNothing = iota // "Track 3", "CD 1 - 03"
	saysNumber         // "Chapter 3"
	saysMore
)

func says(title string) int {
	title = strings.TrimSpace(title)
	switch {
	case title == "" || trackTitle.MatchString(title):
		return saysNothing
	case genericTitle.MatchString(title):
		return saysNumber
	}
	return saysMore
}

// informative reports whether a title says more than a number.
func informative(title string) bool { return says(title) == saysMore }

func countInformative(list []Chapter) int {
	n := 0
	for _, c := range list {
		if informative(c.Title) {
			n++
		}
	}
	return n
}

// mergeOfficial fits the official chapters to a copy of the book that lasts
// duration seconds. It returns the chapters that the book should have, or nil and
// the reason when the official ones do not apply.
//
// They replace what is there when they say more, or when what is there says
// nothing. When both are only numbers, the present ones stay.
func mergeOfficial(o OfficialChapters, duration float64, current []Chapter, known string, l *language) ([]Chapter, string) {
	if len(o.Chapters) == 0 || o.Inaccurate {
		return nil, officialNone
	}
	intro, gap, ok := alignment(o, duration)
	if !ok {
		return nil, fmt.Sprintf("another recording (%+.0f s)", gap)
	}
	official := l.fit(o.Chapters, intro, duration, known)
	if len(official) < 2 {
		return nil, officialNone
	}
	if sameLayout(official, current) {
		return mergeTitles(official, current), officialApplied
	}
	titles := countInformative(official)
	if !worthless(current, duration) && (2*titles < len(official) || titles <= countInformative(current)) {
		return nil, officialKept
	}
	moveTitles(official, current, duration)
	return official, officialApplied
}

// alignment finds out whether the copy is the original recording, with or
// without the Audible jingles that many releases cut at the start and the end.
func alignment(o OfficialChapters, duration float64) (intro, gap float64, ok bool) {
	runtime := seconds(o.RuntimeMs)
	if runtime == 0 {
		for _, c := range o.Chapters {
			runtime += seconds(c.LengthMs)
		}
	}
	in, out := seconds(o.BrandIntroMs), seconds(o.BrandOutroMs)
	gap = math.Inf(1)
	for _, cut := range [][2]float64{{0, 0}, {in, 0}, {0, out}, {in, out}} {
		if g := duration - (runtime - cut[0] - cut[1]); math.Abs(g) < math.Abs(gap) {
			intro, gap = cut[0], g
		}
	}
	return intro, gap, math.Abs(gap) <= max(sameRecording, 0.002*runtime)
}

// shorter reports whether a copy is so much shorter than the original recording that
// files may be missing. Whoever adds them later relies on the names of the others:
// a copy that is started again would put every renamed file there twice.
func shorter(o OfficialChapters, duration float64) bool {
	if len(o.Chapters) == 0 || duration <= 0 {
		return false
	}
	_, gap, ok := alignment(o, duration)
	return !ok && gap < -0.02*duration
}

func seconds(ms int64) float64 { return float64(ms) / 1000 }

func round(s float64) float64 { return math.Round(s*1000) / 1000 }

// fit moves the official chapters to the times of this copy. Each one lasts until
// the next one starts: some lists have gaps, or a part that holds its chapters.
func (l *language) fit(official []OfficialChapter, intro, duration float64, known string) []Chapter {
	sorted := slices.Clone(official)
	slices.SortStableFunc(sorted, func(a, b OfficialChapter) int {
		// Of two chapters that start together, the shorter one is the real one.
		return cmp.Or(cmp.Compare(a.StartMs, b.StartMs), cmp.Compare(b.LengthMs, a.LengthMs))
	})
	var out []Chapter
	for i, c := range sorted {
		start, end := max(0, seconds(c.StartMs)-intro), duration
		if i+1 < len(sorted) {
			end = min(duration, seconds(sorted[i+1].StartMs)-intro)
		}
		if end-start < 1 {
			continue // the jingle that this copy does not have, or a part title
		}
		out = append(out, Chapter{ID: len(out), Start: round(start), Title: c.Title})
	}
	if len(out) == 0 {
		return nil
	}
	out[0].Start = 0
	titles := make([]string, len(out))
	for i := range out {
		out[i].End = round(duration)
		if i+1 < len(out) {
			out[i].End = out[i+1].Start
		}
		titles[i] = l.translate(strings.TrimSpace(out[i].Title))
		if titles[i] == "" {
			titles[i] = l.chapterN(i + 1)
		}
	}
	titles = l.names(titles, known, true)
	dropShift(titles, l)
	for i := range out {
		out[i].Title = titles[i]
	}
	return out
}

// translate writes the labels of an official title in this language. The store may
// have the edition of another country.
func (l *language) translate(title string) string {
	for _, other := range languages {
		if other.opening != "" && strings.EqualFold(title, other.opening) {
			return cmp.Or(l.opening, "Opening Credits")
		}
		if other.closing != "" && strings.EqualFold(title, other.closing) {
			return cmp.Or(l.closing, "End Credits")
		}
	}
	m := foreignLabel.FindStringSubmatchIndex(title)
	if m == nil || l.foreign {
		return title
	}
	if m[2] >= 0 {
		return l.chapter + " " + title[m[4]:]
	}
	return l.part + " " + title[m[4]:]
}

// dropShift numbers the chapters from 1 when the list counted the credits or the
// foreword that come first: "Foreword, Chapter 2, Chapter 3".
func dropShift(titles []string, l *language) {
	var at []int
	for i, title := range titles {
		m := genericTitle.FindStringSubmatch(title)
		switch {
		case m == nil && len(at) == 0 && !informative(title):
			return
		case m == nil:
		case m[1] == "" || m[2] != strconv.Itoa(i+1):
			return // a part, or a number that is not a position
		default:
			at = append(at, i)
		}
	}
	if len(at) == 0 || at[0] == 0 {
		return
	}
	for n, i := range at {
		titles[i] = l.chapterN(n + 1)
	}
}

// sameLayout reports whether two lists cut the book at the same places.
func sameLayout(a, b []Chapter) bool {
	return slices.EqualFunc(a, b, func(x, y Chapter) bool { return math.Abs(x.Start-y.Start) < nearby })
}

// worthless reports whether chapters can be replaced without a loss: none says
// anything, or they were made for a book that was not complete yet.
func worthless(list []Chapter, duration float64) bool {
	return len(list) < 2 || placeholders(list) || list[len(list)-1].End < duration-sameRecording
}

// placeholders reports whether the titles are those of last resort: "Part N" at
// the place N, or track names.
func placeholders(list []Chapter) bool {
	for i, c := range list {
		if says(c.Title) == saysNothing {
			continue
		}
		if m := genericTitle.FindStringSubmatch(c.Title); m == nil || m[1] != "" || m[2] != strconv.Itoa(i+1) {
			return false
		}
	}
	return true
}

// counted reports whether every title that is only a number has that of its place
// in the list: they then count the credits and the foreword as chapters.
func counted(list []Chapter) bool {
	for i, c := range list {
		if m := genericTitle.FindStringSubmatch(c.Title); m != nil && m[2] != strconv.Itoa(i+1) {
			return false
		}
	}
	return true
}

// mergeTitles gives to the current chapters the official titles that say more.
// When both only have numbers, those that are there stay.
func mergeTitles(official, current []Chapter) []Chapter {
	more := false
	for i, c := range current {
		more = more || informative(official[i].Title) && !informative(c.Title)
	}
	numbers := placeholders(current) || more && counted(current)
	out := slices.Clone(current)
	for i, c := range current {
		title := official[i].Title
		if s := says(c.Title); s < saysMore && (s == saysNothing || numbers || informative(title)) {
			out[i].Title = title
		}
	}
	return out
}

// moveTitles gives the current titles that say something to the official chapters
// they belong to. Each goes to the one it shares the most time with, among those
// that start nearby. A title that the official list already has during that time is
// not moved, or the book would have two prologues in a row.
func moveTitles(official, current []Chapter, duration float64) {
	shared := make([]float64, len(official)) // time shared with the title given so far
	titles := titlesOf(official)
	for i, a := range current {
		if !informative(a.Title) {
			continue
		}
		end := duration
		if i+1 < len(current) {
			end = current[i+1].Start
		}
		if slices.ContainsFunc(official, func(c Chapter) bool {
			return c.Start < end && c.End > a.Start && sameText(a.Title, titles[c.ID])
		}) {
			continue
		}
		best, most := -1, 0.0
		for k, c := range official {
			if s := min(end, c.End) - max(a.Start, c.Start); math.Abs(a.Start-c.Start) < nearby && s > most {
				best, most = k, s
			}
		}
		if best >= 0 && most > shared[best] {
			official[best].Title, shared[best] = a.Title, most
		}
	}
}
