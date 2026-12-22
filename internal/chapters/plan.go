package chapters

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

var seriesNumber = regexp.MustCompile(`#[^\s\p{Z}]+`)

// knownWords returns what the chapter names of a book are likely to repeat.
func knownWords(item Item) string {
	return strings.Join([]string{item.Title, item.Subtitle, seriesNumber.ReplaceAllString(item.Series, "")}, " ")
}

// playingFiles returns the files that are played, in order.
func playingFiles(item Item) []AudioFile {
	files := slices.DeleteFunc(slices.Clone(item.AudioFiles), func(f AudioFile) bool { return f.Excluded })
	slices.SortStableFunc(files, func(a, b AudioFile) int { return cmp.Compare(a.Index, b.Index) })
	return files
}

// chaptersFromFiles reports whether the files are the chapters: there are
// several, and none has chapters of its own.
func chaptersFromFiles(files []AudioFile) bool {
	return len(files) >= 2 && !slices.ContainsFunc(files, func(f AudioFile) bool { return f.HasChapters })
}

// sameChapters reports whether a list would change nothing for the listener.
func sameChapters(a, b []Chapter) bool { return alike(a, b, sameMoment) }

// identical is sameChapters for a list that has to come back as it was.
func identical(a, b []Chapter) bool {
	return alike(a, b, 0.01) && slices.EqualFunc(a, b, func(x, y Chapter) bool { return math.Abs(x.End-y.End) < 0.01 })
}

func alike(a, b []Chapter, tolerance float64) bool {
	return slices.EqualFunc(a, b, func(x, y Chapter) bool {
		return x.Title == y.Title && math.Abs(x.Start-y.Start) < tolerance
	})
}

func titlesOf(list []Chapter) []string {
	out := make([]string, len(list))
	for i, c := range list {
		out[i] = c.Title
	}
	return out
}

func withTitles(list []Chapter, titles []string) []Chapter {
	out := slices.Clone(list)
	for i, title := range titles {
		out[i].Title = title
	}
	return out
}

// draft is all that the chapters and the file names of a book depend on.
type draft struct {
	item     Item
	fallback string      // language of the books without one
	files    []AudioFile // in playing order, when they are the chapters
	// originals are the names of the files before they were renamed. They say more
	// than the ones made from them.
	originals []string
	official  *OfficialChapters // nil when they were not asked for
	keep      bool              // the titles were cleaned before, somebody may have changed them since
	// taken holds the names used in the folder of the book, nil when the files
	// keep their names.
	taken map[string]bool
}

// decision is what a draft leads to.
type decision struct {
	chapters []Chapter
	official string   // what came of the official chapters
	replaced bool     // they are in chapters
	targets  []string // new name of each file, nil when they stay
}

func (a decision) equal(b decision) bool {
	return sameChapters(a.chapters, b.chapters) && slices.Equal(a.targets, b.targets)
}

// decide returns what the book should be, so that deciding again on the result
// changes nothing: not in the next run, not when the state is lost, not when the
// official chapters cannot be had that day. A book for which there is no such
// result is left as it is.
func (d draft) decide() decision {
	first := d.once()
	last := first
	for range maxPasses {
		next := last
		for _, again := range d.after(last) {
			if next = again.once(); !next.equal(last) {
				break
			}
		}
		if next.equal(last) {
			last.official, last.replaced = first.official, first.replaced
			return last
		}
		last = next
	}
	if d.official != nil { // they contradict the names of this book in some way
		d.official = nil
		out := d.decide()
		out.official = officialRefused
		return out
	}
	asIs := decision{chapters: d.item.Chapters}
	if d.taken != nil {
		asIs.targets = d.paths()
	}
	return asIs
}

// paths returns the present names of the files.
func (d draft) paths() []string {
	out := make([]string, len(d.files))
	for i, f := range d.files {
		out[i] = f.Path
	}
	return out
}

// after returns what a later run can start from once the decision is carried out.
func (d draft) after(done decision) []draft {
	next := d
	next.item.Chapters = done.chapters
	if done.targets != nil {
		next.files = slices.Clone(d.files)
		next.taken = make(map[string]bool, len(d.taken))
		for i, target := range done.targets {
			next.files[i].Path = target
			next.taken[nameKey(target)] = true
		}
	}
	offline, forgotten := next, next
	offline.official = nil
	forgotten.originals = nil
	return []draft{next, offline, forgotten}
}

