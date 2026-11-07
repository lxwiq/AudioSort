package core

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"audiosort/pkg/models"
)

// recordingWriter is a Writer that counts its calls and can run a hook.
type recordingWriter struct {
	calls atomic.Int32
	hook  func()
}

func (w *recordingWriter) Write(_ context.Context, _ *models.Audiobook, _ string) error {
	w.calls.Add(1)
	if w.hook != nil {
		w.hook()
	}
	return nil
}

// booksWithMetadata builds n source books (one audio file each) whose
// metadata is already known, so no fetcher is needed.
func booksWithMetadata(t *testing.T, src string, n int) []models.Audiobook {
	t.Helper()
	books := make([]models.Audiobook, 0, n)
	for i := 0; i < n; i++ {
		book := makeBook(t, filepath.Join(src, fmt.Sprintf("book%03d", i)),
			map[string]string{"01.mp3": fmt.Sprintf("audio %d", i), "cover.jpg": "jpeg"},
			fmt.Sprintf("Title %03d", i))
		books = append(books, *book)
	}
	return books
}

func TestNewPipeline_WorkerBounds(t *testing.T) {
	for workers, want := range map[int]int{0: 4, -3: 4, 1: 1, 16: 16, 1 << 30: maxWorkers} {
		p := NewPipeline(PipelineOptions{DryRun: true, Workers: workers})
		if p.workers != want || p.scanner.workers != want {
			t.Errorf("Workers=%d: pipeline %d / scanner %d workers, want %d", workers, p.workers, p.scanner.workers, want)
		}
	}
}

func TestProcessBooks_ConcurrentOrganize(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	books := booksWithMetadata(t, src, 40)

	writer := &recordingWriter{}
	p := NewPipeline(PipelineOptions{DestPath: dest, Pattern: PatternAuthorTitle, Workers: 8, Writers: []Writer{writer}})
	summary := p.ProcessBooks(context.Background(), books, nil)

	if summary.Total != 40 || summary.Processed != 40 || summary.Errors != 0 {
		t.Fatalf("summary = %+v, want 40 processed (failures: %v)", *summary, summary.Failures)
	}
	if got := writer.calls.Load(); got != 40 {
		t.Errorf("writer called %d times, want 40", got)
	}
	for i := 0; i < 40; i++ {
		assertContent(t, filepath.Join(dest, "Author", fmt.Sprintf("Title %03d", i), "01.mp3"), fmt.Sprintf("audio %d", i))
	}
}

func TestProcessBooks_WritersSkippedForSkippedBooks(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	books := booksWithMetadata(t, src, 2)
	// The first book's destination already exists: it must be skipped and
	// that existing folder left alone, sidecar files included.
	existing := filepath.Join(dest, "Author", "Title 000")
	writeTestFile(t, filepath.Join(existing, "metadata.opf"), "the existing book's metadata")

	writer := &recordingWriter{}
	p := NewPipeline(PipelineOptions{
		DestPath: dest, Pattern: PatternAuthorTitle, Workers: 1, SkipExist: true, Writers: []Writer{writer},
	})
	summary := p.ProcessBooks(context.Background(), books, nil)

	if summary.Skipped != 1 || summary.Processed != 1 {
		t.Fatalf("summary = %+v, want 1 skipped and 1 processed", *summary)
	}
	if got := writer.calls.Load(); got != 1 {
		t.Errorf("writer called %d times, want 1 (not for the skipped book)", got)
	}
	assertContent(t, filepath.Join(existing, "metadata.opf"), "the existing book's metadata")
	assertContent(t, filepath.Join(src, "book000", "01.mp3"), "audio 0")
}

func TestProcessBooks_ResultDeliveredAfterCancellation(t *testing.T) {
	// A book that was organized must be reported even if the run is
	// cancelled before its result is collected; previously the worker could
	// drop it, hiding files that had been moved.
	for i := 0; i < 20; i++ {
		src, dest := t.TempDir(), t.TempDir()
		books := booksWithMetadata(t, src, 1)

		ctx, cancel := context.WithCancel(context.Background())
		writer := &recordingWriter{hook: cancel}
		p := NewPipeline(PipelineOptions{DestPath: dest, Pattern: PatternAuthorTitle, Workers: 1, Writers: []Writer{writer}})
		summary := p.ProcessBooks(ctx, books, nil)
		cancel()

		if summary.Total != 1 || summary.Processed != 1 {
			t.Fatalf("run %d: summary = %+v, want the organized book reported", i, *summary)
		}
	}
}

func TestProcessBooks_CancelledRunDoesNotBlockOnProgress(t *testing.T) {
	p := NewPipeline(PipelineOptions{DryRun: true, Workers: 2})
	books := make([]models.Audiobook, 10)
	for i := range books {
		books[i].Path = fmt.Sprintf("/tmp/%d", i)
	}

	ctx, cancel := context.WithCancel(context.Background())
	progress := make(chan ProgressUpdate) // unbuffered, and nobody listens
	done := make(chan *models.Summary, 1)
	go func() { done <- p.ProcessBooks(ctx, books, progress) }()

	time.Sleep(50 * time.Millisecond)
	cancel() // the UI went away

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ProcessBooks blocked on progress after cancellation")
	}
}

// Cancelled runs, running concurrently on one pipeline, must not leave
// goroutines behind (feeder, workers, scanner).
func TestPipeline_CancelledRunsLeakNoGoroutines(t *testing.T) {
	src := t.TempDir()
	for i := 0; i < 30; i++ {
		writeTestFile(t, filepath.Join(src, fmt.Sprintf("book%02d", i), "01.mp3"), "x")
	}
	books := make([]models.Audiobook, 500)
	for i := range books {
		books[i].Path = fmt.Sprintf("/tmp/%d", i)
	}

	before := runtime.NumGoroutine()
	p := NewPipeline(PipelineOptions{DryRun: true, Workers: maxWorkers})

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				time.Sleep(time.Millisecond)
				cancel()
			}()
			if i%2 == 0 {
				summary := p.ProcessBooks(ctx, books, make(chan ProgressUpdate))
				if summary.Total > len(books) {
					t.Errorf("processed %d books out of %d", summary.Total, len(books))
				}
			} else if _, err := p.Run(ctx, src); err != nil {
				t.Errorf("Run() error = %v", err)
			}
		}()
	}
	wg.Wait()

	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines still running after the runs returned, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
