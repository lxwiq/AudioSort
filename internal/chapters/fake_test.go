package chapters

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeServer is an Audiobookshelf whose library folder is a real directory.
type fakeServer struct {
	dir      string // library folder
	items    map[string]*Item
	folders  map[string]string // item -> library folder ID
	official map[string]OfficialChapters
	lookup   func(asin string) (OfficialChapters, error) // used instead of official when set
	inodes   []os.FileInfo                               // the position of a file here is its inode
	seconds  map[string]float64                          // inode -> duration, 100 when not given
	rebuilds bool                                        // a rescan makes one chapter per file again

	calls   []string // everything but the listings
	fetched int
	fail    map[string]error // by method name
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	return &fakeServer{dir: t.TempDir(), items: make(map[string]*Item), folders: make(map[string]string),
		official: make(map[string]OfficialChapters), seconds: make(map[string]float64), fail: make(map[string]error)}
}

// addBook creates a book of 100 s files on the disk and scans it. The contents of
// a file are its original name.
func (f *fakeServer) addBook(t *testing.T, id, title string, files ...string) *Item {
	t.Helper()
	it := &Item{ID: id, Title: title, RelPath: "Author/" + title, Language: "fr"}
	f.items[id], f.folders[id] = it, "main"
	for _, name := range files {
		f.writeFile(t, it.RelPath+"/"+name, name)
	}
	f.age(t)
	f.scan(it)
	f.chapters(it)
	return it
}

// chapters names one chapter after each file, as the server does.
func (f *fakeServer) chapters(it *Item) {
	it.Chapters = nil
	at := 0.0
	for i, a := range playingFiles(*it) {
		name := strings.TrimSuffix(path.Base(a.Path), path.Ext(a.Path))
		it.Chapters = append(it.Chapters, Chapter{ID: i, Start: at, End: at + a.Duration, Title: name})
		at += a.Duration
	}
}

func (f *fakeServer) writeFile(t *testing.T, name, content string) {
	t.Helper()
	full := filepath.Join(f.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// age makes every file and directory an hour old.
func (f *fakeServer) age(t *testing.T) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	err := filepath.WalkDir(f.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink != 0 {
			return err
		}
		return os.Chtimes(p, old, old)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fakeServer) inode(info os.FileInfo) string {
	for i, known := range f.inodes {
		if os.SameFile(known, info) {
			return fmt.Sprint(i)
		}
	}
	f.inodes = append(f.inodes, info)
	return fmt.Sprint(len(f.inodes) - 1)
}

// scan reads the files of a book again, in the order of their names.
func (f *fakeServer) scan(it *Item) {
	it.AudioFiles = nil
	root := filepath.Join(f.dir, filepath.FromSlash(it.RelPath))
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") || !audioExtensions[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		a := AudioFile{Index: len(it.AudioFiles) + 1, Path: filepath.ToSlash(rel), Ino: f.inode(info), Duration: 100}
		if d, known := f.seconds[a.Ino]; known {
			a.Duration = d
		}
		it.AudioFiles = append(it.AudioFiles, a)
		return nil
	})
	it.Duration = totalDuration(it.AudioFiles)
}

func (f *fakeServer) called(method, format string, args ...any) error {
	f.calls = append(f.calls, method+" "+fmt.Sprintf(format, args...))
	return f.fail[method]
}

func (f *fakeServer) Items(context.Context) ([]ItemSummary, error) {
	var out []ItemSummary
	for _, id := range slices.Sorted(maps.Keys(f.items)) {
		it := f.items[id]
		out = append(out, ItemSummary{ID: id, Title: it.Title, NumAudioFiles: len(it.AudioFiles),
			NumChapters: len(it.Chapters), Missing: it.Missing, FolderID: f.folders[id], RelPath: it.RelPath})
	}
	return out, f.fail["Items"]
}

func (f *fakeServer) Item(_ context.Context, id string) (Item, error) {
	f.fetched++
	it, ok := f.items[id]
	if !ok {
		return Item{}, errors.New("not found")
	}
	c := *it
	c.AudioFiles, c.Chapters = slices.Clone(it.AudioFiles), slices.Clone(it.Chapters)
	return c, f.fail["Item"]
}

