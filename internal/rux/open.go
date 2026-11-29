package rux

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/rex-agents/r-x/internal/rux/authapi"
	"github.com/rex-agents/r-x/internal/rux/authtui"
)

// rux open AGENT opens one agent of the pack (the lead, a project's manager, a worker thread
// or a sub-agent) in this terminal, two ways:
//
//   - the rux view (default): its conversation as rux shows it, live, where you read and send
//     messages: the authority TUI's conversation, on that thread alone.
//   - --native: the agent's own harness (Claude Code, Codex) running interactively on the
//     agent's real session, in its guest (rox shell GUEST -- ...) or on its host. The runner
//     hands the session off first and takes it back when the harness exits (see native.go).
//
// --pane opens either in a new Rex pane instead, beside this one. The Rex actions (rux rex
// install) are pickers over rux open --list --json that run rux open in a pane.

// openAgent is one agent rux open takes, as rux open --list --json prints it.
type openAgent struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // lead, manager, worker or subagent
	Title     string `json:"title"`
	Project   string `json:"project,omitempty"` // the project's name
	Status    string `json:"status"`
	Authority string `json:"authority"`
	Guest     string `json:"guest,omitempty"`
	Host      bool   `json:"host,omitempty"` // runs unsandboxed on its authority's host
	Parent    string `json:"parent,omitempty"`
	Archived  bool   `json:"archived,omitempty"`
}

// packAgents is every thread of the pack as an agent: the lead first, then each project in
// name order (scratch last) with its manager, then its threads, each followed by its sub-agents.
func packAgents(pack authapi.Pack, projects []authtui.Project, archived bool) []openAgent {
	names := map[string]string{}
	for _, p := range projects {
		names[p.ID] = p.Name
	}
	all := map[string]authapi.ThreadSummary{}
	var order []string
	for _, a := range pack.Authorities {
		for _, t := range a.Threads {
			if t.Authority == "" {
				t.Authority = a.Name
			}
			if _, dup := all[t.ID]; !dup {
				order = append(order, t.ID)
			}
			all[t.ID] = t
		}
	}
	children := map[string][]string{}
	for _, id := range order {
		if p := all[id].Parent; p != "" {
			if _, ok := all[p]; ok {
				children[p] = append(children[p], id)
			}
		}
	}
	isBoss := func(id string) bool { k := all[id].Kind; return k == "manager" || k == "lead" }
	kindOf := func(t authapi.ThreadSummary) string {
		switch {
		case t.Kind == "lead" || t.Kind == "manager":
			return t.Kind
		case t.Parent == "" || isBoss(t.Parent):
			return "worker"
		}
		if _, ok := all[t.Parent]; !ok {
			return "worker"
		}
		return "subagent"
	}
	var out []openAgent
	done := map[string]bool{}
	var add func(id string)
	add = func(id string) {
		if done[id] {
			return
		}
		done[id] = true
		t := all[id]
		gone := t.Archived || t.Status == "archived"
		if !gone || archived {
			out = append(out, openAgent{
				ID: t.ID, Kind: kindOf(t), Title: cmpOr(t.Title, t.ID), Project: cmpOr(names[t.Project], t.Project),
				Status: t.Status, Authority: t.Authority, Guest: t.Guest, Host: t.Placement.Local, Parent: t.Parent, Archived: gone,
			})
		}
		for _, c := range children[id] {
			if !isBoss(c) && kindOf(all[c]) == "subagent" {
				add(c)
			}
		}
	}
	for _, id := range order {
		if all[id].Kind == "lead" {
			add(id)
		}
	}
	project := func(id string) string { return cmpOr(names[all[id].Project], all[id].Project) }
	var ps []string
	seen := map[string]bool{}
	for _, id := range order {
		if p := project(id); !seen[p] {
			seen[p] = true
			ps = append(ps, p)
		}
	}
	last := func(p string) bool { return p == "" || p == "scratch" } // threads with no project
	sort.SliceStable(ps, func(i, j int) bool {
		if last(ps[i]) != last(ps[j]) {
			return last(ps[j])
		}
		return ps[i] < ps[j]
	})
	for _, p := range ps {
		for _, id := range order {
			if project(id) == p && all[id].Kind == "manager" {
				add(id)
			}
		}
		for _, id := range order {
			if project(id) == p && kindOf(all[id]) == "worker" {
				add(id)
			}
		}
	}
	for _, id := range order { // sub-agents whose parent we never reached
		add(id)
	}
	return out
}

