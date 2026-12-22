package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
)

// Header renders the app header with logo
func Header(width int, title string) string {
	logo := LogoStyle.Render(LogoSmall)
	subtitle := SubtitleStyle.Render(title)

	content := lipgloss.JoinVertical(lipgloss.Left, logo, subtitle)

	// lipgloss v2 Width is the outer width (border included), so the box
	// exactly fills AppStyle's content area (width minus its 2+2 padding).
	return BoxStyle.Width(width - 4).Render(content)
}

// HeaderCompact renders a compact header
func HeaderCompact(title string) string {
	return TitleStyle.Render("AudioSort") + " " + DimStyle.Render("|") + " " + SubtitleStyle.Render(title)
}

// Footer renders the help footer
func Footer(keys ...string) string {
	var items []string
	for i := 0; i < len(keys)-1; i += 2 {
		items = append(items, RenderHelpKey(keys[i], keys[i+1]))
	}
	return HelpBarStyle.Render(strings.Join(items, DimStyle.Render("  •  ")))
}

// Section renders a section with title
func Section(title string, content string) string {
	header := SectionStyle.Render(title)
	return lipgloss.JoinVertical(lipgloss.Left, header, content)
}

// Alert renders an alert message
func Alert(alertType, message string) string {
	var style lipgloss.Style
	var icon string

	switch alertType {
	case "success":
		style = SuccessStyle
		icon = IconCheck
	case "error":
		style = ErrorMsgStyle
		icon = IconCross
	case "warning":
		style = WarningStyle
		icon = "!"
	default:
		style = InfoStyle
		icon = "i"
	}

	return BoxStyle.BorderForeground(style.GetForeground()).Render(
		style.Render(icon + " " + message),
	)
}

// NewSpinner creates a new spinner model
func NewSpinner() spinner.Model {
	return spinner.New(
		spinner.WithSpinner(spinner.Dot),
		spinner.WithStyle(lipgloss.NewStyle().Foreground(ColorPrimary)),
	)
}

// NewTextInput creates a text input styled for both dark and light terminals.
//
// bubbles v2 defaults textinput to DefaultDarkStyles, which paints the prompt
// and cursor in ANSI 7 (light gray): nearly invisible on a light background.
// bubbles v1 left them in the terminal's own colors, so that look is pinned
// here explicitly (see textInputStyles).
func NewTextInput() textinput.Model {
	ti := textinput.New()
	ti.SetStyles(textInputStyles())
	return ti
}

// textInputStyles mirrors the bubbles v1 textinput defaults: prompt and text
// in the terminal's default foreground, placeholder and suggestions in ANSI
// 240, and a blinking reverse-video cursor. A nil cursor color renders with the
// default foreground, so the cursor stays visible on any background.
func textInputStyles() textinput.Styles {
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	state := textinput.StyleState{
		Text:        lipgloss.NewStyle(),
		Placeholder: dim,
		Suggestion:  dim,
		Prompt:      lipgloss.NewStyle(),
	}
	return textinput.Styles{
		Focused: state,
		Blurred: state,
		Cursor:  textinput.CursorStyle{Blink: true},
	}
}

// SpinnerWithText renders a spinner with text
func SpinnerWithText(s spinner.Model, text string) string {
	return s.View() + " " + TextStyle.Render(text)
}

// Progress renders a progress section
func Progress(current, total int, label string, width int) string {
	if total == 0 {
		total = 1
	}
	progress := float64(current) / float64(total)
	percent := fmt.Sprintf("%d%%", int(progress*100))

	bar := RenderProgressBar(progress, width-20)
	counter := DimStyle.Render(fmt.Sprintf("%d/%d", current, total))

	return lipgloss.JoinVertical(lipgloss.Left,
		TextStyle.Render(label),
		bar+" "+percent,
		counter,
	)
}

// truncate truncates a string to the given number of runes, appending an
// ellipsis when it is cut. It operates on runes (not bytes) so multi-byte
// UTF-8 titles are never corrupted mid-character.
func truncate(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return string(r[:maxLen])
	}
	return string(r[:maxLen-3]) + "..."
}
