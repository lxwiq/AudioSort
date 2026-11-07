package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"audiosort/pkg/models"

	"go.etcd.io/bbolt"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// putRaw writes a raw value under key, bypassing SetMetadata.
func putRaw(t *testing.T, s *Store, key string, value []byte) {
	t.Helper()
	err := s.db.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket(metadataBucket).Put([]byte(key), value)
	})
	if err != nil {
		t.Fatalf("raw put: %v", err)
	}
}

func TestNewStore_CreatesParentDirectory(t *testing.T) {
	// On a fresh install ~/.cache/audiosort does not exist yet; bbolt does
	// not create it, so the cache used to be silently disabled.
	path := filepath.Join(t.TempDir(), "does", "not", "exist", "metadata.db")
	store, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	defer store.Close()

	if err := store.SetMetadata("q", models.BookMetadata{Title: "T"}); err != nil {
		t.Fatalf("SetMetadata() error = %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("database file not created: %v", err)
	}
}

func TestNewStore_LockedByAnotherHandleFailsFast(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locked.db")
	first, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	defer first.Close()

	done := make(chan error, 1)
	go func() {
		second, err := NewStore(path)
		if second != nil {
			_ = second.Close()
		}
		done <- err
	}()

	select {
	case err := <-done:
		if !errors.Is(err, ErrLocked) {
			t.Errorf("error = %v, want ErrLocked", err)
		}
		if err != nil && !strings.Contains(err.Error(), path) {
			t.Errorf("error %q should name the database path", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("NewStore() hung on a locked database")
	}
}

func TestNewStore_ReplacesCorruptFile(t *testing.T) {
	// Different sizes hit different bbolt validation paths (unreadable meta
	// page, "file size too small", invalid meta after mmap).
	sizes := map[string]int{"tiny": 10, "under two pages": 8000, "large": 256 << 10}
	for name, size := range sizes {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "metadata.db")
			garbage := []byte(strings.Repeat("not a bolt database! ", size/21+1)[:size])
			if err := os.WriteFile(path, garbage, 0o600); err != nil {
				t.Fatal(err)
			}

			store, err := NewStore(path)
			if err != nil {
				t.Fatalf("NewStore() on a corrupt file error = %v, want a fresh cache", err)
			}
			defer store.Close()

			if err := store.SetMetadata("q", models.BookMetadata{Title: "T"}); err != nil {
				t.Fatalf("store unusable after recovery: %v", err)
			}

			aside, _ := filepath.Glob(path + ".corrupt-*")
			if len(aside) != 1 {
				t.Fatalf("expected the corrupt file to be kept aside, found %v", aside)
			}
			if kept, _ := os.ReadFile(aside[0]); string(kept) != string(garbage) {
				t.Error("the corrupt file's content was not preserved")
			}
		})
	}
}

func TestNewStore_DoesNotTreatLockAsCorruption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metadata.db")
	first, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := first.SetMetadata("keep me", models.BookMetadata{Title: "Kept"}); err != nil {
		t.Fatal(err)
	}

	if _, err := NewStore(path); err == nil {
		t.Fatal("second NewStore() should fail while the first holds the lock")
	}
	if aside, _ := filepath.Glob(path + ".corrupt-*"); len(aside) != 0 {
		t.Fatalf("a locked database must never be moved aside: %v", aside)
	}
	if _, ok := first.GetMetadata("keep me"); !ok {
		t.Error("data lost after a failed second open")
	}
}

