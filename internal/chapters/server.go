// Package chapters gives audiobooks readable chapter titles, in the media server
// and, when asked, in the names of the audio files. The contents of the files are
// never changed.
package chapters

import "context"

// Server is the media server holding the books (Audiobookshelf).
type Server interface {
	// Items lists the books of every book library.
	Items(ctx context.Context) ([]ItemSummary, error)
	// Item returns one book with its audio files and chapters.
	Item(ctx context.Context, id string) (Item, error)
	// SetChapters replaces all the chapters of a book. A nil error means that
	// the server accepted them.
	SetChapters(ctx context.Context, id string, chapters []Chapter) error
	// OfficialChapters returns the chapters published by Audible for this ASIN
	// in this region ("fr", "us"...). When there are none it returns a zero
	// value and a nil error, so that a failed lookup is never taken for a book
	// without official chapters.
	OfficialChapters(ctx context.Context, asin, region string) (OfficialChapters, error)
	// Rescan makes the server read the files of a book again, and returns when it
	// is done. That can take minutes for a large book.
	Rescan(ctx context.Context, id string) error
	// RemoveItem removes a book from the database of the server. It must never
	// delete the files.
	RemoveItem(ctx context.Context, id string) error
	// SetTracks replaces the audio files of a book by the ones with these inodes
	// (AudioFile.Ino), in playing order, none of them excluded.
	SetTracks(ctx context.Context, id string, inodes []string) error
}

// ItemSummary is a book as the library listing returns it. The counts decide
// whether the full book is worth fetching.
type ItemSummary struct {
	ID            string
	Title         string
	NumAudioFiles int // excluded ones too
	NumChapters   int
	Missing       bool   // the server no longer finds the files of this book
	FolderID      string // the library folder that holds the book
	RelPath       string // the book inside that folder, with forward slashes
}

// Item is a book with everything needed to name its chapters.
type Item struct {
	ID       string
	Title    string
	Subtitle string
	Author   string
	Series   string // as displayed by the server, for example "The Saga #3"
	Language string // free text, may be empty
	ASIN     string // may be empty
	Missing  bool
	RelPath  string // the book inside its library folder, with forward slashes

	Duration   float64     // seconds, 0 when unknown
	AudioFiles []AudioFile // in any order
	Chapters   []Chapter   // in playing order
}

// AudioFile is one audio file of a book.
type AudioFile struct {
	Index       int     // position in the playing order
	Path        string  // relative to the book folder, with forward slashes
	Ino         string  // inode, which identifies the file for the server
	Duration    float64 // seconds, 0 when the server has not read it yet
	HasChapters bool    // the file itself carries chapters
	Excluded    bool    // the user removed this file from the book
}

// Chapter is a chapter as the server stores it, times in seconds. The JSON names
// are those of the Audiobookshelf API and of the backup file.
type Chapter struct {
	ID    int     `json:"id"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Title string  `json:"title"`
}

// OfficialChapters is the chapter list published for the original recording.
type OfficialChapters struct {
	Chapters     []OfficialChapter
	RuntimeMs    int64 // 0 when not given
	BrandIntroMs int64 // length of the Audible jingle at the start
	BrandOutroMs int64 // and at the end
	Inaccurate   bool  // true only when the source says so explicitly
}

// OfficialChapter is one chapter of the original recording.
type OfficialChapter struct {
	Title    string
	StartMs  int64
	LengthMs int64
}