func (f *fakeServer) SetChapters(_ context.Context, id string, list []Chapter) error {
	if err := f.called("SetChapters", "%s", id); err != nil {
		return err
	}
	f.items[id].Chapters = slices.Clone(list)
	return nil
}

func (f *fakeServer) OfficialChapters(_ context.Context, asin, region string) (OfficialChapters, error) {
	err := f.called("OfficialChapters", "%s %s", asin, region)
	if err == nil && f.lookup != nil {
		return f.lookup(asin)
	}
	return f.official[asin], err
}

func (f *fakeServer) Rescan(_ context.Context, id string) error {
	if err := f.called("Rescan", "%s", id); err != nil {
		return err
	}
	f.scan(f.items[id])
	if f.rebuilds {
		f.chapters(f.items[id])
	}
	return nil
}

func (f *fakeServer) RemoveItem(_ context.Context, id string) error {
	if err := f.called("RemoveItem", "%s", id); err != nil {
		return err
	}
	delete(f.items, id)
	return nil
}

func (f *fakeServer) SetTracks(_ context.Context, id string, inodes []string) error {
	if err := f.called("SetTracks", "%s %s", id, strings.Join(inodes, ",")); err != nil {
		return err
	}
	it := f.items[id]
	var files []AudioFile
	for _, ino := range inodes {
		i := slices.IndexFunc(it.AudioFiles, func(a AudioFile) bool { return a.Ino == ino })
		files = append(files, it.AudioFiles[i])
	}
	it.AudioFiles, it.Duration = files, totalDuration(files)
	return nil
}

// files returns the contents of every file of a book, by name, hidden ones too.
func (f *fakeServer) files(t *testing.T, id string) map[string]string {
	t.Helper()
	root := filepath.Join(f.dir, filepath.FromSlash(f.items[id].RelPath))
	out := make(map[string]string)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// changing is a server that changes once between the listing and what follows.
type changing struct {
	*fakeServer
	change func()
}

func (c changing) Items(ctx context.Context) ([]ItemSummary, error) {
	items, err := c.fakeServer.Items(ctx)
	if len(c.calls) == 0 {
		c.change()
	}
	return items, err
}

// harness is a service on a fake server, with its own state directory.
type harness struct {
	*fakeServer
	Service
	pauses int
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{fakeServer: newFakeServer(t)}
	h.Service = Service{Server: h.fakeServer, StateDir: filepath.Join(t.TempDir(), "state"), Region: "fr",
		LibraryDir: h.dir, Log: t.Logf,
		wait: func(ctx context.Context, _ time.Duration) error { h.pauses++; return ctx.Err() }}
	return h
}

func (h *harness) run(t *testing.T, opts RunOptions) Report {
	t.Helper()
	h.calls, h.fetched = nil, 0
	r, err := h.Run(t.Context(), opts)
	if err != nil {
		t.Fatalf("Run(%+v): %v", opts, err)
	}
	return r
}

// only returns the single book of a report, with the expected outcome.
func only(t *testing.T, r Report, want Outcome) BookReport {
	t.Helper()
	if len(r.Books) != 1 || r.Books[0].Outcome != want {
		t.Fatalf("got %+v, want one book %s", r.Books, want)
	}
	return r.Books[0]
}

// quiet checks that a run has nothing to do and changes nothing.
func (h *harness) quiet(t *testing.T, opts RunOptions) {
	t.Helper()
	r := h.run(t, opts)
	for _, b := range r.Books {
		if b.Outcome != Unchanged {
			t.Errorf("Run(%+v) reports %+v", opts, b)
		}
	}
	for _, call := range h.calls {
		if !strings.HasPrefix(call, "OfficialChapters") {
			t.Errorf("Run(%+v) calls %s", opts, call)
		}
	}
	if len(r.Repairs) > 0 {
		t.Errorf("Run(%+v) repairs %+v", opts, r.Repairs)
	}
}

func check(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}
