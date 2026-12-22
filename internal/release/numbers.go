package release

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// All of these apply to normalized text, except tightRange.
var (
	volumeNumber = regexp.MustCompile(`\b(?:` + volumeLabels + `) ?0*(\d{1,2})\b`)
	volumeWord   = regexp.MustCompile(`^(?:` + volumeLabels + `)?0*(\d{1,2})$`)
	volumeLabel  = regexp.MustCompile(`^(?:` + volumeLabels + `)$`)
	lastNumber   = regexp.MustCompile(`[a-z] 0*(\d{1,2})$`)

	// "Partie 2", "2e partie", "deuxieme partie", "part two" and "2 sur 3", the last
	// one without a label: "Tome 2 sur 3" is a volume.
	partNamed = regexp.MustCompile(`\b(?:` + partLabels + `) ?0*(\d{1,2})\b|` +
		`\b(\d{1,2}) ?(?:e|er|re|ere|eme|nd|nde|st|rd|th) (?:partie|part)\b|` +
		`\b(premiere|deuxieme|seconde|troisieme|quatrieme|first|second|third|fourth) (?:partie|part)\b|` +
		`\bpart (one|two|three|four)\b`)
	partOfTotal = regexp.MustCompile(`(\b(?:` + volumeLabels + `) ?)?\b(\d{1,2}) (?:sur|of|von) \d{1,2}\b`)
	ordinals    = map[string]int{
		"premiere": 1, "first": 1, "one": 1, "deuxieme": 2, "seconde": 2, "second": 2, "two": 2,
		"troisieme": 3, "third": 3, "three": 3, "quatrieme": 4, "fourth": 4, "four": 4,
	}

	// Several volumes at once: "Tomes 1 2", "T1 a 3", "Band 1 und Band 2", and on
	// raw titles "T1-3" or "Vol. 1 & 2".
	pluralRange = regexp.MustCompile(`\b(?:tomes|livres|parties|parts|books|volumes|vols|bande|baende|teile|libros|libri|livros|tomos|` +
		`partes|parti|boeken|delen) ?\d{1,3} (?:\w{1,4} )?\d{1,3}\b`)
	wordRange = regexp.MustCompile(`\b(?:` + volumeLabels + `|` + partLabels + `) ?0*(\d{1,2}) (?:a|au|et|and|to|through|bis|und|y|al|e|ao|en|tot) ` +
		`(?:(?:` + volumeLabels + `|` + partLabels + `) ?)?0*(\d{1,2})\b`)
	tightRange = regexp.MustCompile(`(?i)(?:^|` + nonWord + `)(?:` + volumeLabels + `|` + partLabels + `)[ ._#]*0*([0-9]{1,2})(?:[-–—+&]| [&+] )` +
		`(?:(?:` + volumeLabels + `|` + partLabels + `)[ ._]*)?0*([0-9]{1,2})(?:` + nonWord + `|$)`)

	// What follows a number that counts something else than volumes.
	unit = regexp.MustCompile(`(?i)^[ ._]*(?:k|kb|kbs|kbps|kbits?|cds?|h|hrs?|heures?|hours?|min|mn|mo|go|mb|gb)(?:` + nonWord + `|$)`)
)

// partLabels number the parts of one volume.
const partLabels = `partie|part|teil|parte`

// releaseVolume returns the volume number written in a normalized title.
func releaseVolume(normalized string) (int, bool) {
	found := volumeNumber.FindStringSubmatch(normalized)
	if found == nil {
		return 0, false
	}
	return atoi(found[1]), true
}

// atoi reads digits that a pattern has already checked.
func atoi(digits string) int {
	n, _ := strconv.Atoi(digits)
	return n
}

// titleNumber returns the volume number written in the title of a book, with a
// label ("Title, Tome 2") or at the very end ("Title 2"), and 0 without any.
func titleNumber(title string) (number int, labelled bool) {
	normalized := Normalize(title)
	if n, ok := releaseVolume(normalized); ok {
		return n, true
	}
	if len(partsNamed(normalized)) > 0 {
		return 0, false
	}
	found := lastNumber.FindStringSubmatch(Normalize(bracketed.ReplaceAllString(title, " ")))
	if found == nil {
		return 0, false
	}
	return atoi(found[1]), false
}

// partsNamed returns the part numbers written in a normalized title.
func partsNamed(normalized string) []int {
	var parts []int
	for _, found := range partNamed.FindAllStringSubmatch(normalized, -1) {
		for _, s := range found[1:] {
			if n, ok := ordinals[s]; ok {
				parts = append(parts, n)
			} else if s != "" {
				parts = append(parts, atoi(s))
			}
		}
	}
	return parts
}

// isPartOfTotal recognizes "2 sur 3" or "2 of 3".
func isPartOfTotal(normalized string) bool {
	return slices.ContainsFunc(partOfTotal.FindAllStringSubmatch(normalized, -1), func(found []string) bool {
		return found[1] == ""
	})
}

// numberAfterTitle returns the number that follows the last title word, glued to
// it or not, with a label or not: "title 2", "title2", "title t2", "title tome 2".
func (m Matcher) numberAfterTitle(words []string) (int, bool) {
	for i, w := range slices.Backward(words) {
		rest, ok := strings.CutPrefix(w, m.LastWord)
		if !ok || m.LastWord == "" {
			continue
		}
		next := words[i+1:]
		if rest != "" {
			next = append([]string{rest}, next...)
			if !isNumber(rest) {
				continue // a longer word
			}
		}
		if len(next) > 1 && volumeLabel.MatchString(next[0]) {
			next = next[1:]
		}
		if len(next) == 0 {
			return 0, false
		}
		found := volumeWord.FindStringSubmatch(next[0])
		if found == nil || unit.MatchString(strings.Join(next[1:], " ")) {
			return 0, false
		}
		return atoi(found[1]), true
	}
	return 0, false
}

// namesSeveralVolumes recognizes a range or a list of volumes.
func namesSeveralVolumes(title string) bool {
	normalized := Normalize(title)
	return pluralRange.MatchString(normalized) || Ascends(wordRange, normalized) || Ascends(tightRange, title)
}

// Ascends reports whether re finds two numbers in ascending order in s, the second
// one not being a bitrate or a duration. Groups 1 and 2 of re are the numbers.
func Ascends(re *regexp.Regexp, s string) bool {
	for _, loc := range re.FindAllStringSubmatchIndex(s, -1) {
		if atoi(s[loc[2]:loc[3]]) < atoi(s[loc[4]:loc[5]]) && !unit.MatchString(s[loc[5]:]) {
			return true
		}
	}
	return false
}
