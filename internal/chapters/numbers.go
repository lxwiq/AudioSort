package chapters

import (
	"slices"
	"strconv"
	"strings"
)

// track is a number in front of a name.
type track struct {
	n      int
	padded bool   // written "01"
	dash   bool   // followed by a dash or a dot
	rest   string // the name without it
}

var (
	leadingNumber = compile(`^\s*([0-9]{1,4})(?:\s*[-–.]\s*|\s+|\z)`)
	gluedNumber   = compile(`^\s*([0-9]{1,4})(\l+)`) // "00Le soir"
	// trackCode is a title that only gives a place: "03", "1-03".
	trackCode = compile(`^[^\p{L}\p{N}]*0*[0-9]{1,3}(?:\s*-\s*0*[0-9]{1,3})?[^\p{L}\p{N}]*\z`)
	// year is a file name that is no track number: "1914".
	year = compile(`^[-–—,:;.' ]*(?:1[0-9]|2[01])[0-9]{2}[-–—,:;.' ]*\z`)
	// ordinals follow a number without being a word: "2nd", "3e", "3D".
	ordinals = set(`st nd rd th er ère re ª º o a e è ème eme ième ieme nde de te d k`)
)

func leading(s string) (track, bool) {
	m, rest := leadingNumber.FindStringSubmatchIndex(s), 0
	if m != nil {
		rest = m[1]
	} else {
		m = gluedNumber.FindStringSubmatchIndex(s)
		if m == nil || ordinals[strings.ToLower(s[m[4]:m[5]])] {
			return track{}, false
		}
		rest = m[4]
	}
	number := s[m[2]:m[3]]
	n, err := strconv.Atoi(number)
	return track{n: n, padded: number[0] == '0' && len(number) > 1, dash: strings.ContainsAny(s[m[3]:rest], "-–."),
		rest: strings.TrimLeft(s[rest:], " :;,")}, err == nil
}

// tracks holds the track numbers taken off each name, from left to right.
type tracks [][]int

// drop takes the track numbers off the names. The numbers in front of the names
// are track numbers when most names have one and they count up. Otherwise they
// belong to the name: "10 Years Later", "1914". In a file name, "01 - " is always
// a track number.
func (t tracks) drop(names []string, titles bool) []string {
	names = slices.Clone(names)
	for {
		var found, certain []track
		var where, certainWhere []int
		for i, name := range names {
			l, ok := leading(name)
			if !ok {
				continue
			}
			found, where = append(found, l), append(where, i)
			if !titles && l.padded && l.dash {
				certain, certainWhere = append(certain, l), append(certainWhere, i)
			}
		}
		if !countUp(found, len(names), titles) {
			found, where = certain, certainWhere
		}
		changed := false
		for k, l := range found {
			if hasLetter(l.rest) || leadsToNumber(l.rest) {
				i := where[k]
				names[i], changed = l.rest, true
				t[i] = append(t[i], l.n)
			}
		}
		if !changed {
			return names
		}
	}
}

func leadsToNumber(s string) bool {
	_, ok := leading(s)
	return ok
}

// countUp reports whether the numbers in front of some of the total names are
// track numbers. The order does not matter: some players sort 10 before 2.
func countUp(found []track, total int, titles bool) bool {
	share, fill := 0.5, 0.6
	if titles {
		share, fill = 0.75, 0.8
	}
	if len(found) < 2 || float64(len(found)) < share*float64(total) {
		return false
	}
	var all, discs, onDisc []int // 312 can be track 12 of disc 3
	padded, more := false, 0
	for _, f := range found {
		all, discs, onDisc = append(all, f.n), append(discs, f.n/100), append(onDisc, f.n%100)
		padded = padded || f.padded
		if leadsToNumber(f.rest) {
			more++
		}
	}
	low := slices.Min(all)
	if low >= 1000 && !padded {
		return false // years
	}
	if low == slices.Max(all) { // the number of the disc or of the volume, before the track
		return more == len(found) && len(found) == total
	}
	return filled(all) >= fill || low > 100 && filled(discs) >= fill && filled(onDisc) >= fill && slices.Min(onDisc) > 0
}

// filled returns how much of the range of the numbers they fill.
func filled(numbers []int) float64 {
	different := make(map[int]bool, len(numbers))
	for _, n := range numbers {
		different[n] = true
	}
	return float64(len(different)) / float64(slices.Max(numbers)-slices.Min(numbers)+1)
}

var (
	loneNumber = compile(`^[^\p{L}\p{N}]*0*([0-9]{1,3})[^\p{L}\p{N}]*\z`)
	markNumber = compile(`^[^\p{L}\p{N}]*([0-9]{1,3})(?:/| (?:` + anyOf + `) )[0-9]+[^\p{L}\p{N}]*\z`)
	partNumber = compile(`^(?i)(?:` + anyPart + `)\s+([0-9]+)(?:\z|[^\p{L}\p{N}_])`)
)

func hasNumber(s string) bool { return strings.ContainsAny(s, "0123456789") }

// number gives "Part N" to the names that say nothing. N is their own number when
// most have one, so that a prologue does not shift the others. The rest get their
// position, or the next number that no other part has.
func (l *language) number(names []string, nameless []int, stripped []string, t tracks) {
	own := func(read func(i int) int) map[int]int {
		numbers, seen := make(map[int]int), make(map[int]bool)
		for _, i := range nameless {
			switch n := read(i); {
			case n < 0:
			case n == 0 || n > 999 || seen[n]:
				return nil // counted from zero, or not a number for each
			default:
				numbers[i], seen[n] = n, true
			}
		}
		if 2*len(numbers) < len(nameless) {
			return nil
		}
		return numbers
	}
	match := func(re interface{ FindStringSubmatch(string) []string }) func(int) int {
		return func(i int) int {
			if m := re.FindStringSubmatch(stripped[i]); m != nil {
				n, _ := strconv.Atoi(m[1])
				return n
			}
			return -1
		}
	}
	var numbers map[int]int
	for _, read := range []func(int) int{
		match(loneNumber), match(markNumber),
		func(i int) int {
			if len(t[i]) == 0 {
				return -1
			}
			return t[i][len(t[i])-1]
		},
		func(i int) int {
			if len(t[i]) == 0 {
				return -1
			}
			return t[i][0]
		},
	} {
		if numbers = own(read); len(numbers) > 0 {
			break
		}
	}

	used := make(map[int]bool)
	for _, name := range names {
		if m := partNumber.FindStringSubmatch(name); m != nil {
			n, _ := strconv.Atoi(m[1])
			used[n] = true
		}
	}
	for _, n := range numbers {
		used[n] = true
	}
	next := 0
	for _, i := range nameless {
		n, ok := numbers[i]
		if !ok {
			n = i + 1
			if used[n] || n <= next {
				for n = next + 1; used[n]; n++ {
				}
			}
			used[n] = true
		}
		names[i], next = l.partN(n), n
	}
}
