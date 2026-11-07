package tui

import (
	"fmt"
	"os"
	"path/filepath"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// PathInputModel is a TUI for entering a directory path
type PathInputModel struct {
	input textinput.Model
	title string
	err   error

	width  int
	height int
}

// Note: pathConfirmMsg is defined in menu.go and used for communication

// NewPathInputModel creates a new path input model
func NewPathInputModel(title, placeholder, defaultValue string) PathInputModel {
	ti := NewTextInput()
	ti.Placeholder = placeholder
	ti.Focus()
	ti.CharLimit = 500
	ti.SetWidth(60)

	if defaultValue != "" {
		ti.SetValue(defaultValue)
	} else {
		// Use current directory as default
		if cwd, err := os.Getwd(); err == nil {
			ti.SetValue(cwd)
		}
	}

	return PathInputModel{
		input:  ti,
		title:  title,
		width:  80,
		height: 24,
	}
}

// Init initializes the path input
func (m PathInputModel) Init() tea.Cmd {
	return textinput.Blink
}

// SetSize updates the cached terminal dimensions and resizes the input.
func (m PathInputModel) SetSize(width, height int) subView {
	m.width = width
	m.height = height
	m.input.SetWidth(width - 20)
	return m
}

// Update handles input
func (m PathInputModel) Update(msg tea.Msg) (subView, tea.Cmd) {
	before := m.input.Value()

	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c", "esc":
			return m, func() tea.Msg {
				return pathConfirmMsg{path: "", confirmed: false}
			}

		case "enter":
			path := expandHome(m.input.Value())

			// Validate path exists
			info, err := os.Stat(path)
			if err != nil {
				m.err = err
				return m, nil
			}
			if !info.IsDir() {
				m.err = fmt.Errorf("not a directory: %s", path)
				return m, nil
			}

			return m, func() tea.Msg {
				return pathConfirmMsg{path: path, confirmed: true}
			}

		case "tab":
			// Simple tab completion - find matching directories
			m.autocomplete()
			return m.clearErrIfEdited(before), nil
		}
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m.clearErrIfEdited(before), cmd
}

// clearErrIfEdited drops the validation error once the user has changed the
// path. Every other message (cursor blinks, terminal replies, cursor moves)
// must leave it on screen: clearing it unconditionally erased it within one
// blink, before it could be read.
func (m PathInputModel) clearErrIfEdited(before string) PathInputModel {
	if m.input.Value() != before {
		m.err = nil
	}
	return m
}

// View renders the path input
func (m PathInputModel) View() string {
	var sections []string

	// Header
	sections = append(sections, HeaderCompact(m.title))
	sections = append(sections, "")

	// Instructions
	sections = append(sections, TextStyle.Render("Enter the path to your audiobooks folder:"))
	sections = append(sections, "")

	// Input box (lipgloss v2 Width includes the border)
	inputStyle := InputFocusedStyle.Width(m.width - 8)
	sections = append(sections, inputStyle.Render(m.input.View()))

	// Error message
	if m.err != nil {
		sections = append(sections, "")
		sections = append(sections, ErrorMsgStyle.Render(m.err.Error()))
	}

	// Hints
	sections = append(sections, "")
	sections = append(sections, DimStyle.Render("Tip: Use ~ for home directory, Tab for autocomplete"))

	// Footer
	sections = append(sections, "")
	sections = append(sections, Footer("enter", "confirm", "tab", "autocomplete", "esc", "cancel"))

	content := lipgloss.JoinVertical(lipgloss.Left, sections...)
	return AppStyle.Width(m.width).Height(m.height).Render(content)
}

// autocomplete tries to complete the current path
func (m *PathInputModel) autocomplete() {
	path := m.input.Value()
	if path == "" {
		return
	}

	path = expandHome(path)

	// Get directory and prefix
	dir := filepath.Dir(path)
	prefix := filepath.Base(path)

	// If path ends with separator, list that directory
	if path[len(path)-1] == filepath.Separator {
		dir = path
		prefix = ""
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	// Find first matching directory
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if prefix == "" || len(name) >= len(prefix) && name[:len(prefix)] == prefix {
			completed := filepath.Join(dir, name)
			m.input.SetValue(completed + string(filepath.Separator))
			m.input.CursorEnd()
			return
		}
	}
}
