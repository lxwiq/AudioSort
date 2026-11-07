package tui

import (
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

// expandHome expands a leading "~" in a path to the user's home directory.
// If expansion fails or the path does not start with "~", it is returned unchanged.
func expandHome(path string) string {
	if len(path) > 0 && path[0] == '~' {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[1:])
		}
	}
	return path
}

// newProgram builds the bubbletea program shared by every TUI entry point.
// Centralising this avoids the configuration drift that came from seven
// separate tea.NewProgram call sites. Terminal features (alt screen, ...) are
// declared per frame by newView rather than passed as program options.
func newProgram(model tea.Model) *tea.Program {
	return tea.NewProgram(model)
}

// newView wraps rendered screen content in a tea.View with the terminal
// features every screen uses. Bubble Tea v2 turned the v1 tea.WithAltScreen()
// program option into a declarative View field, so the root models (the main
// app and the standalone wrapper) must both go through here to keep running
// full-screen.
func newView(content string) tea.View {
	v := tea.NewView(content)
	v.AltScreen = true
	return v
}
