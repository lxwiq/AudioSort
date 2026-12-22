package abs

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"audiosort/internal/acquire"
	"audiosort/internal/chapters"
)

const testToken = "abs-test-token"

// server is a fake Audiobookshelf under /audiobookshelf. It answers the routes
// ("GET /api/x?a=1") with a 200, or with a 500 when the answer starts with "500 ",
// and records what it receives.
type server struct {
	routes map[string]string
	calls  []string
	bodies []string
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	call := r.Method + " " + strings.TrimPrefix(r.URL.RequestURI(), "/audiobookshelf")
	s.calls = append(s.calls, call)
	s.bodies = append(s.bodies, strings.TrimSpace(string(body)))
	answer, ok := s.routes[call]
	switch {
	case r.Header.Get("Authorization") != "Bearer "+testToken:
		w.WriteHeader(http.StatusUnauthorized)
		answer = "Unauthorized " + r.Header.Get("Authorization")
	case !ok || !strings.HasPrefix(r.URL.Path, "/audiobookshelf/"):
		w.WriteHeader(http.StatusNotFound)
		answer = "Not Found"
	default:
		if text, failed := strings.CutPrefix(answer, "500 "); failed {
			w.WriteHeader(http.StatusInternalServerError)
			answer = text
		}
	}
	_, _ = io.WriteString(w, answer)
}

func newTestClient(t *testing.T, routes map[string]string) (*Client, *server) {
	t.Helper()
	fake := &server{routes: routes}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+"/audiobookshelf/", testToken+"\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, fake
}

const (
	librariesCall = "GET /api/libraries"
	itemsCall     = "GET /api/libraries/l1/items?limit=0&minified=1"
)

func libraryRoutes() map[string]string {
	return map[string]string{
		librariesCall: `{"libraries":[{"id":"l1","mediaType":"book"},{"id":"p1","mediaType":"podcast"},{"id":"l2","mediaType":"book"}]}`,
		itemsCall: `{"results":[
			{"id":"i1","folderId":"f1","relPath":"Ada Moreau/Salt Lanterns","isMissing":false,
			 "media":{"metadata":{"title":"Salt Lanterns","asin":" b0test000x "},"numAudioFiles":12,"numChapters":12}},
			{"id":"i2","isMissing":true,"media":{"metadata":{"title":"Lost","asin":"B0TEST0002"},"numAudioFiles":1,"numChapters":9}}],"total":2}`,
		"GET /api/libraries/l2/items?limit=0&minified=1": `{"results":[
			{"id":"i3","media":{"metadata":{"title":"Bare","asin":null},"numAudioFiles":null}}],"total":1}`,
	}
}

func TestBooksSkipsMissingItems(t *testing.T) {
	c, _ := newTestClient(t, libraryRoutes())
	want := []acquire.OwnedBook{{ID: "i1", ASIN: "B0TEST000X", Title: "Salt Lanterns"}, {ID: "i3", Title: "Bare"}}
	if got, err := c.Books(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Books = %+v, %v", got, err)
	}
}

func TestItemsKeepsMissingItems(t *testing.T) {
	c, _ := newTestClient(t, libraryRoutes())
	want := []chapters.ItemSummary{
		{ID: "i1", Title: "Salt Lanterns", NumAudioFiles: 12, NumChapters: 12, FolderID: "f1", RelPath: "Ada Moreau/Salt Lanterns"},
		{ID: "i2", Title: "Lost", NumAudioFiles: 1, NumChapters: 9, Missing: true},
		{ID: "i3", Title: "Bare"},
	}
	if got, err := c.Items(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Items = %+v, %v", got, err)
	}
}

