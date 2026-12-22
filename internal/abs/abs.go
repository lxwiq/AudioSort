// Package abs is a client for the Audiobookshelf API: it lists the books of the
// library, reads or replaces their chapters and repairs their entries. It never
// makes the server delete or change a file.
package abs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"audiosort/internal/acquire"
	"audiosort/internal/chapters"
	"audiosort/internal/httpjson"
)

// rescanTimeout is long because the server answers once it has read every file of
// the book, on disks that may be slow.
const rescanTimeout = 30 * time.Minute

// Client implements acquire.Library and chapters.Server.
type Client struct {
	api   *httpjson.Client
	token string
}

var (
	_ acquire.Library = (*Client)(nil)
	_ chapters.Server = (*Client)(nil)
)

// New returns a client for the Audiobookshelf server at baseURL, including its
// path if it has one ("https://example.org/audiobookshelf"). A nil hc gives a
// default client.
func New(baseURL, token string, hc *http.Client) (*Client, error) {
	api, err := httpjson.New("audiobookshelf", baseURL, hc)
	if err != nil {
		return nil, err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("audiobookshelf: missing API token")
	}
	return &Client{api: api, token: token}, nil
}

func (c *Client) do(ctx context.Context, r httpjson.Request, dst any) error {
	r.Header = map[string]string{"Authorization": "Bearer " + c.token}
	r.Secrets = []string{c.token}
	return c.api.Do(ctx, r, dst)
}

func (c *Client) get(ctx context.Context, path string, query url.Values, dst any) error {
	return c.do(ctx, httpjson.Request{Method: http.MethodGet, Path: path, Query: query}, dst)
}

type librariesAnswer struct {
	Libraries *[]struct {
		ID        httpjson.Text `json:"id"`
		MediaType string        `json:"mediaType"`
	} `json:"libraries"`
}

func (a *librariesAnswer) Check() error {
	if a.Libraries == nil {
		return errors.New("no list of libraries")
	}
	return nil
}

// summaryJSON is a book in a minified listing.
type summaryJSON struct {
	ID       httpjson.Text `json:"id"`
	FolderID httpjson.Text `json:"folderId"`
	RelPath  httpjson.Text `json:"relPath"`
	Missing  bool          `json:"isMissing"`
	Media    struct {
		Metadata struct {
			Title httpjson.Text `json:"title"`
			ASIN  httpjson.Text `json:"asin"`
		} `json:"metadata"`
		NumAudioFiles httpjson.Number `json:"numAudioFiles"`
		NumChapters   httpjson.Number `json:"numChapters"`
	} `json:"media"`
}

type itemsAnswer struct {
	Results *[]summaryJSON `json:"results"`
}

func (a *itemsAnswer) Check() error {
	if a.Results == nil {
		return errors.New("no list of items")
	}
	return nil
}

// list returns the books of every book library. It is all or nothing, because a
// book absent from the list would be downloaded again. For the same reason it is
// an error when the token gives access to no book library at all.
func (c *Client) list(ctx context.Context) ([]summaryJSON, error) {
	var libraries librariesAnswer
	if err := c.get(ctx, "/api/libraries", nil, &libraries); err != nil {
		return nil, err
	}
	var all []summaryJSON
	found := false
	for _, lib := range *libraries.Libraries {
		if lib.MediaType != "book" {
			continue
		}
		found = true
		var items itemsAnswer
		err := c.get(ctx, "/api/libraries/"+url.PathEscape(string(lib.ID))+"/items",
			url.Values{"limit": {"0"}, "minified": {"1"}}, &items)
		if err != nil {
			return nil, err
		}
		all = append(all, *items.Results...)
	}
	if !found {
		return nil, errors.New("audiobookshelf: this token gives access to no book library")
	}
	return all, nil
}

// Books lists the books present in the library. Those whose files are gone are
// left out, so that they can be found again.
func (c *Client) Books(ctx context.Context) ([]acquire.OwnedBook, error) {
	items, err := c.list(ctx)
	if err != nil {
		return nil, err
	}
	owned := make([]acquire.OwnedBook, 0, len(items))
	for _, it := range items {
		if it.Missing {
			continue
		}
		owned = append(owned, acquire.OwnedBook{
			ID:    string(it.ID),
			ASIN:  it.Media.Metadata.ASIN.ASIN(),
			Title: string(it.Media.Metadata.Title),
		})
	}
	return owned, nil
}

