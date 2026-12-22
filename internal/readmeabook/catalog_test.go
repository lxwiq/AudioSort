package readmeabook

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"audiosort/internal/acquire"
	"audiosort/internal/release"
)

func TestBook(t *testing.T) {
	c, _ := newTestClient(t, map[string]string{
		"GET /api/audiobooks/B0TEST0001": `{"success":true,"audiobook":{"asin":"B0TEST0001","title":"Salt Lanterns","subtitle":"A Tale",
			"author":"Ada Moreau, Jo Field - translator","narrator":"Sam Reed","coverArtUrl":"http://example.org/c.jpg",
			"releaseDate":"2025-02-03","rating":4,"series":"The Harbour","seriesPart":9.1,"seriesAsin":"B0SERIES01",
			"language":"english","formatType":"unabridged","durationMinutes":612,"isIgnored":true,"genres":["x"]}}`,
		"GET /api/audiobooks/B0TEST0002": `{"audiobook":{"asin":"B0TEST0002","title":"Bare","subtitle":null,"author":null,"narrator":null,
			"coverArtUrl":null,"releaseDate":null,"rating":null,"series":null,"seriesPart":null,"seriesAsin":null,
			"language":null,"formatType":null,"durationMinutes":null,"isIgnored":null}}`,
		"GET /api/audiobooks/B0TEST0003": `{"audiobook":null}`,
		"GET /api/audiobooks/B0TEST0004": `{"message":"maintenance"}`,
		"GET /api/audiobooks/B0TEST0005": `{"audiobook":{"title":"No ASIN"}}`,
		"GET /api/audiobooks/B0TEST0006": `{"audiobook":{"asin":"B0TEST0006","rating":"4.5","seriesPart":"1-2","durationMinutes":90.6}}`,
	})
	want := map[string]release.Book{
		"B0TEST0001": {ASIN: "B0TEST0001", Title: "Salt Lanterns", Subtitle: "A Tale", Author: "Ada Moreau, Jo Field - translator",
			Narrator: "Sam Reed", CoverURL: "http://example.org/c.jpg", ReleaseDate: "2025-02-03", Rating: 4, Series: "The Harbour",
			SeriesPart: "9.1", SeriesASIN: "B0SERIES01", Language: "english", FormatType: "unabridged", DurationMinutes: 612, Ignored: true},
		"B0TEST0002": {ASIN: "B0TEST0002", Title: "Bare"},
		"B0TEST0006": {ASIN: "B0TEST0006", Rating: 4.5, SeriesPart: "1-2", DurationMinutes: 90},
	}
	for asin, book := range want {
		if got, err := c.Book(t.Context(), asin); err != nil || got != book {
			t.Errorf("Book(%s) = %+v, %v", asin, got, err)
		}
	}
	for asin, notFound := range map[string]bool{
		"B0TEST0003": true, "B0TEST0004": false, "B0TEST0005": false,
		"B0UNKNOWN0": true, // 404
	} {
		if _, err := c.Book(t.Context(), asin); err == nil || errors.Is(err, acquire.ErrNotFound) != notFound {
			t.Errorf("Book(%s): %v, want ErrNotFound: %v", asin, err, notFound)
		}
	}
}

