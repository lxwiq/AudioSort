package relay

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"testing"
)

// A reason explains why this package reads a string differently from the Python
// relay. Each one is written apart from the patterns that it explains.
type reason struct {
	why   string
	where *regexp.Regexp
}

const (
	otherVolume = `(?:bk|band|bd|teil|folge|libro|livro|tomo|parte|deel|boek)`
	packWords   = `(?:box.?set|omnibus|collected.works|gesamtausgabe|sammelband|obras?.completas?|opere.complete|verzameld.werk)`
	range99     = `[ ._-]*[0-9]{1,2}(?:-|[^0-9]{1,5})[0-9]{1,2}`
)

func because(why, where string) reason { return reason{why, regexp.MustCompile(`(?i)` + where)} }

// reasons lists the accepted differences by function and by direction: a reason
// to show a release is none to hide it.
var reasons = map[string][]reason{
	"variants": {
		because("volume label of another language", before+otherVolume+`\.? *0*[0-9]`),
		because("translator in another language", `- *übersetzer`),
		because("the point of \"Vol.\" does not end a sentence", before+`(?:vol|tome|part|parte|tomo)\.[\s\pZ]+`+digit),
	},
	"wantsPack true": {
		because("the book is itself a range of volumes", before+`(?:tomes?|to?)`+range99),
		because("the book is itself a range of volumes", before+`to?[0-9]{1,2}[ ._-]*[-àa][ ._-]*to?[0-9]`),
		because("asks for a whole series", `s[ée]rie.compl[èe]te|complete.(?:series|collection|works|saga)`),
	},
	"isPack true": {
		because("pack in another language", before+packWords),
	},
	"isPack false": {
		because("unabridged, not a complete series", `(?:version|texte|lecture|édition|livre.?audio)[ ._(\[-]*int[ée]grale`),
		because("\"intégralement\", or a longer word", `int[ée]grales?\pL`),
		because("a dash with spaces around may start the title", before+`tome[ ._-]*[0-9]{1,2}[ ._-]*-[ ._-]*[0-9]`),
		because("a bitrate or a duration", `[0-9]{2,3}[ ._-]*(?:kbps|k|h|heures)`),
		because("digits of another script", `[^\P{Nd}0-9]`),
	},
	// Only matters when the query has a volume number, see merge.
	"isWholeSeries true": {
		because("may hold the volume that is asked", `s[ée]rie.compl[èe]te|complete.(?:series|collection|works|saga)`),
	},
	"isAudio false": {
		because("\"aac\" is inside another word", `\pLaac|aac\pL`),
	},
	"isAudio true": {
		because("the word for an e-book is inside another word", `(?:[\pL\pN](?:epub|pdf|mobi|azw|ebook)|(?:epub|pdf|mobi|azw|ebook)[\pL\pN])`),
		because("audiobook in another language", `h(?:ö|oe)rbuch|luisterboek`),
	},
}

var volumeRange = regexp.MustCompile(`(?i)` + before + `to?(?:mes?)?[ ._-]*([0-9]{1,2})[ ._-]*(?:à|au?|-)[ ._-]*(?:to?)?([0-9]{1,2})`)

// descends reports whether a range of volumes goes from a number to a smaller one
// or to itself.
func descends(in string) bool {
	for _, m := range volumeRange.FindAllStringSubmatch(in, -1) {
		first, _ := strconv.Atoi(m[1])
		if last, _ := strconv.Atoi(m[2]); first >= last {
			return true
		}
	}
	return false
}

func explain(name, in string) string {
	for _, r := range reasons[name] {
		if r.where.MatchString(in) {
			return r.why
		}
	}
	if name == "isPack false" && descends(in) {
		return "the numbers do not ascend"
	}
	return ""
}

// TestOracle compares this package with the decisions of the Python relay it was
// ported from, on real titles. That data is private, so the file stays out of the
// repository and is named by AUDIOSORT_RELAY_ORACLE.
func TestOracle(t *testing.T) {
	path := os.Getenv("AUDIOSORT_RELAY_ORACLE")
	if path == "" {
		t.Skip("AUDIOSORT_RELAY_ORACLE is not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var oracle struct {
		Queries []struct {
			Kind string   `json:"kind"` // real or invented
			In   string   `json:"in"`
			Base string   `json:"base"`
			Want []string `json:"want"`
			Pack bool     `json:"pack"`
		} `json:"queries"`
		Sizes    []float64 `json:"sizes"`
		Releases []struct {
			Kind  string `json:"kind"`
			In    string `json:"in"`
			Pack  bool   `json:"pack"`
			Audio []bool `json:"audio"` // one per size
		} `json:"releases"`
	}
	if err := json.Unmarshal(data, &oracle); err != nil {
		t.Fatal(err)
	}
	if len(oracle.Queries) == 0 || len(oracle.Releases) == 0 {
		t.Fatal("the reference file is empty")
	}

	counts := map[string]int{}
	check := func(name, kind, in string, got, want any) {
		if reflect.DeepEqual(got, want) {
			return
		}
		key := name
		if b, ok := got.(bool); ok {
			key = fmt.Sprint(name, " ", b)
		}
		why := explain(key, in)
		if why == "" {
			t.Errorf("%s(%q) = %q, want %q", name, in, fmt.Sprint(got), fmt.Sprint(want))
			return
		}
		counts[key+": "+why]++
		if kind != "invented" {
			t.Logf("%s(%q) = %q, was %q: %s", name, in, fmt.Sprint(got), fmt.Sprint(want), why)
		}
	}
	for _, q := range oracle.Queries {
		check("variants", q.Kind, q.In, withoutNoise(q.In), q.Base)
		check("variants", q.Kind, q.In, variants(q.In), q.Want)
		check("wantsPack", q.Kind, q.In, wantsPack(q.In), q.Pack)
	}
	for _, r := range oracle.Releases {
		check("isPack", r.Kind, r.In, isPack(r.In), r.Pack)
		check("isWholeSeries", r.Kind, r.In, isWholeSeries(r.In), false)
		for i, size := range oracle.Sizes {
			check("isAudio", r.Kind, r.In, isAudio(r.In, size), r.Audio[i])
		}
	}
	for _, why := range slices.Sorted(maps.Keys(counts)) {
		t.Logf("%6d %s", counts[why], why)
	}
	t.Logf("%d queries, %d releases", len(oracle.Queries), len(oracle.Releases))
}
