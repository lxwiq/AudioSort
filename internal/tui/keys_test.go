package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"audiosort/internal/config"
	"audiosort/internal/core"
	"audiosort/pkg/models"

	tea "charm.land/bubbletea/v2"
)

// TestKeyHelperMatchesBubbleteaNames guards the test helper itself: every key
// it builds must stringify to the name the TUI handlers switch on.
func TestKeyHelperMatchesBubbleteaNames(t *testing.T) {
	cases := map[string]string{
		"esc": "esc", "enter": "enter", "tab": "tab", "backspace": "backspace",
		"up": "up", "down": "down", "left": "left", "right": "right",
		"ctrl+c": "ctrl+c", " ": "space", "space": "space",
		"j": "j", "k": "k", "q": "q", "?": "?", "K": "K", "7": "7",
	}
	for in, want := range cases {
		if got := key(in).String(); got != want {
			t.Errorf("key(%q).String() = %q, want %q", in, got, want)
		}
	}
}

// keyRecorder is a minimal root model that records the string of every key
// press it receives and quits after the expected number of keys.
type keyRecorder struct {
	want int
	got  []string
}

func (r keyRecorder) Init() tea.Cmd { return nil }

func (r keyRecorder) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		r.got = append(r.got, k.String())
		if len(r.got) == r.want {
			return r, tea.Quit
		}
	}
	return r, nil
}

func (r keyRecorder) View() tea.View { return tea.NewView("") }

// TestTerminalInputDecodesToHandledKeyNames feeds raw terminal bytes through a
// real Bubble Tea v2 program and checks they arrive as the key names the TUI
// matches on. This is what catches the v2 "space" rename: v1 reported the
// space bar as " ", v2 reports "space".
func TestTerminalInputDecodesToHandledKeyNames(t *testing.T) {
	input := " \r\tjkq?as\x1b[A\x1b[B\x03\x1b"
	want := []string{"space", "enter", "tab", "j", "k", "q", "?", "a", "s", "up", "down", "ctrl+c", "esc"}

	type result struct {
		model tea.Model
		err   error
	}
	done := make(chan result, 1)
	go func() {
		p := tea.NewProgram(keyRecorder{want: len(want)},
			tea.WithInput(strings.NewReader(input)),
			tea.WithOutput(io.Discard),
			tea.WithWindowSize(80, 24),
		)
		m, err := p.Run()
		done <- result{m, err}
	}()

	var res result
	select {
	case res = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("program did not quit after receiving the expected keys")
	}
	if res.err != nil {
		t.Fatalf("program returned error: %v", res.err)
	}
	got := res.model.(keyRecorder).got
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("decoded keys = %q, want %q", got, want)
	}
}

func TestMenuEnterAndSpaceSelectCurrentItem(t *testing.T) {
	for _, k := range []string{"enter", "space"} {
		m := NewMenuModel(config.DefaultConfig())
		// Move to the third item (Config) with both navigation styles:
		// 0 -down-> 1 -j-> 2 -up-> 1 -k-> 0 -j-> 1 -down-> 2.
		var sv subView = m
		for _, nav := range []string{"down", "j", "up", "k", "j", "down"} {
			sv, _ = sv.Update(key(nav))
		}
		if c := sv.(MenuModel).cursor; c != 2 {
			t.Fatalf("cursor should be 2 after navigating, got %d", c)
		}

		_, cmd := sv.Update(key(k))
		msg, ok := msgFromCmd(t, cmd).(menuActionMsg)
		if !ok || msg.action != "Config" {
			t.Fatalf("menu %q should select the current item (Config), got %#v", k, msg)
		}
	}
}

func TestMenuQuickKeys(t *testing.T) {
	cases := map[string]string{
		"s": "Scan", "f": "Search", "c": "Config", "x": "Cache",
		"1": "Scan", "2": "Search", "3": "Config", "4": "Cache",
	}
	for k, want := range cases {
		m := NewMenuModel(config.DefaultConfig())
		_, cmd := m.Update(key(k))
		msg, ok := msgFromCmd(t, cmd).(menuActionMsg)
		if !ok || msg.action != want {
			t.Errorf("menu %q should emit menuActionMsg{%s}, got %#v", k, want, msg)
		}
	}
}

func TestMainAppCtrlCQuitsFromAnyView(t *testing.T) {
	m := NewMainAppModel(config.DefaultConfig())
	if _, cmd := m.Update(key("ctrl+c")); cmd == nil {
		t.Fatal("ctrl+c on the menu should quit")
	} else if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("ctrl+c on the menu should return tea.Quit")
	}

	next, _ := m.Update(menuActionMsg{action: "Config"})
	_, cmd := next.Update(key("ctrl+c"))
	if _, ok := msgFromCmd(t, cmd).(tea.QuitMsg); !ok {
		t.Fatal("ctrl+c inside a sub-view should return tea.Quit")
	}

	// The standalone wrapper honours ctrl+c too.
	s := standaloneModel{sub: NewConfigModel(config.DefaultConfig())}
	_, cmd = s.Update(key("ctrl+c"))
	if _, ok := msgFromCmd(t, cmd).(tea.QuitMsg); !ok {
		t.Fatal("ctrl+c in standalone mode should return tea.Quit")
	}
}