// resolveAgent finds the agent target names: a thread ID or a unique prefix of one, "lead"
// (or "leader") for the lead, a project's name for its manager, or a unique title.
func resolveAgent(agents []openAgent, target string) (openAgent, error) {
	t := strings.TrimSpace(target)
	low := strings.ToLower(t)
	steps := []func(a openAgent) bool{
		func(a openAgent) bool { return a.ID == t },
		func(a openAgent) bool { return (low == "lead" || low == "leader") && a.Kind == "lead" },
		func(a openAgent) bool { return a.Kind == "manager" && strings.EqualFold(a.Project, t) },
		func(a openAgent) bool { return len(t) >= 4 && strings.HasPrefix(a.ID, t) },
		func(a openAgent) bool { return strings.EqualFold(a.Title, t) },
	}
	for _, match := range steps {
		var hits []openAgent
		for _, a := range agents {
			if match(a) {
				hits = append(hits, a)
			}
		}
		if len(hits) == 1 {
			return hits[0], nil
		}
		if len(hits) > 1 {
			var ids []string
			for _, h := range hits {
				ids = append(ids, h.ID+" ("+h.Title+")")
			}
			return openAgent{}, fmt.Errorf("%q matches %d agents: %s", t, len(hits), strings.Join(ids, ", "))
		}
	}
	if low == "lead" || low == "leader" {
		return openAgent{}, errors.New("there's no lead agent yet; start it from rux (enter on the leader) or the web app")
	}
	for _, a := range agents {
		if strings.EqualFold(a.Project, t) {
			return openAgent{}, fmt.Errorf("project %s has no manager yet; start it from rux or the web app, or open one of its threads", a.Project)
		}
	}
	return openAgent{}, fmt.Errorf("no agent %q; rux open --list shows them", t)
}

// openFlags are rux open's options.
type openFlags struct {
	native, force, list, asJSON, pane, archived bool
	split                                       string
}

func runOpen(args []string) {
	fs := flag.NewFlagSet("open", flag.ExitOnError)
	var o openFlags
	fs.BoolVar(&o.native, "native", false, "the agent's own harness (Claude Code, Codex) on its session, in its guest or on its host")
	fs.BoolVar(&o.force, "force", false, "with --native: interrupt a turn in progress rather than wait for it")
	fs.BoolVar(&o.list, "list", false, "list the agents rux open takes")
	fs.BoolVar(&o.asJSON, "json", false, "with --list: as JSON")
	fs.BoolVar(&o.pane, "pane", false, "open it in a new Rex pane beside this one")
	fs.StringVar(&o.split, "split", "right", "with --pane: right, left, above or below")
	fs.BoolVar(&o.archived, "archived", false, "with --list: include archived threads")
	authority := fs.String("authority", "", "the authority's URL (default: RUX_AUTHORITY_URL, else the local authority)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: rux open AGENT [--native [--force]] [--pane]\n       rux open --list [--json]\n\n"+
			"AGENT is a thread ID (or a unique prefix), lead, a project's name (its manager), or a thread's title.")
		fs.PrintDefaults()
	}
	fs.Parse(reorderFlags(args))
	if *authority != "" {
		os.Setenv("RUX_AUTHORITY_URL", *authority)
	}
	base, err := ensureAuthority()
	if err != nil {
		fail("%v", err)
	}
	c := authtui.NewClient(base)
	pack, err := c.Pack()
	if err != nil {
		fail("reading the pack: %v", err)
	}
	projects, _ := c.Projects()
	agents := packAgents(pack, projects, o.archived || o.list && o.archived)
	if o.list || fs.NArg() == 0 {
		printAgents(agents, o.asJSON)
		if !o.list {
			fmt.Fprintln(os.Stderr, "\nOpen one with: rux open AGENT [--native]")
			os.Exit(2)
		}
		return
	}
	a, err := resolveAgent(packAgents(pack, projects, true), strings.Join(fs.Args(), " "))
	if err != nil {
		fail("%v", err)
	}
	if o.pane {
		if err := openInPane(a, o); err != nil {
			fail("%v", err)
		}
		return
	}
	if !o.native {
		if err := authtui.Run(base, authtui.Options{Logo: trexLogo, Mascot: mascotLogo, Thread: a.ID, Self: selfExe()}); err != nil {
			fail("%v", err)
		}
		return
	}
	os.Exit(openNative(c, pack, a, o.force))
}

