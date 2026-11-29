package authtui

import (
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"
)

// o and O on a card, and ctrl+n in a conversation, open that agent in a Rex pane with
// rux open: o as rux shows it, O (and ctrl+n) in its own harness on its session. Outside Rex,
// o opens the conversation here, and O runs the native harness in this terminal, with the TUI
// suspended until it exits.

// single reports whether the TUI shows one conversation (rux open THREAD), so leaving it quits.
func (m *Model) single() bool { return m.opts.Thread != "" }

// agentTarget is the thread the selected card stands for: a thread, a project's manager, the
// lead, or a sub-agent (which is a thread of its own).
func (m *Model) agentTarget() string {
	n := m.current()
	switch {
	case n == nil:
		return ""
	case n.th != nil:
		return n.th.ID
	case n.sub != nil:
		return n.sub.ID
	}
	return ""
}

func (m *Model) openAgentPane(id string, native bool) tea.Cmd {
	self := cmpOr(m.opts.Self, "rux")
	argv := []string{self, "open", id, "--authority", m.c.Base}
	label := id + " · rux"
	if native {
		argv = append(argv, "--native")
		label = id + " · native"
	}
	if lookEnv("REX_BLOCK") != "" {
		m.flash = "opening " + label + " in a Rex pane"
		return m.shellCmd(argv, label)
	}
	if !native {
		return m.openThread(id)
	}
	m.flash = ""
	return execProc(exec.Command(argv[0], argv[1:]...), func(err error) tea.Msg { return shellDoneMsg{err} })
}
