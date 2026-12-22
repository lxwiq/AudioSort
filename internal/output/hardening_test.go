package output

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"audiosort/pkg/models"
)

// --- helpers ---

// opfElement is a flattened view of one element of a parsed OPF document.
type opfElement struct {
	name  xml.Name
	attrs []xml.Attr
	text  string
}

// parseOPF parses data with a strict decoder (which also resolves namespace
// prefixes) and returns every element in document order. It fails the test if
// the document is not well-formed.
func parseOPF(t *testing.T, data []byte) []opfElement {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
		elems []opfElement
		stack []int
	)
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("OPF is not well-formed XML: %v\n%s", err, data)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			elems = append(elems, opfElement{name: tok.Name, attrs: tok.Copy().Attr})
			stack = append(stack, len(elems)-1)
		case xml.CharData:
			if len(stack) > 0 {
				elems[stack[len(stack)-1]].text += string(tok)
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	return elems
}

func findAll(elems []opfElement, space, local string) []opfElement {
	var out []opfElement
	for _, e := range elems {
		if e.name.Space == space && e.name.Local == local {
			out = append(out, e)
		}
	}
	return out
}

func attr(e opfElement, space, local string) string {
	for _, a := range e.attrs {
		if a.Name.Space == space && a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func noTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temporary file left behind: %s", e.Name())
		}
	}
}

func assertPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%s): %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s mode = %v, want %v", filepath.Base(path), got, want)
	}
}

// --- OPF ---

func TestBuildOPF_EscapesSpecialAndControlCharacters(t *testing.T) {
	meta := &models.BookMetadata{
		Title:          "Tom & Jerry <Live> \"Quoted\" 'single'\x01\x0b",
		Authors:        []string{"A & B", "  ", "C<D>\x1f"},
		Narrators:      []string{"N \"the\" narrator"},
		Summary:        "Line one\nLine <b>two</b> & more\x00",
		Publisher:      "P&P",
		Series:         "Saga \"One\" & <Two>",
		SeriesPosition: "1.5",
		Genres:         []string{"Sci-Fi & Fantasy", ""},
	}

	data, err := buildOPF(meta)
	if err != nil {
		t.Fatalf("buildOPF() error = %v", err)
	}
	if bytes.ContainsRune(data, '�') {
		t.Error("control characters must be dropped, not replaced with U+FFFD")
	}

	elems := parseOPF(t, data)

	titles := findAll(elems, dcNamespace, "title")
	if len(titles) != 1 || titles[0].text != `Tom & Jerry <Live> "Quoted" 'single'` {
		t.Fatalf("dc:title = %+v, want the original title without control characters", titles)
	}

	creators := findAll(elems, dcNamespace, "creator")
	type creator struct{ role, name string }
	var got []creator
	for _, c := range creators {
		got = append(got, creator{attr(c, opfNamespace, "role"), c.text})
	}
	want := []creator{{"aut", "A & B"}, {"aut", "C<D>"}, {"nrt", `N "the" narrator`}}
	if len(got) != len(want) {
		t.Fatalf("creators = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("creator[%d] = %v, want %v", i, got[i], want[i])
		}
	}

	desc := findAll(elems, dcNamespace, "description")
	if len(desc) != 1 || desc[0].text != "Line one\nLine <b>two</b> & more" {
		t.Errorf("dc:description = %+v, want the summary", desc)
	}
	if pub := findAll(elems, dcNamespace, "publisher"); len(pub) != 1 || pub[0].text != "P&P" {
		t.Errorf("dc:publisher = %+v", pub)
	}
	if subj := findAll(elems, dcNamespace, "subject"); len(subj) != 1 || subj[0].text != "Sci-Fi & Fantasy" {
		t.Errorf("dc:subject = %+v, want one non-blank subject", subj)
	}

	metas := map[string]string{}
	for _, m := range findAll(elems, opfNamespace, "meta") {
		metas[attr(m, "", "name")] = attr(m, "", "content")
	}
	if metas["calibre:series"] != `Saga "One" & <Two>` {
		t.Errorf("calibre:series = %q", metas["calibre:series"])
	}
	if metas["calibre:series_index"] != "1.5" {
		t.Errorf("calibre:series_index = %q", metas["calibre:series_index"])
	}
}

