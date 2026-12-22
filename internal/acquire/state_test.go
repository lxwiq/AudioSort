package acquire

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"audiosort/internal/release"
)

func TestStateSurvivesReopening(t *testing.T) {
	w := newWorld(t)
	matcher, ok := release.NewMatcher(phare, saga, []string{reine.Title})
	if !ok {
		t.Fatal("no matcher for the test book")
	}
	p := Pending{Book: phare, Matcher: matcher, SearchTitle: saga, Release: m4b(phare, "AAA"), FoundAt: w.at}
	w.State.put(p)
	noError(t, w.State.save())
	w.reopen()

	queue := w.State.Pending()
	if len(queue) != 1 {
		t.Fatalf("got %d entries, want 1", len(queue))
	}
	got := queue[0]
	check(t, "book", got.Book, p.Book)
	check(t, "raw release", string(got.Release.Raw), string(p.Release.Raw))
	check(t, "found at", got.FoundAt.Equal(p.FoundAt), true)
	check(t, "matcher still matches", got.Matcher.Match(p.Release.Title), true)
	check(t, "matcher still refuses", got.Matcher.Match(m4b(reine, "AAA").Title), false)
}

func TestStateRemove(t *testing.T) {
	w := newWorld(t)
	w.enqueue(m4b(phare, "AAA"), phare)
	for _, tt := range []struct {
		asin string
		want bool
	}{{jardin.ASIN, false}, {strings.ToLower(phare.ASIN), true}, {phare.ASIN, false}} {
		got, err := w.State.Remove(tt.asin)
		noError(t, err)
		check(t, "removed "+tt.asin, got, tt.want)
	}
	check(t, "entries on disk", len(w.onDisk().Queue), 0)
}

func TestStateIsLocked(t *testing.T) {
	w := newWorld(t)
	if _, err := OpenState(w.dir); !errors.Is(err, ErrBusy) {
		t.Fatalf("second run: got %v, want ErrBusy", err)
	}
	noError(t, w.State.Close())
	noError(t, w.State.Close()) // closing twice is harmless
	if err := w.State.save(); err == nil {
		t.Error("a closed state must not be saved: it is no longer locked")
	}
	again, err := OpenState(w.dir) // the lock file is still there
	noError(t, err)
	noError(t, again.Close())
}

// TestLockDiesWithItsProcess kills a process holding the lock.
func TestLockDiesWithItsProcess(t *testing.T) {
	const env = "ACQUIRE_TEST_HOLD_LOCK"
	if dir := os.Getenv(env); dir != "" {
		if _, err := OpenState(dir); err != nil {
			t.Fatal(err)
		}
		_, _ = os.Stdout.WriteString("locked\n")
		time.Sleep(time.Minute)
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockDiesWithItsProcess$")
	cmd.Env = append(os.Environ(), env+"="+dir)
	out, err := cmd.StdoutPipe()
	noError(t, err)
	noError(t, cmd.Start())
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("the other process did not take the lock: %q, %v", line, err)
	}
	if _, err := OpenState(dir); !errors.Is(err, ErrBusy) {
		t.Errorf("lock held by another process: got %v, want ErrBusy", err)
	}
	noError(t, cmd.Process.Kill())
	_ = cmd.Wait()
	state, err := OpenState(dir)
	noError(t, err)
	noError(t, state.Close())
}

func TestCorruptStateIsAnError(t *testing.T) {
	for _, name := range []string{stateFile, catalogFile} {
		for _, content := range []string{"", `{"queue":[{"bo`, `[]`} {
			dir := t.TempDir()
			path := filepath.Join(dir, name)
			noError(t, os.WriteFile(path, []byte(content), 0o600))
			for range 2 { // the second time, the lock must be free again
				_, err := OpenState(dir)
				if err == nil || errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), path) {
					t.Errorf("%s containing %q: got %v, want an error naming the file", name, content, err)
				}
			}
			after, err := os.ReadFile(path)
			noError(t, err)
			check(t, "content left alone", string(after), content)
		}
	}
}

