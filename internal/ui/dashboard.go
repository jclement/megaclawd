package ui

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/jclement/megaclawd/internal/docker"
	"golang.org/x/term"
)

// Color palette
var (
	colorMagenta = lipgloss.Color("#EE6FF8")
	colorCyan    = lipgloss.Color("#00CCFF")
	colorGreen   = lipgloss.Color("#00CC00")
	colorDim     = lipgloss.Color("#777777")
	colorWhite   = lipgloss.Color("#FFFFFF")
	colorBorder  = lipgloss.Color("#555555")
)

// RenderDashboard prints a styled TUI dashboard for usage data.
func RenderDashboard(sessions []docker.UsageSession) {
	isTTY := term.IsTerminal(int(os.Stderr.Fd()))
	w := os.Stderr

	if !isTTY {
		renderPlain(w, sessions)
		return
	}

	// ── Compute aggregates ──
	totalCost := 0.0
	modelTotals := make(map[string]docker.UsageModelData)
	for _, s := range sessions {
		totalCost += s.Cost
		for name, m := range s.Models {
			agg := modelTotals[name]
			agg.Input += m.Input
			agg.CacheWrite += m.CacheWrite
			agg.CacheRead += m.CacheRead
			agg.Output += m.Output
			agg.Cost += m.Cost
			modelTotals[name] = agg
		}
	}

	// ── Banner ──
	bannerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(colorWhite).
		Background(lipgloss.Color("#5B2C8E")).
		Padding(0, 2).
		Width(60).
		Align(lipgloss.Center)

	subtitleStyle := lipgloss.NewStyle().
		Foreground(colorDim).
		Width(60).
		Align(lipgloss.Center)

	fmt.Fprintln(w)
	fmt.Fprintln(w, bannerStyle.Render("⚡ M E G A C L A W D ⚡"))
	fmt.Fprintln(w, subtitleStyle.Render(fmt.Sprintf("%d sessions  ·  $%.2f total", len(sessions), totalCost)))
	fmt.Fprintln(w)

	// ── Model breakdown table ──
	modelNames := make([]string, 0, len(modelTotals))
	for name := range modelTotals {
		modelNames = append(modelNames, name)
	}
	sort.Strings(modelNames)

	var modelRows [][]string
	var grandTokens int64
	for _, name := range modelNames {
		m := modelTotals[name]
		tokens := m.Input + m.CacheWrite + m.CacheRead + m.Output
		grandTokens += tokens
		modelRows = append(modelRows, []string{
			name,
			formatTokens(m.Input),
			formatTokens(m.CacheWrite),
			formatTokens(m.CacheRead),
			formatTokens(m.Output),
			formatTokens(tokens),
			fmt.Sprintf("$%.2f", m.Cost),
		})
	}

	if len(modelNames) > 1 {
		modelRows = append(modelRows, []string{
			"total", "", "", "", "",
			formatTokens(grandTokens),
			fmt.Sprintf("$%.2f", totalCost),
		})
	}

	modelTable := table.New().
		Headers("Model", "Input", "Cache W", "Cache R", "Output", "Total", "Cost").
		Rows(modelRows...).
		Border(lipgloss.ThickBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(colorBorder)).
		BorderColumn(true).
		BorderRow(false).
		StyleFunc(func(row, col int) lipgloss.Style {
			s := lipgloss.NewStyle().PaddingLeft(1).PaddingRight(1)
			if row == table.HeaderRow {
				return s.Foreground(colorCyan).Bold(true)
			}
			// Last row is total if multiple models
			if len(modelNames) > 1 && row == len(modelRows)-1 {
				return s.Foreground(colorWhite).Bold(true)
			}
			if col == 0 {
				return s.Foreground(colorMagenta).Bold(true)
			}
			if col == 6 { // Cost column
				return s.Foreground(colorGreen)
			}
			return s.Foreground(colorDim)
		})

	fmt.Fprintln(w, modelTable.Render())
	fmt.Fprintln(w)

	// ── Top 10 Most Expensive ──
	byCost := make([]docker.UsageSession, len(sessions))
	copy(byCost, sessions)
	sort.Slice(byCost, func(i, j int) bool {
		return byCost[i].Cost > byCost[j].Cost
	})

	limit := 10
	if len(byCost) < limit {
		limit = len(byCost)
	}

	var expensiveRows [][]string
	for i := 0; i < limit; i++ {
		s := byCost[i]
		expensiveRows = append(expensiveRows, []string{
			fmt.Sprintf("$%.2f", s.Cost),
			formatDate(s.Timestamp),
			sessionLabel(s),
			truncateMessage(s.FirstMessage, 40),
		})
	}

	expensiveTable := table.New().
		Headers("Cost", "Date", "Session", "First Message").
		Rows(expensiveRows...).
		Border(lipgloss.ThickBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(colorBorder)).
		BorderColumn(true).
		BorderRow(false).
		StyleFunc(sessionTableStyle)

	headerStyle := lipgloss.NewStyle().Foreground(colorMagenta).Bold(true)
	fmt.Fprintln(w, headerStyle.Render("Top 10 Most Expensive"))
	fmt.Fprintln(w, expensiveTable.Render())
	fmt.Fprintln(w)

	// ── 5 Most Recent ──
	byTime := make([]docker.UsageSession, len(sessions))
	copy(byTime, sessions)
	sort.Slice(byTime, func(i, j int) bool {
		return byTime[i].Timestamp > byTime[j].Timestamp
	})

	recentLimit := 5
	if len(byTime) < recentLimit {
		recentLimit = len(byTime)
	}

	var recentRows [][]string
	for i := 0; i < recentLimit; i++ {
		s := byTime[i]
		recentRows = append(recentRows, []string{
			fmt.Sprintf("$%.2f", s.Cost),
			formatDate(s.Timestamp),
			sessionLabel(s),
			truncateMessage(s.FirstMessage, 40),
		})
	}

	recentTable := table.New().
		Headers("Cost", "Date", "Session", "First Message").
		Rows(recentRows...).
		Border(lipgloss.ThickBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(colorBorder)).
		BorderColumn(true).
		BorderRow(false).
		StyleFunc(sessionTableStyle)

	fmt.Fprintln(w, headerStyle.Render("5 Most Recent"))
	fmt.Fprintln(w, recentTable.Render())
	fmt.Fprintln(w)
}