func TestBuildOPF_PackageStructure(t *testing.T) {
	data, err := buildOPF(&models.BookMetadata{Title: "T", Language: "fr"})
	if err != nil {
		t.Fatalf("buildOPF() error = %v", err)
	}
	if !bytes.HasPrefix(data, []byte(`<?xml version="1.0" encoding="UTF-8"?>`)) {
		t.Errorf("missing XML declaration:\n%s", data)
	}
	if !bytes.HasSuffix(data, []byte("</package>\n")) {
		t.Errorf("document should end with </package> and a newline")
	}

	elems := parseOPF(t, data)
	if len(elems) < 2 || elems[0].name != (xml.Name{Space: opfNamespace, Local: "package"}) {
		t.Fatalf("root element = %+v, want OPF package", elems[0].name)
	}
	if v := attr(elems[0], "", "version"); v != "2.0" {
		t.Errorf("package version = %q, want 2.0", v)
	}
	if elems[1].name != (xml.Name{Space: opfNamespace, Local: "metadata"}) {
		t.Errorf("second element = %+v, want OPF metadata", elems[1].name)
	}
	if lang := findAll(elems, dcNamespace, "language"); len(lang) != 1 || lang[0].text != "fr" {
		t.Errorf("dc:language = %+v", lang)
	}
	// No identifier available: no dangling unique-identifier reference.
	if uid := attr(elems[0], "", "unique-identifier"); uid != "" {
		t.Errorf("unique-identifier = %q without any dc:identifier", uid)
	}
}

func TestBuildOPF_Identifiers(t *testing.T) {
	data, err := buildOPF(&models.BookMetadata{Title: "T", ISBN: " 9780000000001 ", ASIN: "B00TEST"})
	if err != nil {
		t.Fatalf("buildOPF() error = %v", err)
	}
	elems := parseOPF(t, data)

	ids := findAll(elems, dcNamespace, "identifier")
	if len(ids) != 2 {
		t.Fatalf("got %d dc:identifier, want 2", len(ids))
	}
	if attr(ids[0], opfNamespace, "scheme") != "ISBN" || ids[0].text != "9780000000001" {
		t.Errorf("identifier[0] = %+v, want ISBN 9780000000001", ids[0])
	}
	if attr(ids[1], opfNamespace, "scheme") != "ASIN" || ids[1].text != "B00TEST" {
		t.Errorf("identifier[1] = %+v, want ASIN B00TEST", ids[1])
	}
	uid := attr(elems[0], "", "unique-identifier")
	if uid == "" || attr(ids[0], "", "id") != uid {
		t.Errorf("unique-identifier %q must reference the first dc:identifier id (%q)", uid, attr(ids[0], "", "id"))
	}
}

func TestOPFWriter_ReplacesAtomicallyWithReadablePermissions(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "Book")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	opfPath := filepath.Join(dir, OPFFileName)
	if err := os.WriteFile(opfPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := NewOPFWriter(base)
	book := &models.Audiobook{Metadata: &models.BookMetadata{Title: "New Title"}}
	if err := w.Write(context.Background(), book, "Book"); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	data, err := os.ReadFile(opfPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("New Title")) {
		t.Errorf("metadata.opf was not replaced:\n%s", data)
	}
	assertPerm(t, opfPath, sidecarPerm)
	noTempFiles(t, dir)
}

// writer is what the sidecar writers have in common (core.Writer, which cannot
// be imported here).
type writer interface {
	Write(ctx context.Context, book *models.Audiobook, destPath string) error
}

func TestWriters_SkipExistingKeepsFile(t *testing.T) {
	book := &models.Audiobook{Metadata: &models.BookMetadata{Title: "Fresh"}}

	tests := []struct {
		name   string
		file   string
		writer func(base string, skip bool) writer
	}{
		{"opf", OPFFileName, func(base string, skip bool) writer {
			w := NewOPFWriter(base)
			w.SkipExisting = skip
			return w
		}},
		{"json", JSONFileName, func(base string, skip bool) writer {
			w := NewJSONWriter(base)
			w.SkipExisting = skip
			return w
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			path := filepath.Join(base, "Book", tt.file)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("user content"), 0o644); err != nil {
				t.Fatal(err)
			}

			if err := tt.writer(base, true).Write(context.Background(), book, "Book"); err != nil {
				t.Fatalf("Write(skip) error = %v", err)
			}
			if data, _ := os.ReadFile(path); string(data) != "user content" {
				t.Errorf("SkipExisting must keep the existing file, got %q", data)
			}

			if err := tt.writer(base, false).Write(context.Background(), book, "Book"); err != nil {
				t.Fatalf("Write(overwrite) error = %v", err)
			}
			if data, _ := os.ReadFile(path); !bytes.Contains(data, []byte("Fresh")) {
				t.Errorf("without SkipExisting the file must be replaced, got %q", data)
			}
		})
	}
}