func TestMainAppMenuQuitKeyQuits(t *testing.T) {
	m := NewMainAppModel(config.DefaultConfig())
	_, cmd := m.Update(key("q"))
	msg := msgFromCmd(t, cmd)
	if _, ok := msg.(quitMsg); !ok {
		t.Fatalf("'q' on the menu should emit quitMsg, got %T", msg)
	}
	_, cmd = m.Update(msg)
	if _, ok := msgFromCmd(t, cmd).(tea.QuitMsg); !ok {
		t.Fatal("the root should turn quitMsg into tea.Quit")
	}
}

// readyScan returns a scan model in the ready state with n scanned books, all
// selected (as after a completed scan).
func readyScan(t *testing.T, n int) ScanModel {
	t.Helper()
	books := make([]models.Audiobook, n)
	for i := range books {
		books[i] = models.Audiobook{Path: "/library/book" + string(rune('A'+i)), Status: models.StatusPending}
	}
	sv, _ := NewScanModel(t.TempDir(), config.DefaultConfig(), nil).Update(scanCompleteMsg{books: books})
	m := sv.(ScanModel)
	if m.state != stateReady || m.selectedCount() != n {
		t.Fatalf("expected ready state with %d selected, got state=%d selected=%d", n, m.state, m.selectedCount())
	}
	return m
}

func TestScanSpaceTogglesCursorBook(t *testing.T) {
	m := readyScan(t, 3)

	sv, _ := m.Update(key("down"))
	sv, _ = sv.Update(key("space"))
	m = sv.(ScanModel)
	if m.cursor != 1 {
		t.Fatalf("cursor should be 1, got %d", m.cursor)
	}
	if m.selected[1] || !m.selected[0] || !m.selected[2] {
		t.Fatalf("space should deselect only the book under the cursor, got %v", m.selected)
	}

	sv, _ = m.Update(key("space"))
	if !sv.(ScanModel).selected[1] {
		t.Fatal("a second space should re-select the book")
	}
}

func TestScanNavigationStaysInBounds(t *testing.T) {
	m := readyScan(t, 2)
	var sv subView = m
	for _, k := range []string{"k", "up", "j", "down", "j", "down"} {
		sv, _ = sv.Update(key(k))
	}
	if c := sv.(ScanModel).cursor; c != 1 {
		t.Fatalf("cursor should clamp to the last book (1), got %d", c)
	}
	for _, k := range []string{"k", "up", "k"} {
		sv, _ = sv.Update(key(k))
	}
	if c := sv.(ScanModel).cursor; c != 0 {
		t.Fatalf("cursor should clamp to the first book (0), got %d", c)
	}
}

func TestScanSelectAllToggle(t *testing.T) {
	m := readyScan(t, 3)

	// Everything is selected after a scan: 'a' deselects all...
	sv, _ := m.Update(key("a"))
	if n := sv.(ScanModel).selectedCount(); n != 0 {
		t.Fatalf("'a' with everything selected should deselect all, got %d selected", n)
	}
	// ...and a second 'a' selects all again.
	sv, _ = sv.Update(key("a"))
	if n := sv.(ScanModel).selectedCount(); n != 3 {
		t.Fatalf("'a' with nothing selected should select all, got %d selected", n)
	}

	// Partial selection: toggling one book off leaves a false entry in the
	// selection map, which must not count as selected. 'a' selects all.
	sv, _ = sv.Update(key("space"))
	if n := sv.(ScanModel).selectedCount(); n != 2 {
		t.Fatalf("space should leave 2 of 3 selected, got %d", n)
	}
	sv, _ = sv.Update(key("a"))
	if n := sv.(ScanModel).selectedCount(); n != 3 {
		t.Fatalf("'a' with a partial selection should select all, got %d selected", n)
	}
}

func TestScanSkipMarksSelectedBooks(t *testing.T) {
	m := readyScan(t, 3)
	sv, _ := m.Update(key("space")) // deselect book 0
	sv, _ = sv.Update(key("s"))
	m = sv.(ScanModel)

	if m.books[0].Status == models.StatusSkipped {
		t.Fatal("an unselected book must not be skipped")
	}
	if m.books[1].Status != models.StatusSkipped || m.books[2].Status != models.StatusSkipped {
		t.Fatalf("selected books should be skipped, got %q %q", m.books[1].Status, m.books[2].Status)
	}
	if m.selectedCount() != 0 {
		t.Fatalf("skip should clear the selection, got %d selected", m.selectedCount())
	}
}

// With no book found there is nothing to toggle: space used to select a book
// that does not exist, and s then crashed on it.
func TestScanKeysWithoutBooks(t *testing.T) {
	var sv subView = NewScanModel("/src", config.DefaultConfig(), nil)
	sv, _ = sv.Update(scanCompleteMsg{})
	for _, k := range []string{"space", "s", "space", "enter"} {
		sv, _ = sv.Update(key(k))
		if n := sv.(ScanModel).selectedCount(); n != 0 {
			t.Fatalf("%q selected %d books out of 0", k, n)
		}
	}
}

