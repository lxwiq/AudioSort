package readmeabook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"audiosort/internal/acquire"
	"audiosort/internal/httpjson"
	"audiosort/internal/release"
)

// maxSeriesPages bounds the pages read for one series, which the server fetches
// from Audible one by one. A longer one is a collection of hundreds of books.
const maxSeriesPages = 10

// bookJSON is release.Book as the server sends it: any field may be null, and
// numbers and strings are not always what they should be.
type bookJSON struct {
	ASIN            httpjson.Text   `json:"asin"`
	Title           httpjson.Text   `json:"title"`
	Subtitle        httpjson.Text   `json:"subtitle"`
	Author          httpjson.Text   `json:"author"`
	Narrator        httpjson.Text   `json:"narrator"`
	CoverURL        httpjson.Text   `json:"coverArtUrl"`
	ReleaseDate     httpjson.Text   `json:"releaseDate"`
	Rating          httpjson.Number `json:"rating"`
	Series          httpjson.Text   `json:"series"`
	SeriesPart      httpjson.Text   `json:"seriesPart"`
	SeriesASIN      httpjson.Text   `json:"seriesAsin"`
	Language        httpjson.Text   `json:"language"`
	FormatType      httpjson.Text   `json:"formatType"`
	DurationMinutes httpjson.Number `json:"durationMinutes"`
	Ignored         bool            `json:"isIgnored"`
}

func (b bookJSON) book() release.Book {
	return release.Book{
		ASIN:            b.ASIN.ASIN(),
		Title:           string(b.Title),
		Subtitle:        string(b.Subtitle),
		Author:          string(b.Author),
		Narrator:        string(b.Narrator),
		CoverURL:        string(b.CoverURL),
		ReleaseDate:     string(b.ReleaseDate),
		Rating:          float64(b.Rating),
		Series:          string(b.Series),
		SeriesPart:      string(b.SeriesPart),
		SeriesASIN:      b.SeriesASIN.ASIN(),
		Language:        string(b.Language),
		FormatType:      string(b.FormatType),
		DurationMinutes: int(b.DurationMinutes),
		Ignored:         b.Ignored,
	}
}

func books(list []bookJSON) []release.Book {
	out := make([]release.Book, 0, len(list))
	for _, b := range list {
		out = append(out, b.book())
	}
	return out
}

// The lists below are pointers to tell a missing list, which is an error, from an
// empty one.

type bookAnswer struct {
	Audiobook json.RawMessage `json:"audiobook"`
}

func (a *bookAnswer) Check() error {
	if a.Audiobook == nil {
		return errors.New("no audiobook")
	}
	return nil
}

var asinShape = regexp.MustCompile(`^[A-Z0-9]{10}$`)

// catalogID returns the identifier as the server wants it. Anything else, such as
// the ISBN that some libraries hold as ASIN, gets a 400 from the server: that is
// not a failure of the catalogue, which just cannot have it.
func catalogID(asin string) (string, error) {
	id := httpjson.Text(asin).ASIN()
	if !asinShape.MatchString(id) {
		return "", fmt.Errorf("readmeabook: %q is not an ASIN: %w", asin, acquire.ErrNotFound)
	}
	return id, nil
}

// Book returns the catalogue entry of an ASIN, or acquire.ErrNotFound (wrapped).
func (c *Client) Book(ctx context.Context, asin string) (release.Book, error) {
	id, err := catalogID(asin)
	if err != nil {
		return release.Book{}, err
	}
	path := "/api/audiobooks/" + id
	var answer bookAnswer
	if err := c.get(ctx, path, nil, &answer); err != nil {
		return release.Book{}, err
	}
	var b *bookJSON
	if err := json.Unmarshal(answer.Audiobook, &b); err != nil {
		return release.Book{}, fmt.Errorf("readmeabook: GET %s: unexpected audiobook: %w", path, err)
	}
	if b == nil { // null: the server answered, there is no such book
		return release.Book{}, fmt.Errorf("readmeabook: GET %s: %w", path, acquire.ErrNotFound)
	}
	if b.ASIN == "" {
		return release.Book{}, fmt.Errorf("readmeabook: GET %s: unexpected audiobook without ASIN", path)
	}
	return b.book(), nil
}

type seriesAnswer struct {
	Series *struct {
		ASIN    httpjson.Text `json:"asin"`
		Title   httpjson.Text `json:"title"`
		Books   *[]bookJSON   `json:"books"`
		HasMore bool          `json:"hasMore"`
	} `json:"series"`
}

