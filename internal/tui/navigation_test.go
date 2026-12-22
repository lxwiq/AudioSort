package tui

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"audiosort/internal/cache"
	"audiosort/internal/config"
	"audiosort/pkg/models"

	tea "charm.land/bubbletea/v2"
)

// key builds a tea.KeyPressMsg from a key string the way bubbletea v2 reports
// it. TestKeyHelperMatchesBubbleteaNames pins that each built key's String()
// is the name the handlers switch on.
func key(s string) tea.KeyPressMsg {
	switch s {
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case " ", "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	default:
		r := []rune(s)
		if len(r) != 1 {
			panic("key: unsupported key " + s)
		}
		return tea.KeyPressMsg{Code: r[0], Text: s}
	}
}

// msgFromCmd executes a tea.Cmd and returns the message it produced.
func msgFromCmd(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command, got nil")
	}
	return cmd()
}

func TestMenuQuitEmitsQuitMsg(t *testing.T) {
	m := NewMenuModel(config.DefaultConfig())
	_, cmd := m.Update(key("q"))
	if _, ok := msgFromCmd(t, cmd).(quitMsg); !ok {
		t.Fatalf("menu 'q' should emit quitMsg")
	}
}

func TestMenuQuickKeyEmitsAction(t *testing.T) {
	m := NewMenuModel(config.DefaultConfig())
	_, cmd := m.Update(key("f"))
	msg, ok := msgFromCmd(t, cmd).(menuActionMsg)
	if !ok || msg.action != "Search" {
		t.Fatalf("menu 'f' should emit menuActionMsg{Search}, got %#v", msg)
	}
}

func TestSubViewsEscReturnToMenu(t *testing.T) {
	cfg := config.DefaultConfig()
	cases := map[string]subView{
		"search": NewSearchModel(cfg, ""),
		"config": NewConfigModel(cfg),
		"cache":  NewCacheModel(nil, ""),
		"scan":   NewScanModel("/tmp", cfg, nil),
	}
	for name, sv := range cases {
		_, cmd := sv.Update(key("esc"))
		if _, ok := msgFromCmd(t, cmd).(backToMenuMsg); !ok {
			t.Fatalf("%s 'esc' should emit backToMenuMsg", name)
		}
	}
}

func TestStandaloneTranslatesNavigationToQuit(t *testing.T) {
	s := standaloneModel{sub: NewSearchModel(config.DefaultConfig(), "")}

	for _, nav := range []tea.Msg{backToMenuMsg{}, quitMsg{}} {
		_, cmd := s.Update(nav)
		if _, ok := msgFromCmd(t, cmd).(tea.QuitMsg); !ok {
			t.Fatalf("standalone wrapper should translate %T into tea.Quit", nav)
		}
	}
}

func TestMainAppNavigationAndCursorPreservation(t *testing.T) {
	m := NewMainAppModel(config.DefaultConfig())

	// Move the menu cursor down so we can later assert it is preserved.
	next, _ := m.Update(key("j"))
	m = next.(MainAppModel)
	if m.menu.cursor != 1 {
		t.Fatalf("menu cursor should be 1 after 'j', got %d", m.menu.cursor)
	}

	// Enter the Config view.
	next, _ = m.Update(menuActionMsg{action: "Config"})
	m = next.(MainAppModel)
	if m.view != ViewConfig || m.active == nil {
		t.Fatalf("expected ViewConfig with an active sub-view, got view=%d active=%v", m.view, m.active)
	}

	// Returning to the menu must clear the active view but keep the cursor.
	next, _ = m.Update(backToMenuMsg{})
	m = next.(MainAppModel)
	if m.view != ViewMenu || m.active != nil {
		t.Fatalf("expected ViewMenu with no active sub-view, got view=%d active=%v", m.view, m.active)
	}
	if m.menu.cursor != 1 {
		t.Fatalf("menu cursor should be preserved at 1 after returning, got %d", m.menu.cursor)
	}
}

func TestWindowSizePropagatesToActiveView(t *testing.T) {
	m := NewMainAppModel(config.DefaultConfig())
	next, _ := m.Update(menuActionMsg{action: "Search"})
	m = next.(MainAppModel)

	next, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = next.(MainAppModel)

	sm, ok := m.active.(SearchModel)
	if !ok {
		t.Fatalf("active view should be a SearchModel, got %T", m.active)
	}
	if sm.width != 120 || sm.height != 40 {
		t.Fatalf("window size should propagate to active view, got %dx%d", sm.width, sm.height)
	}
}

func TestScanDryRunToggle(t *testing.T) {
	m := NewScanModel("/tmp", config.DefaultConfig(), nil)
	if m.dryRun {
		t.Fatal("dry-run should default to off")
	}
	// In the ready state, 'd' toggles dry-run.
	m.state = stateReady
	sv, _ := m.Update(key("d"))
	sm := sv.(ScanModel)
	if !sm.dryRun {
		t.Fatal("'d' should enable dry-run in ready state")
	}
	sv, _ = sm.Update(key("d"))
	if sv.(ScanModel).dryRun {
		t.Fatal("'d' should toggle dry-run back off")
	}
}