// once is one pass. The files give the titles where the server has none, then
// come the official chapters.
func (d draft) once() decision {
	l := d.language()
	known := knownWords(d.item)
	out := decision{chapters: d.item.Chapters}
	var named []string // a title for each file
	if d.files != nil {
		named = fileTitles(d.item, l, d.fileNames())
		if !d.keep {
			out.chapters = d.fromFiles(l, named, known)
		}
	} else if !d.keep && len(d.item.Chapters) >= 2 {
		out.chapters = withTitles(d.item.Chapters, l.names(titlesOf(d.item.Chapters), known, true))
	}
	if d.official != nil {
		list, status := mergeOfficial(*d.official, d.item.Duration, out.chapters, known, l)
		if out.official = status; list != nil {
			out.chapters, out.replaced = list, true
		}
	}
	if d.taken != nil {
		out.targets = d.targets(l, named, out.chapters)
	}
	return out
}

func (d draft) fileNames() []string {
	if d.originals != nil {
		return d.originals
	}
	return d.paths()
}

// language returns the language to write in: that of the entry, unless the names
// are already in the preferred one. A German edition can be told in French.
func (d draft) language() *language {
	own, preferred := languageOf(d.item.Language, d.fallback), languageOf(d.fallback)
	if own == preferred {
		return own
	}
	names := append(titlesOf(d.item.Chapters), d.paths()...)
	if n := preferred.labelled(names); n > 0 && n >= own.labelled(names) {
		return preferred
	}
	return own
}

// fromFiles returns the chapters of a book whose files are its chapters. The
// titles on the server are kept when they say as much as the names of the files:
// they may have been typed by hand. Those that the server made itself are the
// names of the files, and are not kept.
func (d draft) fromFiles(l *language, named []string, known string) []Chapter {
	current := d.item.Chapters
	if !follows(current, d.files) {
		if covers(current, d.files) {
			return withTitles(current, l.names(titlesOf(current), known, true))
		}
		return oneChapterPerFile(d.files, named)
	}
	titles := titlesOf(current)
	raw := d.raw(titles)
	kept := make([]string, 0, len(titles))
	for i, title := range titles {
		if !raw[i] {
			kept = append(kept, title)
		}
	}
	kept = l.names(kept, known, true)
	for i := range titles {
		if raw[i] {
			titles[i] = named[i]
		} else {
			titles[i], kept = kept[0], kept[1:]
		}
	}
	list := withTitles(current, titles)
	return mergeTitles(withTitles(current, named), list)
}

// raw tells which titles are only the name of a file. It can be another file than
// that of the chapter, when the order has changed since.
func (d draft) raw(titles []string) []bool {
	stems := make(map[string]bool, len(d.files))
	for _, name := range d.paths() {
		stems[plain(stem(name))] = true
	}
	out := make([]bool, len(titles))
	for i, title := range titles {
		out[i] = stems[plain(title)] || strings.TrimSpace(title) == ""
	}
	return out
}

// targets returns the name that each file should have. They keep names that are
// already as this package makes them, and good enough for a title.
func (d draft) targets(l *language, named []string, chapters []Chapter) []string {
	paths := d.paths()
	titles := make([]string, len(paths))
	for i, name := range paths {
		_, title, _ := strings.Cut(stem(name), " - ")
		titles[i] = mark(title)
	}
	if slices.Equal(paths, l.targetNames(d.files, titles, d.taken)) &&
		slices.Equal(titles, l.names(titles, knownWords(d.item), true)) {
		return paths
	}
	if follows(chapters, d.files) {
		named = titlesOf(chapters)
	}
	return l.targetNames(d.files, named, d.taken)
}

// fileTitles names each file after its original name. A file that only bears the
// title of the book says nothing.
func fileTitles(item Item, l *language, names []string) []string {
	titles := l.names(names, knownWords(item), false)
	for i, name := range titles {
		if fold(name) == fold(item.Title) {
			titles[i] = l.partN(i + 1)
		}
	}
	return titles
}

