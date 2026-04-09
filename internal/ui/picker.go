package ui

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// ErrPickerCancelled is returned when the user presses escape or ctrl+c.
var ErrPickerCancelled = errors.New("selection cancelled")

// SessionItem represents a session for the picker.
type SessionItem struct {
	Name       string // container name (Title + FilterValue)
	State      string // "running", "exited"
	ProjectDir string // host project directory
	Memory     string // e.g. "256MiB" (optional)
}

func (i SessionItem) Title() string       { return i.Name }
func (i SessionItem) FilterValue() string { return i.Name + " " + i.ProjectDir }
func (i SessionItem) Description() string {
	parts := []string{}
	if i.State != "" {
		parts = append(parts, i.State)
	}
	if i.Memory != "" {
		parts = append(parts, i.Memory)
	}
	if i.ProjectDir != "" {
		parts = append(parts, i.ProjectDir)
	}
	return strings.Join(parts, "  ")
}

// pickerModel wraps a list.Model for session selection.
type pickerModel struct {
	list     list.Model
	selected string
	quitting bool
}

func (m pickerModel) Init() tea.Cmd {
	return nil
}

func (m pickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		// Don't intercept keys when filtering
		if m.list.FilterState() == list.Filtering {
			break
		}
		switch {
		case key.Matches(msg, key.NewBinding(key.WithKeys("enter"))):
			if item, ok := m.list.SelectedItem().(SessionItem); ok {
				m.selected = item.Name
				m.quitting = true
				return m, tea.Quit
			}
		case key.Matches(msg, key.NewBinding(key.WithKeys("q", "esc", "ctrl+c"))):
			m.quitting = true
			return m, tea.Quit
		}
	case tea.WindowSizeMsg:
		m.list.SetWidth(msg.Width)
		m.list.SetHeight(msg.Height - 2)
		return m, nil
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m pickerModel) View() tea.View {
	v := tea.NewView(m.list.View())
	v.AltScreen = true
	return v
}

// sessionDelegate is a compact single-line delegate for sessions.
type sessionDelegate struct{}

func (d sessionDelegate) Height() int                               { return 1 }
func (d sessionDelegate) Spacing() int                              { return 0 }
func (d sessionDelegate) Update(msg tea.Msg, m *list.Model) tea.Cmd { return nil }

func (d sessionDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	s, ok := item.(SessionItem)
	if !ok {
		return
	}

	cursor := "  "
	nameStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#dddddd"))
	stateStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#777777"))
	dirStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#555555"))
	memStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#777777"))

	if index == m.Index() {
		cursor = lipgloss.NewStyle().Foreground(lipgloss.Color("#EE6FF8")).Render("▸ ")
		nameStyle = nameStyle.Bold(true).Foreground(lipgloss.Color("#EE6FF8"))
		stateStyle = stateStyle.Foreground(lipgloss.Color("#AD58B4"))
		dirStyle = dirStyle.Foreground(lipgloss.Color("#AD58B4"))
		memStyle = memStyle.Foreground(lipgloss.Color("#AD58B4"))
	}

	stateIcon := "●"
	stateColor := lipgloss.Color("#00cc00")
	if s.State != "running" {
		stateIcon = "○"
		stateColor = lipgloss.Color("#cccc00")
	}
	state := lipgloss.NewStyle().Foreground(stateColor).Render(stateIcon) +
		" " + stateStyle.Render(s.State)

	name := nameStyle.Render(s.Name)

	mem := ""
	if s.Memory != "" {
		mem = "  " + memStyle.Render(s.Memory)
	}

	dir := ""
	if s.ProjectDir != "" {
		dir = "  " + dirStyle.Render(s.ProjectDir)
	}

	line := fmt.Sprintf("%s%s  %s%s%s", cursor, name, state, mem, dir)

	// Truncate to list width
	width := m.Width()
	if width > 0 {
		// Simple truncation (ansi-aware would be better but this is fine for now)
		fmt.Fprint(w, line)
	} else {
		fmt.Fprint(w, line)
	}
}

// PickSession displays a Bubble Tea list picker and returns the selected session name.
// Returns ErrPickerCancelled if the user cancels.
func PickSession(title string, items []SessionItem) (string, error) {
	if len(items) == 0 {
		return "", fmt.Errorf("no sessions available")
	}

	listItems := make([]list.Item, len(items))
	for i, item := range items {
		listItems[i] = item
	}

	delegate := sessionDelegate{}
	l := list.New(listItems, delegate, 80, 20)
	l.Title = title
	l.SetShowStatusBar(true)
	l.SetShowHelp(true)
	l.SetFilteringEnabled(true)
	l.Styles.Title = lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("#EE6FF8")).
		MarginLeft(2)

	m := pickerModel{list: l}

	p := tea.NewProgram(m)
	result, err := p.Run()
	if err != nil {
		return "", fmt.Errorf("running picker: %w", err)
	}

	final := result.(pickerModel)
	if final.selected == "" {
		return "", ErrPickerCancelled
	}
	return final.selected, nil
}
