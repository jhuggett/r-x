package authtui

import (
	"encoding/json"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// MONITOR's dashboard: the authority builds it (GET /api/monitor) as a rux ui spec, the same one
// the web app renders, and the TUI draws it with the transcript's UI renderer. ↑↓ scroll it; g
// switches to the hosts and guests columns, where guests can be started, stopped and shelled into.

type monitorMsg struct {
	spec string
	err  error
}

type monitorTickMsg struct{}

// Monitor is GET /api/monitor: the dashboard spec.
func (c *Client) Monitor() (json.RawMessage, error) {
	var out struct {
		Spec json.RawMessage `json:"spec"`
	}
	err := c.do("GET", "/api/monitor", nil, &out)
	return out.Spec, err
}

func (m *Model) fetchMonitor() tea.Cmd {
	c := m.c
	return func() tea.Msg {
		spec, err := c.Monitor()
		return monitorMsg{string(spec), err}
	}
}

// openMonitor shows MONITOR and loads the dashboard, then keeps it fresh every ten seconds.
func (m *Model) openMonitor() tea.Cmd {
	m.tab = tabMonitor
	return tea.Batch(m.fetchMonitor(), tea.Tick(10*time.Second, func(time.Time) tea.Msg { return monitorTickMsg{} }))
}

func (m *Model) monitorUpdate(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case monitorMsg:
		if msg.err != nil {
			m.monErr = errMessage(msg.err)
		} else {
			m.monSpec, m.monErr = msg.spec, ""
		}
	case monitorTickMsg:
		if m.tab == tabMonitor {
			return tea.Batch(m.fetchMonitor(), tea.Tick(10*time.Second, func(time.Time) tea.Msg { return monitorTickMsg{} }))
		}
	}
	return nil
}

func (m *Model) dashboardLines() []string {
	switch {
	case m.monSpec != "":
		return strings.Split(m.chat.Tr.UI(m.monSpec, m.w-4, true), "\n")
	case m.monErr != "":
		return []string{stDim.Render("couldn't load the monitor: " + m.monErr)}
	}
	return []string{stDim.Render("loading…")}
}

func (m *Model) dashboardView(h int) []string {
	lines := m.dashboardLines()
	m.monScroll = min(max(m.monScroll, 0), max(len(lines)-h, 0))
	out := make([]string, h)
	for y := range out {
		l := ""
		if i := m.monScroll + y; i < len(lines) {
			l = lines[i]
		}
		out[y] = fit("  "+l, m.w)
	}
	return out
}

// dashboardKey scrolls the dashboard; g goes to the columns.
func (m *Model) dashboardKey(s string) tea.Cmd {
	page := max(m.h-8, 4)
	switch s {
	case "up", "k":
		m.monScroll--
	case "down", "j":
		m.monScroll++
	case "pgup":
		m.monScroll -= page
	case "pgdown", " ":
		m.monScroll += page
	case "home":
		m.monScroll = 0
	case "g":
		m.monCols = true
	}
	return nil
}

func (m *Model) dashboardChips() []string {
	return []string{chip("↑↓", "scroll"), chip("g", "hosts & guests"), chip("esc", "back"), chip("q", "quit")}
}