func TestSeriesReadsEveryPage(t *testing.T) {
	c, fake := newTestClient(t, map[string]string{
		"GET /api/series/B0SERIES01": `{"series":{"asin":"B0SERIES01","title":"The Harbour","hasMore":true,"page":1,
			"books":[{"asin":"A1","title":"One","language":"english","durationMinutes":60,"isIgnored":false}]}}`,
		"GET /api/series/B0SERIES01?page=2": `{"series":{"title":null,"hasMore":false,"books":[{"asin":"A2","title":"Two"}]}}`,
	})
	want := release.Series{ASIN: "B0SERIES01", Title: "The Harbour", Books: []release.Book{
		{ASIN: "A1", Title: "One", Language: "english", DurationMinutes: 60}, {ASIN: "A2", Title: "Two"}}}
	got, err := c.Series(t.Context(), "B0SERIES01")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Series = %+v, %v", got, err)
	}

	// Half a series is worse than none.
	fake.status["GET /api/series/B0SERIES01?page=2"] = 500
	if got, err := c.Series(t.Context(), "B0SERIES01"); err == nil || got.Books != nil {
		t.Errorf("failing second page: %+v, %v", got, err)
	}
	delete(fake.routes, "GET /api/series/B0SERIES01?page=2") // 404
	if _, err := c.Series(t.Context(), "B0SERIES01"); err == nil || errors.Is(err, acquire.ErrNotFound) {
		t.Errorf("missing second page: %v", err)
	}
	if _, err := c.Series(t.Context(), "B0UNKNOWN0"); !errors.Is(err, acquire.ErrNotFound) {
		t.Errorf("unknown series: %v", err)
	}
}

func TestSeriesOfMoreThanTenPages(t *testing.T) {
	const page = `{"series":{"title":"Endless","hasMore":true,"books":[{"asin":"A","title":"T"}]}}`
	routes := map[string]string{"GET /api/series/B0ENDLESS1": page}
	for i := 2; i <= 12; i++ {
		routes[fmt.Sprintf("GET /api/series/B0ENDLESS1?page=%d", i)] = page
	}
	c, fake := newTestClient(t, routes)
	got, err := c.Series(t.Context(), "B0ENDLESS1")
	if !errors.Is(err, acquire.ErrSeriesTooLong) || errors.Is(err, acquire.ErrNotFound) {
		t.Errorf("error = %v", err)
	}
	if got.Title != "Endless" || got.ASIN != "B0ENDLESS1" || got.Books != nil || len(fake.calls) != 10 {
		t.Errorf("series = %+v in %d calls", got, len(fake.calls))
	}

	// Ten pages are not too many.
	routes["GET /api/series/B0ENDLESS1?page=10"] = strings.Replace(page, `"hasMore":true`, `"hasMore":false`, 1)
	if got, err := c.Series(t.Context(), "B0ENDLESS1"); err != nil || len(got.Books) != 10 {
		t.Errorf("ten pages: %d books, %v", len(got.Books), err)
	}
}

func TestCatalogueASINsAreInUpperCase(t *testing.T) {
	c, _ := newTestClient(t, map[string]string{
		"GET /api/audiobooks/B0TEST000X": `{"audiobook":{"asin":"b0test000x","seriesAsin":"b0series0x"}}`,
		"GET /api/series/B0SERIES0X":     `{"series":{"title":"The Harbour","books":[{"asin":"b0test000x"}]}}`,
	})
	if got, err := c.Book(t.Context(), " b0test000x"); err != nil || got.ASIN != "B0TEST000X" || got.SeriesASIN != "B0SERIES0X" {
		t.Errorf("Book = %+v, %v", got, err)
	}
	if got, err := c.Series(t.Context(), "b0series0x"); err != nil || got.ASIN != "B0SERIES0X" || got.Books[0].ASIN != "B0TEST000X" {
		t.Errorf("Series = %+v, %v", got, err)
	}
}

func TestMalformedASINIsNotFound(t *testing.T) {
	c, fake := newTestClient(t, nil)
	for _, asin := range []string{"", "9781234567897", "B0TEST", "B0TEST/001", ".."} {
		if _, err := c.Book(t.Context(), asin); !errors.Is(err, acquire.ErrNotFound) {
			t.Errorf("Book(%q): %v", asin, err)
		}
		if _, err := c.Series(t.Context(), asin); !errors.Is(err, acquire.ErrNotFound) {
			t.Errorf("Series(%q): %v", asin, err)
		}
	}
	if len(fake.calls) != 0 {
		t.Errorf("the server was asked: %v", fake.calls)
	}
}