// reorderFlags lets flags follow the agent, as in rux open lead --native.
func reorderFlags(args []string) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			rest = append(rest, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "-"):
			flags = append(flags, a)
			if (a == "--split" || a == "-split" || a == "--authority" || a == "-authority") && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
		default:
			rest = append(rest, a)
		}
	}
	return append(flags, rest...)
}

func printAgents(agents []openAgent, asJSON bool) {
	if asJSON {
		if agents == nil {
			agents = []openAgent{}
		}
		b, _ := json.MarshalIndent(map[string]any{"agents": agents}, "", "  ")
		fmt.Println(string(b))
		return
	}
	if len(agents) == 0 {
		fmt.Println("No agents yet. Start a thread from rux or the web app.")
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tKIND\tPROJECT\tSTATUS\tWHERE\tTITLE")
	for _, a := range agents {
		where := a.Authority
		switch {
		case a.Host:
			where += " · host"
		case a.Guest != "":
			where += " · " + a.Guest
		}
		title := a.Title
		if a.Kind == "subagent" {
			title = "└ " + title
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", a.ID, a.Kind, cmpOr(a.Project, "-"), a.Status, where, trunc(title, 60))
	}
	w.Flush()
}

func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// paneLabel names an agent's pane.
func paneLabel(a openAgent, native bool) string {
	name := a.Title
	switch a.Kind {
	case "lead":
		name = "lead"
	case "manager":
		name = a.Project + " manager"
	}
	if native {
		return trunc(name, 32) + " · native"
	}
	return trunc(name, 32) + " · rux"
}

// rexCommand runs rex; tests replace it.
var rexCommand = func(args ...string) ([]byte, error) { return exec.Command("rex", args...).Output() }

// openInPane opens rux open AGENT in a new Rex pane: a split beside this pane in Rex, or a
// new tab when this terminal isn't one of Rex's.
func openInPane(a openAgent, o openFlags) error {
	argv := []string{selfExe(), "open", a.ID}
	if o.native {
		argv = append(argv, "--native")
		if o.force {
			argv = append(argv, "--force")
		}
	}
	if u := os.Getenv("RUX_AUTHORITY_URL"); u != "" { // a pane doesn't inherit this environment
		argv = append(argv, "--authority", u)
	}
	out, err := rexCommand(paneArgs(os.Getenv("REX_BLOCK"), o.split, paneLabel(a, o.native), argv)...)
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return fmt.Errorf("rex: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return fmt.Errorf("rex: %v (is Rex installed and running?)", err)
	}
	var res struct {
		BlockIDs []string `json:"block_ids"`
	}
	json.Unmarshal(out, &res)
	if len(res.BlockIDs) > 0 {
		fmt.Println(res.BlockIDs[0])
	}
	return nil
}

// paneArgs is the rex command line that opens argv in a pane labelled label.
func paneArgs(block, split, label string, argv []string) []string {
	if block != "" {
		return append([]string{"split", "-b", block, "--split=" + split, "--label", label, "--json", "--"}, argv...)
	}
	return append([]string{"run", "--label", label, "--json", "--"}, argv...)
}

// openNative hands the agent's session to its native harness and runs it here, then hands it
// back. It returns the harness's exit status.
func openNative(c *authtui.Client, pack authapi.Pack, a openAgent, force bool) int {
	fmt.Fprintf(os.Stderr, "\x1b[2mrux · handing %s (%s) to its native harness…\x1b[0m\n", a.Title, a.ID)
	h, err := c.Native(a.ID, force)
	if err != nil {
		if h.State == "busy" {
			fail("%s is in the middle of a turn. Wait for it, or open it with --force, which interrupts the turn", a.Title)
		}
		fail("%v", err)
	}
	argv, err := nativeArgv(h, attachIsLocal(pack, c.Base, h.Authority), memberURL(pack, h.Authority))
	if err != nil {
		c.NativeRelease(a.ID)
		fail("%v", err)
	}
	fmt.Fprintf(os.Stderr, "\x1b[2mrux · %s session %s · %s\x1b[0m\n", h.Harness, cmpOr(h.Session, "(new)"), strings.Join(argv, " "))
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	signal.Ignore(os.Interrupt) // ctrl+c belongs to the harness
	code := 0
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			fmt.Fprintf(os.Stderr, "rux: %v\n", err)
			code = 1
		}
	}
	// The runner notices the harness is gone by itself; this makes the handback immediate.
	if r, err := c.NativeRelease(a.ID); err != nil && r.State != "attached" {
		fmt.Fprintf(os.Stderr, "rux: handing the session back: %v\n", err)
	} else if r.Imported > 0 {
		fmt.Fprintf(os.Stderr, "\x1b[2mrux · %d native messages added to the thread\x1b[0m\n", r.Imported)
	}
	return code
}

