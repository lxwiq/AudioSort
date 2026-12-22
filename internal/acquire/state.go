package acquire

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"audiosort/internal/release"
)

const (
	stateFile   = "acquire.json"
	catalogFile = "catalog.json"
	lockFile    = "acquire.lock"

	// searchMemory is how long a book searched without success is left alone.
	searchMemory = 14 * 24 * time.Hour
	// seenMemory is how long the releases already examined are remembered.
	seenMemory = 90 * 24 * time.Hour
	// sentMemory is how long the releases already sent are remembered. It is long
	// because a release stays on the trackers for years, and must not be taken
	// for another book once the first one has left the queue.
	sentMemory = 365 * 24 * time.Hour
)

// Pending is a book waiting in the queue with the release chosen for it.
type Pending struct {
	Book    release.Book    `json:"book"`
	Matcher release.Matcher `json:"matcher"`
	// SearchTitle is the query that finds the release, used to search again.
	SearchTitle string          `json:"searchTitle"`
	Release     release.Release `json:"release"`
	FoundAt     time.Time       `json:"foundAt"`
	// FromFeed marks a release read from the feed. The downloader only accepts
	// its own search results, so the book is searched again before it is sent.
	FromFeed bool `json:"fromFeed,omitempty"`
	// UncertainSince is when the book was last sent without a confirmed answer,
	// zero otherwise. The request may or may not exist on the other side.
	UncertainSince time.Time `json:"uncertainSince,omitzero"`
	// Attempts counts the sends that failed while the downloader worked.
	Attempts int `json:"attempts,omitempty"`
}

// State is what acquire remembers between two runs. The queue and the memory of
// past searches live in one file, so that a release is marked as seen and its
// book queued in a single atomic write. It is not safe for concurrent use.
type State struct {
	dir     string
	lock    *os.File // nil once closed
	data    stateData
	catalog catalogCache
	unsaved int // catalogue answers not written yet
}

type stateData struct {
	Queue    []Pending              `json:"queue"`
	Searched map[string]time.Time   `json:"searched"` // by ASIN, unsuccessful searches only
	Seen     map[string]seenRelease `json:"seen"`     // by releaseKey
	Sent     []sentRelease          `json:"sent"`
}

// sentRelease is a release handed to the downloader, and the book it was for.
type sentRelease struct {
	Book  release.Book `json:"book"` // only what identifies it
	Title string       `json:"title"`
	At    time.Time    `json:"at"`
}

type seenRelease struct {
	At    time.Time `json:"at"`
	Title string    `json:"title"`
}

type catalogCache struct {
	Books  map[string]cached[release.Book]   `json:"books"`
	Series map[string]cached[release.Series] `json:"series"`
}

// cached is a catalogue answer. "No such item" is an answer too; an error is not
// and never gets here.
type cached[T any] struct {
	At       time.Time `json:"at"`
	NotFound bool      `json:"notFound,omitempty"`
	TooLong  bool      `json:"tooLong,omitempty"` // a series with too many volumes
	Value    T         `json:"value,omitzero"`
}

// OpenState loads the state kept in dir, creating the directory if needed, and
// locks it until Close. It returns ErrBusy (wrapped) when another run holds it.
// A file that cannot be read back is an error: starting afresh would silently
// lose the queue.
func OpenState(dir string) (*State, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating the state directory: %w", err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening the lock file: %w", err)
	}
	if err := tryLock(lock); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("locking %s: %w", lock.Name(), err)
	}
	s := &State{dir: dir, lock: lock}
	if err := errors.Join(s.read(stateFile, &s.data), s.read(catalogFile, &s.catalog)); err != nil {
		_ = s.Close()
		return nil, err
	}
	makeMap(&s.data.Searched)
	makeMap(&s.data.Seen)
	makeMap(&s.catalog.Books)
	makeMap(&s.catalog.Series)
	return s, nil
}

func makeMap[V any](m *map[string]V) {
	if *m == nil {
		*m = make(map[string]V)
	}
}

// ReadQueue returns the queue kept in dir without locking it, so that it can be
// shown while another run is under way. State files are replaced atomically:
// what is read is always one complete version. A missing directory is an empty
// queue, and nothing is created.
func ReadQueue(dir string) ([]Pending, error) {
	s := &State{dir: dir}
	if err := s.read(stateFile, &s.data); err != nil {
		return nil, err
	}
	return s.data.Queue, nil
}

// Close releases the lock. The lock file stays: removing it would let two runs
// lock two different files of the same name.
func (s *State) Close() error {
	if s.lock == nil {
		return nil
	}
	lock := s.lock
	s.lock = nil
	return lock.Close()
}

// Pending lists the queue, oldest entry first.
func (s *State) Pending() []Pending {
	return slices.Clone(s.data.Queue)
}

