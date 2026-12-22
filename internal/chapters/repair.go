package chapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// rescanPause is the least time between two rescans of the same book.
const rescanPause = time.Hour

var errNoLibrary = errors.New("the path of the library folder is needed")

func (r *run) openBook(relPath string) (*os.Root, error) {
	if r.library == nil {
		return nil, errNoLibrary
	}
	return openBook(r.library, relPath)
}

func (r *run) scan(relPath string) (folder, error) {
	if r.shared[relPath] {
		return folder{}, fmt.Errorf("two library folders have a book at %s, its files cannot be told apart", relPath)
	}
	book, err := r.openBook(relPath)
	if err != nil {
		return folder{}, err
	}
	defer book.Close()
	return scanFolder(book)
}

// repair fixes what a scan made while a book was being copied leaves behind.
func (r *run) repair(ctx context.Context, items []ItemSummary) error {
	type place struct{ folder, path string }
	valid := make(map[place]string)
	for _, it := range items {
		if !it.Missing {
			valid[place{it.FolderID, it.RelPath}] = it.ID
		}
	}
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.opts.ItemID != "" && it.ID != r.opts.ItemID {
			continue
		}
		if it.Missing {
			// Without its folder, a book could be mistaken for one of another library.
			twin := valid[place{it.FolderID, it.RelPath}]
			if it.FolderID != "" && it.RelPath != "" && twin != "" {
				rep := Repair{ID: it.ID, Title: it.Title, Action: RemoveGhost, Reason: it.RelPath}
				if err := r.fix(ctx, rep, func() error { return r.removeGhost(ctx, it, twin) }); err != nil {
					return err
				}
			}
			continue
		}
		if err := r.checkFileCount(ctx, it); err != nil {
			return err
		}
	}
	return nil
}

// removeGhost removes the entry of a book whose files belong to another entry. The
// listing can be old by now, and a scan can give the files back to either entry,
// so both are looked at again: removing the wrong one loses the progress of its
// listeners.
func (r *run) removeGhost(ctx context.Context, ghost ItemSummary, twin string) error {
	now, err := r.Server.Item(ctx, ghost.ID)
	if err != nil {
		return err
	}
	other, err := r.Server.Item(ctx, twin)
	if err != nil {
		return err
	}
	if !now.Missing || other.Missing || now.RelPath != ghost.RelPath || other.RelPath != ghost.RelPath {
		return errors.New("the server changed one of the two entries since, nothing was removed")
	}
	if len(other.AudioFiles) == 0 || !r.hasFiles(other) {
		return errors.New("the other entry does not have the files of the folder, nothing was removed")
	}
	return r.Server.RemoveItem(ctx, ghost.ID)
}

// hasFiles reports whether the files of a book are those on the disk.
func (r *run) hasFiles(item Item) bool {
	if disk, err := r.scan(item.RelPath); err == nil {
		return disk.holds(withoutDoubles(item.AudioFiles))
	}
	// A book can be a single file without a folder.
	local := filepath.FromSlash(item.RelPath)
	if r.shared[item.RelPath] || !filepath.IsLocal(local) {
		return false
	}
	info, err := r.library.Lstat(local)
	return err == nil && info.Mode().IsRegular()
}

// checkFileCount asks for a rescan when the server and the disk do not have the
// same number of audio files.
func (r *run) checkFileCount(ctx context.Context, it ItemSummary) error {
	disk, err := r.scan(it.RelPath)
	if err != nil {
		return nil // a single file, or a folder this machine does not see
	}
	if disk.files == 0 || len(disk.audio) == it.NumAudioFiles || r.now().Sub(disk.newest) < settleTime {
		return nil
	}
	reason := fmt.Sprintf("%d files on the server, %d on the disk", it.NumAudioFiles, len(disk.audio))
	return r.askRescan(ctx, Item{ID: it.ID, Title: it.Title}, reason)
}

// askRescan rescans a book, at most once an hour. It does nothing unless repairs
// were asked for.
func (r *run) askRescan(ctx context.Context, item Item, reason string) error {
	last := r.store.data.Rescans
	if !r.opts.Repair || r.now().Sub(last[item.ID]) < rescanPause {
		return nil
	}
	for id, at := range last {
		if r.now().Sub(at) >= rescanPause {
			delete(last, id)
		}
	}
	last[item.ID] = r.now()
	if r.opts.Apply {
		if err := r.store.save(); err != nil {
			return err
		}
	}
	rep := Repair{ID: item.ID, Title: item.Title, Action: RescanFiles, Reason: reason}
	return r.fix(ctx, rep, func() error { return r.Server.Rescan(ctx, item.ID) })
}

// dropDoubles sends back the list of files without the repeated ones. It reports
// whether the book can be handled further.
func (r *run) dropDoubles(ctx context.Context, item Item, unique []AudioFile, listed int, disk folder) (bool, error) {
	inodes, seen := make([]string, len(unique)), make(map[string]bool)
	for i, f := range unique {
		inodes[i] = f.Ino
		seen[f.Ino] = true
	}
	for _, f := range playingFiles(item) {
		seen[f.Ino] = true
	}
	// The server knows files by inode: one inode per file, or the wrong one goes.
	if len(seen) != len(unique) || seen[""] || !disk.holds(unique) {
		return false, r.askRescan(ctx, item, "a file is listed twice")
	}
	rep := Repair{ID: item.ID, Title: item.Title, Action: DropDoubles,
		Reason: fmt.Sprintf("%d of %d entries", listed-len(unique), listed)}
	err := r.fix(ctx, rep, func() error { return r.Server.SetTracks(ctx, item.ID, inodes) })
	return r.report.Repairs[len(r.report.Repairs)-1].Outcome != Failed, err
}

// fix does a repair, or only reports it in a dry run. It returns an error only
// when the run was cancelled.
func (r *run) fix(ctx context.Context, rep Repair, do func() error) error {
	rep.Outcome = Proposed
	if r.opts.Apply {
		rep.Outcome = Applied
		if err := do(); err != nil {
			rep.Outcome, rep.Reason = Failed, err.Error()
		}
	}
	r.report.Repairs = append(r.report.Repairs, rep)
	return ctx.Err()
}
