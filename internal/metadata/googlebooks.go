package metadata

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"audiosort/pkg/models"
)

var yearRegex = regexp.MustCompile(`\d{4}`)

const googleBooksBaseURL = "https://www.googleapis.com/books/v1"

// GoogleBooks implements MetadataSource for Google Books API
type GoogleBooks struct {
	client  *http.Client
	baseURL string // API root; overridden in tests
}

// NewGoogleBooks creates a new Google Books metadata source. A nil client
// selects the package's shared client, which has a request timeout.
func NewGoogleBooks(client *http.Client) *GoogleBooks {
	return &GoogleBooks{client: clientOrDefault(client), baseURL: googleBooksBaseURL}
}

// Name returns the source identifier
func (g *GoogleBooks) Name() string {
	return "googlebooks"
}

// Priority returns the source priority (1 = highest)
func (g *GoogleBooks) Priority() int {
	return 1
}

// Supports checks if the source supports the given language
func (g *GoogleBooks) Supports(lang string) bool {
	return true // Google Books supports all languages
}

// Search queries Google Books API for metadata
func (g *GoogleBooks) Search(ctx context.Context, query string) ([]models.BookMetadata, error) {
	params := url.Values{}
	params.Set("q", query)
	params.Set("maxResults", "5")
	apiURL := orDefault(g.baseURL, googleBooksBaseURL) + "/volumes?" + params.Encode()

	var result struct {
		Items []struct {
			VolumeInfo struct {
				Title               string           `json:"title"`
				Authors             []string         `json:"authors"`
				Publisher           string           `json:"publisher"`
				PublishedDate       string           `json:"publishedDate"`
				Description         string           `json:"description"`
				Language            string           `json:"language"`
				Categories          []string         `json:"categories"`
				ImageLinks          googleImageLinks `json:"imageLinks"`
				IndustryIdentifiers []struct {
					Type       string `json:"type"`
					Identifier string `json:"identifier"`
				} `json:"industryIdentifiers"`
			} `json:"volumeInfo"`
		} `json:"items"`
	}

	if err := getJSON(ctx, g.client, g.Name(), apiURL, &result); err != nil {
		return nil, err
	}

	var books []models.BookMetadata
	for _, item := range result.Items {
		v := item.VolumeInfo
		book := models.BookMetadata{
			Title:       strings.TrimSpace(v.Title),
			Authors:     cleanNames(v.Authors),
			Publisher:   strings.TrimSpace(v.Publisher),
			PublishYear: extractYear(v.PublishedDate),
			Summary:     stripHTML(v.Description),
			Language:    normalizeLanguage(v.Language),
			Genres:      cleanNames(v.Categories),
			CoverURL:    v.ImageLinks.best(),
			Source:      "googlebooks",
		}

		// Prefer an ISBN-13, but fall back to an ISBN-10 (normalized to 13).
		var isbn13, isbn10 []string
		for _, id := range v.IndustryIdentifiers {
			switch id.Type {
			case "ISBN_13":
				isbn13 = append(isbn13, id.Identifier)
			case "ISBN_10":
				isbn10 = append(isbn10, id.Identifier)
			}
		}
		book.ISBN = pickISBN(append(isbn13, isbn10...)...)

		books = append(books, book)
	}

	return books, nil
}

// googleImageLinks lists the cover sizes Google Books may return.
type googleImageLinks struct {
	SmallThumbnail string `json:"smallThumbnail"`
	Thumbnail      string `json:"thumbnail"`
	Small          string `json:"small"`
	Medium         string `json:"medium"`
	Large          string `json:"large"`
	ExtraLarge     string `json:"extraLarge"`
}

// best returns the largest available cover, as an https URL.
func (l googleImageLinks) best() string {
	return googleImageURL(firstNonEmpty(l.ExtraLarge, l.Large, l.Medium, l.Small, l.Thumbnail, l.SmallThumbnail))
}

// extractYear extracts the year from a date string
func extractYear(date string) string {
	return yearRegex.FindString(date)
}