func TestWriters_RejectDestinationOutsideBase(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "library")
	book := &models.Audiobook{Metadata: &models.BookMetadata{Title: "T", CoverURL: "http://127.0.0.1:1/c.jpg"}}

	writers := map[string]writer{
		"opf":   NewOPFWriter(base),
		"json":  NewJSONWriter(base),
		"cover": NewCoverWriter(base, nil),
	}
	for name, w := range writers {
		t.Run(name, func(t *testing.T) {
			if err := w.Write(context.Background(), book, filepath.Join("..", "escaped")); err == nil {
				t.Fatal("Write() should refuse a destination outside the base path")
			}
			if _, err := os.Stat(filepath.Join(root, "escaped")); !os.IsNotExist(err) {
				t.Errorf("nothing may be created outside the base path (stat err = %v)", err)
			}
		})
	}
}

// --- atomic write ---

func TestWriteAtomic_FailureLeavesOriginalUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "metadata.json")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}

	boom := errors.New("boom")
	err := writeAtomic(path, sidecarPerm, func(w io.Writer) error {
		_, _ = w.Write([]byte("partial"))
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("writeAtomic() error = %v, want %v", err, boom)
	}
	if data, _ := os.ReadFile(path); string(data) != "original" {
		t.Errorf("original file changed to %q after a failed write", data)
	}
	noTempFiles(t, dir)
}

func TestWriters_ChmodRefusedStillWritesFile(t *testing.T) {
	// FAT/exFAT mounts on Linux return EPERM for chmod; sidecars must still
	// be written there.
	orig := chmodFile
	chmodFile = func(*os.File, os.FileMode) error { return os.ErrPermission }
	t.Cleanup(func() { chmodFile = orig })

	base := t.TempDir()
	book := &models.Audiobook{Metadata: &models.BookMetadata{Title: "On FAT"}}
	for name, w := range map[string]writer{"opf": NewOPFWriter(base), "json": NewJSONWriter(base)} {
		if err := w.Write(context.Background(), book, "Book"); err != nil {
			t.Errorf("%s Write() error = %v, want success when chmod is refused", name, err)
		}
	}
	for _, f := range []string{OPFFileName, JSONFileName} {
		if data, err := os.ReadFile(filepath.Join(base, "Book", f)); err != nil || !bytes.Contains(data, []byte("On FAT")) {
			t.Errorf("%s not written: %v", f, err)
		}
	}
	noTempFiles(t, filepath.Join(base, "Book"))
}

// --- JSON ---

func TestJSONWriter_StableDocumentedFormat(t *testing.T) {
	base := t.TempDir()
	book := &models.Audiobook{Metadata: &models.BookMetadata{
		Title:   "Rock & <Roll>",
		Summary: "<p>HTML summary</p>",
		Source:  "audible",
	}}
	if err := NewJSONWriter(base).Write(context.Background(), book, "Book"); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	path := filepath.Join(base, "Book", JSONFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	want := `{
  "title": "Rock & <Roll>",
  "authors": [],
  "narrators": [],
  "summary": "<p>HTML summary</p>",
  "source": "audible"
}
`
	if string(data) != want {
		t.Errorf("metadata.json =\n%s\nwant\n%s", data, want)
	}
	assertPerm(t, path, sidecarPerm)
	noTempFiles(t, filepath.Dir(path))

	// Writing must not mutate the caller's metadata.
	if book.Metadata.Authors != nil || book.Metadata.Narrators != nil {
		t.Error("JSONWriter must not modify the book's metadata")
	}
}

// --- cover ---

var (
	jpegBytes = append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, bytes.Repeat([]byte{0xAB}, 2000)...)
	pngBytes  = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x01}, 100)...)
)

func coverBook(url string) *models.Audiobook {
	return &models.Audiobook{Metadata: &models.BookMetadata{Title: "T", CoverURL: url}}
}

