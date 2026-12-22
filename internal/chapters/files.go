package chapters

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// settleTime is how long a folder must have been quiet before its files are
// renamed: a younger one may still be receiving files.
const settleTime = 10 * time.Minute

// audioExtensions are those that Audiobookshelf takes for audio. One missing here
// would make the disk and the server look different.
var audioExtensions = map[string]bool{
	".mp3": true, ".m4a": true, ".m4b": true, ".flac": true, ".ogg": true, ".opus": true, ".aac": true,
	".oga": true, ".mp4": true, ".wma": true, ".aiff": true, ".aif": true, ".wav": true, ".webm": true,
	".webma": true, ".mka": true, ".awb": true, ".caf": true, ".mpg": true, ".mpeg": true,
}

// openBook opens the folder of a book. The path comes from the server: os.Root
// refuses anything that leaves the library, symbolic links included.
func openBook(library *os.Root, relPath string) (*os.Root, error) {
	local := filepath.FromSlash(relPath)
	if !filepath.IsLocal(local) || filepath.Clean(local) == "." {
		return nil, fmt.Errorf("unsafe book folder %q", relPath)
	}
	book, err := library.OpenRoot(local)
	if err != nil {
		return nil, fmt.Errorf("opening the book folder: %w", err)
	}
	return book, nil
}

// folder is what a book folder holds. Paths use forward slashes.
type folder struct {
	audio   map[string]bool // audio files, hidden ones left out as the server does
	entries map[string]bool // every file and directory, by nameKey
	files   int             // files that are not hidden
	newest  time.Time       // last change of a file or directory
}

// nameKey makes equal two names that some file systems hold for the same.
func nameKey(name string) string { return strings.ToLower(norm.NFC.String(name)) }

func scanFolder(book *os.Root) (folder, error) {
	f := folder{audio: make(map[string]bool), entries: make(map[string]bool)}
	err := fs.WalkDir(book.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(f.newest) {
			f.newest = info.ModTime()
		}
		if name == "." {
			return nil
		}
		f.entries[nameKey(name)] = true
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		f.files++
		// A symbolic link is not counted, so the book does not match the list of
		// the server and is left alone.
		if d.Type().IsRegular() && audioExtensions[strings.ToLower(path.Ext(name))] {
			f.audio[name] = true
		}
		return nil
	})
	if err != nil {
		return folder{}, fmt.Errorf("listing the book folder: %w", err)
	}
	return f, nil
}

// holds reports whether these are exactly the audio files of the folder.
func (f folder) holds(files []AudioFile) bool {
	for _, a := range files {
		if !f.audio[a.Path] {
			return false
		}
	}
	return len(files) == len(f.audio)
}

var (
	unsafeChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	colon       = compile(`\s*:(?:\s+|\z)`)
)

// File names are limited to 255 bytes; the number and the extension need some.
const maxNameRunes, maxNameBytes = 120, 235

// fileTitle makes a chapter title usable as a file name on any system.
func (l *language) fileTitle(title string) string {
	s := colon.ReplaceAllString(l.unmark(title), " - ") // "Chapter 1: The Harbour"
	s = strings.Join(strings.Fields(unsafeChars.ReplaceAllString(s, "")), " ")
	s = upperFirst(strings.Trim(s, " .-"))
	runes := 0
	for i, r := range s {
		if runes == maxNameRunes || i+utf8.RuneLen(r) > maxNameBytes {
			s = s[:i]
			break
		}
		runes++
	}
	return strings.TrimRight(s, " .")
}

// targetNames returns the new path of each file, in its own directory. A name
// already taken by something that is not renamed gets a suffix.
func (l *language) targetNames(files []AudioFile, titles []string, taken map[string]bool) []string {
	free := make(map[string]bool, len(files)) // names that the renaming vacates
	for _, f := range files {
		free[nameKey(f.Path)] = true
	}
	used := make(map[string]bool, len(files))
	width := max(2, len(fmt.Sprint(len(files))))
	out := make([]string, len(files))
	for i, f := range files {
		base := fmt.Sprintf("%0*d - %s", width, i+1, l.fileTitle(titles[i]))
		for {
			out[i] = path.Join(path.Dir(f.Path), base+strings.ToLower(path.Ext(f.Path)))
			if key := nameKey(out[i]); !used[key] && (free[key] || !taken[key]) {
				used[key] = true
				break
			}
			base += "_"
		}
	}
	return out
}

