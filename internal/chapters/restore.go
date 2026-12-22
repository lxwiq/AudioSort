package chapters

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

func (r *run) renamer(files *bookFiles) (rn renamer, closeBook func(), err error) {
	book, err := r.openBook(files.Folder)
	if err != nil {
		return renamer{}, nil, err
	}
	return renamer{book: book, disk: r.disk(book), files: files, save: r.store.saveBookFiles},
		func() { _ = book.Close() }, nil
}

// renameBook renames the files of a book. The server gets the chapters before if
// that is undone later, and after if it is done. Nothing has changed if it fails.
func (r *run) renameBook(files bookFiles, moves []move, before, after []Chapter) error {
	rn, closeBook, err := r.renamer(&files)
	if err != nil {
		return err
	}
	defer closeBook()
	return rn.apply(moves, before, after)
}

// finishRename completes what a renaming leaves to do: undo it if it was
// interrupted, tell the server about the names, then give it the chapters.
func (r *run) finishRename(ctx context.Context, id string) error {
	files, err := r.store.bookFiles(id)
	if err != nil {
		return err
	}
	if files.Journal != nil {
		rn, closeBook, err := r.renamer(&files)
		if err == nil {
			err = rn.undo()
			closeBook()
		}
		if err != nil {
			return fmt.Errorf("undoing an interrupted renaming: %w; the old names are kept in %s", err, r.store.filesPath(id))
		}
	}
	if files.Rescan {
		if err := r.Server.Rescan(ctx, id); err != nil {
			return fmt.Errorf("rescanning the renamed files: %w", err)
		}
		files.Rescan = false
		if err := r.store.saveBookFiles(files); err != nil {
			return err
		}
	}
	if files.Chapters == nil {
		return nil
	}
	item, err := r.Server.Item(ctx, id)
	if err != nil {
		return err
	}
	list := files.Chapters
	files.Chapters = nil
	if !fits(list, 0, item.Duration) {
		return errors.Join(errors.New("the book has other files than when they were renamed, the next run names its chapters"),
			r.store.saveBookFiles(files))
	}
	if !identical(item.Chapters, list) {
		if err := r.Server.SetChapters(ctx, id, list); err != nil {
			return fmt.Errorf("setting the chapters: %w", err)
		}
	}
	return r.store.saveBookFiles(files)
}

// finishRenames does it for every book left halfway by an earlier run. It comes
// first: the files of such a book may still have their temporary names.
func (r *run) finishRenames(ctx context.Context, items []ItemSummary) error {
	all, err := r.store.allBookFiles()
	if err != nil {
		return err
	}
	for _, b := range all {
		if !b.unfinished() {
			continue
		}
		if b.Journal == nil && !slices.ContainsFunc(items, func(it ItemSummary) bool { return it.ID == b.ID }) {
			b.Rescan, b.Chapters = false, nil // the book left the library
			if r.opts.Apply {
				if err := r.store.saveBookFiles(b); err != nil {
					return err
				}
			}
			continue
		}
		r.halfway[b.ID] = true
		if !r.opts.Apply {
			r.skip(b.ID, b.Title, "a renaming was interrupted, a run that makes changes must finish it first")
			continue
		}
		rep := BookReport{ID: b.ID, Title: b.Title, Outcome: Applied, Reason: "an interrupted renaming was completed"}
		if b.Journal != nil {
			rep.Outcome, rep.Reason = Restored, "an interrupted renaming was undone"
		}
		if err := r.finishRename(ctx, b.ID); err != nil {
			if err := r.fail(ctx, rep, err); err != nil {
				return err
			}
			continue
		}
		r.add(rep)
	}
	return nil
}

// sameLength is how far apart, in seconds, two durations of the same files can be.
const sameLength = 5

// fits reports whether chapters made for a book of so many seconds (0 when
// unknown) are right for one that now lasts present seconds.
func fits(list []Chapter, duration, present float64) bool {
	if present <= 0 || len(list) == 0 {
		return true
	}
	if duration > 0 && math.Abs(duration-present) > sameLength {
		return false
	}
	return list[len(list)-1].End <= present+sameLength
}

// Restore puts back the original chapters and file names of a book, or of all of
// them when target is "all". What cannot be put back is in the Reason of the book,
// and another call tries again. Later runs leave these books alone, unless they
// are given by ItemID.
func (s *Service) Restore(ctx context.Context, target string) (Report, error) {
	r, err := s.start(RunOptions{Apply: true})
	if err != nil {
		return r.report, err
	}
	defer r.close()
	backups, err := r.store.firstBackups(r.Log)
	if err != nil {
		return r.report, err
	}
	renamed, err := r.store.allBookFiles()
	if err != nil {
		return r.report, err
	}
	for _, b := range renamed {
		if !slices.ContainsFunc(backups, func(old backup) bool { return old.ID == b.ID }) {
			backups = append(backups, backup{ID: b.ID, Title: b.Title})
		}
	}
	if target != "all" {
		backups = slices.DeleteFunc(backups, func(b backup) bool { return b.ID != target })
	}
	if len(backups) == 0 {
		return r.report, fmt.Errorf("nothing was saved for %q", target)
	}
	for _, b := range backups {
		if err := ctx.Err(); err != nil {
			return r.report, err
		}
		r.report.Checked++
		if err := r.restore(ctx, b); err != nil {
			return r.report, err
		}
	}
	return r.report, nil
}