// Items lists every book, including those whose files are missing.
func (c *Client) Items(ctx context.Context) ([]chapters.ItemSummary, error) {
	items, err := c.list(ctx)
	if err != nil {
		return nil, err
	}
	summaries := make([]chapters.ItemSummary, 0, len(items))
	for _, it := range items {
		summaries = append(summaries, chapters.ItemSummary{
			ID:            string(it.ID),
			Title:         string(it.Media.Metadata.Title),
			NumAudioFiles: int(it.Media.NumAudioFiles),
			NumChapters:   int(it.Media.NumChapters),
			Missing:       it.Missing,
			FolderID:      string(it.FolderID),
			RelPath:       string(it.RelPath),
		})
	}
	return summaries, nil
}

type itemAnswer struct {
	ID      httpjson.Text `json:"id"`
	RelPath httpjson.Text `json:"relPath"`
	Missing bool          `json:"isMissing"`
	Media   *struct {
		Metadata struct {
			Title    httpjson.Text `json:"title"`
			Subtitle httpjson.Text `json:"subtitle"`
			Author   httpjson.Text `json:"authorName"`
			Series   httpjson.Text `json:"seriesName"`
			Language httpjson.Text `json:"language"`
			ASIN     httpjson.Text `json:"asin"`
		} `json:"metadata"`
		Duration   httpjson.Number `json:"duration"`
		AudioFiles *[]struct {
			Index    httpjson.Number `json:"index"`
			Ino      httpjson.Text   `json:"ino"`
			Metadata struct {
				Filename httpjson.Text `json:"filename"`
				RelPath  httpjson.Text `json:"relPath"`
			} `json:"metadata"`
			Duration httpjson.Number   `json:"duration"`
			Chapters []json.RawMessage `json:"chapters"`
			Exclude  bool              `json:"exclude"`
		} `json:"audioFiles"`
		Chapters []struct {
			ID    httpjson.Number `json:"id"`
			Start httpjson.Number `json:"start"`
			End   httpjson.Number `json:"end"`
			Title httpjson.Text   `json:"title"`
		} `json:"chapters"`
	} `json:"media"`
}

func (a *itemAnswer) Check() error {
	if a.ID == "" || a.Media == nil || a.Media.AudioFiles == nil {
		return errors.New("not a book with its audio files")
	}
	return nil
}

// Item returns one book with its audio files and chapters.
func (c *Client) Item(ctx context.Context, id string) (chapters.Item, error) {
	var answer itemAnswer
	if err := c.get(ctx, itemPath(id), url.Values{"expanded": {"1"}}, &answer); err != nil {
		return chapters.Item{}, err
	}
	media := answer.Media
	item := chapters.Item{
		ID:       string(answer.ID),
		Title:    string(media.Metadata.Title),
		Subtitle: string(media.Metadata.Subtitle),
		Author:   string(media.Metadata.Author),
		Series:   string(media.Metadata.Series),
		Language: string(media.Metadata.Language),
		ASIN:     media.Metadata.ASIN.ASIN(),
		Missing:  answer.Missing,
		RelPath:  string(answer.RelPath),
		Duration: float64(media.Duration),
	}
	for _, f := range *media.AudioFiles {
		path := f.Metadata.RelPath
		if path == "" {
			path = f.Metadata.Filename
		}
		item.AudioFiles = append(item.AudioFiles, chapters.AudioFile{
			Index:       int(f.Index),
			Path:        string(path),
			Ino:         string(f.Ino),
			Duration:    float64(f.Duration),
			HasChapters: len(f.Chapters) > 0,
			Excluded:    f.Exclude,
		})
	}
	for _, ch := range media.Chapters {
		item.Chapters = append(item.Chapters, chapters.Chapter{
			ID: int(ch.ID), Start: float64(ch.Start), End: float64(ch.End), Title: string(ch.Title),
		})
	}
	return item, nil
}

func itemPath(id string) string { return "/api/items/" + url.PathEscape(id) }

// outcome is the answer to an update, which may carry a refusal with a 2xx status.
type outcome struct {
	Success *bool `json:"success"`
}

func (a *outcome) Check() error {
	if a.Success != nil && !*a.Success {
		return errors.New("the server refused the update")
	}
	return nil
}

