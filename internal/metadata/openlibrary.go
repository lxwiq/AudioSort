package metadata

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"audiosort/pkg/models"
)

const openLibraryBaseURL = "https://openlibrary.org"

// openLibraryFields restricts the search answer to the fields we decode;
// popular works otherwise carry hundreds of ISBNs and subjects per document.
const openLibraryFields = "title,author_name,publisher,first_publish_year,language,subject,cover_i,isbn"

// OpenLibrary implements MetadataSource for Open Library API
type OpenLibrary struct {
	client  *http.Client
	baseURL string // API root; overridden in tests
	// language is the preferred one (ISO 639-1), "" for none.
	language string
}

// NewOpenLibrary creates a new Open Library metadata source. A nil client
// selects the package's shared client, which has a request timeout.
func NewOpenLibrary(client *http.Client) *OpenLibrary {
	return &OpenLibrary{client: clientOrDefault(client), baseURL: openLibraryBaseURL}
}

// WithPreferredLanguage sets the language to report for a work that exists in
// several (any spelling normalizeLanguage understands). It returns o for
// chaining.
func (o *OpenLibrary) WithPreferredLanguage(lang string) *OpenLibrary {
	o.language = normalizeLanguage(lang)
	return o
}

// workLanguage chooses among the languages of all the editions of a work, which
// come in no order: the preferred one, else the only one. Any other choice would
// be a guess.
func (o *OpenLibrary) workLanguage(languages []string) string {
	for _, l := range languages {
		if o.language != "" && normalizeLanguage(l) == o.language {
			return o.language
		}
	}
	if len(languages) == 1 {
		return normalizeLanguage(languages[0])
	}
	return ""
}

// Name returns the source identifier
func (o *OpenLibrary) Name() string {
	return "openlibrary"
}

// Search queries Open Library API for metadata
func (o *OpenLibrary) Search(ctx context.Context, query string) ([]models.BookMetadata, error) {
	params := url.Values{}
	params.Set("q", query)
	params.Set("limit", "5")
	params.Set("fields", openLibraryFields)
	apiURL := orDefault(o.baseURL, openLibraryBaseURL) + "/search.json?" + params.Encode()

	var result struct {
		Docs []struct {
			Title            string   `json:"title"`
			AuthorName       []string `json:"author_name"`
			Publisher        []string `json:"publisher"`
			FirstPublishYear int      `json:"first_publish_year"`
			Language         []string `json:"language"`
			Subject          []string `json:"subject"`
			CoverI           int      `json:"cover_i"`
			ISBN             []string `json:"isbn"`
		} `json:"docs"`
	}

	if err := getJSON(ctx, o.client, o.Name(), apiURL, &result); err != nil {
		return nil, err
	}

	var books []models.BookMetadata
	for _, doc := range result.Docs {
		book := models.BookMetadata{
			Title:     strings.TrimSpace(doc.Title),
			Authors:   cleanNames(doc.AuthorName),
			Publisher: firstNonEmpty(doc.Publisher...),
			Language:  o.workLanguage(doc.Language),
			// The isbn list mixes ISBN-10s, ISBN-13s and junk in no order.
			ISBN:   pickISBN(doc.ISBN...),
			Source: "openlibrary",
		}

		if doc.FirstPublishYear > 0 {
			book.PublishYear = fmt.Sprintf("%d", doc.FirstPublishYear)
		}
		if genres := cleanNames(doc.Subject); len(genres) > 0 {
			book.Genres = genres[:min(len(genres), 5)]
		}
		if doc.CoverI > 0 {
			book.CoverURL = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", doc.CoverI)
		}

		books = append(books, book)
	}

	return books, nil
}
