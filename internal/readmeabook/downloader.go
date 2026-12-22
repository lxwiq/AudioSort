package readmeabook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"

	"audiosort/internal/acquire"
	"audiosort/internal/httpjson"
	"audiosort/internal/release"
)

const (
	// requestsPerPage is the most that the server gives at once.
	requestsPerPage = 100
	// maxRequestPages stops a listing that never ends.
	maxRequestPages = 1000
)

type requestJSON struct {
	ID        httpjson.Text `json:"id"`
	Status    httpjson.Text `json:"status"`
	Error     httpjson.Text `json:"errorMessage"`
	UpdatedAt httpjson.Text `json:"updatedAt"`
	Audiobook struct {
		ASIN  httpjson.Text `json:"audibleAsin"`
		Title httpjson.Text `json:"title"`
	} `json:"audiobook"`
}

type requestsAnswer struct {
	Requests   *[]requestJSON `json:"requests"`
	NextCursor httpjson.Text  `json:"nextCursor"`
	// Counts came with the cursor, in ReadMeABook 1.1.4. The versions before have
	// neither, and no maximum for the limit.
	Counts struct {
		All *httpjson.Number `json:"all"`
	} `json:"counts"`
}

func (a *requestsAnswer) Check() error {
	if a.Requests == nil {
		return errors.New("no list of requests")
	}
	for _, r := range *a.Requests {
		if r.ID == "" || r.Status == "" {
			return errors.New("a request without identifier or status")
		}
	}
	return nil
}

// Requests returns every request made so far. It is all or nothing: a book
// absent from a partial list would be requested a second time.
//
// The account must be an administrator to see the requests of the other users.
func (c *Client) Requests(ctx context.Context) ([]acquire.Request, error) {
	list, err := c.listRequests(ctx)
	if err != nil {
		return nil, err
	}
	requests := make([]acquire.Request, 0, len(list))
	for _, r := range list {
		updated, err := httpjson.ParseTime(r.UpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("readmeabook: date of request %s: %w", r.ID, err)
		}
		requests = append(requests, acquire.Request{
			ID:        string(r.ID),
			ASIN:      r.Audiobook.ASIN.ASIN(),
			Title:     string(r.Audiobook.Title),
			Status:    string(r.Status),
			Error:     string(r.Error),
			UpdatedAt: updated,
		})
	}
	return requests, nil
}

// listRequests follows the cursor to the last page, then checks the number of
// requests against the total given by the server. An old server gives neither: a
// full page may then have been cut, and the list is asked again with room to
// spare.
func (c *Client) listRequests(ctx context.Context) ([]requestJSON, error) {
	var list []requestJSON
	limit, cursor := requestsPerPage, ""
	total := math.MaxInt
	for range maxRequestPages {
		page, err := c.requestsPage(ctx, limit, cursor)
		if err != nil {
			return nil, err
		}
		list = append(list, *page.Requests...)
		if page.Counts.All != nil {
			// The lowest one: requests may come and go between two pages.
			total = min(total, int(*page.Counts.All))
		}
		next := string(page.NextCursor)
		switch {
		case next != "" && next == cursor:
			return nil, errEndlessRequests
		case next != "":
			cursor = next
		case total == math.MaxInt && len(*page.Requests) >= limit:
			list, cursor, limit = nil, "", limit*10
		case total != math.MaxInt && len(list) < total:
			return nil, fmt.Errorf("readmeabook: GET /api/requests: only %d of the %d requests were listed, try again",
				len(list), total)
		default:
			return list, nil
		}
	}
	return nil, errEndlessRequests
}

var errEndlessRequests = errors.New("readmeabook: GET /api/requests: the list of requests never ends")

func (c *Client) requestsPage(ctx context.Context, limit int, cursor string) (requestsAnswer, error) {
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	var page requestsAnswer
	err := c.do(ctx, httpjson.Request{
		Method: http.MethodGet, Path: "/api/requests", Query: query,
		PrivateAnswer: true, // an administrator also gets the chosen releases, with their links
	}, &page)
	return page, err
}

type releasesAnswer struct {
	outcome
	Results *[]json.RawMessage `json:"results"`
	// Failures is there when some tracker searches failed, since ReadMeABook 1.2.13.
	Failures *struct {
		Failed httpjson.Number `json:"failed"`
		Total  httpjson.Number `json:"total"`
		Errors []httpjson.Text `json:"errors"`
	} `json:"searchFailures"`
}

func (a *releasesAnswer) Check() error {
	if a.Results == nil {
		return errors.New("no list of results")
	}
	if f := a.Failures; f != nil && len(*a.Results) == 0 {
		// Not the same as nothing found: the book must be searched again soon.
		return fmt.Errorf("%v of %v tracker searches failed: %q", f.Failed, f.Total, f.Errors)
	}
	return a.outcome.Check()
}