// renderPlain outputs a simple text dashboard when not in a TTY.
func renderPlain(w *os.File, sessions []docker.UsageSession) {
	totalCost := 0.0
	for _, s := range sessions {
		totalCost += s.Cost
	}

	fmt.Fprintf(w, "\n=== MEGACLAWD Usage Dashboard ===\n\n")
	fmt.Fprintf(w, "%d sessions, Total: $%.2f\n\n", len(sessions), totalCost)

	byCost := make([]docker.UsageSession, len(sessions))
	copy(byCost, sessions)
	sort.Slice(byCost, func(i, j int) bool { return byCost[i].Cost > byCost[j].Cost })

	limit := 10
	if len(byCost) < limit {
		limit = len(byCost)
	}

	fmt.Fprintf(w, "Top %d Most Expensive:\n", limit)
	for i := 0; i < limit; i++ {
		s := byCost[i]
		fmt.Fprintf(w, "  %2d. $%-8.2f %s  %-20s  %s\n", i+1, s.Cost, formatDate(s.Timestamp), sessionLabel(s), truncateMessage(s.FirstMessage, 40))
	}

	fmt.Fprintln(w)
	byTime := make([]docker.UsageSession, len(sessions))
	copy(byTime, sessions)
	sort.Slice(byTime, func(i, j int) bool { return byTime[i].Timestamp > byTime[j].Timestamp })

	recentLimit := 5
	if len(byTime) < recentLimit {
		recentLimit = len(byTime)
	}

	fmt.Fprintf(w, "5 Most Recent:\n")
	for i := 0; i < recentLimit; i++ {
		s := byTime[i]
		fmt.Fprintf(w, "  %2d. $%-8.2f %s  %-20s  %s\n", i+1, s.Cost, formatDate(s.Timestamp), sessionLabel(s), truncateMessage(s.FirstMessage, 40))
	}
	fmt.Fprintln(w)
}

// sessionTableStyle is the shared style for session list tables.
// Columns: Cost | Date | Session | First Message
func sessionTableStyle(row, col int) lipgloss.Style {
	s := lipgloss.NewStyle().PaddingLeft(1).PaddingRight(1)
	if row == table.HeaderRow {
		return s.Foreground(colorCyan).Bold(true)
	}
	switch col {
	case 0: // Cost
		return s.Foreground(colorGreen)
	case 1: // Date
		return s.Foreground(colorDim)
	case 2: // Session
		return s.Foreground(colorMagenta)
	default: // First Message
		return s
	}
}

// sessionLabel returns a display label for the session — project basename or session name.
func sessionLabel(s docker.UsageSession) string {
	if s.ProjectDir != "" {
		// Show just the last path component (project folder name)
		parts := strings.Split(s.ProjectDir, "/")
		for i := len(parts) - 1; i >= 0; i-- {
			if parts[i] != "" {
				return parts[i]
			}
		}
	}
	if s.SessionName != "" {
		return s.SessionName
	}
	return ""
}

func formatTokens(n int64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	}
	if n == 0 {
		return "-"
	}
	return fmt.Sprintf("%d", n)
}

func formatDate(ts string) string {
	if len(ts) >= 16 {
		return ts[0:10] + " " + ts[11:16]
	}
	if len(ts) >= 10 {
		return ts[0:10]
	}
	return ts
}

func truncateMessage(msg string, maxLen int) string {
	// Clean up newlines and excess whitespace
	msg = strings.ReplaceAll(msg, "\n", " ")
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > maxLen {
		return msg[:maxLen-3] + "..."
	}
	return msg
}