// oneChapterPerFile lays the chapters out end to end.
func oneChapterPerFile(files []AudioFile, titles []string) []Chapter {
	out := make([]Chapter, len(files))
	at := 0.0
	for i, f := range files {
		out[i] = Chapter{ID: i, Start: round(at), End: round(at + f.Duration), Title: titles[i]}
		at += f.Duration
	}
	return out
}

func totalDuration(files []AudioFile) float64 {
	total := 0.0
	for _, f := range files {
		total += f.Duration
	}
	return total
}

// follows reports whether there is one chapter for each file.
func follows(list []Chapter, files []AudioFile) bool {
	if len(list) != len(files) {
		return false
	}
	at := 0.0
	for i, f := range files {
		if math.Abs(list[i].Start-at) >= sameMoment {
			return false
		}
		at += f.Duration
	}
	return true
}

// covers reports whether the chapters are those of the whole book. Somebody chose
// them if they do not follow the files: one chapter per file would be a loss.
func covers(list []Chapter, files []AudioFile) bool {
	return len(list) >= 2 && math.Abs(list[len(list)-1].End-totalDuration(files)) <= sameRecording
}

// originalNames returns the names the files had before they were renamed.
func originalNames(files []AudioFile, known []fileName) []string {
	original := make(map[string]string, len(known))
	for _, f := range known {
		original[f.Name] = f.Original
	}
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = cmp.Or(original[f.Path], f.Path)
	}
	return out
}

// lookAtFiles completes the draft of a book whose files are its chapters. It
// returns the reason why the book cannot be handled now, if any. An error stops
// the whole run.
func (r *run) lookAtFiles(ctx context.Context, d *draft, p *plan) (string, error) {
	unique := withoutDoubles(d.files)
	doubles := len(unique) != len(d.files)
	if doubles && !r.opts.Repair {
		return "the server lists a file twice", nil
	}
	var disk folder
	if doubles || r.opts.RenameFiles {
		var err error
		if disk, err = r.scan(p.item.RelPath); err != nil {
			return err.Error(), nil
		}
	}
	if doubles {
		done, err := r.dropDoubles(ctx, p.item, unique, len(d.files), disk)
		if err != nil || !done {
			return "the server lists a file twice", err
		}
		d.files, p.item.AudioFiles = unique, unique
		p.item.Duration = totalDuration(unique)
		d.item = p.item
		if len(unique) < 2 {
			return "only one file is left, a later run handles it", nil
		}
	}
	if slices.ContainsFunc(d.files, func(f AudioFile) bool { return f.Duration <= 0 }) {
		return "the server has not read the duration of every file yet", r.askRescan(ctx, p.item, "durations not read yet")
	}
	// The files that the user took out of the book are in its folder too.
	if listed := withoutDoubles(p.item.AudioFiles); r.opts.RenameFiles && !disk.holds(listed) {
		reason := fmt.Sprintf("the server lists %d files, not the same as the %d on the disk", len(listed), len(disk.audio))
		return reason, r.askRescan(ctx, p.item, reason)
	}
	known, err := r.store.bookFiles(p.item.ID)
	if err != nil {
		return "", err
	}
	if len(known.Files) > 0 {
		d.originals = originalNames(d.files, known.Files)
	}
	if r.opts.RenameFiles && (!d.keep || !r.store.data.Books[p.item.ID].FilesNamed) {
		d.taken = disk.entries
	}
	p.changed = disk.newest
	p.files = known
	p.files.ID, p.files.Title, p.files.Folder = p.item.ID, p.item.Title, p.item.RelPath
	p.files.Files = slices.DeleteFunc(slices.Clone(known.Files), func(k fileName) bool {
		return !disk.audio[k.Name] // replaced since: its old name is of no use
	})
	return "", nil
}

// withoutDoubles keeps the first entry of each path.
func withoutDoubles(files []AudioFile) []AudioFile {
	seen := make(map[string]bool, len(files))
	var out []AudioFile
	for _, f := range files {
		if !seen[f.Path] {
			seen[f.Path] = true
			out = append(out, f)
		}
	}
	return out
}
