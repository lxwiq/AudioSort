package metadata

import (
	"context"
	"reflect"
	"testing"
)

func TestGoogleBooks_ParseRobustness(t *testing.T) {
	srv := newJSONServer(t, map[string]string{"/volumes": `{
	  "items": [
	    {"volumeInfo": {
	      "title": "  Dune ",
	      "authors": ["  Frank  Herbert ", "", "Frank Herbert"],
	      "description": "<p>Set on <b>Arrakis</b>.</p><p>Tom &amp; Jerry&#39;s &quot;spice&quot;.</p>",
	      "language": "EN",
	      "industryIdentifiers": [
	        {"type": "OTHER", "identifier": "UOM:39015047494339"},
	        {"type": "ISBN_10", "identifier": "0441172717"}
	      ],
	      "imageLinks": {
	        "smallThumbnail": "http://books.google.com/books/content?id=x&zoom=5",
	        "thumbnail": "http://books.google.com/books/content?id=x&zoom=1&edge=curl",
	        "extraLarge": "http://books.google.com/books/content?id=x&zoom=6&edge=curl"
	      }
	    }},
	    {"volumeInfo": {
	      "title": "Sparse", "authors": null, "categories": null,
	      "imageLinks": {"smallThumbnail": "http://books.google.com/s.jpg"},
	      "industryIdentifiers": [{"type": "ISBN_13", "identifier": "not-an-isbn"}]
	    }},
	    {"volumeInfo": null},
	    {}
	  ]
	}`})
	g := NewGoogleBooks(srv.Client())
	g.baseURL = srv.URL

	books, err := g.Search(context.Background(), "dune")
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(books) != 4 {
		t.Fatalf("expected 4 books (null entries must not fail decoding), got %d", len(books))
	}

	b := books[0]
	if b.Title != "Dune" {
		t.Errorf("title = %q", b.Title)
	}
	if !reflect.DeepEqual(b.Authors, []string{"Frank Herbert"}) {
		t.Errorf("authors = %q, want trimmed, de-duplicated, no blanks", b.Authors)
	}
	if want := "Set on Arrakis.\nTom & Jerry's \"spice\"."; b.Summary != want {
		t.Errorf("summary = %q, want %q", b.Summary, want)
	}
	if b.Language != "en" {
		t.Errorf("language = %q, want en", b.Language)
	}
	if b.ISBN != "9780441172719" {
		t.Errorf("isbn = %q, want the ISBN-10 normalized to ISBN-13", b.ISBN)
	}
	if want := "https://books.google.com/books/content?id=x&zoom=6"; b.CoverURL != want {
		t.Errorf("cover = %q, want largest image over https without edge=curl (%q)", b.CoverURL, want)
	}

	s := books[1]
	if s.Authors != nil || s.Genres != nil || s.ISBN != "" {
		t.Errorf("sparse entry: authors=%q genres=%q isbn=%q", s.Authors, s.Genres, s.ISBN)
	}
	if s.CoverURL != "https://books.google.com/s.jpg" {
		t.Errorf("sparse entry cover = %q, want smallThumbnail fallback over https", s.CoverURL)
	}
}

