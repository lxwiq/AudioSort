package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"audiosort/internal/config"
	"audiosort/pkg/models"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// typeText sends each rune of s to the sub-view as a key press, the way the
// terminal would deliver typing.
func typeText(sv subView, s string) subView {
	for _, r := range s {
		sv, _ = sv.Update(key(string(r)))
	}
	return sv
}

func TestPathInputIsFocusedAndAcceptsTyping(t *testing.T) {
	m := NewPathInputModel("Scan", "", "/tmp")
	if !m.input.Focused() {
		t.Fatal("path input should be focused on creation")
	}
	sv := typeText(m, "/a b")
	if got := sv.(PathInputModel).input.Value(); got != "/tmp/a b" {
		t.Fatalf("typed text (including space) should be appended, got %q", got)
	}

	sv, _ = sv.Update(tea.PasteMsg{Content: "/pasted"})
	if got := sv.(PathInputModel).input.Value(); got != "/tmp/a b/pasted" {
		t.Fatalf("pasted text should be inserted, got %q", got)
	}
}

func TestPathInputTabAutocompletesDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "audiobooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "audio.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewPathInputModel("Scan", "", filepath.Join(root, "aud"))
	sv, _ := m.Update(key("tab"))
	want := filepath.Join(root, "audiobooks") + string(filepath.Separator)
	if got := sv.(PathInputModel).input.Value(); got != want {
		t.Fatalf("tab should complete to the matching directory %q, got %q", want, got)
	}
}