// The scan and cache screens of the main app share one cache handle (bbolt
// locks the file, a second handle could not open it), and closing it when
// the program ends releases the lock.
func TestMainAppSharesOneCacheHandleAndClosesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	m := NewMainAppModel(config.DefaultConfig())
	m.cache.path = path

	next, _ := m.Update(menuActionMsg{action: "Cache"})
	cacheView, ok := next.(MainAppModel).active.(CacheModel)
	if !ok || cacheView.store == nil || cacheView.notice != "" {
		t.Fatalf("the cache view should get an open store and no notice, got %T store=%v notice=%q",
			next.(MainAppModel).active, cacheView.store, cacheView.notice)
	}

	next, _ = next.Update(backToMenuMsg{})
	next, _ = next.Update(pathConfirmMsg{path: t.TempDir(), confirmed: true})
	scan, ok := next.(MainAppModel).active.(ScanModel)
	if !ok {
		t.Fatalf("expected the scan view, got %T", next.(MainAppModel).active)
	}
	scan.cancel()
	if scan.cache != cacheView.store {
		t.Fatal("the scan view must reuse the cache view's store, not open another one")
	}

	next, _ = next.Update(backToMenuMsg{})
	next, _ = next.Update(menuActionMsg{action: "Cache"})
	if again := next.(MainAppModel).active.(CacheModel).store; again != cacheView.store {
		t.Fatal("returning to the cache view must reuse the same store")
	}

	if err := m.cache.close(); err != nil {
		t.Fatalf("close() error = %v", err)
	}
	other, err := cache.NewStore(path)
	if err != nil {
		t.Fatalf("the cache should be unlocked once the app closed it: %v", err)
	}
	_ = other.Close()
}

// A cache that cannot be opened leaves the app working without it, says why
// on the screens that use it, and is not retried (each try waits for the lock).
func TestMainAppReportsLockedCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	held, err := cache.NewStore(path)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	defer held.Close()

	m := NewMainAppModel(config.DefaultConfig())
	m.cache.path = path
	const want = "locked by another audiosort process"

	next, _ := m.Update(menuActionMsg{action: "Cache"})
	cacheView := next.(MainAppModel).active.(CacheModel)
	if cacheView.store != nil || !strings.Contains(cacheView.notice, want) {
		t.Fatalf("a locked cache should leave no store and a notice, got store=%v notice=%q", cacheView.store, cacheView.notice)
	}
	if view := next.View().Content; !strings.Contains(view, want) {
		t.Errorf("the cache view should show the notice:\n%s", view)
	}

	next, _ = next.Update(backToMenuMsg{})
	start := time.Now()
	next, _ = next.Update(pathConfirmMsg{path: t.TempDir(), confirmed: true})
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("the failed open should not be retried (took %v)", elapsed)
	}
	scan := next.(MainAppModel).active.(ScanModel)
	scan.cancel()
	if scan.cache != nil || !strings.Contains(scan.cacheNotice, want) {
		t.Fatalf("the scan view should run without the cache and know why, got store=%v notice=%q", scan.cache, scan.cacheNotice)
	}
	next, _ = next.Update(scanCompleteMsg{books: []models.Audiobook{{Path: "/library/Dune"}}})
	if view := next.View().Content; !strings.Contains(view, want) {
		t.Errorf("the scan list should show the notice:\n%s", view)
	}
}

// Every entry point closes the cache it opened once its program exits, so the
// bbolt lock is not held any longer than needed.
func TestEntryPointsReleaseTheCacheLock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	path := config.CachePath()
	source := t.TempDir()

	// "q" leaves each of these screens; the program then exits.
	opts := func() []tea.ProgramOption {
		return []tea.ProgramOption{
			tea.WithInput(strings.NewReader("q")),
			tea.WithOutput(io.Discard),
			tea.WithWindowSize(80, 24),
		}
	}
	runs := []struct {
		name    string
		prepare func() (run func() error)
	}{
		{"scan", func() func() error {
			return func() error { return runScan(source, config.DefaultConfig(), opts()...) }
		}},
		{"cache", func() func() error {
			return func() error { return runCache(path, opts()...) }
		}},
		{"menu", func() func() error {
			m := NewMainAppModel(config.DefaultConfig())
			if store, notice := m.cache.get(); store == nil { // as a screen would
				t.Fatalf("the main app could not open the cache: %s", notice)
			}
			return func() error { return runMainApp(m, opts()...) }
		}},
	}
	for _, r := range runs {
		run := r.prepare()
		done := make(chan error, 1)
		go func() { done <- run() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: program error = %v", r.name, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: program did not exit on q", r.name)
		}

		store, err := cache.NewStore(path)
		if err != nil {
			t.Errorf("%s: the cache is still locked after the program exited: %v", r.name, err)
			continue
		}
		_ = store.Close()
	}
}
