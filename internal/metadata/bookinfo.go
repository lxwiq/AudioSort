package metadata

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"audiosort/pkg/models"
)

const bookInfoBaseURL = "https://api.bookinfo.pro"

// BookInfo implements MetadataSource for BookInfo.pro API (GoodReads alternative)
type BookInfo struct {
	client   *http.Client
	baseURL  string // API root; overridden in tests
	language string // preferred edition language (ISO 639-1); "" means English
}

// NewBookInfo creates a new BookInfo metadata source. A nil client selects the
// package's shared client, which has a request timeout.
func NewBookInfo(client *http.Client) *BookInfo {
	return &BookInfo{client: clientOrDefault(client), baseURL: bookInfoBaseURL}
}

// Name returns the source identifier
func (b *BookInfo) Name() string {
	return "bookinfo"
}

// Priority returns the source priority (lower is higher; see MetadataSource)
func (b *BookInfo) Priority() int {
	return 2
}

// Supports checks if the source supports the given language
func (b *BookInfo) Supports(lang string) bool {
	return true
}

// Search queries BookInfo API for metadata
func (b *BookInfo) Search(ctx context.Context, query string) ([]models.BookMetadata, error) {
	base := orDefault(b.baseURL, bookInfoBaseURL)

	// Step 1: Search for works
	params := url.Values{}
	params.Set("q", query)
	searchURL := base + "/search?" + params.Encode()

	var searchResults []struct {
		BookID int64 `json:"bookId"`
		WorkID int64 `json:"workId"`
		Author struct {
			ID int64 `json:"id"`
		} `json:"author"`
	}

	if err := getJSON(ctx, b.client, b.Name(), searchURL, &searchResults); err != nil {
		return nil, err
	}

	// Step 2: Get work details for the first result that has a work ID
	// (requesting /work/0 for an entry without one can only fail).
	for _, r := range searchResults {
		if r.WorkID <= 0 {
			continue
		}
		work, err := b.getWork(ctx, base, r.WorkID)
		if err != nil {
			return nil, err
		}
		return []models.BookMetadata{*work}, nil
	}
	return nil, nil
}

// getWork fetches detailed work information
func (b *BookInfo) getWork(ctx context.Context, base string, workID int64) (*models.BookMetadata, error) {
	workURL := base + "/work/" + strconv.FormatInt(workID, 10)

	var work bookInfoWork
	if err := getJSON(ctx, b.client, b.Name(), workURL, &work); err != nil {
		return nil, err
	}

	return b.workToMetadata(&work), nil
}

// WithPreferredLanguage sets the language whose editions are favored when a
// work has several (any spelling normalizeLanguage understands, e.g. "fr",
// "fre", "French"). The default is English. It returns b for chaining.
func (b *BookInfo) WithPreferredLanguage(lang string) *BookInfo {
	b.language = normalizeLanguage(lang)
	return b
}

// workToMetadata converts BookInfo work to BookMetadata
func (b *BookInfo) workToMetadata(work *bookInfoWork) *models.BookMetadata {
	meta := &models.BookMetadata{
		Title:       firstNonEmpty(work.Title, work.FullTitle),
		PublishYear: extractYear(work.ReleaseDateRaw),
		Genres:      cleanNames(work.Genres),
		Source:      "bookinfo",
	}

	// Extract authors
	authors := make([]string, 0, len(work.Authors))
	for _, author := range work.Authors {
		authors = append(authors, author.Name)
	}
	meta.Authors = cleanNames(authors)

	// Extract series info
	for _, series := range work.Series {
		if title := strings.TrimSpace(series.Title); title != "" {
			meta.Series = title
			meta.SeriesPosition = seriesPosition(series, work.ForeignID)
			break
		}
	}

	// Get best book info (description, cover, ISBN, etc.)
	if len(work.Books) > 0 {
		bestBook := bestEdition(work.Books, orDefault(b.language, "en"))

		meta.Summary = stripHTML(bestBook.Description)
		meta.Publisher = strings.TrimSpace(bestBook.Publisher)
		meta.CoverURL = strings.TrimSpace(bestBook.ImageURL)
		meta.ISBN = normalizeISBN(bestBook.ISBN13)
		meta.ASIN = strings.TrimSpace(bestBook.ASIN)
		meta.Language = normalizeLanguage(bestBook.Language)
		meta.Narrators = narrators(bestBook)
	}

	return meta
}