// move is one file to rename. Files go through a temporary name because the new
// name of one may be the old name of another.
type move struct {
	From string `json:"from"`
	Temp string `json:"temp"`
	To   string `json:"to"`
}

// journal is a renaming in progress. It is on the disk before the first file
// moves, so an interrupted renaming can always be undone.
//
// First every file goes from From to Temp, and Vacated is false: a file is at one
// or the other. Then every file goes from Temp to To, and Vacated is true: a file
// is at one or the other. The flag is needed because To may be the From of another
// file, so the names alone do not tell the two steps apart. A file has both names
// for an instant, see renamer.move.
type journal struct {
	Vacated bool   `json:"vacated"`
	Moves   []move `json:"moves"`
	// Before holds the chapters to give back to the server if the renaming is
	// undone: it may make its own when it reads the files again.
	Before []Chapter `json:"before,omitempty"`
}

// newMoves returns the files whose name changes.
func newMoves(files []AudioFile, targets []string) []move {
	var out []move
	for i, f := range files {
		if f.Path != targets[i] {
			out = append(out, newMove(i, f.Path, targets[i]))
		}
	}
	return out
}

func newMove(i int, from, to string) move {
	return move{From: from, To: to, Temp: path.Join(path.Dir(from), fmt.Sprintf(".chapters-%04d%s", i+1, path.Ext(from)))}
}

// disk is what a renaming changes. *os.Root does it.
type disk interface {
	Link(from, to string) error
	Remove(name string) error
	Rename(from, to string) error
}

// renamer renames the files of one book.
type renamer struct {
	book  *os.Root
	disk  disk
	files *bookFiles
	save  func(bookFiles) error
}

// apply does all the moves or none. The contents and inodes of the files do not
// change: they may be hard links to files that a torrent client still shares.
// before and after are the chapters that the server must have once it has read the
// files again, if the moves are undone and if they are done.
func (r renamer) apply(moves []move, before, after []Chapter) error {
	if r.files.Journal != nil { // it is the only trace of files under a temporary name
		return errors.New("an earlier renaming is not finished")
	}
	if err := r.check(moves); err != nil {
		return err
	}
	r.files.Journal = &journal{Moves: moves, Before: before}
	if err := r.save(*r.files); err != nil {
		r.files.Journal = nil
		return err
	}
	if err := r.advance(moves); err != nil {
		if undo := r.undo(); undo != nil {
			return fmt.Errorf("%w; the old names are not all back, the next run tries again: %w", err, undo)
		}
		return err
	}
	done := *r.files
	done.Files, done.Journal, done.Rescan, done.Chapters = renameEntries(r.files.Files, moves), nil, true, after
	if err := r.save(done); err != nil {
		return err // the journal is still there: the next run undoes it all
	}
	*r.files = done
	return nil
}

