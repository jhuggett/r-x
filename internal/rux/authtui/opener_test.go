package authtui

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

// openerEnv stubs everything openWays and openOutside look at, and records what they run.
type openerEnv struct {
	env     map[string]string
	paths   map[string]bool // programs on PATH
	rex     bool            // rux rex install was run
	fail    map[string]bool // ways (by where) whose command fails
	started [][]string
}

func stubOpener(t *testing.T, goOS string) *openerEnv {
	t.Helper()
	o := &openerEnv{env: map[string]string{}, paths: map[string]bool{}, fail: map[string]bool{}}
	oldEnv, oldOS, oldLook, oldRex, oldStart, oldRunRex := lookEnv, goos, lookPath, rexInstalled, startProc, runRex
	t.Cleanup(func() {
		lookEnv, goos, lookPath, rexInstalled, startProc, runRex = oldEnv, oldOS, oldLook, oldRex, oldStart, oldRunRex
	})
	lookEnv = func(k string) string { return o.env[k] }
	goos = goOS
	lookPath = func(name string) (string, error) {
		if o.paths[name] {
			return "/usr/bin/" + name, nil
		}
		return "", exec.ErrNotFound
	}
	rexInstalled = func() bool { return o.rex }
	startProc = func(argv []string, wait bool) error {
		o.started = append(o.started, argv)
		for where := range o.fail {
			if strings.Contains(strings.Join(argv, " "), where) {
				return errors.New("it failed")
			}
		}
		return nil
	}
	runRex = func([]string) error { return nil }
	return o
}

func TestOpenWaysChoice(t *testing.T) {
	argv := []string{"/opt/rux", "agent", "t1", "--authority", "http://127.0.0.1:7700"}
	cases := []struct {
		name   string
		goos   string
		env    map[string]string
		paths  []string
		rex    bool
		wheres []string // the ways, in order
		first  string   // the first way's command, joined
		why    string   // part of the reason there's no window
	}{
		{name: "in Rex", goos: "linux", env: map[string]string{"REX_BLOCK": "block:7"}, paths: []string{"rex"},
			wheres: []string{"a Rex pane"}, first: "/usr/bin/rex split -b block:7 --split=right --label t1 · rux -- /opt/rux agent t1", why: "no display"},
		{name: "rex installed, not in Rex", goos: "darwin", env: map[string]string{"TERM_PROGRAM": "iTerm.app"}, paths: []string{"rex"}, rex: true,
			wheres: []string{"a Rex tab", "iTerm", "Terminal"}, first: "/usr/bin/rex run --label t1 · rux -- /opt/rux agent t1"},
		{name: "rex installed but missing", goos: "darwin", env: map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, rex: true,
			wheres: []string{"Terminal"}, first: `osascript -e tell application "Terminal" -e activate -e do script "/opt/rux agent t1 --authority http://127.0.0.1:7700" -e end tell`},
		{name: "iTerm", goos: "darwin", env: map[string]string{"TERM_PROGRAM": "iTerm.app"},
			wheres: []string{"iTerm", "Terminal"}, first: `osascript -e tell application "iTerm" -e activate -e create window with default profile command "/opt/rux agent t1 --authority http://127.0.0.1:7700" -e end tell`},
		{name: "Ghostty", goos: "darwin", env: map[string]string{"TERM_PROGRAM": "ghostty"},
			wheres: []string{"Ghostty", "Terminal"}, first: "open -na Ghostty --args -e /opt/rux agent t1"},
		{name: "WezTerm on PATH", goos: "darwin", env: map[string]string{"TERM_PROGRAM": "WezTerm"}, paths: []string{"wezterm"},
			wheres: []string{"WezTerm", "Terminal"}, first: "/usr/bin/wezterm start -- /opt/rux agent t1"},
		{name: "kitty", goos: "darwin", env: map[string]string{"KITTY_WINDOW_ID": "1"},
			wheres: []string{"kitty", "Terminal"}, first: "open -na kitty --args /opt/rux agent t1"},
		{name: "unknown mac terminal", goos: "darwin", env: map[string]string{"TERM_PROGRAM": "vscode"},
			wheres: []string{"Terminal"}},
		{name: "mac over ssh", goos: "darwin", env: map[string]string{"SSH_CONNECTION": "1 2 3 4", "TERM_PROGRAM": "iTerm.app"},
			why: "over ssh"},
		{name: "linux $TERMINAL first", goos: "linux", env: map[string]string{"DISPLAY": ":0", "TERMINAL": "foot --app-id=x"},
			paths: []string{"foot", "gnome-terminal", "alacritty"}, wheres: []string{"foot", "gnome-terminal", "alacritty"},
			first: "/usr/bin/foot --app-id=x -e /opt/rux agent t1"},
		{name: "linux wayland", goos: "linux", env: map[string]string{"WAYLAND_DISPLAY": "wayland-0"},
			paths: []string{"konsole", "wezterm"}, wheres: []string{"konsole", "wezterm"}, first: "/usr/bin/konsole -e /opt/rux agent t1"},
		{name: "linux no terminal", goos: "linux", env: map[string]string{"DISPLAY": ":0"}, why: "no terminal emulator found"},
		{name: "linux over ssh", goos: "linux", env: map[string]string{"SSH_TTY": "/dev/pts/1"}, paths: []string{"gnome-terminal"},
			why: "over ssh with no display"},
		{name: "linux ssh -X", goos: "linux", env: map[string]string{"SSH_TTY": "/dev/pts/1", "DISPLAY": "localhost:10"}, paths: []string{"xterm", "x-terminal-emulator"},
			wheres: []string{"x-terminal-emulator"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := stubOpener(t, c.goos)
			o.env, o.rex = c.env, c.rex
			for _, p := range c.paths {
				o.paths[p] = true
			}
			ways, why := openWays(argv, "t1 · rux")
			var wheres []string
			for _, w := range ways {
				wheres = append(wheres, w.where)
			}
			if strings.Join(wheres, ",") != strings.Join(c.wheres, ",") {
				t.Errorf("ways %v, want %v", wheres, c.wheres)
			}
			if c.first != "" && (len(ways) == 0 || !strings.HasPrefix(strings.Join(ways[0].argv, " "), c.first)) {
				t.Errorf("first way %q, want %q…", ways[0].argv, c.first)
			}
			if c.why != "" && !strings.Contains(why, c.why) {
				t.Errorf("why %q, want %q", why, c.why)
			}
		})
	}
}

