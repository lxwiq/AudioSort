package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"audiosort/pkg/models"

	"go.etcd.io/bbolt"
	bolterrors "go.etcd.io/bbolt/errors"
)

// Store is the on-disk cache. All methods are safe for concurrent use and
// tolerate a nil *Store (the cache is optional: callers keep a nil store when
// it cannot be opened), behaving like an empty, read-only cache.
type Store struct {
	db *bbolt.DB
}

// ErrLocked is returned (wrapped) by NewStore when another process holds the
// database: bbolt takes an exclusive file lock, so a second audiosort would
// otherwise wait for it forever.
var ErrLocked = errors.New("cache database is locked by another process")

// errNotOpen is returned by writes on a nil store.
var errNotOpen = errors.New("cache: store is not open")

const (
	// openTimeout bounds how long NewStore waits for the file lock.
	openTimeout = 1 * time.Second
	// metadataTTL is how long a cached lookup stays valid.
	metadataTTL = 30 * 24 * time.Hour
	// maxClockSkew is how far in the future an entry's timestamp may be before
	// it is considered bogus; otherwise a clock set back would make entries
	// look fresh far beyond metadataTTL.
	maxClockSkew = 24 * time.Hour
)

type CachedBook struct {
	Query     string              `json:"query"`
	Metadata  models.BookMetadata `json:"metadata"`
	FetchedAt time.Time           `json:"fetched_at"`
}

var metadataBucket = []byte("metadata")

// NewStore opens (creating it and its parent directory if needed) the cache
// database at path. It waits at most openTimeout for another process's lock
// and then fails with an error wrapping ErrLocked. A file that is not a valid
// database is renamed to "<path>.corrupt-<unix time>" and replaced by an
// empty cache, instead of leaving the application without a cache.
func NewStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create cache directory: %w", err)
	}

	db, err := openDB(path)
	if isCorrupt(err) {
		aside := fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix())
		if renameErr := os.Rename(path, aside); renameErr != nil {
			return nil, fmt.Errorf("open cache %s: %w (moving it aside failed: %v)", path, err, renameErr)
		}
		db, err = openDB(path)
	}
	if err != nil {
		if errors.Is(err, bolterrors.ErrTimeout) {
			return nil, fmt.Errorf("open cache %s: %w: %w", path, ErrLocked, err)
		}
		return nil, fmt.Errorf("open cache %s: %w", path, err)
	}

	err = db.Update(func(tx *bbolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(metadataBucket)
		return err
	})
	if err != nil {
		db.Close()
		return nil, err
	}

	return &Store{db: db}, nil
}

func openDB(path string) (*bbolt.DB, error) {
	return bbolt.Open(path, 0600, &bbolt.Options{Timeout: openTimeout})
}

// isCorrupt reports whether a bbolt open error means the file itself is not a
// usable database (as opposed to a lock, permission or I/O problem). bbolt
// reports a non-empty file shorter than two pages with an unwrapped "file size
// too small" error; a real database is never that small, so it counts too.
func isCorrupt(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, bolterrors.ErrInvalid) ||
		errors.Is(err, bolterrors.ErrChecksum) ||
		errors.Is(err, bolterrors.ErrVersionMismatch) ||
		strings.Contains(err.Error(), "file size too small")
}

// normalizeQuery is the metadata key for a query: case and whitespace
// differences ("Frank  Herbert Dune " vs "frank herbert dune") must not
// cause a cache miss and a new network lookup.
func normalizeQuery(query string) string {
	return strings.Join(strings.Fields(strings.ToLower(query)), " ")
}

// GetMetadata returns the cached lookup for query, if present, decodable and
// younger than metadataTTL. A corrupt entry is reported as a miss (the next
// SetMetadata overwrites it).
func (s *Store) GetMetadata(query string) (*CachedBook, bool) {
	if s == nil || s.db == nil {
		return nil, false
	}
	key := normalizeQuery(query)
	if key == "" {
		return nil, false
	}

	var cached CachedBook
	err := s.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket(metadataBucket)
		if b == nil {
			return nil
		}
		data := b.Get([]byte(key))
		if data == nil && key != query {
			// Entry written before keys were normalized.
			data = b.Get([]byte(query))
		}
		if data == nil {
			return nil
		}
		return json.Unmarshal(data, &cached)
	})

	if err != nil || cached.Query == "" {
		return nil, false
	}

	age := time.Since(cached.FetchedAt)
	if age > metadataTTL || age < -maxClockSkew {
		return nil, false
	}

	return &cached, true
}

// SetMetadata stores the lookup result for query under its normalized key.
func (s *Store) SetMetadata(query string, metadata models.BookMetadata) error {
	if s == nil || s.db == nil {
		return errNotOpen
	}
	key := normalizeQuery(query)
	if key == "" {
		return errors.New("cache: empty query")
	}

	cached := CachedBook{
		Query:     query,
		Metadata:  metadata,
		FetchedAt: time.Now(),
	}
	data, err := json.Marshal(cached)
	if err != nil {
		return err
	}

	return s.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket(metadataBucket)
		if b == nil {
			return fmt.Errorf("metadata bucket not found")
		}
		if key != query {
			// Drop a legacy entry stored under the raw query, if any.
			if err := b.Delete([]byte(query)); err != nil {
				return err
			}
		}
		return b.Put([]byte(key), data)
	})
}

// Clear removes every cached lookup in a single write transaction on the
// existing handle. It never opens a second handle, so it is safe to call while
// the store is held open elsewhere (bbolt takes an exclusive file lock).
func (s *Store) Clear() error {
	if s == nil || s.db == nil {
		return errNotOpen
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		if err := tx.DeleteBucket(metadataBucket); err != nil && !errors.Is(err, bolterrors.ErrBucketNotFound) {
			return err
		}
		_, err := tx.CreateBucket(metadataBucket)
		return err
	})
}

// Count reports how many lookups are cached.
func (s *Store) Count() int {
	if s == nil || s.db == nil {
		return 0
	}
	count := 0
	_ = s.db.View(func(tx *bbolt.Tx) error {
		if b := tx.Bucket(metadataBucket); b != nil {
			count = b.Stats().KeyN
		}
		return nil
	})
	return count
}

// Close releases the database and its file lock. It is idempotent and a no-op
// on a nil store; using the store after Close behaves like a closed cache
// (lookups miss, writes fail).
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}
