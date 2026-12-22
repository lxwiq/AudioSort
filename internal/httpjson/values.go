package httpjson

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

// Text is a JSON string that a server may also send as null (empty) or as a
// number, whose digits are kept as written ("9.1").
type Text string

func (t *Text) UnmarshalJSON(b []byte) error {
	switch {
	case string(b) == "null":
		*t = ""
		return nil
	case len(b) > 0 && (b[0] == '-' || b[0] >= '0' && b[0] <= '9'):
		*t = Text(b)
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return errors.New("expected a text")
	}
	*t = Text(s)
	return nil
}

// ASIN returns t as an Audible identifier. These are compared from one server to
// another, and a library may hold them in lower case.
func (t Text) ASIN() string { return strings.ToUpper(strings.TrimSpace(string(t))) }

// Number is a JSON number that a server may also send as null (0) or inside a
// string.
type Number float64

func (n *Number) UnmarshalJSON(b []byte) error {
	var t Text
	if err := t.UnmarshalJSON(b); err != nil {
		return errors.New("expected a number")
	}
	s := strings.TrimSpace(string(t))
	if s == "" {
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return errors.New("expected a number")
	}
	*n = Number(f)
	return nil
}

// ParseTime reads the timestamps of these APIs. One without a zone is in UTC,
// and an empty one is the zero time. The error does not quote the value.
func ParseTime(t Text) (time.Time, error) {
	s := strings.TrimSpace(string(t))
	if s == "" {
		return time.Time{}, nil
	}
	if parsed, err := time.Parse(time.RFC3339, s); err == nil {
		return parsed, nil
	}
	parsed, err := time.Parse("2006-01-02T15:04:05", s)
	if err != nil {
		return time.Time{}, errors.New("not a date")
	}
	return parsed, nil
}