func TestOpenLibrary_ParseRobustness(t *testing.T) {
	srv := newJSONServer(t, map[string]string{"/search.json": `{
	  "docs": [
	    {"title": "Dune", "author_name": ["Frank Herbert", "Frank Herbert"],
	     "publisher": ["", "Chilton Books"], "language": ["eng", "fre"],
	     "subject": ["a", "b", "", "c", "d", "e", "f"],
	     "isbn": ["junk", "0441172717", "9780441172719"]},
	    {"title": "No data", "author_name": null, "publisher": [], "language": null,
	     "cover_i": null, "first_publish_year": null, "isbn": null}
	  ]
	}`})
	o := NewOpenLibrary(srv.Client()).WithPreferredLanguage("en")
	o.baseURL = srv.URL

	books, err := o.Search(context.Background(), "dune")
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(books) != 2 {
		t.Fatalf("expected 2 books, got %d", len(books))
	}

	b := books[0]
	if !reflect.DeepEqual(b.Authors, []string{"Frank Herbert"}) {
		t.Errorf("authors = %q, want de-duplicated", b.Authors)
	}
	if b.Publisher != "Chilton Books" {
		t.Errorf("publisher = %q, want first non-empty", b.Publisher)
	}
	if b.Language != "en" {
		t.Errorf("language = %q, want en", b.Language)
	}
	if b.ISBN != "9780441172719" {
		t.Errorf("isbn = %q, want first valid ISBN-13 (junk skipped)", b.ISBN)
	}
	if !reflect.DeepEqual(b.Genres, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("genres = %q, want first 5 non-empty subjects", b.Genres)
	}

	n := books[1]
	if n.Title != "No data" || n.Authors != nil || n.Publisher != "" || n.Language != "" ||
		n.CoverURL != "" || n.PublishYear != "" || n.ISBN != "" {
		t.Errorf("null fields should map to zero values: %+v", n)
	}
}

func TestBookInfo_WorkToMetadata(t *testing.T) {
	work := &bookInfoWork{
		ForeignID: 42,
		Title:     "",
		FullTitle: "Dune",
		Authors:   []bookInfoAuthor{{Name: "Frank Herbert"}, {Name: " "}},
		Series: []bookInfoSeries{
			{Title: ""},
			{Title: "Dune Chronicles", LinkItems: []bookInfoSeriesLink{
				{ForeignWorkID: 7, PositionInSeries: "3"},
				{ForeignWorkID: 42, PositionInSeries: "1"},
			}},
		},
		Books: []bookInfoBook{
			{Language: "fre", ImageURL: "https://img/fr.jpg"},
			{Language: "eng", Description: "Plain."},
			{
				Language:     "eng",
				Description:  "<p>Desert</p><p>planet &amp; spice.</p>",
				ISBN13:       "978-0-441-17271-9",
				ImageURL:     " https://img/en.jpg ",
				Contributors: []bookInfoContributor{{Role: "Author", Name: "Frank Herbert"}, {Role: "narrator", Name: "Scott Brick"}},
			},
		},
	}

	meta := NewBookInfo(nil).workToMetadata(work)
	if meta.Title != "Dune" {
		t.Errorf("title = %q, want FullTitle fallback", meta.Title)
	}
	if !reflect.DeepEqual(meta.Authors, []string{"Frank Herbert"}) {
		t.Errorf("authors = %q", meta.Authors)
	}
	if meta.Series != "Dune Chronicles" || meta.SeriesPosition != "1" {
		t.Errorf("series = %q #%q, want the link item for this work (#1)", meta.Series, meta.SeriesPosition)
	}
	if meta.Summary != "Desert\nplanet & spice." {
		t.Errorf("summary = %q, want the richest English edition, HTML stripped", meta.Summary)
	}
	if !reflect.DeepEqual(meta.Narrators, []string{"Scott Brick"}) {
		t.Errorf("narrators = %q (role match must be case-insensitive)", meta.Narrators)
	}
	if meta.ISBN != "9780441172719" || meta.CoverURL != "https://img/en.jpg" || meta.Language != "en" {
		t.Errorf("isbn=%q cover=%q language=%q", meta.ISBN, meta.CoverURL, meta.Language)
	}
}

func TestBookInfo_BestEditionWithoutDescriptions(t *testing.T) {
	// No edition has a description: the old code fell back to Books[0] even
	// when it was empty; the edition with a cover and ISBN must win instead.
	work := &bookInfoWork{
		Title: "Dune",
		Books: []bookInfoBook{
			{Language: "ger"},
			{Language: "ger", ImageURL: "https://img/de.jpg", ISBN13: "9780441172719"},
		},
	}
	meta := NewBookInfo(nil).workToMetadata(work)
	if meta.CoverURL != "https://img/de.jpg" || meta.ISBN != "9780441172719" {
		t.Errorf("cover=%q isbn=%q, want the more complete edition", meta.CoverURL, meta.ISBN)
	}
}