func TestCoverWriter_SavesImageWithMatchingExtension(t *testing.T) {
	tests := []struct {
		name string
		body []byte
		file string
	}{
		{"jpeg", jpegBytes, "cover.jpg"},
		{"png", pngBytes, "cover.png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// A misleading header must not matter: the bytes decide.
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(tt.body)
			}))
			defer srv.Close()

			base := t.TempDir()
			if err := NewCoverWriter(base, srv.Client()).Write(context.Background(), coverBook(srv.URL+"/c"), "Book"); err != nil {
				t.Fatalf("Write() error = %v", err)
			}
			path := filepath.Join(base, "Book", tt.file)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s should exist: %v", tt.file, err)
			}
			if !bytes.Equal(data, tt.body) {
				t.Errorf("saved %d bytes, want the %d downloaded bytes", len(data), len(tt.body))
			}
			assertPerm(t, path, sidecarPerm)
			noTempFiles(t, filepath.Dir(path))
		})
	}
}

func TestCoverWriter_RejectsBadResponses(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"html error page", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg") // lying header
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Not found</body></html>"))
		}},
		{"not found", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "nope", http.StatusNotFound)
		}},
		{"empty body", func(w http.ResponseWriter, r *http.Request) {}},
		{"declared too large", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "4096")
			_, _ = w.Write(append(jpegBytes[:12:12], bytes.Repeat([]byte{0}, 4096-12)...))
		}},
		{"streamed too large", func(w http.ResponseWriter, r *http.Request) {
			// No Content-Length: the limit must be enforced while copying.
			w.(http.Flusher).Flush()
			_, _ = w.Write(append(jpegBytes[:12:12], bytes.Repeat([]byte{0}, 4096)...))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()

			base := t.TempDir()
			dir := filepath.Join(base, "Book")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			existing := filepath.Join(dir, "cover.jpg")
			if err := os.WriteFile(existing, []byte("previous cover"), 0o644); err != nil {
				t.Fatal(err)
			}

			w := NewCoverWriter(base, srv.Client())
			w.maxBytes = 2048
			if err := w.Write(context.Background(), coverBook(srv.URL+"/c"), "Book"); err == nil {
				t.Fatal("Write() should fail")
			}
			if data, _ := os.ReadFile(existing); string(data) != "previous cover" {
				t.Errorf("a failed download must leave the existing cover untouched, got %d bytes", len(data))
			}
			noTempFiles(t, dir)
		})
	}
}

func TestCoverWriter_Timeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	w := NewCoverWriter(t.TempDir(), &http.Client{}) // client without its own timeout
	w.timeout = 50 * time.Millisecond

	start := time.Now()
	err := w.Write(context.Background(), coverBook(srv.URL+"/slow"), "Book")
	if err == nil {
		t.Fatal("Write() should time out")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want a deadline error", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Write() took %v despite a 50ms timeout", elapsed)
	}
}

func TestCoverWriter_SkipExistingAvoidsDownload(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(jpegBytes)
	}))
	defer srv.Close()

	base := t.TempDir()
	dir := filepath.Join(base, "Book")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A cover in another format (e.g. copied from the source folder) counts.
	if err := os.WriteFile(filepath.Join(dir, "cover.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	w := NewCoverWriter(base, srv.Client())
	w.SkipExisting = true
	if err := w.Write(context.Background(), coverBook(srv.URL+"/c"), "Book"); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if hits.Load() != 0 {
		t.Errorf("SkipExisting with an existing cover must not download (got %d requests)", hits.Load())
	}
	if _, err := os.Stat(filepath.Join(dir, "cover.jpg")); !os.IsNotExist(err) {
		t.Error("no new cover should be written when one exists")
	}
}

func TestCoverWriter_InvalidURLAndNoURL(t *testing.T) {
	base := t.TempDir()
	w := NewCoverWriter(base, nil)

	if err := w.Write(context.Background(), coverBook(""), "Book"); err != nil {
		t.Errorf("missing cover URL is not an error, got %v", err)
	}
	for _, u := range []string{"file:///etc/passwd", "not a url", "/relative/cover.jpg"} {
		if err := w.Write(context.Background(), coverBook(u), "Book"); err == nil {
			t.Errorf("Write(%q) should be rejected", u)
		}
	}
	if existingCover(filepath.Join(base, "Book")) != "" {
		t.Error("no cover should have been written")
	}
}