// Remove takes a book out of the queue and reports whether it was there.
func (s *State) Remove(asin string) (bool, error) {
	i := s.index(asin)
	if i < 0 {
		return false, nil
	}
	s.data.Queue = slices.Delete(s.data.Queue, i, i+1)
	return true, s.save()
}

func (s *State) index(asin string) int {
	return slices.IndexFunc(s.data.Queue, func(p Pending) bool { return strings.EqualFold(p.Book.ASIN, asin) })
}

// put adds p to the queue, or replaces the entry of the same book.
func (s *State) put(p Pending) {
	if i := s.index(p.Book.ASIN); i >= 0 {
		s.data.Queue[i] = p
		return
	}
	s.data.Queue = append(s.data.Queue, p)
}

// queued reports whether b, or another edition of it, is waiting.
func (s *State) queued(b release.Book) bool {
	return slices.ContainsFunc(s.data.Queue, func(p Pending) bool { return sameBook(p.Book, b) })
}

// markSent remembers the release of p. The caller saves the state.
func (s *State) markSent(p Pending, at time.Time) {
	s.data.Sent = append(s.data.Sent, sentRelease{
		Book: release.Book{
			ASIN: p.Book.ASIN, Title: p.Book.Title, SeriesASIN: p.Book.SeriesASIN, SeriesPart: p.Book.SeriesPart,
		},
		Title: p.Release.Title, At: at,
	})
}

// releasesOfOthers returns the releases queued or sent for other books than b, by
// titleKey. Another edition of b is not another book.
func (s *State) releasesOfOthers(b release.Book) map[string]bool {
	taken := make(map[string]bool)
	for _, p := range s.data.Queue {
		if !sameBook(p.Book, b) {
			taken[titleKey(p.Release.Title)] = true
		}
	}
	for _, sent := range s.data.Sent {
		if !sameBook(sent.Book, b) {
			taken[titleKey(sent.Title)] = true
		}
	}
	return taken
}

// holder returns the book a release was queued or sent for.
func (s *State) holder(rel release.Release) (release.Book, bool) {
	key := titleKey(rel.Title)
	for _, p := range s.data.Queue {
		if titleKey(p.Release.Title) == key {
			return p.Book, true
		}
	}
	for _, sent := range s.data.Sent {
		if titleKey(sent.Title) == key {
			return sent.Book, true
		}
	}
	return release.Book{}, false
}

// knownTitle returns the title of a book seen before, however long ago, or "".
func (s *State) knownTitle(asin string) string {
	if title := s.catalog.Books[asin].Value.Title; title != "" {
		return title
	}
	for _, sent := range s.data.Sent {
		if sent.Book.ASIN == asin {
			return sent.Book.Title
		}
	}
	return ""
}

// recentlySearched reports whether asin was searched without success lately.
func (s *State) recentlySearched(asin string, now time.Time) bool {
	at, ok := s.data.Searched[asin]
	return ok && now.Sub(at) < searchMemory
}

// forget drops the memories that no longer count, to keep the files small.
func (s *State) forget(now time.Time) {
	maps.DeleteFunc(s.data.Searched, func(_ string, at time.Time) bool { return now.Sub(at) >= searchMemory })
	maps.DeleteFunc(s.data.Seen, func(_ string, r seenRelease) bool { return now.Sub(r.At) >= seenMemory })
	s.data.Sent = slices.DeleteFunc(s.data.Sent, func(r sentRelease) bool { return now.Sub(r.At) >= sentMemory })
	maps.DeleteFunc(s.catalog.Books, func(_ string, b cached[release.Book]) bool { return now.Sub(b.At) >= bookMemory })
	maps.DeleteFunc(s.catalog.Series, func(_ string, c cached[release.Series]) bool { return now.Sub(c.At) >= seriesMemory })
}

// save writes the queue and the memory of past searches.
func (s *State) save() error {
	return s.write(stateFile, s.data)
}

// saveCatalog writes the catalogue answers received since the last call.
func (s *State) saveCatalog() error {
	if s.unsaved == 0 {
		return nil
	}
	if err := s.write(catalogFile, s.catalog); err != nil {
		return err
	}
	s.unsaved = 0
	return nil
}

func (s *State) read(name string, v any) error {
	path := filepath.Join(s.dir, name)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the state: %w", err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("state file %s is corrupt, repair it or move it away: %w", path, err)
	}
	return nil
}

// write replaces a state file atomically: a crash leaves the old version or the
// new one, never half of it. CreateTemp makes the file 0600, which matters
// because search results can carry private download links.
func (s *State) write(name string, v any) (err error) {
	if s.lock == nil {
		return errors.New("saving the state: it is already closed")
	}
	path := filepath.Join(s.dir, name)
	defer func() {
		if err != nil {
			err = fmt.Errorf("saving %s: %w", path, err)
		}
	}()
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, "."+name+".*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
