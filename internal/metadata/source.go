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
}