func TestScanHelpToggle(t *testing.T) {
	m := readyScan(t, 1)
	sv, _ := m.Update(key("?"))
	if !sv.(ScanModel).showHelp || !strings.Contains(sv.View(), "Toggle selection") {
		t.Fatal("'?' should open the help screen")
	}
	sv, _ = sv.Update(key("?"))
	if sv.(ScanModel).showHelp {
		t.Fatal("a second '?' should close the help screen")
	}
}

func TestScanEnterStartsProcessingSelection(t *testing.T) {
	m := readyScan(t, 2)
	sv, cmd := m.Update(key("enter"))
	if sv.(ScanModel).state != stateProcessing || cmd == nil {
		t.Fatalf("enter with a selection should start processing, got state=%d cmd=%v", sv.(ScanModel).state, cmd != nil)
	}
	// Leave the view so the (never-run) processing context is cancelled.
	sv.(ScanModel).cancel()

	// With nothing selected, enter is a no-op.
	m = readyScan(t, 1)
	sv, _ = m.Update(key("space"))
	sv, cmd = sv.Update(key("enter"))
	if sv.(ScanModel).state != stateReady || cmd != nil {
		t.Fatal("enter with an empty selection should do nothing")
	}
}

func TestScanQuitKeysCancelAndReturnToMenu(t *testing.T) {
	for _, k := range []string{"q", "esc"} {
		m := readyScan(t, 1)
		_, cmd := m.Update(key(k))
		if _, ok := msgFromCmd(t, cmd).(backToMenuMsg); !ok {
			t.Fatalf("scan %q should emit backToMenuMsg", k)
		}
		if m.ctx.Err() == nil {
			t.Fatalf("scan %q should cancel the in-flight scan/processing context", k)
		}
	}
}

// v1 reported the space bar as " ", so the modal's "space" cases never fired;
// under v2 they do. These pin the documented "Space: toggle" behaviour.
func TestEditModalSpaceTogglesBool(t *testing.T) {
	m := NewBoolModal("Copy Mode", "Edit Copy Mode", false)
	m, _ = m.Update(key("space"))
	if !m.boolValue {
		t.Fatal("space should toggle the bool modal on")
	}
	m, _ = m.Update(key("left"))
	if m.boolValue {
		t.Fatal("left should toggle the bool modal back off")
	}
}

func TestEditModalSpaceTogglesMultiSelect(t *testing.T) {
	m := NewMultiSelectModal("Sources", "Edit Sources", []string{"a", "b", "c"}, []string{"a"})
	m, _ = m.Update(key("down")) // cursor on "b"
	m, _ = m.Update(key("space"))
	got, _ := m.getValue().([]string)
	if strings.Join(got, ",") != "a,b" {
		t.Fatalf("space should select the item under the cursor, got %v", got)
	}
	m, _ = m.Update(key("space"))
	got, _ = m.getValue().([]string)
	if strings.Join(got, ",") != "a" {
		t.Fatalf("a second space should deselect it, got %v", got)
	}
}

func TestEditModalEscCancels(t *testing.T) {
	m := NewTextModal("Language", "Edit Language", "fr", false)
	m, cmd := m.Update(key("esc"))
	res, ok := msgFromCmd(t, cmd).(EditModalResult)
	if !ok || res.Confirmed || res.Field != "Language" || m.Visible() {
		t.Fatalf("esc should close the modal without confirming, got %#v visible=%v", res, m.Visible())
	}
}

// The scan list must come out in the same order on every run of the same
// library (by path, case-insensitively), whatever order the parallel scan
// finds the books in, so the list and the cursor do not jump around.
func TestScanCmdListsBooksInPathOrder(t *testing.T) {
	root := t.TempDir()
	var want []string
	for i := 0; i < 24; i++ {
		name := fmt.Sprintf("Book %02d", i)
		if i%2 == 1 {
			name = strings.ToLower(name)
		}
		want = append(want, filepath.Join(root, name))
	}
	for i := len(want) - 1; i >= 0; i-- {
		if err := os.MkdirAll(want[i], 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(want[i], "01.mp3"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for run := 0; run < 5; run++ {
		msg, ok := scanCmd(context.Background(), root, core.NewScanner(8))().(scanCompleteMsg)
		if !ok || msg.err != nil {
			t.Fatalf("scanCmd() = %#v", msg)
		}
		var got []string
		for _, b := range msg.books {
			got = append(got, b.Path)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("run %d: books not in path order:\n got %q\nwant %q", run, got, want)
		}
	}
}

// The selected books are handed to the pipeline in list order, not in the
// selection map's random iteration order.
func TestScanSelectedBooksKeepListOrder(t *testing.T) {
	m := readyScan(t, 20)
	m.selected[3] = false
	var want []string
	for i, b := range m.books {
		if i != 3 {
			want = append(want, b.Path)
		}
	}
	for run := 0; run < 5; run++ {
		var got []string
		for _, b := range m.selectedBooks() {
			got = append(got, b.Path)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("selected books not in list order:\n got %q\nwant %q", got, want)
		}
	}
}