// releaseJSON is the part of a search result that is read. The whole result is
// kept next to it.
type releaseJSON struct {
	GUID        httpjson.Text   `json:"guid"`
	Title       httpjson.Text   `json:"title"`
	Indexer     httpjson.Text   `json:"indexer"`
	Format      httpjson.Text   `json:"format"`
	Size        httpjson.Number `json:"size"`
	Seeders     httpjson.Number `json:"seeders"`
	PublishDate httpjson.Text   `json:"publishDate"`
}

// Search looks for releases on the trackers, for a book not requested yet.
func (c *Client) Search(ctx context.Context, title, author, asin string) ([]release.Release, error) {
	return c.searchReleases(ctx, "/api/audiobooks/search-torrents",
		map[string]string{"title": title, "author": author, "asin": asin})
}

// SearchRequest looks for releases for an existing request. An empty title keeps
// the one the server would use.
func (c *Client) SearchRequest(ctx context.Context, requestID, title string) ([]release.Release, error) {
	body := map[string]string{}
	if title != "" {
		body["customTitle"] = title
	}
	return c.searchReleases(ctx, "/api/requests/"+url.PathEscape(requestID)+"/interactive-search", body)
}

func (c *Client) searchReleases(ctx context.Context, path string, body map[string]string) ([]release.Release, error) {
	var answer releasesAnswer
	if err := c.post(ctx, path, body, &answer); err != nil {
		return nil, err
	}
	releases := make([]release.Release, 0, len(*answer.Results))
	for i, raw := range *answer.Results {
		var r releaseJSON
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("readmeabook: POST %s: unexpected result %d: %w", path, i+1, err)
		}
		published, _ := httpjson.ParseTime(r.PublishDate) // informative only
		releases = append(releases, release.Release{
			GUID:        string(r.GUID),
			Title:       string(r.Title),
			Indexer:     string(r.Indexer),
			Format:      string(r.Format),
			Size:        int64(r.Size),
			Seeders:     int(r.Seeders),
			PublishedAt: published,
			Raw:         raw,
		})
	}
	return releases, nil
}

// requestedBook has the only fields the server is known to accept in a request.
type requestedBook struct {
	ASIN            string  `json:"asin"`
	Title           string  `json:"title"`
	Author          string  `json:"author"`
	Narrator        string  `json:"narrator,omitempty"`
	CoverURL        string  `json:"coverArtUrl,omitempty"`
	DurationMinutes int     `json:"durationMinutes,omitempty"`
	ReleaseDate     string  `json:"releaseDate,omitempty"`
	Rating          float64 `json:"rating,omitempty"`
}

// Submit requests a new book with this exact release, which must come from
// Search. It is sent once: after an error the request may still exist, so look at
// Requests before trying again.
func (c *Client) Submit(ctx context.Context, book release.Book, r release.Release) error {
	if book.ASIN == "" {
		return errors.New("readmeabook: cannot request a book without ASIN")
	}
	return c.sendRelease(ctx, "/api/audiobooks/request-with-torrent", r, map[string]any{
		"audiobook": requestedBook{
			ASIN:            book.ASIN,
			Title:           book.Title,
			Author:          book.Author,
			Narrator:        book.Narrator,
			CoverURL:        book.CoverURL,
			DurationMinutes: book.DurationMinutes,
			ReleaseDate:     book.ReleaseDate,
			Rating:          book.Rating,
		},
	})
}

// Reassign makes an existing request download this release, which must come from
// SearchRequest or Search. Same warning as Submit.
func (c *Client) Reassign(ctx context.Context, requestID string, r release.Release) error {
	return c.sendRelease(ctx, "/api/requests/"+url.PathEscape(requestID)+"/select-torrent", r, map[string]any{})
}

func (c *Client) sendRelease(ctx context.Context, path string, r release.Release, body map[string]any) error {
	raw := bytes.TrimSpace(r.Raw)
	if !json.Valid(raw) || raw[0] != '{' {
		return fmt.Errorf("readmeabook: release %q is not a search result of the server", r.Title)
	}
	body["torrent"] = json.RawMessage(raw)
	err := c.do(ctx, httpjson.Request{Method: http.MethodPost, Path: path, Body: body, StatusOnly: true, PrivateAnswer: true}, &outcome{})
	if isUnavailable(err) {
		return fmt.Errorf("%w: %w", acquire.ErrUnavailable, err)
	}
	return err
}

// isUnavailable tells a server that is down, or that lets nobody in, from one that
// refuses a release. A timeout is not in the list: the release may be the cause.
func isUnavailable(err error) bool {
	var failed *httpjson.Error
	if !errors.As(err, &failed) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	switch failed.Status {
	case 0, http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}
