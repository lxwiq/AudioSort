package relay

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Newznab categories.
const (
	audiobooks = "3030"
	books      = "7000"

	audiobookCategory = `{"id":3030,"name":"Audio/Audiobook"}`
)

// Limits of a search answer, once decompressed. They keep a wrong or hostile
// server from filling the memory, with room above a big honest answer: at about
// 100 releases per tracker, each of 1 or 2 KB, 40 trackers send 4000 releases and
// 6 MB. A larger answer is passed on to the client as it is, which is streamed and
// has no limit.
const (
	maxSearchBytes  int64 = 16 << 20
	maxReleases           = 10_000
	maxReleaseBytes       = 1 << 20 // small values take more memory once decoded
)

// answer is what Prowlarr replied to one search. err is set when it did not.
type answer struct {
	status   int
	releases []result // when status is 200
	header   http.Header
	body     []byte // when it is not
	err      error
}

func (a answer) failed() bool { return a.err != nil || a.status != http.StatusOK }

func (a answer) String() string {
	if a.err != nil {
		return a.err.Error()
	}
	return "HTTP " + strconv.Itoa(a.status)
}

// errUnusable is an answer that cannot be merged. It can still be passed on.
var errUnusable = errors.New("unusable search answer")

// search answers a search with the merged results of all its variants. When it
// returns an error nothing has been written, and the request can be passed on as
// it is.
func (c call) search(w http.ResponseWriter) error {
	params, err := url.ParseQuery(c.r.URL.RawQuery)
	if err != nil {
		return errors.New("malformed query string")
	}
	query := params.Get("query")
	categories := params["categories"]
	widened := slices.Contains(categories, audiobooks) && !slices.Contains(categories, books)
	if widened {
		params.Add("categories", books)
	}

	queries := variants(query)
	answers := make([]answer, len(queries))
	var wg sync.WaitGroup
	for i, q := range queries {
		wg.Go(func() { answers[i] = c.ask(params, q) })
	}
	wg.Wait()

	for i, a := range answers {
		if errors.Is(a.err, errUnusable) {
			return a.err
		}
		if a.failed() {
			c.logf("search %q failed: %v", queries[i], a)
		}
	}
	found, err := c.merge(answers, query, widened)
	if err != nil {
		return err
	}

	// Nothing found while a search failed is not "no such book".
	if i := slices.IndexFunc(answers, answer.failed); i >= 0 && len(found.releases) == 0 {
		c.writeFailure(w, answers[i])
		return nil
	}
	c.logf("search %q in %q: %d results (%d from the variants, %d filed under books), left out %d without seeders and %d packs",
		queries, params["categories"], len(found.releases), found.byVariants, found.fromBooks, len(found.dead), len(found.packs))

	list := bytes.Join(found.releases, []byte(","))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(list)+2))
	for _, part := range [][]byte{[]byte("["), list, []byte("]")} {
		_, _ = w.Write(part)
	}
	return nil
}

// ask sends one search, with these parameters and the headers of the request.
func (c call) ask(params url.Values, query string) answer {
	ctx, cancel := context.WithTimeout(c.r.Context(), c.timeout)
	defer cancel()

	params = maps.Clone(params)
	params.Set("query", query)
	target := c.upstream.JoinPath(searchPath)
	target.RawQuery = params.Encode()
	out, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return answer{err: errors.New("invalid request")} // err has the whole URL
	}
	out.Header = c.r.Header.Clone()
	removeHopByHop(out.Header)
	out.Header.Del("Accept-Encoding") // left to the transport, which decompresses
	if out.Header.Get("User-Agent") == "" {
		out.Header.Set("User-Agent", "") // no default one, as for the other requests
	}

	// Not a http.Client: it would follow redirects, and quote the URL in errors.
	resp, err := c.searches.RoundTrip(out)
	if err != nil {
		return answer{err: err}
	}
	defer resp.Body.Close()
	body := http.MaxBytesReader(nil, resp.Body, c.maxBytes)
	a := answer{status: resp.StatusCode, header: resp.Header}
	if a.failed() {
		a.body, err = io.ReadAll(body)
	} else {
		a.releases, err = readReleases(body)
	}
	switch {
	case err == nil:
	case interrupted(ctx, err):
		a.err = fmt.Errorf("read answer: %w", err)
	default:
		a.err = fmt.Errorf("%w: %w", errUnusable, err)
	}
	return a
}

// interrupted tells an answer that did not come whole from one that is wrong.
func interrupted(ctx context.Context, err error) bool {
	_, network := errors.AsType[net.Error](err)
	return network || ctx.Err() != nil || errors.Is(err, io.ErrUnexpectedEOF)
}

