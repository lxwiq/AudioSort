// Package prowlarr reads the latest tracker releases through the Prowlarr API.
package prowlarr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"audiosort/internal/acquire"
	"audiosort/internal/httpjson"
	"audiosort/internal/release"
)

// maxReleases is how many releases are asked to each indexer.
const maxReleases = 100

// Client implements acquire.Feed.
type Client struct {
	api      *httpjson.Client
	key      string
	indexers []int
	category int
}

var _ acquire.Feed = (*Client)(nil)

// New returns a client for the Prowlarr server at baseURL. indexers are the
// Prowlarr identifiers of the trackers to follow and category the Newznab
// category to list (3030 for audiobooks). A nil hc gives a default client.
func New(baseURL, apiKey string, indexers []int, category int, hc *http.Client) (*Client, error) {
	api, err := httpjson.New("prowlarr", baseURL, hc)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil, errors.New("prowlarr: missing API key")
	}
	return &Client{api: api, key: key, indexers: slices.Clone(indexers), category: category}, nil
}

// Latest returns the latest releases of every indexer, newest first.
//
// When some indexers fail, it returns the releases of the others together with a
// non-nil error that names each failure: use the releases, and report the error.
// There are no releases at all when every indexer failed or ctx is done.
//
// Release.Raw is left empty: the downloader only accepts its own search results,
// and the download links of Prowlarr contain the API key.
func (c *Client) Latest(ctx context.Context) ([]release.Release, error) {
	if len(c.indexers) == 0 {
		return nil, errors.New("prowlarr: no indexer configured, nothing to list")
	}
	var all []release.Release
	var failures []error
	for _, id := range c.indexers {
		found, err := c.latest(ctx, id)
		if err != nil {
			err = fmt.Errorf("indexer %d: %w", id, err)
			if ctx.Err() != nil {
				return nil, err
			}
			failures = append(failures, err)
			continue
		}
		all = append(all, found...)
	}
	slices.SortStableFunc(all, func(a, b release.Release) int { return b.PublishedAt.Compare(a.PublishedAt) })
	return all, errors.Join(failures...)
}

// result is the part of a Prowlarr search result that is used.
type result struct {
	GUID        httpjson.Text   `json:"guid"`
	Title       httpjson.Text   `json:"title"`
	Indexer     httpjson.Text   `json:"indexer"`
	Size        httpjson.Number `json:"size"`
	Seeders     httpjson.Number `json:"seeders"`
	PublishDate httpjson.Text   `json:"publishDate"`
}

func (c *Client) latest(ctx context.Context, indexer int) ([]release.Release, error) {
	var results []result
	err := c.api.Do(ctx, httpjson.Request{
		Method: http.MethodGet,
		Path:   "/api/v1/search",
		Query: url.Values{
			"query":      {""}, // an empty search lists the latest releases
			"type":       {"search"},
			"limit":      {strconv.Itoa(maxReleases)},
			"categories": {strconv.Itoa(c.category)},
			"indexerIds": {strconv.Itoa(indexer)},
		},
		Header:        map[string]string{"X-Api-Key": c.key},
		Secrets:       []string{c.key},
		PrivateAnswer: true, // download links
	}, &results)
	if err != nil {
		return nil, err
	}
	releases := make([]release.Release, 0, len(results))
	for _, r := range results {
		published, _ := httpjson.ParseTime(r.PublishDate) // only used to sort: an unreadable date goes last
		releases = append(releases, release.Release{
			GUID:        string(r.GUID),
			Title:       string(r.Title),
			Indexer:     string(r.Indexer),
			Size:        int64(r.Size),
			Seeders:     int(r.Seeders),
			PublishedAt: published,
		})
	}
	return releases, nil
}