func TestFailedWriteLeavesNothingBehind(t *testing.T) {
	w := newWorld(t)
	blocked := filepath.Join(w.dir, stateFile)
	noError(t, os.Mkdir(blocked, 0o700)) // a file cannot replace a directory
	w.State.put(Pending{Book: jardin})
	if err := w.State.save(); err == nil || !strings.Contains(err.Error(), blocked) {
		t.Errorf("got %v, want an error naming the file", err)
	}
	entries, err := os.ReadDir(w.dir)
	noError(t, err)
	check(t, "directory entries, the lock included", len(entries), 2)
}

func TestStateIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	w := newWorld(t)
	w.enqueue(m4b(phare, "AAA"), phare)
	w.State.unsaved++
	noError(t, w.State.saveCatalog())
	info, err := os.Stat(w.dir)
	noError(t, err)
	check(t, "directory mode", info.Mode().Perm(), 0o700)
	entries, err := os.ReadDir(w.dir)
	noError(t, err)
	check(t, "files, none of them temporary", len(entries), 3)
	for _, e := range entries {
		info, err := e.Info()
		noError(t, err)
		check(t, e.Name(), info.Mode().Perm(), 0o600)
	}
}

func TestStateForgets(t *testing.T) {
	w := newWorld(t)
	w.State.data.Searched["old"] = w.at.Add(-searchMemory)
	w.State.data.Searched["recent"] = w.at.Add(-searchMemory + time.Second)
	w.State.data.Seen["old"] = seenRelease{At: w.at.Add(-seenMemory)}
	w.State.data.Seen["recent"] = seenRelease{At: w.at.Add(-seenMemory + time.Second)}
	w.State.catalog.Books["old"] = cached[release.Book]{At: w.at.Add(-bookMemory)}
	w.State.catalog.Series["old"] = cached[release.Series]{At: w.at.Add(-seriesMemory)}
	w.State.catalog.Series["recent"] = cached[release.Series]{At: w.at}
	w.State.forget(w.at)
	check(t, "catalogue", len(w.State.catalog.Books)+len(w.State.catalog.Series), 1)
	check(t, "searches", len(w.State.data.Searched), 1)
	check(t, "releases", len(w.State.data.Seen), 1)
	check(t, "recent search", w.State.recentlySearched("recent", w.at), true)
}

func TestTitlesWithoutLatinLetters(t *testing.T) {
	check(t, "same title", titleKey(" 雪国 ") == titleKey("雪国"), true)
	check(t, "different titles", titleKey("雪国") == titleKey("古都"), false)
	check(t, "no title", titleKey(" "), "")
}

func TestSameLanguage(t *testing.T) {
	for _, tt := range []struct {
		preferred, catalogue string
		want                 bool
	}{
		{"fr", "French", true},
		{"fr", "Français", true},
		{"fr_CA", "french", true},
		{"french", "fr", true},
		{"en-GB", "English", true},
		{"pt-BR", "Portuguese", true},
		{"cy", "cy", true}, // unknown to the table
		{"fr", "English", false},
		{"fr", "", false},
		{"", "", false},
	} {
		check(t, tt.preferred+" and "+tt.catalogue, sameLanguage(tt.preferred, tt.catalogue), tt.want)
	}
}

func TestReadQueueDuringARun(t *testing.T) {
	w := newWorld(t) // holds the lock
	w.enqueue(m4b(reine, "AAA"), reine)
	noError(t, w.State.save())
	queue, err := ReadQueue(w.State.dir)
	noError(t, err)
	equal(t, "queue", queuedASINs(queue), asins(reine))

	missing := filepath.Join(t.TempDir(), "missing")
	queue, err = ReadQueue(missing)
	noError(t, err)
	check(t, "books", len(queue), 0)
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("reading created the directory: %v", err)
	}
}
