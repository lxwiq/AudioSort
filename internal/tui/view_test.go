package tui

import (
	"errors"
	"strings"
	"testing"

	"audiosort/internal/config"
	"audiosort/pkg/models"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Bubble Tea v2 dropped the tea.WithAltScreen() program option: the alt
// screen is a View field now, so every root model must set it on every frame.
func TestRootViewsUseAltScreen(t *testing.T) {
	cfg := config.DefaultConfig()

	m := NewMainAppModel(cfg)
	v := m.View()
	if !v.AltScreen {
		t.Fatal("main app menu view must request the alt screen")
	}
	if v.Content != m.menu.View() {
		t.Fatal("main app should render the menu while on the menu")
	}

	next, _ := m.Update(menuActionMsg{action: "Config"})
	m = next.(MainAppModel)
	v = m.View()
	if !v.AltScreen {
		t.Fatal("main app sub-view must keep the alt screen")
	}
	if v.Content != m.active.View() || !strings.Contains(v.Content, "Configuration") {
		t.Fatal("main app should render the active sub-view")
	}

	s := standaloneModel{sub: NewCacheModel(nil, t.TempDir()+"/cache.db")}
	v = s.View()
	if !v.AltScreen {
		t.Fatal("standalone sub-command view must request the alt screen")
	}
	if v.Content != s.sub.View() {
		t.Fatal("standalone wrapper should render its sub-view")
	}
}

func TestWindowResizeReachesMenuAndStandalone(t *testing.T) {
	m := NewMainAppModel(config.DefaultConfig())
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	content := next.View().Content
	if w, h := lipgloss.Width(content), lipgloss.Height(content); w != 120 || h != 40 {
		t.Fatalf("menu should be placed in the full 120x40 window, got %dx%d", w, h)
	}

	s := standaloneModel{sub: NewConfigModel(config.DefaultConfig())}
	nextS, _ := s.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	cm := nextS.(standaloneModel).sub.(ConfigModel)
	if cm.width != 100 || cm.height != 30 {
		t.Fatalf("standalone wrapper should resize its sub-view, got %dx%d", cm.width, cm.height)
	}
}

// Bubble Tea v1's renderer kept the last lines of a frame taller than the
// terminal; the v2 alt-screen renderer clips the bottom instead. The root
// models restore the v1 behaviour so footers and confirm buttons stay visible.
func TestRootViewsKeepTheBottomOfTallFrames(t *testing.T) {
	// The cache-clear confirmation is taller than an 80x24 terminal.
	confirm := func() subView {
		c := NewCacheModel(nil, t.TempDir()+"/cache.db").SetSize(80, 24).(CacheModel)
		c.confirmClear = true
		return c
	}
	if h := lipgloss.Height(confirm().View()); h <= 24 {
		t.Fatalf("the confirm view should be taller than 24 lines for this test, got %d", h)
	}

	m := NewMainAppModel(config.DefaultConfig())
	m.view, m.active = ViewCache, confirm()
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s := standaloneModel{sub: confirm()}
	nextS, _ := s.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	for name, v := range map[string]tea.View{"main app": next.View(), "standalone": nextS.View()} {
		if h := lipgloss.Height(v.Content); h != 24 {
			t.Errorf("%s: frame should be cut to the 24-line terminal, got %d lines", name, h)
		}
		// "Yes" is the confirm button, "cancel" the last footer hint.
		if !strings.Contains(v.Content, "Yes") || !strings.Contains(v.Content, "cancel") {
			t.Errorf("%s: the confirm buttons and the footer must stay on screen", name)
		}
	}

	if got := keepLastLines("a\nb\nc", 2); got != "b\nc" {
		t.Errorf("keepLastLines should drop lines from the top, got %q", got)
	}
	for _, h := range []int{0, 3, 5} {
		if got := keepLastLines("a\nb\nc", h); got != "a\nb\nc" {
			t.Errorf("keepLastLines(height=%d) should leave a fitting frame unchanged, got %q", h, got)
		}
	}
}

// boxWidths returns the display width of every rounded box's top border
// (from ╭ to ╮ inclusive) in a rendered view. It fails if a top border was
// wrapped onto two lines, which happens when a box overflows its frame.
func boxWidths(t *testing.T, view string) []int {
	t.Helper()
	var widths []int
	for _, line := range strings.Split(view, "\n") {
		start := strings.Index(line, "╭")
		if start < 0 {
			continue
		}
		end := strings.LastIndex(line, "╮")
		if end < start {
			t.Fatalf("box top border is broken across lines: %q", line)
		}
		widths = append(widths, lipgloss.Width(line[start:end+len("╮")]))
	}
	return widths
}

// lipgloss v2 counts the border in Style.Width (v1 drew it outside). These pin
// the rendered box sizes to what they were under v1, so the layout does not
// shift by two columns after the upgrade.
func TestBoxesKeepTheirV1Widths(t *testing.T) {
	for _, w := range []int{80, 120} {
		cfg := config.DefaultConfig()

		help := readyScan(t, 1)
		help.showHelp = true
		cfgView := NewConfigModel(cfg)
		cacheView := NewCacheModel(nil, t.TempDir()+"/cache.db")

		cases := []struct {
			name string
			view string
			want int
		}{
			{"scan help", help.SetSize(w, 40).View(), w - 4},
			{"config", cfgView.SetSize(w, 40).View(), w - 4},
			{"cache", cacheView.SetSize(w, 40).View(), w - 4},
			{"path input", NewPathInputModel("Scan", "", "/tmp").SetSize(w, 40).View(), w - 8},
			{"search input", NewSearchModel(cfg, nil, "").SetSize(w, 40).View(), w - 4},
		}
		for _, c := range cases {
			got := boxWidths(t, c.view)
			if len(got) == 0 {
				t.Fatalf("%s@%d: expected at least one box", c.name, w)
			}
			if got[0] != c.want {
				t.Errorf("%s@%d: box width = %d, want %d", c.name, w, got[0], c.want)
			}
		}
	}
}

// The scanning header box used to be two columns wider than the frame it sits
// in, so its borders wrapped. With v2 sizing it fills the frame exactly.
func TestScanningHeaderFitsFrame(t *testing.T) {
	m := NewScanModel(t.TempDir(), config.DefaultConfig(), nil)
	defer m.cancel()
	for _, w := range []int{80, 120} {
		view := m.SetSize(w, 30).View()
		got := boxWidths(t, view)
		if len(got) != 1 || got[0] != w-4 {
			t.Fatalf("scanning header@%d: box widths = %v, want [%d]", w, got, w-4)
		}
		for _, line := range strings.Split(view, "\n") {
			if lw := lipgloss.Width(line); lw > w {
				t.Fatalf("scanning view@%d has a %d-wide line: %q", w, lw, line)
			}
		}
	}
}

func TestEditModalKeepsItsSize(t *testing.T) {
	m := NewTextModal("Language", "Edit Language", "fr", false)
	got := boxWidths(t, m.View())
	// Outer modal (inner width 60 + border) and the input box inside it.
	if len(got) != 2 || got[0] != 62 || got[1] != 54 {
		t.Fatalf("text modal box widths = %v, want [62 54]", got)
	}
}

func TestConfigModalOverlayIsPlacedInWindow(t *testing.T) {
	m := NewConfigModel(config.DefaultConfig()).SetSize(100, 30)
	sv, _ := m.Update(key("enter"))
	view := sv.View()
	if !sv.(ConfigModel).editing || !strings.Contains(view, "Edit Sources") {
		t.Fatal("enter should open the edit modal for the first field")
	}
	if w, h := lipgloss.Width(view), lipgloss.Height(view); w != 100 || h != 30 {
		t.Fatalf("modal overlay should fill the 100x30 window, got %dx%d", w, h)
	}
}

func TestScanSpinnerAnimates(t *testing.T) {
	m := NewScanModel(t.TempDir(), config.DefaultConfig(), nil)
	defer m.cancel()

	before := m.spinner.View()
	tick, ok := m.spinner.Tick().(spinner.TickMsg)
	if !ok {
		t.Fatalf("spinner.Tick should produce a TickMsg, got %T", m.spinner.Tick())
	}
	sv, cmd := m.Update(tick)
	if cmd == nil {
		t.Fatal("a spinner tick should schedule the next frame")
	}
	if after := sv.(ScanModel).spinner.View(); after == before {
		t.Fatalf("spinner frame should advance on tick, stayed %q", after)
	}
}

func TestSearchSpinnerOnlyTicksWhileSearching(t *testing.T) {
	m := NewSearchModel(config.DefaultConfig(), nil, "")
	tick := m.spinner.Tick()
	if _, cmd := m.Update(tick); cmd != nil {
		t.Fatal("idle search should not keep the spinner running")
	}

	m.searching = true
	sv, cmd := m.Update(tick)
	if cmd == nil {
		t.Fatal("an in-flight search should keep the spinner ticking")
	}
	if sv.(SearchModel).spinner.View() == m.spinner.View() {
		t.Fatal("spinner frame should advance while searching")
	}
}

// bubbles v2 defaults text inputs to dark-background styles (prompt and cursor
// in light-gray ANSI 7). Our inputs keep v1's terminal-default colors so they
// stay readable on light terminals too.
func TestTextInputsUseBackgroundNeutralStyles(t *testing.T) {
	inputs := map[string]textinput.Model{
		"path":   NewPathInputModel("t", "", "/tmp").input,
		"search": NewSearchModel(config.DefaultConfig(), nil, "").input,
		"modal":  NewTextModal("f", "t", "", false).textInput,
	}
	for name, ti := range inputs {
		s := ti.Styles()
		for state, st := range map[string]lipgloss.Style{
			"focused prompt": s.Focused.Prompt, "focused text": s.Focused.Text,
			"blurred prompt": s.Blurred.Prompt, "blurred text": s.Blurred.Text,
		} {
			if _, ok := st.GetForeground().(lipgloss.NoColor); !ok {
				t.Errorf("%s input: %s should use the terminal default color, got %v", name, state, st.GetForeground())
			}
		}
		if s.Cursor.Color != nil {
			t.Errorf("%s input: cursor color should be the terminal default, got %v", name, s.Cursor.Color)
		}
		if !s.Cursor.Blink {
			t.Errorf("%s input: cursor should blink", name)
		}
		if s.Focused.Placeholder.GetForeground() != lipgloss.Color("240") {
			t.Errorf("%s input: placeholder should stay ANSI 240", name)
		}
	}
}

// Sidecar files that could not be written are warnings, not errors: the done
// screen must show them, with the book and the reason, next to the counts.
func TestScanDoneShowsWarnings(t *testing.T) {
	m := NewScanModel(t.TempDir(), config.DefaultConfig(), nil)
	defer m.cancel()

	book := &models.Audiobook{Path: "/library/Dune", Status: models.StatusDone}
	warned := models.Result{Audiobook: book, Warnings: []error{errors.New("failed to download cover: HTTP 404")}}
	sv, _ := m.SetSize(100, 40).Update(processCompleteMsg{summary: &models.Summary{
		Total: 1, Processed: 1, Warnings: 1, Warned: []models.Result{warned},
	}})
	view := sv.View()
	for _, want := range []string{"Warnings:  1", "Warning Details", "Dune", "failed to download cover: HTTP 404"} {
		if !strings.Contains(view, want) {
			t.Errorf("done view should contain %q:\n%s", want, view)
		}
	}

	// Without warnings the summary keeps its usual lines only.
	sv, _ = m.SetSize(100, 40).Update(processCompleteMsg{summary: &models.Summary{Total: 1, Processed: 1}})
	if view := sv.View(); strings.Contains(view, "Warning") {
		t.Errorf("done view without warnings should not mention them:\n%s", view)
	}
}
