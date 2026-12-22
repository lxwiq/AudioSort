package core

import "testing"

func TestCleanQuery(t *testing.T) {
	for input, want := range map[string]string{
		"Dune":                                 "Dune",
		"Frank_Herbert_-_Dune":                 "Frank Herbert - Dune",
		"Dune [Unabridged] (2007)":             "Dune",
		"Dune mp3 128kbps":                     "Dune",
		"Dune - 64 kb/s M4B":                   "Dune",
		"The Hobbit 320k FLAC":                 "The Hobbit",
		"  Foundation   and   Empire  ":        "Foundation and Empire",
		"- Leading and trailing dashes -":      "Leading and trailing dashes",
		"Harry Potter (Book 1) [MP3] 2001 ogg": "Harry Potter 2001",
	} {
		if got := cleanQuery(input); got != want {
			t.Errorf("cleanQuery(%q) = %q, want %q", input, got, want)
		}
	}
}

func BenchmarkCleanQuery(b *testing.B) {
	for b.Loop() {
		cleanQuery("Frank_Herbert_-_Dune [Unabridged] (2007) 128kbps MP3")
	}
}