func TestStore_KeyNormalization(t *testing.T) {
	store := openTestStore(t)

	if err := store.SetMetadata("  Frank   HERBERT\tDune ", models.BookMetadata{Title: "Dune"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"frank herbert dune", "Frank Herbert Dune", " FRANK HERBERT  DUNE"} {
		cached, ok := store.GetMetadata(q)
		if !ok {
			t.Errorf("GetMetadata(%q) missed; case/whitespace must not matter", q)
			continue
		}
		if cached.Metadata.Title != "Dune" {
			t.Errorf("GetMetadata(%q).Title = %q", q, cached.Metadata.Title)
		}
	}

	if err := store.SetMetadata("Frank Herbert Dune", models.BookMetadata{Title: "Dune v2"}); err != nil {
		t.Fatal(err)
	}
	if meta, _ := store.Stats(); meta != 1 {
		t.Errorf("metadata entries = %d, want 1 (same normalized key)", meta)
	}

	if err := store.SetMetadata("   ", models.BookMetadata{Title: "x"}); err == nil {
		t.Error("SetMetadata() with a blank query should fail")
	}
	if _, ok := store.GetMetadata(""); ok {
		t.Error("GetMetadata(\"\") should miss")
	}
}

func TestStore_LegacyRawKeyStillReadable(t *testing.T) {
	store := openTestStore(t)
	legacy, _ := json.Marshal(CachedBook{Query: "Frank Herbert Dune", Metadata: models.BookMetadata{Title: "Old"}, FetchedAt: time.Now()})
	putRaw(t, store, "Frank Herbert Dune", legacy)

	cached, ok := store.GetMetadata("Frank Herbert Dune")
	if !ok || cached.Metadata.Title != "Old" {
		t.Fatalf("entry stored under the raw query before normalization should still hit: %v %v", cached, ok)
	}

	if err := store.SetMetadata("Frank Herbert Dune", models.BookMetadata{Title: "New"}); err != nil {
		t.Fatal(err)
	}
	if meta, _ := store.Stats(); meta != 1 {
		t.Errorf("metadata entries = %d, want 1 (legacy key replaced)", meta)
	}
	if cached, _ := store.GetMetadata("Frank Herbert Dune"); cached == nil || cached.Metadata.Title != "New" {
		t.Errorf("GetMetadata() = %v, want the new entry", cached)
	}
}

func TestStore_CorruptEntryIsAMissAndCanBeOverwritten(t *testing.T) {
	store := openTestStore(t)
	putRaw(t, store, "dune", []byte("{not json"))

	if _, ok := store.GetMetadata("dune"); ok {
		t.Fatal("a corrupt entry must be reported as a miss")
	}
	if err := store.SetMetadata("dune", models.BookMetadata{Title: "Dune"}); err != nil {
		t.Fatalf("SetMetadata() over a corrupt entry error = %v", err)
	}
	if cached, ok := store.GetMetadata("dune"); !ok || cached.Metadata.Title != "Dune" {
		t.Errorf("GetMetadata() = %v, %v after overwrite", cached, ok)
	}
}

func TestStore_Expiry(t *testing.T) {
	store := openTestStore(t)
	now := time.Now()
	tests := []struct {
		name      string
		fetchedAt time.Time
		wantHit   bool
	}{
		{"fresh", now.Add(-time.Hour), true},
		{"almost expired", now.Add(-metadataTTL + time.Hour), true},
		{"expired", now.Add(-metadataTTL - time.Hour), false},
		{"zero time", time.Time{}, false},
		{"slightly in the future", now.Add(time.Hour), true},
		{"far in the future", now.Add(30 * 24 * time.Hour), false},
	}
	for i, tt := range tests {
		key := fmt.Sprintf("q%d", i)
		data, _ := json.Marshal(CachedBook{Query: key, Metadata: models.BookMetadata{Title: "T"}, FetchedAt: tt.fetchedAt})
		putRaw(t, store, key, data)
		if _, ok := store.GetMetadata(key); ok != tt.wantHit {
			t.Errorf("%s: hit = %v, want %v", tt.name, ok, tt.wantHit)
		}
	}
}

func TestStore_ConcurrentAccess(t *testing.T) {
	store := openTestStore(t)

	const workers, perWorker = 8, 10
	var wg sync.WaitGroup
	errs := make(chan error, workers*perWorker)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				q := fmt.Sprintf("query %d", i) // workers share keys on purpose
				if err := store.SetMetadata(q, models.BookMetadata{Title: q}); err != nil {
					errs <- err
					return
				}
				if cached, ok := store.GetMetadata(q); !ok || cached.Metadata.Title != q {
					errs <- fmt.Errorf("GetMetadata(%q) = %v, %v", q, cached, ok)
					return
				}
				store.Stats()
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if meta, _ := store.Stats(); meta != perWorker {
		t.Errorf("metadata entries = %d, want %d", meta, perWorker)
	}
}

func TestStore_CloseIsIdempotent(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "close.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata("q", models.BookMetadata{Title: "T"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Errorf("second Close() error = %v, want nil", err)
	}

	// A closed store behaves like an unavailable cache instead of panicking.
	if _, ok := store.GetMetadata("q"); ok {
		t.Error("GetMetadata() after Close() should miss")
	}
	if err := store.SetMetadata("q", models.BookMetadata{}); err == nil {
		t.Error("SetMetadata() after Close() should fail")
	}
	if meta, processed := store.Stats(); meta != 0 || processed != 0 {
		t.Errorf("Stats() after Close() = %d, %d", meta, processed)
	}
}

func TestStore_ReopenAfterCloseReleasesLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reopen.db")
	first, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore() after Close() error = %v", err)
	}
	_ = second.Close()
}

func TestStore_NilStoreIsSafe(t *testing.T) {
	var store *Store // the "cache unavailable" value callers keep around

	if _, ok := store.GetMetadata("q"); ok {
		t.Error("GetMetadata() on nil store should miss")
	}
	if err := store.SetMetadata("q", models.BookMetadata{}); err == nil {
		t.Error("SetMetadata() on nil store should fail")
	}
	if store.IsProcessed("/p") {
		t.Error("IsProcessed() on nil store should be false")
	}
	if err := store.MarkProcessed("/a", "/b", "c"); err == nil {
		t.Error("MarkProcessed() on nil store should fail")
	}
	if err := store.Clear(); err == nil {
		t.Error("Clear() on nil store should fail")
	}
	if meta, processed := store.Stats(); meta != 0 || processed != 0 {
		t.Errorf("Stats() on nil store = %d, %d", meta, processed)
	}
	if err := store.Close(); err != nil {
		t.Errorf("Close() on nil store = %v, want nil", err)
	}
}