func TestIncompleteLibraryIsAnError(t *testing.T) {
	for name, change := range map[string]func(map[string]string){
		"no list of libraries": func(r map[string]string) { r[librariesCall] = `{}` },
		"no book library":      func(r map[string]string) { r[librariesCall] = `{"libraries":[{"id":"p1","mediaType":"podcast"}]}` },
		"no list of items":     func(r map[string]string) { r[itemsCall] = `{"message":"scanning"}` },
		"login page":           func(r map[string]string) { r[itemsCall] = `<html></html>` },
		"one library fails":    func(r map[string]string) { r[itemsCall] = "500 boom" },
	} {
		routes := libraryRoutes()
		change(routes)
		c, _ := newTestClient(t, routes)
		if got, err := c.Books(t.Context()); err == nil || got != nil {
			t.Errorf("%s: Books = %+v, %v", name, got, err)
		}
		if got, err := c.Items(t.Context()); err == nil || got != nil {
			t.Errorf("%s: Items = %+v, %v", name, got, err)
		}
	}

	c, _ := newTestClient(t, map[string]string{
		librariesCall: `{"libraries":[{"id":"l1","mediaType":"book"}]}`, itemsCall: `{"results":[]}`})
	if got, err := c.Books(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("a new library is just empty: %+v, %v", got, err)
	}
}

func TestItem(t *testing.T) {
	c, _ := newTestClient(t, map[string]string{
		"GET /api/items/i1?expanded=1": `{"id":"i1","relPath":"Ada Moreau/Salt Lanterns","isMissing":true,"media":{
			"metadata":{"title":"Salt Lanterns","subtitle":null,"authorName":"Ada Moreau","seriesName":"The Harbour #3","language":"English","asin":"b0test0001"},
			"duration":7200.5,
			"audioFiles":[
				{"index":2,"ino":"9007199254740993","duration":3600.25,"exclude":false,"chapters":[],"metadata":{"filename":"02.mp3","relPath":"CD1/02.mp3"}},
				{"index":1,"ino":9007199254740995,"duration":null,"exclude":true,"chapters":[{"id":0,"start":"0.000","end":"1.5"}],"metadata":{"filename":"01.mp3"}}],
			"chapters":[{"id":0,"start":0,"end":3600.25,"title":"One"},{"id":1,"start":3600.25,"end":7200.5,"title":null}]}}`,
		"GET /api/items/i2?expanded=1": `{"id":"i2","media":{"metadata":{"title":"Bare"},"audioFiles":[],"chapters":null}}`,
		"GET /api/items/i3?expanded=1": `{"id":"i3","media":{"metadata":{"title":"A podcast"},"episodes":[]}}`,
		"GET /api/items/i4?expanded=1": `{"id":"i4"}`,
	})
	want := map[string]chapters.Item{
		"i1": {ID: "i1", Title: "Salt Lanterns", Author: "Ada Moreau", Series: "The Harbour #3", Language: "English", ASIN: "B0TEST0001",
			Missing: true, RelPath: "Ada Moreau/Salt Lanterns", Duration: 7200.5,
			AudioFiles: []chapters.AudioFile{
				{Index: 2, Path: "CD1/02.mp3", Ino: "9007199254740993", Duration: 3600.25},
				{Index: 1, Path: "01.mp3", Ino: "9007199254740995", HasChapters: true, Excluded: true}},
			Chapters: []chapters.Chapter{{ID: 0, End: 3600.25, Title: "One"}, {ID: 1, Start: 3600.25, End: 7200.5}}},
		"i2": {ID: "i2", Title: "Bare"},
	}
	for id, item := range want {
		if got, err := c.Item(t.Context(), id); err != nil || !reflect.DeepEqual(got, item) {
			t.Errorf("Item(%s) = %+v, %v", id, got, err)
		}
	}
	for _, id := range []string{"i3", "i4", ""} {
		if _, err := c.Item(t.Context(), id); err == nil || errors.Is(err, acquire.ErrNotFound) {
			t.Errorf("Item(%q): %v", id, err)
		}
	}
	if _, err := c.Item(t.Context(), "gone"); !errors.Is(err, acquire.ErrNotFound) {
		t.Errorf("unknown item: %v", err)
	}
}