func TestBookInfo_PreferredLanguage(t *testing.T) {
	work := &bookInfoWork{
		Title: "L'Étranger",
		Books: []bookInfoBook{
			{Language: "eng", Description: "The Stranger."},
			{Language: "fre", Description: "Aujourd'hui, maman est morte."},
		},
	}
	if got := NewBookInfo(nil).workToMetadata(work).Summary; got != "The Stranger." {
		t.Errorf("default language summary = %q, want the English edition", got)
	}
	if got := NewBookInfo(nil).WithPreferredLanguage("French").workToMetadata(work).Summary; got != "Aujourd'hui, maman est morte." {
		t.Errorf("French-preferring summary = %q, want the French edition", got)
	}
}

func TestBookInfo_PreferredLanguageBeatsForeignDescription(t *testing.T) {
	// The edition also supplies the language, cover and publisher written to
	// the OPF: a described French edition must not replace the English one
	// for an English-preferring user just because it has a blurb.
	work := &bookInfoWork{
		Title: "Dune",
		Books: []bookInfoBook{
			{Language: "fre", Description: "Sur la planète Arrakis.", ImageURL: "https://img/fr.jpg", Publisher: "Pocket"},
			{Language: "eng", ImageURL: "https://img/en.jpg", ISBN13: "9780441172719", Publisher: "Ace"},
		},
	}
	meta := NewBookInfo(nil).workToMetadata(work)
	if meta.Language != "en" || meta.CoverURL != "https://img/en.jpg" || meta.Publisher != "Ace" || meta.Summary != "" {
		t.Errorf("language=%q cover=%q publisher=%q summary=%q, want the English edition",
			meta.Language, meta.CoverURL, meta.Publisher, meta.Summary)
	}
}

func TestParseAudibleResponse_Robustness(t *testing.T) {
	books, err := parseAudibleResponse([]byte(`{"products": [{
	  "asin": " B0TEST ",
	  "title": "Dune",
	  "authors": [{"name": "Frank Herbert"}, {"name": ""}],
	  "narrators": [{"name": "Scott Brick"}, {"name": "scott brick"}],
	  "series": [{"title": "", "sequence": "9"}, {"title": "Dune", "sequence": " 1 "}],
	  "language": "english",
	  "merchandising_summary": "",
	  "publisher_summary": "<p>Longer</p><p>blurb.</p>",
	  "product_images": {"500": "https://img/500.jpg", "2400": ""}
	}]}`))
	if err != nil {
		t.Fatalf("parseAudibleResponse error: %v", err)
	}
	b := books[0]
	if b.ASIN != "B0TEST" || b.Language != "en" {
		t.Errorf("asin=%q language=%q", b.ASIN, b.Language)
	}
	if !reflect.DeepEqual(b.Authors, []string{"Frank Herbert"}) || !reflect.DeepEqual(b.Narrators, []string{"Scott Brick"}) {
		t.Errorf("authors=%q narrators=%q", b.Authors, b.Narrators)
	}
	if b.Series != "Dune" || b.SeriesPosition != "1" {
		t.Errorf("series = %q #%q, want first titled series", b.Series, b.SeriesPosition)
	}
	if b.Summary != "Longer\nblurb." {
		t.Errorf("summary = %q, want publisher_summary fallback", b.Summary)
	}
	if b.CoverURL != "https://img/500.jpg" {
		t.Errorf("cover = %q, blank image URLs must be skipped", b.CoverURL)
	}

	if books, err := parseAudibleResponse([]byte(`{"products": null}`)); err != nil || len(books) != 0 {
		t.Errorf("null products = %v, %v; want no books, no error", books, err)
	}
	if _, err := parseAudibleResponse([]byte(`{"products": [`)); err == nil {
		t.Error("malformed JSON should be an error")
	}
}
