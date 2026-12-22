package output

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"audiosort/internal/version"
	"audiosort/pkg/models"
)

const (
	// DefaultCoverTimeout bounds a whole cover download (connect + body),
	// whatever timeout the HTTP client itself has.
	DefaultCoverTimeout = 30 * time.Second

	// MaxCoverBytes is the largest cover image that will be saved.
	MaxCoverBytes = 10 << 20 // 10 MiB

	// sniffLen is how many leading bytes are inspected to identify the image
	// format (the same amount http.DetectContentType considers).
	sniffLen = 512
)

// coverExtensions maps the image types accepted as covers to the extension
// the file is saved with: a JPEG is written as cover.jpg, a PNG as cover.png...
var coverExtensions = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// coverFileNames lists every cover file name the writer can produce (plus the
// common .jpeg spelling), used to detect an existing cover.
var coverFileNames = []string{"cover.jpg", "cover.jpeg", "cover.png", "cover.gif", "cover.webp"}

// errCoverTooLarge is returned when the image exceeds MaxCoverBytes.
var errCoverTooLarge = fmt.Errorf("cover image exceeds %d bytes", MaxCoverBytes)

// CoverWriter downloads and saves cover images
type CoverWriter struct {
	basePath string
	client   *http.Client

	// SkipExisting keeps an existing cover image (cover.jpg, cover.png, ...)
	// and skips the download. It mirrors the skip_existing config setting.
	SkipExisting bool

	timeout  time.Duration
	maxBytes int64
}

// NewCoverWriter creates a new cover image writer. A nil client gets a default
// client; every download is bounded by DefaultCoverTimeout regardless.
func NewCoverWriter(basePath string, client *http.Client) *CoverWriter {
	if client == nil {
		client = &http.Client{Timeout: DefaultCoverTimeout}
	}
	return &CoverWriter{
		basePath: basePath,
		client:   client,
		timeout:  DefaultCoverTimeout,
		maxBytes: MaxCoverBytes,
	}
}

// Write downloads book.Metadata.CoverURL and saves it as cover.<ext> in the
// book's folder, where <ext> matches the actual image format (jpg, png, gif or
// webp). The response must be an image according to its leading bytes and be
// at most MaxCoverBytes; otherwise nothing is written. A missing CoverURL is
// not an error.
func (w *CoverWriter) Write(ctx context.Context, book *models.Audiobook, destPath string) error {
	// Check context
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	// Validate input
	if book == nil || book.Metadata == nil {
		return fmt.Errorf("book or metadata is nil")
	}

	// Check if cover URL is available
	coverURL := book.Metadata.CoverURL
	if coverURL == "" {
		return nil // Not an error, just no cover available
	}
	if u, err := url.Parse(coverURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid cover URL %q: only absolute http(s) URLs are supported", coverURL)
	}

	dir, err := targetDir(w.basePath, destPath)
	if err != nil {
		return err
	}
	if w.SkipExisting && existingCover(dir) != "" {
		return nil
	}

	timeout := w.timeout
	if timeout <= 0 {
		timeout = DefaultCoverTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, coverURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", "AudioSort/"+version.Version)
	req.Header.Set("Accept", "image/*")

	client := w.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to download cover: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to download cover: HTTP %d", resp.StatusCode)
	}

	maxBytes := w.maxBytes
	if maxBytes <= 0 {
		maxBytes = MaxCoverBytes
	}
	if resp.ContentLength > maxBytes {
		return fmt.Errorf("failed to download cover: %w", errCoverTooLarge)
	}

	// Identify the format from the content itself: the Content-Type header is
	// unreliable (error pages served as 200, generic octet-stream...).
	head := make([]byte, sniffLen)
	n, err := io.ReadFull(resp.Body, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return fmt.Errorf("failed to download cover: %w", err)
	}
	head = head[:n]
	if n == 0 {
		return fmt.Errorf("failed to download cover: empty response")
	}
	detected := http.DetectContentType(head)
	ext, ok := coverExtensions[detected]
	if !ok {
		return fmt.Errorf("cover URL did not return a supported image (detected %s, Content-Type %q)",
			detected, resp.Header.Get("Content-Type"))
	}

	coverPath := filepath.Join(dir, "cover"+ext)
	err = writeAtomic(coverPath, sidecarPerm, func(dst io.Writer) error {
		if _, err := dst.Write(head); err != nil {
			return err
		}
		// Read one byte past the limit so an oversized body is detected.
		remaining := maxBytes - int64(len(head))
		copied, err := io.Copy(dst, io.LimitReader(resp.Body, remaining+1))
		if err != nil {
			return err
		}
		if copied > remaining {
			return errCoverTooLarge
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to write cover file: %w", err)
	}

	return nil
}

// existingCover returns the path of a cover image already present in dir, or
// "" if there is none.
func existingCover(dir string) string {
	for _, name := range coverFileNames {
		if p := filepath.Join(dir, name); fileExists(p) {
			return p
		}
	}
	return ""
}
