package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"audiosort/pkg/models"
)

// audibleRegionRegex accepts Audible marketplace TLDs such as "com", "fr",
// "co.uk", "com.au" or "co.jp". Anything else would be spliced into the API
// host name, so it is rejected.
var audibleRegionRegex = regexp.MustCompile(`^[a-z]{2,3}(\.[a-z]{2,3})?$`)

// Audible implements MetadataSource against the Audible catalog API. Unlike the
// book-oriented sources it returns audiobook-specific fields — most importantly
// narrators and series position — plus the ASIN.
type Audible struct {
	client  *http.Client
	region  string // Audible TLD, e.g. "com", "fr", "de"
	baseURL string // overrides the region-derived API root; set in tests
}

// NewAudible creates a new Audible metadata source for the given region TLD
// (defaults to "com", also used for an invalid region). A nil client selects
// the package's shared client, which has a request timeout.
func NewAudible(client *http.Client, region string) *Audible {
	region = strings.ToLower(strings.TrimSpace(region))
	if !audibleRegionRegex.MatchString(region) {
		region = "com"
	}
	return &Audible{client: clientOrDefault(client), region: region}
}

// Name returns the source identifier
func (a *Audible) Name() string { return "audible" }

// Priority returns the source priority (0 = highest: best for audiobooks)
func (a *Audible) Priority() int { return 0 }

// Supports checks if the source supports the given language
func (a *Audible) Supports(lang string) bool { return true }

// Search queries the Audible catalog for audiobook metadata.
func (a *Audible) Search(ctx context.Context, query string) ([]models.BookMetadata, error) {
	params := url.Values{}
	params.Set("keywords", query)
	params.Set("num_results", "10")
	params.Set("products_sort_by", "Relevance")
	params.Set("response_groups", "contributors,product_desc,series,media,product_attrs")

	region := a.region
	if region == "" {
		region = "com"
	}
	base := orDefault(a.baseURL, "https://api.audible."+region)
	apiURL := base + "/1.0/catalog/products?" + params.Encode()

	body, err := getBody(ctx, a.client, a.Name(), apiURL)
	if err != nil {
		return nil, err
	}
	books, err := parseAudibleResponse(body)
	if err != nil {
		return nil, fmt.Errorf("%s: decode response: %w", a.Name(), err)
	}
	return books, nil
}

// audibleProduct mirrors the subset of the Audible catalog product we use.
type audibleProduct struct {
	ASIN          string            `json:"asin"`
	Title         string            `json:"title"`
	Authors       []audibleName     `json:"authors"`
	Narrators     []audibleName     `json:"narrators"`
	Series        []audibleSeries   `json:"series"`
	PublisherName string            `json:"publisher_name"`
	ReleaseDate   string            `json:"release_date"`
	Language      string            `json:"language"`
	Summary       string            `json:"merchandising_summary"`
	PublisherDesc string            `json:"publisher_summary"`
	ProductImages map[string]string `json:"product_images"`
}

type audibleName struct {
	Name string `json:"name"`
}

type audibleSeries struct {
	Title    string `json:"title"`
	Sequence string `json:"sequence"`
}

// parseAudibleResponse maps an Audible catalog JSON payload to BookMetadata.
// It is split out from Search so it can be unit-tested without a network call.
func parseAudibleResponse(body []byte) ([]models.BookMetadata, error) {
	var result struct {
		Products []audibleProduct `json:"products"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}

	var books []models.BookMetadata
	for _, p := range result.Products {
		book := models.BookMetadata{
			Title:       strings.TrimSpace(p.Title),
			Authors:     names(p.Authors),
			Narrators:   names(p.Narrators),
			Publisher:   strings.TrimSpace(p.PublisherName),
			PublishYear: extractYear(p.ReleaseDate),
			Language:    normalizeLanguage(p.Language),
			Summary:     stripHTML(firstNonEmpty(p.Summary, p.PublisherDesc)),
			CoverURL:    largestImage(p.ProductImages),
			ASIN:        strings.TrimSpace(p.ASIN),
			Source:      "audible",
		}
		for _, s := range p.Series {
			if title := strings.TrimSpace(s.Title); title != "" {
				book.Series = title
				book.SeriesPosition = strings.TrimSpace(s.Sequence)
				break
			}
		}
		books = append(books, book)
	}
	return books, nil
}

func names(list []audibleName) []string {
	raw := make([]string, 0, len(list))
	for _, n := range list {
		raw = append(raw, n.Name)
	}
	return cleanNames(raw)
}

// largestImage returns the non-empty image URL with the largest numeric size
// key, falling back to the first non-numeric key in sorted order.
func largestImage(images map[string]string) string {
	best, bestSize := "", -1
	var other []string
	for k, v := range images {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if n, err := strconv.Atoi(k); err == nil {
			if n > bestSize || (n == bestSize && v < best) {
				best, bestSize = v, n
			}
			continue
		}
		other = append(other, k)
	}
	if best != "" || len(other) == 0 {
		return best
	}
	sort.Strings(other)
	return strings.TrimSpace(images[other[0]])
}