// readReleases decodes a list of releases one by one, to stop at the first sign
// that this is something else.
func readReleases(body io.Reader) ([]result, error) {
	dec := json.NewDecoder(body)
	start, err := dec.Token()
	if err == io.EOF {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if start != json.Delim('[') {
		return nil, errors.New("not a list")
	}
	var list []result
	for dec.More() {
		if len(list) == maxReleases {
			return nil, fmt.Errorf("more than %d releases", maxReleases)
		}
		var r result
		if err := dec.Decode(&r.raw); err != nil {
			return nil, err
		}
		if len(r.raw) > maxReleaseBytes {
			return nil, fmt.Errorf("a release larger than %d bytes", maxReleaseBytes)
		}
		if err := json.Unmarshal(r.raw, &r); err != nil {
			return nil, err
		}
		r.inAudio, r.Categories = r.filedInAudio(), nil // a long list of them would be kept
		list = append(list, r)
	}
	if _, err := dec.Token(); err != nil { // the closing bracket
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, cmp.Or(err, errors.New("something after the list"))
	}
	return list, nil
}

// writeFailure passes a failed search on to the client. An error page may show the
// address that was asked, with the key. The headers are left alone: the client
// needs the exact address of a redirect.
func (c call) writeFailure(w http.ResponseWriter, a answer) {
	if a.err != nil {
		c.fail(w, http.StatusGatewayTimeout, a.err)
		return
	}
	header := w.Header()
	maps.Copy(header, a.header)
	removeHopByHop(header)
	body := hideKey(string(a.body), c.r)
	header.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(a.status)
	_, _ = io.WriteString(w, body)
}

// removeHopByHop removes the headers that are about one connection only, and
// those that Connection lists as such.
func removeHopByHop(h http.Header) {
	for _, value := range h["Connection"] {
		for name := range strings.SplitSeq(value, ",") {
			h.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"} {
		h.Del(name)
	}
}

// result is what the relay reads of a search result, and the JSON object that
// Prowlarr sent: writing it again from Go values would lose the fields that the
// relay does not know, and the exact numbers.
type result struct {
	raw         json.RawMessage
	inAudio     bool
	GUID        string   `json:"guid"`
	DownloadURL string   `json:"downloadUrl"`
	InfoURL     string   `json:"infoUrl"`
	Title       string   `json:"title"`
	Protocol    string   `json:"protocol"` // torrent when missing
	Size        float64  `json:"size"`
	Seeders     *float64 `json:"seeders"`
	Categories  []struct {
		ID float64 `json:"id"`
	} `json:"categories"`
}

// filedInAudio reports whether the release is filed under an audio category, either
// standard or specific to its indexer (the same number plus 100000).
func (r result) filedInAudio() bool {
	for _, c := range r.Categories {
		if c.ID >= 3000 && c.ID < 4000 || c.ID >= 103000 && c.ID < 104000 {
			return true
		}
	}
	return false
}

// merged is the answer to a search, made of the answers to its variants.
type merged struct {
	releases   [][]byte
	byVariants int             // not found by the original query
	fromBooks  int             // audiobooks filed under books
	dead       map[string]bool // torrents left out
	packs      map[string]bool // packs left out
}

// merge puts together the answers to the variants of a query, each release once,
// those of the first answer first. Failed answers have no release.
func (rl *relay) merge(answers []answer, query string, widened bool) (merged, error) {
	found := merged{dead: map[string]bool{}, packs: map[string]bool{}}
	seen := map[string]bool{}
	forPack, forVolume := wantsPack(query), namesVolume(query)
	for i, a := range answers {
		for _, r := range a.releases {
			if cmp.Or(r.Protocol, "torrent") == "torrent" && r.Seeders != nil && *r.Seeders < float64(rl.minSeeders) {
				found.dead[cmp.Or(r.GUID, r.Title)] = true
				continue
			}
			// The title of a volume may be the name of the series, and then a pack
			// looks like the best match.
			if !forPack && (isPack(r.Title) || forVolume && isWholeSeries(r.Title)) {
				found.packs[cmp.Or(r.GUID, r.Title)] = true
				continue
			}
			filedAsBook := widened && !r.inAudio
			if filedAsBook && !isAudio(r.Title, r.Size) {
				continue
			}
			key := cmp.Or(r.GUID, r.DownloadURL, r.InfoURL, r.Title)
			if seen[key] {
				continue
			}
			seen[key] = true
			raw := []byte(r.raw)
			if filedAsBook {
				var err error
				if raw, err = asAudiobook(raw); err != nil {
					return merged{}, err
				}
				found.fromBooks++
			}
			if i > 0 {
				found.byVariants++
			}
			found.releases = append(found.releases, raw)
		}
	}
	return found, nil
}

// asAudiobook puts the audiobook category in front of those of a release, for
// ReadMeABook to accept it. The rest of the JSON object is kept byte for byte.
func asAudiobook(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil { // the opening brace
		return nil, fmt.Errorf("read release: %w", err)
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("read release: %w", err)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("read release: %w", err)
		}
		if name != "categories" {
			continue
		}
		list := "[" + audiobookCategory + "]"
		if first := bytes.IndexByte(value, '{'); first >= 0 {
			list = "[" + audiobookCategory + "," + string(value[first:])
		}
		end := int(dec.InputOffset())
		return slices.Concat(raw[:end-len(value)], []byte(list), raw[end:]), nil
	}
	return slices.Concat([]byte(`{"categories":[`+audiobookCategory+`],`), raw[1:]), nil
}
