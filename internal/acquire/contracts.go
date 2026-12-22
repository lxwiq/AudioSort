// Package acquire finds the audiobooks missing from a library, picks a safe
// release for each and hands them over at a measured pace. It talks to the
// outside world only through the interfaces below.
package acquire

import (
	"context"
	"errors"
	"time"

	"audiosort/internal/release"
)

// OwnedBook is a book already in the library.
type OwnedBook struct {
	ID    string
	ASIN  string // may be empty
	Title string
}

// Library is the media server holding the collection (Audiobookshelf).
type Library interface {
	Books(ctx context.Context) ([]OwnedBook, error)
}

// Shelf is a catalogue listing to discover books from.
type Shelf struct {
	Kind       ShelfKind
	CategoryID string // for ShelfCategory only
	Name       string // human label
}

type ShelfKind string

const (
	ShelfPopular  ShelfKind = "popular"
	ShelfNew      ShelfKind = "new"
	ShelfCategory ShelfKind = "category"
)

// ErrSeriesTooLong is returned (wrapped) by Catalog.Series when the series has
// more pages than the client reads. It is an answer about that series, not a
// failure of the catalogue.
var ErrSeriesTooLong = errors.New("too many volumes to read them all")

// ErrUnavailable is returned (wrapped) by Downloader.Submit and Reassign when the
// server is down or unreachable, which says nothing about the book.
var ErrUnavailable = errors.New("the downloader is not available")

// Catalog is the audiobook catalogue (Audible, through ReadMeABook).
type Catalog interface {
	// Book returns ErrNotFound (wrapped) when the catalogue has no such ASIN.
	Book(ctx context.Context, asin string) (release.Book, error)
	// Series returns every page of the series, or ErrSeriesTooLong (wrapped).
	Series(ctx context.Context, asin string) (release.Series, error)
	// Categories lists the category shelves chosen by the user.
	Categories(ctx context.Context) ([]Shelf, error)
	// Shelf returns one page (from 1) and whether there are more.
	Shelf(ctx context.Context, shelf Shelf, page int) (books []release.Book, more bool, err error)
	SearchBooks(ctx context.Context, query string) ([]release.Book, error)
}

// Request is a book already requested from the downloader.
type Request struct {
	ID        string
	ASIN      string
	Title     string // may be empty
	Status    string // see the Status constants
	Error     string
	UpdatedAt time.Time
}

const (
	StatusPending          = "pending"
	StatusAwaitingApproval = "awaiting_approval"
	StatusSearching        = "searching"
	StatusAwaitingSearch   = "awaiting_search"
	StatusDownloading      = "downloading"
	StatusProcessing       = "processing"
	StatusDownloaded       = "downloaded"
	StatusAvailable        = "available"
	StatusFailed           = "failed"
)

// Downloader searches the trackers and downloads releases (ReadMeABook).
type Downloader interface {
	Requests(ctx context.Context) ([]Request, error)
	// Search looks for releases. title and author are free text; asin helps the
	// server rank. An error is never the same thing as an empty result.
	Search(ctx context.Context, title, author, asin string) ([]release.Release, error)
	// SearchRequest is Search for an existing, stuck request. An empty title
	// keeps the server's own.
	SearchRequest(ctx context.Context, requestID, title string) ([]release.Release, error)
	// Submit requests a new book with this exact release. It is not idempotent
	// and must never be retried automatically.
	Submit(ctx context.Context, book release.Book, r release.Release) error
	// Reassign points an existing request at this release. Same warning.
	Reassign(ctx context.Context, requestID string, r release.Release) error
}

// Feed lists the latest releases of the trackers, newest first (Prowlarr).
type Feed interface {
	// Latest may return releases together with an error, when only some of the
	// trackers failed.
	Latest(ctx context.Context) ([]release.Release, error)
}