// nativeArgv is what attaches to a handed-off session from this machine: rox shell into the
// guest (on another rox host with -S), the attach itself for a thread on this host, or ssh to
// the host of another authority for a host thread there.
func nativeArgv(h authapi.NativeHandoff, local bool, authURL string) ([]string, error) {
	if len(h.Attach) == 0 {
		return nil, errors.New("the runner didn't say how to attach")
	}
	if h.Backend == "local" {
		if local {
			return h.Attach, nil
		}
		u, err := url.Parse(authURL)
		if err != nil || isLoopbackHost(u.Hostname()) {
			return nil, fmt.Errorf("%s runs on %s's host, which has no address to ssh to; run rux open there", h.Thread, h.Authority)
		}
		return append([]string{"ssh", "-t", u.Hostname(), "--"}, quoteAll(h.Attach)...), nil
	}
	if h.Guest == "" {
		return nil, fmt.Errorf("%s has no guest yet", h.Thread)
	}
	argv := []string{"rox", "shell"}
	if !local {
		argv = append(argv, "-S", h.Authority)
	}
	return append(append(argv, h.Guest, "--"), h.Attach...), nil
}

func quoteAll(argv []string) []string {
	out := make([]string, len(argv))
	for i, a := range argv {
		out[i] = shQuote(a)
	}
	return out
}

func isLoopbackHost(h string) bool {
	return h == "" || h == "localhost" || h == "::1" || strings.HasPrefix(h, "127.")
}

// attachIsLocal reports whether the authority that runs the thread is the one on this machine.
func attachIsLocal(pack authapi.Pack, base, authority string) bool {
	u, err := url.Parse(base)
	onThis := err == nil && (u.Scheme == "unix" || isLoopbackHost(u.Hostname()) || strings.HasPrefix(base, "/"))
	if len(pack.Authorities) == 0 {
		return onThis
	}
	for _, a := range pack.Authorities {
		if a.Name == authority {
			return a.Local && onThis
		}
	}
	return false
}

func memberURL(pack authapi.Pack, name string) string {
	for _, a := range pack.Authorities {
		if a.Name == name {
			return a.URL
		}
	}
	return ""
}