func TestSetChapters(t *testing.T) {
	c, fake := newTestClient(t, map[string]string{
		"POST /api/items/i1/chapters": `{"success":true,"updated":true}`,
		"POST /api/items/i2/chapters": `{"success":false}`,
		"POST /api/items/i3/chapters": `500 Internal Server Error`,
		"POST /api/items/i4/chapters": `<html></html>`,
		"POST /api/items/i5/chapters": ``,
	})
	list := []chapters.Chapter{{ID: 0, Start: 0, End: 868.023, Title: "Tea & <Salt>"}, {ID: 1, Start: 868.023, End: 1916.03, Title: "Épilogue"}}
	if err := c.SetChapters(t.Context(), "i1", list); err != nil {
		t.Error(err)
	}
	if err := c.SetChapters(t.Context(), "i1", nil); err != nil {
		t.Error(err)
	}
	if want := []string{
		`{"chapters":[{"id":0,"start":0,"end":868.023,"title":"Tea & <Salt>"},{"id":1,"start":868.023,"end":1916.03,"title":"Épilogue"}]}`,
		`{"chapters":[]}`,
	}; !slices.Equal(fake.bodies, want) {
		t.Errorf("bodies = %q", fake.bodies)
	}
	if err := c.SetChapters(t.Context(), "i5", list); err != nil {
		t.Errorf("empty 200: %v", err)
	}
	fake.calls = nil
	for _, id := range []string{"i2", "i3", "i4", "gone"} {
		if err := c.SetChapters(t.Context(), id, list); err == nil {
			t.Errorf("SetChapters(%s): no error", id)
		}
	}
	if len(fake.calls) != 4 {
		t.Errorf("a refused update was sent again: %v", fake.calls)
	}
}

func TestRescan(t *testing.T) {
	c, fake := newTestClient(t, map[string]string{
		"POST /api/items/i1/scan": `{"result":"UPDATED"}`,
		"POST /api/items/i2/scan": `500 Internal Server Error`,
		"POST /api/items/i3/scan": `<html></html>`,
	})
	if err := c.Rescan(t.Context(), "i1"); err != nil {
		t.Error(err)
	}
	for _, id := range []string{"i2", "i3", "gone"} {
		if err := c.Rescan(t.Context(), id); err == nil {
			t.Errorf("Rescan(%s): no error", id)
		}
	}
	if len(fake.calls) != 4 {
		t.Errorf("calls = %v", fake.calls)
	}
}

func TestRescanOutlivesTheUsualTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c, err := New(srv.URL, testToken, &http.Client{Timeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Rescan(t.Context(), "i1"); err != nil {
		t.Error(err)
	}
}

// A "hard=1" in the query of this call would delete the audio files.
func TestRemoveItemNeverHasAQuery(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.URL.ForceQuery || strings.Contains(r.RequestURI, "?") {
			t.Errorf("query sent: %s", r.RequestURI)
		}
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.RequestURI+" "+string(body))
		_, _ = io.WriteString(w, "OK") // plain text, not JSON
	}))
	defer srv.Close()
	c, err := New(srv.URL, testToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"i1", "i1?hard=1"} {
		if err := c.RemoveItem(t.Context(), id); err != nil {
			t.Errorf("RemoveItem(%s): %v", id, err)
		}
	}
	if want := []string{"DELETE /api/items/i1 ", "DELETE /api/items/i1%3Fhard=1 "}; !slices.Equal(got, want) {
		t.Errorf("requests = %q", got)
	}
}

func TestRemoveItemErrors(t *testing.T) {
	c, fake := newTestClient(t, map[string]string{"DELETE /api/items/i1": `500 boom`})
	if err := c.RemoveItem(t.Context(), "i1"); err == nil {
		t.Error("no error for a 500")
	}
	if err := c.RemoveItem(t.Context(), "gone"); !errors.Is(err, acquire.ErrNotFound) {
		t.Errorf("unknown item: %v", err)
	}
	for _, id := range []string{"", ".", ".."} {
		if err := c.RemoveItem(t.Context(), id); err == nil {
			t.Errorf("RemoveItem(%q): no error", id)
		}
	}
	if len(fake.calls) != 2 {
		t.Errorf("calls = %v", fake.calls)
	}
}

