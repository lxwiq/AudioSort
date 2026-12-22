package chapters

// RunOptions tells Run what to do. The zero value shows the chapter titles that
// would change in the whole library.
type RunOptions struct {
	// ItemID limits the run to one book, even if it was handled before.
	ItemID string
	// Apply makes the changes. Without it nothing is written anywhere.
	Apply bool
	// RenameFiles also names the audio files after their chapters ("01 - Chapitre
	// 1.mp3"), for books made of several files. It needs Service.LibraryDir.
	RenameFiles bool
	// Repair also fixes what the server got wrong while a book was being copied:
	// duplicate entries, files listed twice, missing files. It needs
	// Service.LibraryDir.
	Repair bool
}

// Report is what a run did, or would do.
type Report struct {
	Applied   bool // false for a dry run: nothing was changed
	Checked   int  // books in the scope of the run
	Unchanged int  // of which already in order
	Repairs   []Repair
	Books     []BookReport // the others, and with ItemID the book in any case
}

// Outcome is what happened to a book or to a repair.
type Outcome string

const (
	Proposed  Outcome = "proposed" // dry run: Apply would do it
	Applied   Outcome = "applied"
	Restored  Outcome = "restored"
	Unchanged Outcome = "unchanged"
	Skipped   Outcome = "skipped" // cannot be handled now, a later run tries again
	Failed    Outcome = "failed"
)

// BookReport is the result for one book.
type BookReport struct {
	ID      string
	Title   string
	Outcome Outcome
	// Reason says why the book was skipped, failed or left unchanged. For the
	// others it is what came of the official chapters. It may be empty.
	Reason string

	Official      bool // the new chapters are those published by Audible
	Before, After int  // number of chapters
	Changed       int  // chapter titles that differ
	Samples       []Sample

	FilesRenamed int // files renamed, or to rename
	FileSamples  []Sample
}

// Sample is one title or file name before and after. Before is empty for a
// chapter that did not exist, After for one that is gone.
type Sample struct {
	Before, After string
}

// Repair is one correction in the database of the server.
type Repair struct {
	ID      string
	Title   string
	Action  RepairAction
	Outcome Outcome
	Reason  string // error of a failed repair, or details
}

// RepairAction is a kind of repair.
type RepairAction string

const (
	RemoveGhost RepairAction = "remove duplicate entry" // same folder as another book, files missing
	RescanFiles RepairAction = "rescan files"           // not the same files as on the disk
	DropDoubles RepairAction = "drop repeated files"    // the same file listed twice
)