func (a *seriesAnswer) Check() error {
	if a.Series == nil || a.Series.Books == nil {
		return errors.New("no series or no books in it")
	}
	return nil
}

// Series returns every volume of a series, or an error. The titles of the other
// volumes are used to tell them apart, so a partial series would lead to wrong
// choices: a page that fails is an error, and a series of more than ten pages
// gives acquire.ErrSeriesTooLong (wrapped) with its title and no volumes.
func (c *Client) Series(ctx context.Context, asin string) (release.Series, error) {
	id, err := catalogID(asin)
	if err != nil {
		return release.Series{}, err
	}
	series := release.Series{ASIN: id}
	path := "/api/series/" + id
	for page := 1; ; page++ {
		var query url.Values
		if page > 1 {
			query = url.Values{"page": {strconv.Itoa(page)}}
			if err := wait(ctx, c.pagePause); err != nil {
				return release.Series{}, err
			}
		}
		var answer seriesAnswer
		if err := c.get(ctx, path, query, &answer); err != nil {
			if page > 1 && errors.Is(err, acquire.ErrNotFound) {
				err = fmt.Errorf("page %d of the series: %v", page, err) // the series itself does exist
			}
			return release.Series{}, err
		}
		if series.Title == "" {
			series.Title = string(answer.Series.Title)
		}
		series.Books = append(series.Books, books(*answer.Series.Books)...)
		if !answer.Series.HasMore {
			return series, nil
		}
		if page == maxSeriesPages {
			series.Books = nil
			return series, fmt.Errorf("readmeabook: series %q (%s) has more than %d pages: %w",
				series.Title, series.ASIN, maxSeriesPages, acquire.ErrSeriesTooLong)
		}
	}
}

func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type sectionsAnswer struct {
	Sections *[]struct {
		Type         httpjson.Text `json:"sectionType"`
		CategoryID   httpjson.Text `json:"categoryId"`
		CategoryName httpjson.Text `json:"categoryName"`
	} `json:"sections"`
}

func (a *sectionsAnswer) Check() error {
	if a.Sections == nil {
		return errors.New("no list of sections")
	}
	return nil
}

// Categories returns the categories the user put on the ReadMeABook home page.
func (c *Client) Categories(ctx context.Context) ([]acquire.Shelf, error) {
	var answer sectionsAnswer
	if err := c.get(ctx, "/api/user/home-sections", nil, &answer); err != nil {
		return nil, err
	}
	var shelves []acquire.Shelf
	for _, s := range *answer.Sections {
		if s.Type != "category" || s.CategoryID == "" {
			continue
		}
		name := s.CategoryName
		if name == "" {
			name = s.CategoryID
		}
		shelves = append(shelves, acquire.Shelf{
			Kind: acquire.ShelfCategory, CategoryID: string(s.CategoryID), Name: string(name),
		})
	}
	return shelves, nil
}

type shelfAnswer struct {
	Audiobooks *[]bookJSON `json:"audiobooks"`
	HasMore    bool        `json:"hasMore"`
}

func (a *shelfAnswer) Check() error {
	if a.Audiobooks == nil {
		return errors.New("no list of audiobooks")
	}
	return nil
}

// Shelf returns one page (from 1) of a catalogue listing.
func (c *Client) Shelf(ctx context.Context, shelf acquire.Shelf, page int) ([]release.Book, bool, error) {
	var path string
	switch shelf.Kind {
	case acquire.ShelfPopular:
		path = "/api/audiobooks/popular"
	case acquire.ShelfNew:
		path = "/api/audiobooks/new-releases"
	case acquire.ShelfCategory:
		path = "/api/audiobooks/category/" + url.PathEscape(shelf.CategoryID)
	default:
		return nil, false, fmt.Errorf("readmeabook: unknown shelf kind %q", shelf.Kind)
	}
	var answer shelfAnswer
	if err := c.get(ctx, path, url.Values{"page": {strconv.Itoa(page)}}, &answer); err != nil {
		return nil, false, err
	}
	return books(*answer.Audiobooks), answer.HasMore, nil
}

type searchAnswer struct {
	outcome
	Results *[]bookJSON `json:"results"`
}

func (a *searchAnswer) Check() error {
	if a.Results == nil {
		return errors.New("no list of results")
	}
	return a.outcome.Check()
}

// SearchBooks searches the catalogue.
func (c *Client) SearchBooks(ctx context.Context, query string) ([]release.Book, error) {
	var answer searchAnswer
	if err := c.get(ctx, "/api/audiobooks/search", url.Values{"q": {query}}, &answer); err != nil {
		return nil, err
	}
	return books(*answer.Results), nil
}
