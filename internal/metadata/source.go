package metadata

import (
	"context"

	"audiosort/pkg/models"
)

// MetadataSource defines the interface for metadata providers
type MetadataSource interface {
	// Name returns the identifier of the source
	Name() string

	// Search queries the source for book metadata
	Search(ctx context.Context, query string) ([]models.BookMetadata, error)

	// Priority is the source's intrinsic preference (lower is higher
	// priority). Fetcher queries all sources concurrently and breaks ties by
	// the order the sources were given in (the user's configured order), not
	// by Priority.
	Priority() int

	// Supports checks if the source supports a given language
	Supports(language string) bool
}