func TestShellLineQuotes(t *testing.T) {
	if got := shellLine([]string{"/opt/rux", "agent", "it's/x y", "--authority", "http://127.0.0.1:7700"}); got != `/opt/rux agent 'it'\''s/x y' --authority http://127.0.0.1:7700` {
		t.Errorf("%s", got)
	}
	if got := appleString(`say "hi" \ there`); got != `say \"hi\" \\ there` {
		t.Errorf("%s", got)
	}
}

// run applies a key and then the command it returns, as the program would.
func run(m *Model, k tea.KeyMsg) {
	_, cmd := m.Update(k)
	for cmd != nil {
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				if c != nil {
					if r := c(); r != nil {
						m.Update(r)
					}
				}
			}
			return
		}
		_, cmd = m.Update(msg)
	}
}

func key(s string) tea.KeyMsg {
	if s == "enter" {
		return tea.KeyMsg{Type: tea.KeyEnter}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestSimpleEnterOpensTheAgentOutside(t *testing.T) {
	o := stubOpener(t, "darwin")
	m := boot(t, newFake(t), 170, 45)
	m.opts.Simple, m.opts.Self = true, "/opt/rux"
	press(m, "v", "down", "down", "down", "down") // the list: fix the login bug (t1)
	base := m.c.Base

	// In Rex: a pane beside the TUI.
	o.env["REX_BLOCK"], o.paths["rex"] = "block:7", true
	run(m, key("enter"))
	if len(o.started) != 1 || strings.Join(o.started[0], " ") != "/usr/bin/rex split -b block:7 --split=right --label t1 · rux -- /opt/rux agent t1 --authority "+base {
		t.Fatalf("enter in Rex ran %q", o.started)
	}
	if m.flash != "opened t1 · rux in a Rex pane" || m.tab == tabThread {
		t.Errorf("flash %q tab %v", m.flash, m.tab)
	}
	// N is the same, natively.
	run(m, key("N"))
	if len(o.started) != 2 || !strings.HasSuffix(strings.Join(o.started[1], " "), "agent t1 --authority "+base+" --native") {
		t.Errorf("N ran %q", o.started[1:])
	}

	// Not in Rex, no Rex actions: the terminal the TUI runs in.
	delete(o.env, "REX_BLOCK")
	o.env["TERM_PROGRAM"] = "iTerm.app"
	run(m, key("enter"))
	if last := strings.Join(o.started[len(o.started)-1], " "); !strings.HasPrefix(last, `osascript -e tell application "iTerm"`) || m.flash != "opened t1 · rux in iTerm" {
		t.Errorf("iTerm: ran %q, flash %q", last, m.flash)
	}
	// iTerm fails: Terminal instead.
	o.fail["iTerm"] = true
	run(m, key("enter"))
	if m.flash != "opened t1 · rux in Terminal" {
		t.Errorf("fallback: flash %q", m.flash)
	}
	// Over ssh, nothing opens: the footer says what to run, and why.
	o.env["SSH_CONNECTION"] = "a b c d"
	n := len(o.started)
	run(m, key("enter"))
	if len(o.started) != n || !strings.Contains(m.flash, "rux agent t1 opens it") || !strings.Contains(m.flash, "over ssh") {
		t.Errorf("over ssh: ran %q, flash %q", o.started[n:], m.flash)
	}
	run(m, key("N"))
	if !strings.Contains(m.flash, "rux agent t1 --native opens it") {
		t.Errorf("N over ssh: flash %q", m.flash)
	}
	if v := plain(m.View()); strings.Contains(v, "Message this thread") {
		t.Error("simple mode shows a prompt")
	}
}

func TestSimpleRefs(t *testing.T) {
	m := boot(t, newFake(t), 170, 45)
	th := &authapi.ThreadSummary{ID: "t9"}
	for _, c := range []struct {
		n    *node
		want string
	}{
		{&node{kind: colLeader}, "lead"},
		{&node{kind: colProject, project: "p-web"}, "p-web"},
		{&node{kind: colProject, scratch: true}, ""},
		{&node{kind: colProject, project: "p-web", th: th}, "t9"}, // a project with a manager: the manager's thread
		{&node{kind: colThread, th: th}, "t9"},
		{nil, ""},
	} {
		if got := m.simpleRef(c.n); got != c.want {
			t.Errorf("%+v: %q, want %q", c.n, got, c.want)
		}
	}
	// A sub-agent is THREAD/SUB of the selected thread.
	m.focus = colThread
	if tn := m.selected(colThread); tn != nil && tn.th != nil {
		if got := m.simpleRef(&node{sub: &authapi.SubAgentSummary{ID: "s1"}}); got != tn.th.ID+"/s1" {
			t.Errorf("sub-agent: %q", got)
		}
	}
}

func TestFullTUIOpensAgentsInRexPanes(t *testing.T) {
	o := stubOpener(t, "linux")
	m := boot(t, newFake(t), 160, 50)
	m.opts.Self = "/opt/rux"
	var rex [][]string
	var execd []string
	runRex = func(a []string) error { rex = append(rex, a); return nil }
	oldExec := execProc
	defer func() { execProc = oldExec }()
	execProc = func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
		execd = append(execd, strings.Join(c.Args, " "))
		return func() tea.Msg { return done(nil) }
	}
	m.focus = colThread
	id := m.agentTarget()
	if id == "" {
		t.Fatal("no thread selected")
	}
	base := m.c.Base
	// Outside Rex: O runs the native harness here; o opens the conversation in the TUI.
	press(m, "O")
	if len(execd) != 1 || execd[0] != "/opt/rux agent "+id+" --authority "+base+" --native" {
		t.Fatalf("O outside Rex: %v", execd)
	}
	press(m, "o")
	if m.tab != tabThread || m.convID != id {
		t.Fatalf("o outside Rex: tab %v conv %q", m.tab, m.convID)
	}
	// ctrl+t in the conversation is O.
	run(m, tea.KeyMsg{Type: tea.KeyCtrlT})
	if len(execd) != 2 {
		t.Errorf("ctrl+t: %v", execd)
	}
	m.closeConv()
	// In Rex, o and O open panes beside the TUI.
	o.env["REX_BLOCK"] = "block:b7"
	m.focus = colThread
	press(m, "o", "O")
	want := []string{
		"split -b block:b7 --split=right --label " + id + " · rux -- /opt/rux agent " + id + " --authority " + base,
		"split -b block:b7 --split=right --label " + id + " · native -- /opt/rux agent " + id + " --authority " + base + " --native",
	}
	if len(rex) != 2 || strings.Join(rex[0], " ") != want[0] || strings.Join(rex[1], " ") != want[1] {
		t.Errorf("rex %q\nwant %q", rex, want)
	}
}
