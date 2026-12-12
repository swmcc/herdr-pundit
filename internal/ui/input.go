package ui

import (
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// input is a one line text field that wraps when it's drawn. Everything you type
// in a popup is one line wherever it goes, so newlines become spaces.
type input struct {
	value  []rune
	cursor int
	// placeholder shows, faint, while the field is empty.
	placeholder string
}

func (in *input) String() string { return string(in.value) }

func (in *input) set(s string) {
	in.value = []rune(s)
	in.cursor = len(in.value)
}

// key edits the field. It reports whether the key was one it handles.
func (in *input) key(k tea.KeyMsg) bool {
	switch k.Type {
	case tea.KeyRunes, tea.KeySpace:
		in.insert(k.Runes)
	case tea.KeyBackspace, tea.KeyCtrlH:
		if in.cursor > 0 {
			in.value = append(in.value[:in.cursor-1], in.value[in.cursor:]...)
			in.cursor--
		}
	case tea.KeyDelete, tea.KeyCtrlD:
		if in.cursor < len(in.value) {
			in.value = append(in.value[:in.cursor], in.value[in.cursor+1:]...)
		}
	case tea.KeyLeft, tea.KeyCtrlB:
		if in.cursor > 0 {
			in.cursor--
		}
	case tea.KeyRight, tea.KeyCtrlF:
		if in.cursor < len(in.value) {
			in.cursor++
		}
	case tea.KeyHome, tea.KeyCtrlA:
		in.cursor = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		in.cursor = len(in.value)
	case tea.KeyCtrlU:
		in.value = append([]rune(nil), in.value[in.cursor:]...)
		in.cursor = 0
	case tea.KeyCtrlK:
		in.value = in.value[:in.cursor]
	case tea.KeyCtrlW:
		i := in.cursor
		for i > 0 && unicode.IsSpace(in.value[i-1]) {
			i--
		}
		for i > 0 && !unicode.IsSpace(in.value[i-1]) {
			i--
		}
		in.value = append(in.value[:i], in.value[in.cursor:]...)
		in.cursor = i
	default:
		return false
	}
	return true
}

func (in *input) insert(rs []rune) {
	clean := make([]rune, 0, len(rs))
	for _, r := range rs {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			clean = append(clean, ' ')
		case unicode.IsControl(r):
		default:
			clean = append(clean, r)
		}
	}
	v := make([]rune, 0, len(in.value)+len(clean))
	v = append(v, in.value[:in.cursor]...)
	v = append(v, clean...)
	v = append(v, in.value[in.cursor:]...)
	in.value = v
	in.cursor += len(clean)
}

// view draws the field wrapped to width, with the cursor shown when focused.
func (in *input) view(width int, focused bool) string {
	if len(in.value) == 0 && !focused {
		return faint.Render(in.placeholder)
	}
	var b strings.Builder
	for i, r := range in.value {
		if focused && i == in.cursor {
			b.WriteString(cursorStyle.Render(string(r)))
			continue
		}
		b.WriteRune(r)
	}
	if focused && in.cursor >= len(in.value) {
		b.WriteString(cursorStyle.Render(" "))
	}
	if len(in.value) == 0 && in.placeholder != "" {
		b.WriteString(faint.Render(in.placeholder))
	}
	return lipgloss.NewStyle().Width(width).Render(b.String())
}
