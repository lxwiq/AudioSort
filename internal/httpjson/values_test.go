package httpjson

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestText(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{`"9.1"`, "9.1", true},
		{`9.1`, "9.1", true},
		{`3`, "3", true},
		{`-1`, "-1", true},
		{`null`, "", true},
		{`""`, "", true},
		{`"L\u00e9a"`, "Léa", true},
		{`true`, "", false},
		{`{"a":1}`, "", false},
		{`["a"]`, "", false},
	}
	for _, tt := range tests {
		got := Text("before")
		err := json.Unmarshal([]byte(tt.in), &got)
		if (err == nil) != tt.ok || (tt.ok && string(got) != tt.want) {
			t.Errorf("Text(%s) = %q, %v", tt.in, got, err)
		}
	}
}

func TestNumber(t *testing.T) {
	tests := []struct {
		in   string
		want float64
		ok   bool
	}{
		{`4`, 4, true},
		{`4.5`, 4.5, true},
		{`"4.5"`, 4.5, true},
		{`null`, 0, true},
		{`""`, 0, true},
		{`"many"`, 0, false},
		{`"NaN"`, 0, false},
		{`"Inf"`, 0, false},
		{`true`, 0, false},
		{`[1]`, 0, false},
	}
	for _, tt := range tests {
		got := Number(7)
		err := json.Unmarshal([]byte(tt.in), &got)
		if (err == nil) != tt.ok || (tt.ok && float64(got) != tt.want) {
			t.Errorf("Number(%s) = %v, %v", tt.in, got, err)
		}
	}
}

func TestParseTime(t *testing.T) {
	want := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	for _, in := range []Text{"2026-03-04T05:06:07Z", "2026-03-04T06:06:07+01:00", "2026-03-04T05:06:07"} {
		if got, err := ParseTime(in); err != nil || !got.Equal(want) {
			t.Errorf("ParseTime(%q) = %v, %v", in, got, err)
		}
	}
	if got, err := ParseTime("2026-03-04T05:06:07.890Z"); err != nil || got.Sub(want) != 890*time.Millisecond {
		t.Errorf("fractional seconds: %v, %v", got, err)
	}
	if got, err := ParseTime(""); err != nil || !got.IsZero() {
		t.Errorf("empty: %v, %v", got, err)
	}
	if _, err := ParseTime("yesterday"); err == nil || strings.Contains(err.Error(), "yesterday") {
		t.Errorf("invalid time: %v", err)
	}
}

func TestASIN(t *testing.T) {
	for in, want := range map[Text]string{" b0test000x\n": "B0TEST000X", "B0TEST0001": "B0TEST0001", "": ""} {
		if got := in.ASIN(); got != want {
			t.Errorf("ASIN(%q) = %q, want %q", in, got, want)
		}
	}
}
