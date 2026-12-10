package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/discovery"
)

// PickerModel lets the user choose a database when multiple engines are detected locally.
type PickerModel struct {
	engines  []discovery.DetectedEngine
	cursor   int
	width    int
	selected *discovery.DetectedEngine
	aborted  bool
	errMsg   string
}

// NewPickerModel creates a PickerModel (useful for previews and tests).
func NewPickerModel(engines []discovery.DetectedEngine) PickerModel {
	return PickerModel{engines: engines, width: 80}
}

// SetSize sets the terminal width for responsive picker rendering.
func (m *PickerModel) SetSize(w int) {
	m.width = w
}

// RunEnginePicker launches an interactive terminal menu to pick a detected database.
func RunEnginePicker(engines []discovery.DetectedEngine) (*discovery.DetectedEngine, bool, error) {
	m := PickerModel{engines: engines}
	p := tea.NewProgram(m)
	res, err := p.Run()
	if err != nil {
		return nil, false, err
	}
	final := res.(PickerModel)
	return final.selected, final.aborted, nil
}

func (m PickerModel) Init() tea.Cmd { return nil }

func (m PickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc":
			m.aborted = true
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
				m.errMsg = ""
			}
		case "down", "j":
			if m.cursor < len(m.engines)-1 {
				m.cursor++
				m.errMsg = ""
			}
		case "enter", " ":
			if m.cursor >= 0 && m.cursor < len(m.engines) {
				chosen := m.engines[m.cursor]
				if !chosen.Supported {
					m.errMsg = fmt.Sprintf("%s support is coming soon — select a supported engine.", chosen.DisplayName)
					return m, nil
				}
				m.selected = &chosen
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

func (m PickerModel) View() string {
	maxInnerW := 70
	if m.width > 0 {
		maxInnerW = max(24, min(72, m.width-6))
	}

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	boxStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("63")).
		Padding(1, 2)
	selectedStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Background(lipgloss.Color("57"))
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	warnStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("203"))

	titleText := "dbtop — Multiple Database Engines Detected"
	if maxInnerW < 46 {
		titleText = "dbtop — Select Database"
	}
	subText := "Select an instance to monitor (or use --mysql / --postgres / --redis):"
	if maxInnerW < 68 {
		subText = "Select an instance (or --mysql / --postgres / --redis):"
	}
	if maxInnerW < 56 {
		subText = "Select a database instance:"
	}

	var sb strings.Builder
	sb.WriteString(titleStyle.Render(Truncate(titleText, maxInnerW)))
	sb.WriteString("\n")
	sb.WriteString(dimStyle.Render(Truncate(subText, maxInnerW)))
	sb.WriteString("\n\n")

	for i, eng := range m.engines {
		loc := fmt.Sprintf("%s:%d", eng.Host, eng.Port)
		if eng.Socket != "" {
			loc = eng.Socket
		}
		status := ""
		if !eng.Supported {
			status = " [coming soon]"
		}

		nameW := 16
		if maxInnerW < 52 {
			nameW = 11
		}
		locMax := max(8, maxInnerW-nameW-5-len([]rune(status)))
		line := fmt.Sprintf("  %-*s (%s)%s", nameW, Truncate(eng.DisplayName, nameW), Truncate(loc, locMax), status)
		line = Truncate(line, maxInnerW)

		if i == m.cursor {
			line = "> " + strings.TrimPrefix(line, "  ")
			sb.WriteString(selectedStyle.Render(Truncate(line, maxInnerW)))
		} else if !eng.Supported {
			sb.WriteString(dimStyle.Render(line))
		} else {
			sb.WriteString(line)
		}
		sb.WriteString("\n")
	}

	if m.errMsg != "" {
		sb.WriteString("\n" + warnStyle.Render(Truncate(m.errMsg, maxInnerW)))
	}
	leftHint := "↑/↓ move • Enter connect • q quit"
	if maxInnerW < 52 {
		leftHint = "↑/↓ • Enter • q quit"
	}
	rightVer := fmt.Sprintf("%s v%s (%s)", config.AppName, config.AppVersion, config.AppReleaseDate)
	contentW := min(maxInnerW, max(lipgloss.Width(sb.String()), len([]rune(leftHint))+len([]rune(rightVer))+3))
	if len([]rune(leftHint))+len([]rune(rightVer))+2 <= maxInnerW {
		gap := max(2, contentW-len([]rune(leftHint))-len([]rune(rightVer)))
		sb.WriteString("\n" + dimStyle.Render(leftHint+strings.Repeat(" ", gap)+rightVer))
	} else {
		sb.WriteString("\n" + dimStyle.Render(Truncate(leftHint, maxInnerW)))
		sb.WriteString("\n" + dimStyle.Render(Truncate(rightVer, maxInnerW)))
	}
	return boxStyle.Render(sb.String()) + "\n"
}
