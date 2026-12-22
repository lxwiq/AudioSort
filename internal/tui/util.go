package tui

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"

	"audiosort/internal/config"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// expandHome expands a leading "~" the way config files and flags do.
func expandHome(path string) string {
	return config.ExpandHome(path)
}

// completeDir completes the path typed in input to the first directory that
// starts with it, or to the first one it contains when it ends with a
// separator. The input is left alone when there is none.
func completeDir(input *textinput.Model) {
	if input.Value() == "" {
		return
	}
	dir, prefix := filepath.Split(expandHome(input.Value()))
	entries, err := os.ReadDir(cmp.Or(dir, "."))
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) {
			input.SetValue(filepath.Join(dir, entry.Name()) + string(filepath.Separator))
			input.CursorEnd()
			return
		}
	}
}

// newProgram builds the bubbletea program shared by every TUI entry point.
// Centralising this avoids the configuration drift that came from seven
// separate tea.NewProgram call sites. Terminal features (alt screen, ...) are
// declared per frame by newView rather than passed as program options.
//
// opts are extra program options; the entry points pass none, tests use them
// to supply the input and discard the output.
func newProgram(model tea.Model, opts ...tea.ProgramOption) *tea.Program {
	return tea.NewProgram(model, opts...)
}

// newView wraps rendered screen content in a tea.View with the terminal
// features every screen uses. Bubble Tea v2 turned the v1 tea.WithAltScreen()
// program option into a declarative View field, so the root models (the main
// app and the standalone wrapper) must both go through here to keep running
// full-screen.
//
// height is the terminal height (0 when not known yet). Content taller than
// the terminal keeps its last height lines, as Bubble Tea v1's renderer did.
// The v2 alt-screen renderer clips the bottom instead, which hid the footer
// key hints, the cache-clear Yes/No buttons, the search details box and the
// end of the processing error list on small terminals.
func newView(content string, height int) tea.View {
	v := tea.NewView(keepLastLines(content, height))
	v.AltScreen = true
	return v
}

// keepLastLines drops lines from the top of content so that at most height
// lines remain. A non-positive height leaves content unchanged.
func keepLastLines(content string, height int) string {
	if height <= 0 {
		return content
	}
	lines := strings.Split(content, "\n")
	if len(lines) <= height {
		return content
	}
	return strings.Join(lines[len(lines)-height:], "\n")
}