// A path ending with a separator lists that directory, in the config editor as
// in the scan screen: the editor used to look for the directory's own name
// inside it, so a second tab never went further down.
func TestTabAfterSeparatorCompletesInsideDirectory(t *testing.T) {
	sep := string(filepath.Separator)
	library := filepath.Join(t.TempDir(), "library")
	if err := os.MkdirAll(filepath.Join(library, "audiobooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(library, "audiobooks") + sep

	sv, _ := NewPathInputModel("Scan", "", library+sep).Update(key("tab"))
	if got := sv.(PathInputModel).input.Value(); got != want {
		t.Errorf("scan path: tab gave %q, want %q", got, want)
	}
	m, _ := NewTextModal("Default Output", "Edit", library+sep, true).Update(key("tab"))
	if got := m.textInput.Value(); got != want {
		t.Errorf("config editor: tab gave %q, want %q", got, want)
	}
}

// Only "~" and "~/..." are the user's own home: "~alice/books" used to become
// "<home>/alice/books".
func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	for in, want := range map[string]string{
		"~":            home,
		"~/books":      filepath.Join(home, "books"),
		"~alice/books": "~alice/books",
		"/srv/books":   "/srv/books",
		"":             "",
	} {
		if got := expandHome(in); got != want {
			t.Errorf("expandHome(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPathInputEnterConfirmsOnlyDirectories(t *testing.T) {
	dir := t.TempDir()
	m := NewPathInputModel("Scan", "", dir)
	_, cmd := m.Update(key("enter"))
	msg, ok := msgFromCmd(t, cmd).(pathConfirmMsg)
	if !ok || !msg.confirmed || msg.path != dir {
		t.Fatalf("enter on a directory should confirm it, got %#v", msg)
	}

	file := filepath.Join(dir, "book.mp3")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, filepath.Join(dir, "missing")} {
		sv, cmd := NewPathInputModel("Scan", "", p).Update(key("enter"))
		if cmd != nil || sv.(PathInputModel).err == nil {
			t.Fatalf("enter on %q should show an error instead of confirming", p)
		}
	}
}

// unrelatedMsg stands in for any non-input message (window focus, terminal
// replies, ...) that reaches the path input.
type unrelatedMsg struct{}

// The validation error must survive messages that do not edit the path. It
// used to be cleared on every message, so the first cursor blink (~0.5s, or
// any terminal reply) erased it before the user could read it.
func TestPathInputErrorStaysUntilPathIsEdited(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "audiobooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "aud")

	sv, _ := NewPathInputModel("Scan", "", missing).Update(key("enter"))
	if sv.(PathInputModel).err == nil {
		t.Fatal("enter on a missing path should show an error")
	}

	for _, msg := range []tea.Msg{textinput.Blink(), unrelatedMsg{}, key("left"), key("right")} {
		sv, _ = sv.Update(msg)
		if sv.(PathInputModel).err == nil {
			t.Fatalf("%T must not clear the error: the path did not change", msg)
		}
	}

	// Editing the path clears it: typing...
	edited, _ := sv.Update(key("x"))
	if edited.(PathInputModel).err != nil {
		t.Fatal("typing should clear the error")
	}
	// ...or a tab completion that changes the value.
	completed, _ := sv.Update(key("tab"))
	pm := completed.(PathInputModel)
	if pm.input.Value() != filepath.Join(root, "audiobooks")+string(filepath.Separator) || pm.err != nil {
		t.Fatalf("tab completion should edit the path and clear the error, got %q err=%v", pm.input.Value(), pm.err)
	}
}

func TestPathInputEscCancels(t *testing.T) {
	_, cmd := NewPathInputModel("Scan", "", "/tmp").Update(key("esc"))
	if msg, ok := msgFromCmd(t, cmd).(pathConfirmMsg); !ok || msg.confirmed {
		t.Fatalf("esc should cancel the path input, got %#v", msg)
	}
}

func TestSearchInputAcceptsTypingAndPaste(t *testing.T) {
	m := NewSearchModel(config.DefaultConfig(), "")
	if !m.input.Focused() {
		t.Fatal("search input should be focused on creation")
	}

	// j/k/q are navigation keys on the results list but plain text while typing.
	sv := typeText(m, "jk q")
	if got := sv.(SearchModel).input.Value(); got != "jk q" {
		t.Fatalf("typing should fill the query, got %q", got)
	}

	// Bubble Tea v2 delivers pastes as tea.PasteMsg, not as a key press.
	sv, _ = sv.Update(tea.PasteMsg{Content: " dune"})
	if got := sv.(SearchModel).input.Value(); got != "jk q dune" {
		t.Fatalf("paste should be inserted into the query, got %q", got)
	}
}

func TestSearchEnterStartsSearchAndTabResets(t *testing.T) {
	m := NewSearchModel(config.DefaultConfig(), "")
	sv := typeText(m, "dune")
	sv, cmd := sv.Update(key("enter"))
	sm := sv.(SearchModel)
	if !sm.searching || sm.query != "dune" || cmd == nil {
		t.Fatalf("enter should start a search for the typed query, got searching=%v query=%q", sm.searching, sm.query)
	}

	// Results arrive; q now leaves, tab goes back to a fresh query.
	sv, _ = sv.Update(searchResultsMsg{})
	if !sv.(SearchModel).searched {
		t.Fatal("results should switch to the results state")
	}
	_, cmd = sv.Update(key("q"))
	if _, ok := msgFromCmd(t, cmd).(backToMenuMsg); !ok {
		t.Fatal("q on the results screen should go back to the menu")
	}
	sv, _ = sv.Update(key("tab"))
	sm = sv.(SearchModel)
	if sm.searched || !sm.input.Focused() {
		t.Fatal("tab on the results screen should return to a focused query input")
	}
}

// An error belongs to the search that failed: it used to stay on screen, in
// place of the results, for every later search.
func TestSearchErrorIsClearedByTheNextSearch(t *testing.T) {
	sv := NewSearchModel(config.DefaultConfig(), "dune").SetSize(100, 40)
	sv, _ = sv.Update(searchResultsMsg{err: errors.New("source is down")})
	if !strings.Contains(sv.View(), "source is down") {
		t.Fatal("a failed search should show its error")
	}

	sv, _ = sv.Update(key("tab"))
	sv, _ = sv.Update(key("enter"))
	sv, _ = sv.Update(searchResultsMsg{results: []models.BookMetadata{{Title: "Dune"}}})
	if view := sv.View(); strings.Contains(view, "source is down") || !strings.Contains(view, "Found 1 results") {
		t.Errorf("the next search should show its results, got:\n%s", view)
	}
}

func TestEditModalTextInputAcceptsTyping(t *testing.T) {
	m := NewTextModal("Language", "Edit Language", "", false)
	if !m.textInput.Focused() {
		t.Fatal("modal text input should be focused on creation")
	}
	for _, r := range "en us" {
		m, _ = m.Update(key(string(r)))
	}
	m, _ = m.Update(tea.PasteMsg{Content: "-x"})
	if got := m.textInput.Value(); got != "en us-x" {
		t.Fatalf("modal text input should accept typing and paste, got %q", got)
	}
}