// SetChapters replaces all the chapters of a book in the Audiobookshelf database.
func (c *Client) SetChapters(ctx context.Context, id string, list []chapters.Chapter) error {
	if list == nil {
		list = []chapters.Chapter{} // sent as [], not null
	}
	return c.do(ctx, httpjson.Request{
		Method:     http.MethodPost,
		Path:       itemPath(id) + "/chapters",
		Body:       map[string]any{"chapters": list},
		StatusOnly: true,
	}, &outcome{})
}

// Rescan makes the server read the files of a book again. It returns when the
// scan is done, which can take minutes.
func (c *Client) Rescan(ctx context.Context, id string) error {
	return c.do(ctx, httpjson.Request{
		Method:     http.MethodPost,
		Path:       itemPath(id) + "/scan",
		MinTimeout: rescanTimeout,
	}, nil)
}

// RemoveItem removes a book from the Audiobookshelf database and leaves its files
// alone. The API also deletes the files when the query has "hard=1": this request
// must never have a query.
func (c *Client) RemoveItem(ctx context.Context, id string) error {
	return c.do(ctx, httpjson.Request{Method: http.MethodDelete, Path: itemPath(id)}, nil)
}

type trackJSON struct {
	Ino     string `json:"ino"`
	Exclude bool   `json:"exclude"`
}

// SetTracks replaces the audio files of a book by the ones with these inodes, in
// this order. It only changes the database.
func (c *Client) SetTracks(ctx context.Context, id string, inodes []string) error {
	if len(inodes) == 0 {
		return errors.New("audiobookshelf: refusing to leave a book without audio files")
	}
	tracks := make([]trackJSON, 0, len(inodes))
	for _, ino := range inodes {
		if ino == "" {
			return errors.New("audiobookshelf: an audio file has no inode, cannot set the tracks")
		}
		tracks = append(tracks, trackJSON{Ino: ino})
	}
	return c.do(ctx, httpjson.Request{
		Method:     http.MethodPatch,
		Path:       itemPath(id) + "/tracks",
		Body:       map[string]any{"orderedFileData": tracks},
		StatusOnly: true,
	}, &outcome{})
}

type officialAnswer struct {
	Error    httpjson.Text `json:"error"`
	Chapters *[]struct {
		Title    httpjson.Text   `json:"title"`
		StartMs  httpjson.Number `json:"startOffsetMs"`
		LengthMs httpjson.Number `json:"lengthMs"`
	} `json:"chapters"`
	RuntimeMs    httpjson.Number `json:"runtimeLengthMs"`
	BrandIntroMs httpjson.Number `json:"brandIntroDurationMs"`
	BrandOutroMs httpjson.Number `json:"brandOutroDurationMs"`
	Accurate     *bool           `json:"isAccurate"`
}

func (a *officialAnswer) Check() error {
	if a.Error == "" && a.Chapters == nil {
		return errors.New("neither chapters nor an error")
	}
	return nil
}

// OfficialChapters returns the chapters published by Audible, or a zero value
// when there are none. Audiobookshelf says so with a 200 status and an "error"
// field, whatever the reason: a lookup that failed on its side cannot be told
// apart from a book without official chapters.
func (c *Client) OfficialChapters(ctx context.Context, asin, region string) (chapters.OfficialChapters, error) {
	var answer officialAnswer
	err := c.get(ctx, "/api/search/chapters", url.Values{"asin": {asin}, "region": {region}}, &answer)
	if err != nil {
		return chapters.OfficialChapters{}, err
	}
	if answer.Error != "" || len(*answer.Chapters) == 0 {
		return chapters.OfficialChapters{}, nil
	}
	official := chapters.OfficialChapters{
		RuntimeMs:    int64(answer.RuntimeMs),
		BrandIntroMs: int64(answer.BrandIntroMs),
		BrandOutroMs: int64(answer.BrandOutroMs),
		Inaccurate:   answer.Accurate != nil && !*answer.Accurate,
	}
	for _, ch := range *answer.Chapters {
		official.Chapters = append(official.Chapters, chapters.OfficialChapter{
			Title: string(ch.Title), StartMs: int64(ch.StartMs), LengthMs: int64(ch.LengthMs),
		})
	}
	return official, nil
}
