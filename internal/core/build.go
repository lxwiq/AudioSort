package core

import (
	"net/http"
	"strings"
	"time"

	"audiosort/internal/cache"
	"audiosort/internal/config"
	"audiosort/internal/metadata"
	"audiosort/internal/output"
)

// metadataHTTPTimeout bounds every outbound metadata request.
const metadataHTTPTimeout = 15 * time.Second

// MetadataSources builds the metadata sources described by the configuration,
// sharing a single HTTP client. When the config lists no sources it falls back
// to config.AvailableSources (canonical "bookinfo first" order). This is the
// single place that maps source names to implementations, so the scan pipeline
// and the search view can no longer drift apart.
func MetadataSources(cfg *config.Config) []metadata.MetadataSource {
	return metadataSources(cfg, &http.Client{Timeout: metadataHTTPTimeout})
}

// metadataSources is MetadataSources with the HTTP client supplied by the
// caller (tests use it to answer requests without the network).
func metadataSources(cfg *config.Config, client *http.Client) []metadata.MetadataSource {
	region := audibleRegion(cfg.PreferredLanguage)
	language := editionLanguage(cfg.PreferredLanguage)

	sources := buildSources(cfg.Sources, client, region, language)
	if len(sources) == 0 {
		sources = buildSources(config.AvailableSources, client, region, language)
	}
	return sources
}

// buildSources instantiates the named sources. region is the Audible
// marketplace and language the edition language BookInfo favors.
func buildSources(names []string, client *http.Client, region, language string) []metadata.MetadataSource {
	var sources []metadata.MetadataSource
	for _, name := range names {
		switch name {
		case "audible":
			sources = append(sources, metadata.NewAudible(client, region))
		case "bookinfo":
			sources = append(sources, metadata.NewBookInfo(client).WithPreferredLanguage(language))
		case "googlebooks":
			sources = append(sources, metadata.NewGoogleBooks(client))
		case "openlibrary":
			sources = append(sources, metadata.NewOpenLibrary(client))
		}
	}
	return sources
}

// normalizeLanguageTag trims and lower-cases a preferred_language value and
// spells its separator "-": config validation accepts "fr_FR" as well as
// "fr-FR", so both (in any case) must mean the same thing.
func normalizeLanguageTag(lang string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(lang)), "_", "-")
}

// editionLanguage is the language whose editions BookInfo favors: the
// language part of preferred_language ("fr_FR" -> "fr"), since editions are
// tagged with a bare language. "" leaves BookInfo's default (English).
func editionLanguage(lang string) string {
	primary, _, _ := strings.Cut(normalizeLanguageTag(lang), "-")
	return primary
}

// audibleRegion maps a preferred-language hint to the matching Audible TLD.
// Regions with a marketplace of their own (en-GB, en-AU) are matched first;
// any other tag uses its language's marketplace ("de-AT" -> "de").
func audibleRegion(lang string) string {
	tag := normalizeLanguageTag(lang)
	switch tag {
	case "en-gb", "uk":
		return "co.uk"
	case "en-au":
		return "com.au"
	}

	primary, _, _ := strings.Cut(tag, "-")
	switch primary {
	case "fr", "french":
		return "fr"
	case "de", "german":
		return "de"
	case "es", "spanish":
		return "es"
	case "it", "italian":
		return "it"
	case "ja", "jp", "japanese":
		return "co.jp"
	default:
		return "com"
	}
}

// BuildFetcher assembles a metadata.Fetcher from the configured sources, reusing
// the caller-provided cache store. The store may be nil (the cache is optional).
func BuildFetcher(cfg *config.Config, store *cache.Store) *metadata.Fetcher {
	return metadata.NewFetcher(MetadataSources(cfg), store)
}

// BuildFetcherFromConfig is a convenience wrapper for callers that do not yet
// hold a cache handle: it opens the shared on-disk cache and returns it so the
// caller can reuse the single handle (bbolt takes an exclusive file lock) and
// Close it when done.
//
// The cache is optional: when it cannot be opened the fetcher is still
// returned and works without it, the store is nil, and cacheErr says why so
// the caller can tell the user (it wraps cache.ErrLocked when another
// audiosort process holds the database).
func BuildFetcherFromConfig(cfg *config.Config) (fetcher *metadata.Fetcher, store *cache.Store, cacheErr error) {
	store, cacheErr = cache.NewStore(config.CachePath())
	if cacheErr != nil {
		store = nil
	}
	return BuildFetcher(cfg, store), store, cacheErr
}

// BuildPipeline builds a processing pipeline for the given source/destination
// using the supplied fetcher. dryRun runs the pipeline without touching files.
func BuildPipeline(cfg *config.Config, sourcePath, destPath string, fetcher *metadata.Fetcher, dryRun bool) *Pipeline {
	return NewPipeline(PipelineOptions{
		SourcePath: sourcePath,
		DestPath:   destPath,
		Workers:    cfg.ParallelWorkers,
		CopyMode:   cfg.CopyMode,
		SkipExist:  cfg.SkipExisting,
		DryRun:     dryRun,
		Fetcher:    fetcher,
		Writers:    buildWriters(cfg.Outputs, destPath, cfg.SkipExisting),
	})
}

// buildWriters instantiates the sidecar-file writers selected in the config.
// The writers share one HTTP client (used by the cover downloader).
// skipExisting mirrors the skip_existing setting (on by default): a sidecar
// already in the book's folder, such as the user's own cover.jpg or
// metadata.opf copied along with the audio files, is kept rather than
// replaced (and an existing cover is not downloaded again).
func buildWriters(outputs []string, destPath string, skipExisting bool) []Writer {
	if len(outputs) == 0 {
		return nil
	}
	client := &http.Client{Timeout: metadataHTTPTimeout}
	var writers []Writer
	for _, o := range outputs {
		switch o {
		case "opf":
			w := output.NewOPFWriter(destPath)
			w.SkipExisting = skipExisting
			writers = append(writers, w)
		case "cover":
			w := output.NewCoverWriter(destPath, client)
			w.SkipExisting = skipExisting
			writers = append(writers, w)
		case "json":
			w := output.NewJSONWriter(destPath)
			w.SkipExisting = skipExisting
			writers = append(writers, w)
		}
	}
	return writers
}
