package authtui

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

// openBranches is which projects' threads the tree (or list) draws, by project name.
func openBranches(m *Model) []string {
	var out []string
	for gi, g := range m.groups() {
		if m.branchOpen(gi, g) {
			out = append(out, m.projectName(g.id))
		}
	}
	return out
}

func listNames(m *Model) []string {
	var out []string
	for _, r := range m.listRows() {
		out = append(out, r.n.name)
	}
	return out
}

func TestTreeAllIsTheDefault(t *testing.T) {
	m := boot(t, newFake(t), 160, 45)
	if m.focusedTree() {
		t.Fatal("the tree should start with every branch open")
	}
	if got := openBranches(m); strings.Join(got, ",") != "api,web app,scratch" {
		t.Fatalf("open = %v", got)
	}
	if v := plain(m.View()); !strings.Contains(v, "fix the login bug") || !strings.Contains(v, "rate limiter") || strings.Contains(v, "+4 threads") {
		t.Fatalf("all: every thread should show:\n%s", v)
	}
}

// Focused: only the selected branch's children are drawn; the rest show how many they hide, and
// moving the selection to another branch opens it and shuts the last.
func TestFocusedTree(t *testing.T) {
	f := newFake(t)
	m := boot(t, f, 160, 60)
	press(m, "z")
	if !m.focusedTree() || f.prefs.Tree != authapi.TreeFocused {
		t.Fatalf("z: here %q, authority %q", m.prefs.Tree, f.prefs.Tree)
	}

	// The leader selected: its children (the projects) show, every project shut.
	if got := openBranches(m); len(got) != 0 {
		t.Fatalf("leader selected, open = %v", got)
	}
	geo := m.treeGeom()
	for gi := range geo.ty {
		if len(geo.ty[gi]) != 0 {
			t.Fatalf("project %d has thread cards while shut", gi)
		}
	}
	v := plain(m.View())
	for _, want := range []string{"api", "web app", "scratch", "+4 threads", "+1 thread"} {
		if !strings.Contains(v, want) {
			t.Errorf("leader selected: view lacks %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "fix the login bug") {
		t.Errorf("leader selected: a thread shows:\n%s", v)
	}

	// A project selected: its threads open, its siblings stay as shut cards.
	press(m, "right")
	if m.focus != colProject {
		t.Fatalf("focus %d", m.focus)
	}
	for m.selected(colProject).name != "web app" {
		press(m, "down")
	}
	if got := openBranches(m); strings.Join(got, ",") != "web app" {
		t.Fatalf("web app selected, open = %v", got)
	}
	v = plain(m.View())
	for _, want := range []string{"fix the login bug", "docs pass", "api", "scratch", "+1 thread"} {
		if !strings.Contains(v, want) {
			t.Errorf("web app selected: view lacks %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "rate limiter") || strings.Contains(v, "quick question") {
		t.Errorf("web app selected: another project's thread shows:\n%s", v)
	}

	// Another project: it opens, the last one shuts.
	press(m, "up")
	if got := openBranches(m); strings.Join(got, ",") != "api" {
		t.Fatalf("api selected, open = %v", got)
	}
	if v := plain(m.View()); !strings.Contains(v, "rate limiter") || strings.Contains(v, "fix the login bug") || !strings.Contains(v, "+4 threads") {
		t.Fatalf("api selected:\n%s", v)
	}

	// A thread selected: its project's threads (its siblings) stay open.
	press(m, "right")
	if m.focus != colThread || m.selected(colThread).name != "rate limiter" {
		t.Fatalf("thread: focus %d %v", m.focus, m.selected(colThread))
	}
	if got := openBranches(m); strings.Join(got, ",") != "api" {
		t.Fatalf("thread selected, open = %v", got)
	}
	// ↓ past a project's last thread runs into the next project's, which opens.
	press(m, "down")
	if m.selected(colProject).name != "web app" || m.selected(colThread).name != "fix the login bug" {
		t.Fatalf("down: %v / %v", m.selected(colProject).name, m.selected(colThread).name)
	}
	if got := openBranches(m); strings.Join(got, ",") != "web app" {
		t.Fatalf("after down, open = %v", got)
	}
	// Back to the leader shuts everything again; z brings every branch back.
	press(m, "left", "left")
	if m.focus != colLeader || len(openBranches(m)) != 0 {
		t.Fatalf("leader again: focus %d open %v", m.focus, openBranches(m))
	}
	press(m, "z")
	if m.focusedTree() || f.prefs.Tree != authapi.TreeAll || len(openBranches(m)) != 3 {
		t.Fatalf("z again: here %q authority %q open %v", m.prefs.Tree, f.prefs.Tree, openBranches(m))
	}
}

// The list follows the setting too: only the selected project's threads show under its row.
func TestFocusedList(t *testing.T) {
	m := boot(t, newFake(t), 120, 45) // narrow enough that the list doesn't dock a panel
	press(m, "v", "z")
	if !m.listMode() || !m.focusedTree() {
		t.Fatalf("list %v focused %v", m.listMode(), m.focusedTree())
	}
	if got := strings.Join(listNames(m), ","); got != "mac,api,web app,scratch" {
		t.Fatalf("leader selected: rows %s", got)
	}
	for _, r := range m.listRows() {
		if r.level == colProject && (!r.folded || !r.kids) {
			t.Fatalf("leader selected: %s should be shut with hidden rows", r.n.name)
		}
	}
	if v := plain(m.View()); !strings.Contains(v, "+4 threads") || !strings.Contains(v, "+1 thread") {
		t.Fatalf("list badges:\n%s", v)
	}
	press(m, "down") // api
	if got := strings.Join(listNames(m), ","); got != "mac,api,rate limiter,web app,scratch" {
		t.Fatalf("api selected: rows %s", got)
	}
	press(m, "down", "down") // rate limiter, then web app's row: api shuts, web app opens
	if m.focus != colProject || m.selected(colProject).name != "web app" {
		t.Fatalf("down: focus %d %v", m.focus, m.selected(colProject))
	}
	if got := strings.Join(listNames(m), ","); got != "mac,api,web app,fix the login bug,hand started,add dark mode,docs pass,scratch" {
		t.Fatalf("web app selected: rows %s", got)
	}
	// ← still folds the open project by hand, and → opens it again.
	press(m, "left")
	if got := strings.Join(listNames(m), ","); got != "mac,api,web app,scratch" {
		t.Fatalf("folded: rows %s", got)
	}
	press(m, "right")
	if len(listNames(m)) != 8 {
		t.Fatalf("unfolded: rows %v", listNames(m))
	}
}

// A change made elsewhere (the web app, `rux authority tree`) arrives as a "prefs" event.
func TestPrefsEvent(t *testing.T) {
	m := boot(t, newFake(t), 160, 45)
	b, _ := json.Marshal(authapi.PackEvent{Type: authapi.EventPrefs, Data: authapi.Prefs{Tree: authapi.TreeFocused}})
	m.Update(feedMsg{SSE{Name: "prefs", Data: string(b)}})
	if !m.focusedTree() {
		t.Fatal("the prefs event didn't apply")
	}
	b, _ = json.Marshal(authapi.PackEvent{Type: authapi.EventPrefs, Data: authapi.Prefs{Tree: "bogus"}})
	m.Update(feedMsg{SSE{Name: "prefs", Data: string(b)}})
	if m.focusedTree() {
		t.Fatal("an unknown mode should read as all")
	}
}

// SETTINGS has a Tree row; enter switches it.
func TestSettingsTreeRow(t *testing.T) {
	f := newFake(t)
	m := boot(t, f, 160, 50)
	press(m, ",")
	rows := m.settingsRows()
	if rows[len(rows)-1].kind != setRowTree {
		t.Fatal("no tree row")
	}
	m.set.sel = len(rows) - 1
	if v := plain(m.View()); !strings.Contains(v, "Tree") || !strings.Contains(v, "● all") || !strings.Contains(v, "○ focused") {
		t.Fatalf("settings:\n%s", v)
	}
	press(m, "enter")
	if !m.focusedTree() || f.prefs.Tree != authapi.TreeFocused {
		t.Fatalf("enter: here %q authority %q", m.prefs.Tree, f.prefs.Tree)
	}
	if v := plain(m.View()); !strings.Contains(v, "● focused") {
		t.Fatalf("settings after:\n%s", v)
	}
}

// A dump of the tree in all and focused, the focused list and the settings row, for looking at:
// go test -run TestFocusedRenderDump -v
func TestFocusedRenderDump(t *testing.T) {
	m := boot(t, newFake(t), 150, 40)
	press(m, "right")
	for m.selected(colProject).name != "web app" {
		press(m, "down")
	}
	t.Log("tree: all\n" + plain(m.View()))
	press(m, "z")
	t.Log("tree: focused\n" + plain(m.View()))
	press(m, "v")
	t.Log("list: focused\n" + plain(m.View()))
	press(m, ",")
	t.Log("settings\n" + plain(m.View()))
}

// The tree focus setting works in --simple too, and the footer carries both features' keys:
// z (focus) beside the openers (o/O normally, N in --simple).
func TestFocusedTreeNormalAndSimple(t *testing.T) {
	for _, simple := range []bool{false, true} {
		f := newFake(t)
		m := boot(t, f, 160, 45)
		m.opts.Simple = simple
		press(m, "z")
		if !m.focusedTree() || f.prefs.Tree != authapi.TreeFocused {
			t.Fatalf("simple=%v: z didn't focus the tree", simple)
		}
		press(m, "right")
		for m.selected(colProject).name != "web app" {
			press(m, "down")
		}
		if got := openBranches(m); strings.Join(got, ",") != "web app" {
			t.Fatalf("simple=%v: open = %v", simple, got)
		}
		v := plain(m.View())
		opener := "o/O  pane/native"
		if simple {
			opener = "N  native"
		}
		for _, want := range []string{"z  show all", opener, "n  new thread"} {
			if !strings.Contains(v, want) {
				t.Errorf("simple=%v: footer lacks %q:\n%s", simple, want, v)
			}
		}
		if p := os.Getenv("AUTHTUI_DUMP"); p != "" {
			name := map[bool]string{false: "normal", true: "simple"}[simple]
			if err := os.WriteFile(p+"-"+name+".txt", []byte(v), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
