package models

import (
	"errors"
	"time"
)

var (
	ErrNoMetadataFound   = errors.New("no metadata found for query")
	ErrInvalidPath       = errors.New("invalid audiobook path")
	ErrDestinationExists = errors.New("destination already exists")
)

type Result struct {
	Audiobook *Audiobook
	Error     error
	// Warnings are non-fatal problems with a book that was otherwise
	// processed, such as a metadata.opf or cover that could not be written:
	// the book's audio files are in place, so it does not count as an error.
	Warnings []error
	Duration time.Duration
}

type Summary struct {
	Total     int
	Processed int
	Skipped   int
	Errors    int
	Duration  time.Duration
	Failures  []Result

	// Warnings is the number of warnings over all books, and Warned the
	// results of the books that have some (see Result.Warnings).
	Warnings int
	Warned   []Result
}
