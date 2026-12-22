package chapters

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrBusy is returned (wrapped) when another run is changing the library.
var ErrBusy = errors.New("another chapters run is in progress")

const (
	stateFile  = "chapters.json"
	backupFile = "chapters-backup.jsonl"
	lockFile   = "chapters.lock"
	namesDir   = "chapters-files" // one file per book whose files were renamed
)

// store is what the package remembers between two runs, in StateDir. It is
// read-only in a dry run.
type store struct {
	dir  string
	lock *os.File
	data stateData
}

type stateData struct {
	Books   map[string]bookState `json:"books"`
	Rescans map[string]time.Time `json:"rescans,omitempty"` // last one asked for each book
}

// bookState describes a book as it was left. A book whose counts are still the
// same in the library listing has nothing new, and is not even fetched.
type bookState struct {
	Files      int       `json:"files"`
	Chapters   int       `json:"chapters"`
	Official   string    `json:"official,omitempty"`
	CheckedAt  time.Time `json:"checkedAt,omitzero"` // last answer about the official chapters
	Shorter    bool      `json:"shorter,omitempty"`  // than the official recording, see shorter
	FilesNamed bool      `json:"filesNamed,omitempty"`
	Restored   bool      `json:"restored,omitempty"` // the user wants the original chapters
}

// openStore loads the state. With write it also creates the directory and locks
// it until close. A file that cannot be read back is an error: starting afresh
// would forget the books that were restored on purpose.
func openStore(dir string, write bool) (*store, error) {
	if dir == "" {
		return nil, errors.New("no state directory")
	}
	st := &store{dir: dir}
	if write {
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
		st.lock = lock
	}
	if err := readJSON(filepath.Join(dir, stateFile), &st.data); err != nil {
		st.close()
		return nil, err
	}
	if st.data.Books == nil {
		st.data.Books = make(map[string]bookState)
	}
	if st.data.Rescans == nil {
		st.data.Rescans = make(map[string]time.Time)
	}
	return st, nil
}

// close releases the lock. The lock file stays: removing it would let two runs
// lock two different files of the same name.
func (st *store) close() {
	if st.lock != nil {
		_ = st.lock.Close()
		st.lock = nil
	}
}

func (st *store) save() error {
	return writeJSON(filepath.Join(st.dir, stateFile), st.data)
}

// setBook remembers how a book was left.
func (st *store) setBook(id string, b bookState) error {
	if old, known := st.data.Books[id]; known && old == b {
		return nil
	}
	st.data.Books[id] = b
	return st.save()
}

func readJSON(path string, v any) error {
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

// writeJSON replaces a file atomically and durably: after a crash it holds the
// old version or the new one, never half of it. CreateTemp makes it 0600.
func writeJSON(path string, v any) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("saving %s: %w", path, err)
		}
	}()
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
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
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// syncDir makes the renames done in a directory survive a power cut. Some
// systems cannot do it, and there is nothing better to do then.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// backup is the chapters of a book before a change, one line of the backup file.
type backup struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	At       time.Time `json:"at"`
	Duration float64   `json:"duration,omitempty"` // of the book, in seconds
	Chapters []Chapter `json:"chapters"`
}

// addBackup appends to the backup file and returns once it is on the disk.
func (st *store) addBackup(b backup) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("saving the current chapters: %w", err)
		}
	}()
	if b.Chapters == nil {
		b.Chapters = []Chapter{}
	}
	line, err := json.Marshal(b)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(st.dir, backupFile), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if size := info.Size(); size > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, size-1); err != nil {
			return err
		}
		if last[0] != '\n' { // a crash cut the last line: do not lose this one with it
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

// firstBackups returns the oldest backup of each book, which is the only one
// with the original chapters, in the order of the file.
func (st *store) firstBackups(log func(string, ...any)) ([]backup, error) {
	f, err := os.Open(filepath.Join(st.dir, backupFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the saved chapters: %w", err)
	}
	defer f.Close()
	var out []backup
	seen := make(map[string]bool)
	r := bufio.NewReader(f)
	for n := 1; ; n++ {
		line, readErr := r.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			var b backup
			if err := json.Unmarshal(line, &b); err != nil || b.ID == "" {
				// Cut by a crash, so before the chapters were changed.
				log("line %d of %s cannot be read, ignored", n, f.Name())
			} else if !seen[b.ID] {
				seen[b.ID] = true
				out = append(out, b)
			}
		}
		if errors.Is(readErr, io.EOF) {
			return out, nil
		}
		if readErr != nil {
			return nil, fmt.Errorf("reading the saved chapters: %w", readErr)
		}
	}
}

// bookFiles remembers the original names of the files of a book, and the
// renaming in progress if there is one.
type bookFiles struct {
	ID      string     `json:"id"`
	Title   string     `json:"title"`
	Folder  string     `json:"folder"` // relative to the library folder
	Files   []fileName `json:"files,omitempty"`
	Journal *journal   `json:"journal,omitempty"`
	Rescan  bool       `json:"rescan,omitempty"` // the server does not know the names yet
	// Chapters are to be sent once the server has read the new names. Without them
	// a run that stops there would leave the titles that the server made itself.
	Chapters []Chapter `json:"chapters,omitempty"`
}

// unfinished reports whether a renaming still has something to do.
func (b bookFiles) unfinished() bool { return b.Journal != nil || b.Rescan || b.Chapters != nil }

type fileName struct {
	Original string `json:"original"`
	Name     string `json:"name"`
}

// renamed reports whether a file does not have its original name.
func (b bookFiles) renamed() bool {
	for _, f := range b.Files {
		if f.Name != f.Original {
			return true
		}
	}
	return false
}

func (st *store) filesPath(id string) string {
	return filepath.Join(st.dir, namesDir, url.PathEscape(id)+".json")
}

func (st *store) bookFiles(id string) (bookFiles, error) {
	var b bookFiles
	err := readJSON(st.filesPath(id), &b)
	return b, err
}

// saveBookFiles writes b, or removes its file when there is nothing to remember.
func (st *store) saveBookFiles(b bookFiles) error {
	path := st.filesPath(b.ID)
	if !b.renamed() && !b.unfinished() {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("saving the file names: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("saving the file names: %w", err)
	}
	return writeJSON(path, b)
}

// allBookFiles returns every book with renamed files.
func (st *store) allBookFiles() ([]bookFiles, error) {
	entries, err := os.ReadDir(filepath.Join(st.dir, namesDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("reading the state: %w", err)
	}
	var out []bookFiles
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		var b bookFiles
		if err := readJSON(filepath.Join(st.dir, namesDir, e.Name()), &b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}
