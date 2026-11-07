package metadata

import (
	"reflect"
	"testing"
)

func TestNormalizeISBN(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"9780441172719", "9780441172719"},
		{"978-0-441-17271-9", "9780441172719"},
		{"978 0 441 17271 9", "9780441172719"},
		{"0441172717", "9780441172719"},    // ISBN-10 -> ISBN-13
		{"0-8044-2957-X", "9780804429573"}, // ISBN-10 with X check digit
		{"080442957x", "9780804429573"},
		{"9780441172710", ""}, // bad ISBN-13 checksum
		{"0441172718", ""},    // bad ISBN-10 checksum
		{"X441172717", ""},    // X only allowed as the last ISBN-10 digit
		{"97804411727", ""},   // wrong length
		{"ISBN9780441172719", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := normalizeISBN(tt.in); got != tt.want {
			t.Errorf("normalizeISBN(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestPickISBN(t *testing.T) {
	tests := []struct {
		in   []string
		want string
	}{
		{[]string{"junk", "080442957X", "9780441172719"}, "9780441172719"}, // a native ISBN-13 wins over an earlier ISBN-10
		{[]string{"junk", "0441172717", "080442957X"}, "9780441172719"},    // else the first valid ISBN-10
		{[]string{"junk", ""}, ""},
		{nil, ""},
	}
	for _, tt := range tests {
		if got := pickISBN(tt.in...); got != tt.want {
			t.Errorf("pickISBN(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestNormalizeLanguage(t *testing.T) {
	tests := map[string]string{
		"eng":     "en",
		"English": "en",
		" FRE ":   "fr",
		"fra":     "fr",
		"french":  "fr",
		"ger":     "de",
		"en":      "en",
		"en_US":   "en-us",
		"pt-BR":   "pt-br",
		"klingon": "klingon",
		"":        "",
	}
	for in, want := range tests {
		if got := normalizeLanguage(in); got != want {
			t.Errorf("normalizeLanguage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanNames(t *testing.T) {
	got := cleanNames([]string{" Frank  Herbert ", "", "  ", "frank herbert", "Brian Herbert"})
	want := []string{"Frank Herbert", "Brian Herbert"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("cleanNames() = %q, want %q", got, want)
	}
	if got := cleanNames([]string{"", " "}); got != nil {
		t.Errorf("cleanNames(blank) = %q, want nil", got)
	}
	if got := cleanNames(nil); got != nil {
		t.Errorf("cleanNames(nil) = %q, want nil", got)
	}
}

func TestStripHTML(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"paragraphs do not run together", "<p>First.</p><p>Second.</p>", "First.\nSecond."},
		{"line breaks", "Line one<br>Line two<BR/>three<br />four", "Line one\nLine two\nthree\nfour"},
		{"inline tags", "Set on <b>Arrakis</b> and <i>Caladan</i>.", "Set on Arrakis and Caladan."},
		{"entities", "Tom &amp; Jerry &quot;quoted&quot; &#39;x&#39; caf&eacute;&nbsp;noir", `Tom & Jerry "quoted" 'x' café noir`},
		{"plain comparison survives", "5 < 6 and 7 > 3", "5 < 6 and 7 > 3"},
		{"comment", "<!-- generated -->Text", "Text"},
		{"escaped markup stays text", "&lt;b&gt;literal&lt;/b&gt;", "<b>literal</b>"},
		{"whitespace collapsed", "  lots   of\n\n\t space  ", "lots of\nspace"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripHTML(tt.in); got != tt.want {
				t.Errorf("stripHTML(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestGoogleImageURL(t *testing.T) {
	tests := map[string]string{
		"http://books.google.com/books/content?id=abc&printsec=frontcover&img=1&zoom=1&edge=curl&source=gbs_api": "https://books.google.com/books/content?id=abc&img=1&printsec=frontcover&source=gbs_api&zoom=1",
		"https://books.google.com/books/content?id=abc&zoom=1":                                                   "https://books.google.com/books/content?id=abc&zoom=1",
		"": "",
	}
	for in, want := range tests {
		if got := googleImageURL(in); got != want {
			t.Errorf("googleImageURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLargestImage(t *testing.T) {
	tests := []struct {
		name   string
		images map[string]string
		want   string
	}{
		{"largest numeric key", map[string]string{"500": "a", "1024": "b", "252": "c"}, "b"},
		{"blank largest is skipped", map[string]string{"500": "a", "2400": " "}, "a"},
		{"non-numeric fallback", map[string]string{"zz": "z", "aa": "a"}, "a"},
		{"empty", nil, ""},
	}
	for _, tt := range tests {
		if got := largestImage(tt.images); got != tt.want {
			t.Errorf("%s: largestImage() = %q, want %q", tt.name, got, tt.want)
		}
	}
}