// bestEdition picks the edition whose fields are most useful. The preferred
// language matters most, because the chosen edition also supplies the
// language, cover, publisher and blurb written next to the user's files: an
// English edition without a description must not lose to a described French
// one. Then come a description, audiobook narrators, a cover and a valid
// ISBN. The weights are powers of two, so a described edition in the
// preferred language always beats every other combination. Ties keep the
// API's order.
func bestEdition(books []bookInfoBook, lang string) bookInfoBook {
	best, bestScore := books[0], -1
	for _, book := range books {
		score := 0
		if lang != "" && normalizeLanguage(book.Language) == lang {
			score += 16
		}
		if strings.TrimSpace(book.Description) != "" {
			score += 8
		}
		if len(narrators(book)) > 0 {
			score += 4
		}
		if strings.TrimSpace(book.ImageURL) != "" {
			score += 2
		}
		if normalizeISBN(book.ISBN13) != "" {
			score++
		}
		if score > bestScore {
			best, bestScore = book, score
		}
	}
	return best
}

// narrators lists an edition's contributors credited as narrator.
func narrators(book bookInfoBook) []string {
	var names []string
	for _, c := range book.Contributors {
		if strings.EqualFold(strings.TrimSpace(c.Role), "narrator") {
			names = append(names, c.Name)
		}
	}
	return cleanNames(names)
}

// seriesPosition returns the position of the work in the series: the link
// item for this work when present (LinkItems may list other works of the
// series too), otherwise the first link item.
func seriesPosition(series bookInfoSeries, workID int64) string {
	pick := func(l bookInfoSeriesLink) string {
		if p := strings.TrimSpace(l.PositionInSeries); p != "" {
			return p
		}
		if l.SeriesPosition > 0 {
			return strconv.Itoa(l.SeriesPosition)
		}
		return ""
	}
	if workID != 0 {
		for _, l := range series.LinkItems {
			if l.ForeignWorkID == workID {
				return pick(l)
			}
		}
	}
	if len(series.LinkItems) > 0 {
		return pick(series.LinkItems[0])
	}
	return ""
}

// BookInfo API response structures
type bookInfoWork struct {
	ForeignID      int64            `json:"ForeignId"`
	Title          string           `json:"Title"`
	FullTitle      string           `json:"FullTitle"`
	ReleaseDate    string           `json:"ReleaseDate"`
	ReleaseDateRaw string           `json:"ReleaseDateRaw"`
	Genres         []string         `json:"Genres"`
	Books          []bookInfoBook   `json:"Books"`
	Series         []bookInfoSeries `json:"Series"`
	Authors        []bookInfoAuthor `json:"Authors"`
}

type bookInfoBook struct {
	ForeignID    int64                 `json:"ForeignId"`
	ASIN         string                `json:"Asin"`
	Description  string                `json:"Description"`
	ISBN13       string                `json:"Isbn13"`
	Title        string                `json:"Title"`
	Language     string                `json:"Language"`
	Format       string                `json:"Format"`
	Publisher    string                `json:"Publisher"`
	ImageURL     string                `json:"ImageUrl"`
	NumPages     int                   `json:"NumPages"`
	Contributors []bookInfoContributor `json:"Contributors"`
}

type bookInfoContributor struct {
	ForeignID int64  `json:"ForeignId"`
	Role      string `json:"Role"`
	Name      string `json:"Name,omitempty"`
}

type bookInfoSeries struct {
	ForeignID int64                `json:"ForeignId"`
	Title     string               `json:"Title"`
	LinkItems []bookInfoSeriesLink `json:"LinkItems"`
}

type bookInfoSeriesLink struct {
	ForeignWorkID    int64  `json:"ForeignWorkId"`
	PositionInSeries string `json:"PositionInSeries"`
	SeriesPosition   int    `json:"SeriesPosition"`
}

type bookInfoAuthor struct {
	ForeignID   int64  `json:"ForeignId"`
	Name        string `json:"Name"`
	Description string `json:"Description"`
	ImageURL    string `json:"ImageUrl"`
}
