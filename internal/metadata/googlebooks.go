package metadata

import (
	"context"
	"net/http"
	"net/url"
	"regexp"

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
				Title         string   `json:"title"`
				Authors       []string `json:"authors"`
				Publisher     string   `json:"publisher"`
				PublishedDate string   `json:"publishedDate"`
				Description   string   `json:"description"`
				Language      string   `json:"language"`
				Categories    []string `json:"categories"`
				ImageLinks    struct {
					Thumbnail string `json:"thumbnail"`
					Large     string `json:"large"`
				} `json:"imageLinks"`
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
			Title:       v.Title,
			Authors:     v.Authors,
			Publisher:   v.Publisher,
			PublishYear: extractYear(v.PublishedDate),
			Summary:     v.Description,
			Language:    v.Language,
			Genres:      v.Categories,
			Source:      "googlebooks",
		}

		if v.ImageLinks.Large != "" {
			book.CoverURL = v.ImageLinks.Large
		} else {
			book.CoverURL = v.ImageLinks.Thumbnail
		}

		for _, id := range v.IndustryIdentifiers {
			if id.Type == "ISBN_13" {
				book.ISBN = id.Identifier
				break
			}
		}

		books = append(books, book)
	}

	return books, nil
}

// extractYear extracts the year from a date string
func extractYear(date string) string {
	return yearRegex.FindString(date)
}