func (r *run) restore(ctx context.Context, b backup) error {
	rep := BookReport{ID: b.ID, Title: b.Title, Outcome: Restored}
	if err := r.finishRename(ctx, b.ID); err != nil {
		return r.fail(ctx, rep, err)
	}
	item, err := r.Server.Item(ctx, b.ID) // after the rescan, which can change the chapters
	if err != nil {
		return r.fail(ctx, rep, err)
	}
	files, err := r.store.bookFiles(b.ID)
	if err != nil {
		return err
	}
	if item.RelPath != "" {
		files.Folder = item.RelPath
	}
	p := plan{item: item, chapters: item.Chapters}
	var left []string // what cannot be put back
	if b.Chapters != nil {
		if fits(b.Chapters, b.Duration, item.Duration) {
			p.chapters = b.Chapters
		} else {
			left = append(left, fmt.Sprintf("the chapters are those of a book of %.0f s, and it now lasts %.0f s",
				max(b.Duration, b.Chapters[len(b.Chapters)-1].End), item.Duration))
		}
	}
	moves, kept := r.oldNames(files)
	p.moves, left = moves, append(left, kept...)

	rep.Before = len(item.Chapters)
	rep.describe(p)
	chapters := !identical(item.Chapters, p.chapters)
	if !chapters && len(p.moves) == 0 {
		if len(left) > 0 {
			return r.fail(ctx, rep, fmt.Errorf("nothing could be put back: %s", summary(left)))
		}
		rep.Outcome = Unchanged
		r.report.Unchanged++
		r.add(rep)
		return r.markRestored(b.ID, item, p)
	}

	if err := r.backUp(item); err != nil {
		return err
	}
	if len(p.moves) > 0 {
		// Whatever becomes of the names, the chapters must be the original ones.
		if err := r.renameBook(files, p.moves, p.chapters, p.chapters); err != nil {
			left = append(left, "the file names: "+err.Error())
			p.moves, rep.FilesRenamed, rep.FileSamples = nil, 0, nil
		} else if err := r.finishRename(ctx, b.ID); err != nil {
			return r.fail(ctx, rep, err)
		}
	}
	if len(p.moves) == 0 && chapters {
		if err := r.Server.SetChapters(ctx, b.ID, p.chapters); err != nil {
			return r.fail(ctx, rep, fmt.Errorf("setting the chapters: %w", err))
		}
	}
	if len(left) > 0 {
		rep.Reason = "not everything could be put back: " + summary(left)
	}
	r.add(rep)
	return r.markRestored(b.ID, item, p)
}

func (r *run) markRestored(id string, item Item, p plan) error {
	return r.store.setBook(id, bookState{Files: len(item.AudioFiles), Chapters: len(p.chapters), Restored: true})
}

func summary(list []string) string {
	const shown = 3
	if len(list) > shown {
		list = append(slices.Clone(list[:shown]), fmt.Sprintf("and %d more", len(list)-shown))
	}
	return strings.Join(list, "; ")
}

// oldNames returns the moves that give the renamed files of a book their original
// names, and says which files cannot have theirs. Those stay in the state, so
// that a later call can still do it.
func (r *run) oldNames(files bookFiles) (moves []move, kept []string) {
	if !files.renamed() {
		return nil, nil
	}
	disk, err := r.scan(files.Folder)
	if err != nil {
		return nil, []string{"the file names: " + err.Error()}
	}
	claimed := make(map[string]bool) // the original names given so far
	for i, f := range files.Files {
		switch key := nameKey(f.Original); {
		case f.Name == f.Original:
		case !disk.audio[f.Name]:
			kept = append(kept, f.Name+" is not there any more")
		case claimed[key]:
			kept = append(kept, fmt.Sprintf("%s was called %s, like another file", f.Name, f.Original))
		default:
			claimed[key] = true
			moves = append(moves, newMove(i, f.Name, f.Original))
		}
	}
	// A name is free when nothing has it, or when the file that has it leaves it.
	// Each file that has to stay can block another one.
	for {
		vacated := make(map[string]bool, len(moves))
		for _, m := range moves {
			vacated[nameKey(m.From)] = true
		}
		blocked := func(m move) bool { return disk.entries[nameKey(m.To)] && !vacated[nameKey(m.To)] }
		if !slices.ContainsFunc(moves, blocked) {
			return moves, kept
		}
		for _, m := range moves {
			if blocked(m) {
				kept = append(kept, fmt.Sprintf("%s cannot be called %s again, another file has this name", m.From, m.To))
			}
		}
		moves = slices.DeleteFunc(moves, blocked)
	}
}
