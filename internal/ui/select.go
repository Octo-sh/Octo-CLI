package ui

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/Octo-sh/Octo-CLI/v2/internal/intelligence"
	"golang.org/x/term"
)

type InteractiveDecisionProvider struct{}

func (InteractiveDecisionProvider) IncludeNonPrimaryCandidates() bool {
	return true
}

func (InteractiveDecisionProvider) Decide(ctx context.Context, request intelligence.DecisionRequest) (intelligence.DecisionResult, error) {
	if err := ctx.Err(); err != nil {
		return intelligence.DecisionResult{}, err
	}
	if len(request.Options) == 0 {
		return intelligence.DecisionResult{}, fmt.Errorf("decision %q has no options", request.Name)
	}
	if len(request.Options) == 1 || !interactiveTerminal() {
		return (intelligence.DeterministicDecisionProvider{}).Decide(ctx, request)
	}

	items := make([]decisionItem, len(request.Options))
	for i, option := range request.Options {
		items[i] = decisionItem{option: option}
	}

	model := newDecisionModel(request.Name, items)
	program := tea.NewProgram(
		model,
		tea.WithInput(os.Stdin),
		tea.WithOutput(os.Stdout),
		tea.WithAltScreen(),
	)
	finalModel, err := program.Run()
	if err != nil {
		return intelligence.DecisionResult{}, fmt.Errorf("interactive decision failed: %w", err)
	}

	result, ok := finalModel.(decisionModel)
	if !ok || result.cancelled {
		return intelligence.DecisionResult{}, fmt.Errorf("decision %q cancelled", request.Name)
	}
	if result.selected < 0 || result.selected >= len(result.items) {
		return intelligence.DecisionResult{}, fmt.Errorf("decision %q returned an invalid selection", request.Name)
	}

	selectedID := result.items[result.selected].option.ID
	var selected intelligence.DecisionOption
	found := false
	for _, option := range request.Options {
		if option.ID == selectedID {
			selected = option
			found = true
			break
		}
	}
	if !found {
		return intelligence.DecisionResult{}, fmt.Errorf("decision %q returned an unknown selection", request.Name)
	}
	return intelligence.DecisionResult{
		OptionID: selected.ID,
		Value: selected.Value,
		Confidence: selected.Confidence,
		Reason: "Selected interactively from the evidence-backed candidate set.",
	}, nil
}

// InteractiveTerminal reports whether stdin and stdout are connected to a terminal.
func InteractiveTerminal() bool {
	return interactiveTerminal()
}

func interactiveTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

type decisionItem struct {
	option intelligence.DecisionOption
}

type decisionModel struct {
	title     string
	allItems  []decisionItem
	items     []decisionItem
	cursor    int
	selected  int
	cancelled bool
	showExamples bool
	width     int
	height    int
}

func newDecisionModel(title string, items []decisionItem) decisionModel {
	return decisionModel{title: title, allItems: items, items: filterDecisionItems(items, false), selected: -1, width: 80, height: 24}
}

func filterDecisionItems(items []decisionItem, showExamples bool) []decisionItem {
	if showExamples {
		return append([]decisionItem(nil), items...)
	}
	filtered := make([]decisionItem, 0, len(items))
	for _, item := range items {
		if item.option.Kind != "" && item.option.Kind != "application" {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func (m decisionModel) Init() tea.Cmd {
	return nil
}

func (m decisionModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case tea.KeyMsg:
		switch msg.String() {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.items)-1 {
				m.cursor++
			}
		case "enter":
			m.selected = m.cursor
			return m, tea.Quit
		case "e":
			m.showExamples = !m.showExamples
			m.items = filterDecisionItems(m.allItems, m.showExamples)
			m.cursor = 0
		case "esc", "q", "ctrl+c":
			m.cancelled = true
			return m, tea.Quit
		default:
			if n, err := strconv.Atoi(msg.String()); err == nil && n >= 1 && n <= len(m.items) {
				m.selected = n - 1
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

func (m decisionModel) View() string {
	var b strings.Builder
	width := m.width
	if width < 20 {
		width = 20
	}

	b.WriteString(decisionTitleStyle.Render("? " + m.title))
	b.WriteString("\n")
	b.WriteString(decisionMutedStyle.Render("  Choose a verified execution candidate."))
	if !m.showExamples && len(m.items) < len(m.allItems) {
		b.WriteString("\n")
		b.WriteString(decisionMutedStyle.Render("  Non-primary candidates hidden • press e to show all"))
	}
	b.WriteString("\n\n")

	visibleItems := m.height - 7
	if visibleItems < 5 {
		visibleItems = 5
	}
	start := m.cursor - visibleItems/2
	if start < 0 {
		start = 0
	}
	if start+visibleItems > len(m.items) {
		start = len(m.items) - visibleItems
		if start < 0 {
			start = 0
		}
	}
	end := start + visibleItems
	if end > len(m.items) {
		end = len(m.items)
	}


	for i := start; i < end; i++ {
		cursor := decisionMutedStyle.Render("○ ")
		style := decisionNormalStyle
		if i == m.cursor {
			cursor = decisionSelectedStyle.Render("● ")
			style = decisionSelectedStyle
		}

		number := decisionNumberStyle.Render(fmt.Sprintf("%d", i+1))
		confidence := decisionMutedStyle.Render(fmt.Sprintf("  %3.0f%%", m.items[i].option.Confidence*100))
		b.WriteString(cursor + number + "  " + style.Render(m.items[i].option.Value) + confidence)
		b.WriteString("\n")

		if i == m.cursor && len(m.items[i].option.Evidence) > 0 {
			evidence := "       " + m.items[i].option.Evidence[0].Detail
			evidenceWidth := width - 7
			if evidenceWidth < 12 {
				evidenceWidth = 12
			}
			wrapped := lipgloss.NewStyle().Width(evidenceWidth).Render(evidence)
			b.WriteString(decisionMutedStyle.Render(wrapped))
			b.WriteString("\n")
		}
	}


	b.WriteString("\n")
	footer := "  ↑ ↓ navigate • 1-"+strconv.Itoa(len(m.items))+" select • enter confirm • esc cancel"
	if len(m.items) < len(m.allItems) {
		footer = "  ↑ ↓ navigate • 1-"+strconv.Itoa(len(m.items))+" select • e show all • enter confirm • esc cancel"
	}
	b.WriteString(decisionMutedStyle.Render(footer))
	return b.String()
}

var (
	decisionTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#5B21B6", Dark: "#C4B5FD"})
	decisionSelectedStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#2563EB", Dark: "#60A5FA"})
	decisionNormalStyle = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#222222", Dark: "#E5E7EB"})
	decisionNumberStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#9CA3AF"})
	decisionMutedStyle = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#9CA3AF"})
)
