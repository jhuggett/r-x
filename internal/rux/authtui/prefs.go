package authtui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

// The display preferences (GET /api/prefs): fetched at start and again on every "prefs" event
// from the feed, so a change made anywhere (the web app, `rux authority tree`, another TUI)
// redraws this screen.

// Prefs is GET /api/prefs.
func (c *Client) Prefs() (authapi.Prefs, error) {
	var p authapi.Prefs
	err := c.do("GET", "/api/prefs", nil, &p)
	return p, err
}

// SetPrefs is PUT /api/prefs.
func (c *Client) SetPrefs(u authapi.PrefsUpdate) (authapi.Prefs, error) {
	var p authapi.Prefs
	err := c.do("PUT", "/api/prefs", u, &p)
	return p, err
}

type prefsMsg struct {
	p   authapi.Prefs
	err error
}

func (m *Model) fetchPrefs() tea.Cmd {
	return func() tea.Msg {
		p, err := m.c.Prefs()
		return prefsMsg{p, err}
	}
}

// applyPrefs takes new preferences.
func (m *Model) applyPrefs(p authapi.Prefs) {
	was := m.prefs.Normalize().View
	m.prefs = p.Normalize()
	m.panX, m.panY = 0, 0
	m.clamp()
	if m.prefs.View != was { // the list's filter switched: the list has the keys
		m.day.pane, m.day.leadConv = paneList, false
		m.day.in.Blur()
		m.dockFocus = false
		if m.dailyView() && m.day.days == nil {
			m.day.stale = true
		}
	}
}

// toggleTree switches the tree between all and focused, for every screen (z on WORK).
func (m *Model) toggleTree() tea.Cmd {
	next := authapi.TreeFocused
	if m.focusedTree() {
		next = authapi.TreeAll
	}
	p := m.prefs
	p.Tree = next
	m.applyPrefs(p) // at once here; the feed brings it to the others
	c := m.c
	return func() tea.Msg {
		p, err := c.SetPrefs(authapi.PrefsUpdate{Tree: next})
		return settingsDoneMsg{what: "tree: " + next, err: err, prefs: &p}
	}
}

// focusedTree says the WORK tree shows only the selected branch's children.
func (m *Model) focusedTree() bool { return m.prefs.Tree == authapi.TreeFocused }

// branchOpen says whether project gi's threads are drawn. With the tree focused, only the
// selected project's are, and only while the selection is on that project or one of its
// threads: with the leader selected every project is shut. In the list a project can also be
// folded by hand.
func (m *Model) branchOpen(gi int, g *projectGroup) bool {
	if m.listMode() && m.folded[g.id] {
		return false
	}
	if !m.focusedTree() {
		return true
	}
	return m.focus >= colProject && gi == m.sel[colProject]
}