func TestSetTracks(t *testing.T) {
	c, fake := newTestClient(t, map[string]string{
		"PATCH /api/items/i1/tracks": `{"id":"i1","media":{}}`,
		"PATCH /api/items/i2/tracks": `{"success":false}`,
		"PATCH /api/items/i3/tracks": `500 boom`,
	})
	if err := c.SetTracks(t.Context(), "i1", []string{"9007199254740993", "12"}); err != nil {
		t.Error(err)
	}
	const want = `{"orderedFileData":[{"ino":"9007199254740993","exclude":false},{"ino":"12","exclude":false}]}`
	if !slices.Equal(fake.bodies, []string{want}) {
		t.Errorf("bodies = %q", fake.bodies)
	}
	for _, id := range []string{"i2", "i3", "gone"} {
		if err := c.SetTracks(t.Context(), id, []string{"12"}); err == nil {
			t.Errorf("SetTracks(%s): no error", id)
		}
	}

	fake.calls = nil
	for _, inodes := range [][]string{nil, {}, {"12", ""}} {
		if err := c.SetTracks(t.Context(), "i1", inodes); err == nil {
			t.Errorf("SetTracks(%q): no error", inodes)
		}
	}
	if len(fake.calls) != 0 {
		t.Errorf("calls = %v", fake.calls)
	}
}

func TestOfficialChapters(t *testing.T) {
	const call = "GET /api/search/chapters?asin=B0TEST0001&region=fr"
	tests := []struct {
		name, answer string
		want         chapters.OfficialChapters
		ok           bool
	}{
		{"found", `{"asin":"B0TEST0001","brandIntroDurationMs":15000,"brandOutroDurationMs":14000,"isAccurate":true,"runtimeLengthMs":7200500,
			"chapters":[{"title":"Opening Credits","startOffsetMs":0,"startOffsetSec":0,"lengthMs":15000},{"title":null,"startOffsetMs":15000,"lengthMs":7185500}]}`,
			chapters.OfficialChapters{RuntimeMs: 7200500, BrandIntroMs: 15000, BrandOutroMs: 14000, Chapters: []chapters.OfficialChapter{
				{Title: "Opening Credits", LengthMs: 15000}, {StartMs: 15000, LengthMs: 7185500}}}, true},
		{"inaccurate", `{"isAccurate":false,"runtimeLengthMs":null,"chapters":[{"title":"One","lengthMs":1}]}`,
			chapters.OfficialChapters{Inaccurate: true, Chapters: []chapters.OfficialChapter{{Title: "One", LengthMs: 1}}}, true},
		{"none", `{"error":"Chapters not found"}`, chapters.OfficialChapters{}, true},
		{"empty list", `{"chapters":[],"runtimeLengthMs":5}`, chapters.OfficialChapters{}, true},
		{"other shape", `{}`, chapters.OfficialChapters{}, false},
		{"server error", `500 boom`, chapters.OfficialChapters{}, false},
		{"login page", `<html></html>`, chapters.OfficialChapters{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newTestClient(t, map[string]string{call: tt.answer})
			got, err := c.OfficialChapters(t.Context(), "B0TEST0001", "fr")
			if (err == nil) != tt.ok || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("OfficialChapters = %+v, %v", got, err)
			}
		})
	}
}

func TestErrorsNeverShowTheToken(t *testing.T) {
	c, fake := newTestClient(t, nil)
	c.token = "revoked-token"
	_, err := c.Books(t.Context())
	if err == nil || !strings.Contains(err.Error(), "GET /api/libraries: HTTP 401 Unauthorized: Unauthorized Bearer [redacted]") {
		t.Errorf("error = %v", err)
	}
	if len(fake.calls) != 1 {
		t.Errorf("calls = %v", fake.calls)
	}
}

func TestErrorsNeverShowALink(t *testing.T) {
	const answer = `500 {"error":"cannot read https://bob:hunter2@files.example/HIDDENTOKEN1/cover.jpg?token=HIDDENTOKEN2"}`
	c, _ := newTestClient(t, map[string]string{"POST /api/items/i1/scan": answer})
	err := c.Rescan(t.Context(), "i1")
	if err == nil || strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "HIDDENTOKEN") ||
		!strings.Contains(err.Error(), "cannot read https://files.example/") {
		t.Errorf("error = %v", err)
	}
}

func TestNewRequiresURLAndToken(t *testing.T) {
	if _, err := New("example.org", testToken, nil); err == nil {
		t.Error("URL without a scheme accepted")
	}
	if _, err := New("http://example.org", " ", nil); err == nil {
		t.Error("empty token accepted")
	}
}