// check refuses the moves that could lose a file, before anything is touched.
func (r renamer) check(moves []move) error {
	vacated := make(map[string]bool, len(moves))
	for _, m := range moves {
		vacated[nameKey(m.From)] = true
	}
	for _, m := range moves {
		for _, name := range []string{m.From, m.Temp, m.To} {
			if !filepath.IsLocal(filepath.FromSlash(name)) {
				return fmt.Errorf("unsafe file name %q", name)
			}
		}
		info, err := r.book.Lstat(filepath.FromSlash(m.From))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", m.From)
		}
		if err := r.free(m.Temp); err != nil {
			return err
		}
		if !vacated[nameKey(m.To)] {
			if err := r.free(m.To); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r renamer) advance(moves []move) error {
	for _, m := range moves {
		if err := r.move(m.From, m.Temp); err != nil {
			return err
		}
	}
	if err := r.mark(true); err != nil {
		return err
	}
	for _, m := range moves {
		if err := r.move(m.Temp, m.To); err != nil {
			return err
		}
	}
	r.sync(moves)
	return nil
}

// undo puts every file of the journal back, from any point of the renaming or of
// a previous undo. Nothing moves and the journal stays when a file is not found:
// part of the library may be missing, and its files are lost to the user if their
// temporary names are forgotten.
func (r renamer) undo() error {
	moves := r.files.Journal.Moves
	if err := r.allThere(); err != nil {
		return err
	}
	if r.files.Journal.Vacated {
		if err := each(moves, func(m move) error { return r.putBack(m.To, m.Temp, true) }); err != nil {
			return err
		}
		if err := r.mark(false); err != nil {
			return err
		}
	}
	if err := each(moves, func(m move) error { return r.putBack(m.Temp, m.From, false) }); err != nil {
		return err
	}
	r.sync(moves)
	done := *r.files
	done.Journal, done.Rescan, done.Chapters = nil, true, r.files.Journal.Before
	if err := r.save(done); err != nil {
		return err
	}
	*r.files = done
	return nil
}

func each(moves []move, do func(move) error) error {
	var errs []error
	for _, m := range moves {
		errs = append(errs, do(m))
	}
	return errors.Join(errs...)
}

// allThere checks that every file of the journal has one of the two names it can
// have in this step.
func (r renamer) allThere() error {
	return each(r.files.Journal.Moves, func(m move) error {
		name := m.From
		if r.files.Journal.Vacated {
			name = m.To
		}
		for _, name := range []string{m.Temp, name} {
			if info, err := r.lookup(name); err != nil || info != nil {
				return err
			}
		}
		return fmt.Errorf("%s is not found, neither under this name nor as %s", name, m.Temp)
	})
}

// putBack is move for a file that may already be at to. When another file is at
// from, foreign tells that it can only belong to somebody else and is left alone.
func (r renamer) putBack(from, to string, foreign bool) error {
	here, err := r.lookup(from)
	if err != nil {
		return err
	}
	there, err := r.lookup(to)
	switch {
	case err != nil:
		return err
	case here == nil && there == nil:
		return fmt.Errorf("%s is gone", from)
	case here == nil:
		return nil
	case there == nil:
		return r.move(from, to)
	case os.SameFile(here, there): // a move that was cut after its first half
		return r.disk.Remove(filepath.FromSlash(from))
	case foreign:
		return nil
	}
	return fmt.Errorf("%s already exists, so %s cannot have its name back", to, from)
}

// mark records which step the journal is in, once the disk is there too.
func (r renamer) mark(vacated bool) error {
	next := *r.files
	step := *r.files.Journal
	step.Vacated = vacated
	next.Journal = &step
	r.sync(step.Moves)
	if err := r.save(next); err != nil {
		return err
	}
	*r.files = next
	return nil
}

// move renames a file and never replaces another one. A hard link fails when the
// new name exists, where a rename would replace what a program has just written
// there. Between the link and the removal the file has both names: see putBack.
func (r renamer) move(from, to string) error {
	from, to = filepath.FromSlash(from), filepath.FromSlash(to)
	err := r.disk.Link(from, to)
	if err == nil {
		return r.disk.Remove(from)
	}
	if err := r.free(to); err != nil {
		return err
	}
	return r.disk.Rename(from, to) // no hard links on this file system
}

// lookup describes a file, and returns nil when there is none.
func (r renamer) lookup(name string) (os.FileInfo, error) {
	info, err := r.book.Lstat(filepath.FromSlash(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return info, err
}

func (r renamer) free(name string) error {
	info, err := r.lookup(name)
	if info != nil {
		return fmt.Errorf("%s already exists", name)
	}
	return err
}

// sync puts the renames on the disk, where the system can do it.
func (r renamer) sync(moves []move) {
	done := make(map[string]bool)
	for _, m := range moves {
		dir := path.Dir(m.From)
		if done[dir] {
			continue
		}
		done[dir] = true
		if d, err := r.book.Open(filepath.FromSlash(dir)); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
}

// renameEntries updates the known names after the moves, and keeps the oldest
// name of each file as its original one.
func renameEntries(known []fileName, moves []move) []fileName {
	original := make(map[string]string, len(known))
	for _, f := range known {
		original[f.Name] = f.Original
	}
	moved := make(map[string]bool, len(moves))
	var out []fileName
	for _, m := range moves {
		moved[m.From] = true
		first, ok := original[m.From]
		if !ok {
			first = m.From
		}
		out = append(out, fileName{Original: first, Name: m.To})
	}
	for _, f := range known {
		if !moved[f.Name] {
			out = append(out, f)
		}
	}
	return out
}