func TestSeriesPauseIsCanceled(t *testing.T) {
	c, _ := newTestClient(t, map[string]string{"GET /api/series/B0ENDLESS1": `{"series":{"hasMore":true,"books":[]}}`})
	c.pagePause = time.Hour
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := c.Series(ctx, "B0ENDLESS1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v", err)
	}
}

func TestShelves(t *testing.T) {
	const page = `{"audiobooks":[{"asin":"A1","title":"One","isIgnored":true}],"hasMore":true}`
	c, _ := newTestClient(t, map[string]string{
		"GET /api/audiobooks/popular?page=1":        page,
		"GET /api/audiobooks/new-releases?page=2":   page,
		"GET /api/audiobooks/category/c%2F1?page=3": `{"audiobooks":[],"hasMore":false}`,
		"GET /api/audiobooks/popular?page=9":        `{"error":"Audible is down"}`,
		"GET /api/user/home-sections": `{"sections":[{"sectionType":"popular","categoryId":null,"categoryName":null},
			{"sectionType":"category","categoryId":"c/1","categoryName":"Mystery"},
			{"sectionType":"category","categoryId":18574,"categoryName":null},{"sectionType":"category","categoryId":null}]}`,
	})
	for _, tt := range []struct {
		shelf acquire.Shelf
		page  int
		n     int
		more  bool
	}{
		{acquire.Shelf{Kind: acquire.ShelfPopular}, 1, 1, true},
		{acquire.Shelf{Kind: acquire.ShelfNew}, 2, 1, true},
		{acquire.Shelf{Kind: acquire.ShelfCategory, CategoryID: "c/1"}, 3, 0, false},
	} {
		books, more, err := c.Shelf(t.Context(), tt.shelf, tt.page)
		if err != nil || len(books) != tt.n || more != tt.more {
			t.Errorf("Shelf(%+v) = %v, %v, %v", tt.shelf, books, more, err)
		}
	}
	for _, shelf := range []acquire.Shelf{{Kind: "bestsellers"}, {Kind: acquire.ShelfCategory}} {
		if _, _, err := c.Shelf(t.Context(), shelf, 1); err == nil {
			t.Errorf("Shelf(%+v) accepted", shelf)
		}
	}
	if _, _, err := c.Shelf(t.Context(), acquire.Shelf{Kind: acquire.ShelfPopular}, 9); err == nil || !strings.Contains(err.Error(), "Audible is down") {
		t.Errorf("answer without books: %v", err)
	}

	got, err := c.Categories(t.Context())
	want := []acquire.Shelf{
		{Kind: acquire.ShelfCategory, CategoryID: "c/1", Name: "Mystery"},
		{Kind: acquire.ShelfCategory, CategoryID: "18574", Name: "18574"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Categories = %+v, %v", got, err)
	}
}

func TestSearchBooks(t *testing.T) {
	c, _ := newTestClient(t, map[string]string{
		"GET /api/audiobooks/search?q=l%C3%A9a+%26+co": `{"results":[{"asin":"A1","title":"Léa & Co","rating":null}]}`,
		"GET /api/audiobooks/search?q=down":            `{"success":false,"results":[]}`,
		"GET /api/audiobooks/search?q=none":            `{"success":true,"results":[]}`,
	})
	if got, err := c.SearchBooks(t.Context(), "léa & co"); err != nil || len(got) != 1 || got[0].Title != "Léa & Co" {
		t.Errorf("SearchBooks = %+v, %v", got, err)
	}
	if got, err := c.SearchBooks(t.Context(), "none"); err != nil || len(got) != 0 {
		t.Errorf("nothing found: %+v, %v", got, err)
	}
	if _, err := c.SearchBooks(t.Context(), "down"); err == nil {
		t.Error("a reported failure looks like an empty result")
	}
}

func TestCategoriesError(t *testing.T) {
	c, _ := newTestClient(t, map[string]string{"GET /api/user/home-sections": `{}`})
	if got, err := c.Categories(t.Context()); err == nil {
		t.Errorf("Categories = %v", got)
	}
}
