package rux

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/rex-agents/r-x/internal/rexbridge"
	"github.com/rex-agents/r-x/internal/sys"
	"github.com/rex-agents/r-x/internal/ui"
)

// rux rex install writes rux.lua beside Rex's init.lua and loads it from there, as rox-rex
// install does for rox and rix: Rex actions for rux's commands, and pickers that open any rux
// agent in a Rex pane (rux open). It's rux's own command rather than part of rox-rex because
// the actions run rux and change with it: rux has to know where it's installed, and rewrites
// them when it updates. rox-rex keeps to rox's hooks, and either can be installed alone.

const ruxRexModule = "rux"

const ruxRequireLine = `require("rux") -- rux agents in Rex panes, and rux as Rex actions; managed by rux rex install`

// ruxBridgeTree describes the rux commands that become actions, with their arguments and
// flags. rux parses its own arguments, so this tree is only for the bridge; RuxSpecs and the
// tests keep it in step with Main.
func ruxBridgeTree() *cobra.Command {
	run := func(*cobra.Command, []string) error { return nil }
	cmd := func(use, short string) *cobra.Command { return &cobra.Command{Use: use, Short: short, RunE: run} }
	group := func(use string, subs ...*cobra.Command) *cobra.Command {
		g := &cobra.Command{Use: use}
		g.AddCommand(subs...)
		return g
	}
	root := &cobra.Command{Use: "rux"}

	open := cmd("open", "open an agent in this terminal: its rux conversation, or its own harness")
	open.Flags().Bool("native", false, "the agent's own harness on its session")
	open.Flags().Bool("force", false, "interrupt a turn in progress")

	agent := cmd("agent", "the lead-and-sub-agents harness, in a pane")
	agent.Flags().String("model", "", "the lead's model: claude-code[/MODEL], codex[/MODEL], anthropic/…, openai/…, ollama/…")
	agent.Flags().String("agent-model", "", "the sub-agents' model")
	agent.Flags().String("effort", "", "low, medium, high, xhigh or max")

	lead := cmd("lead", "Claude Code as the lead agent, with sub-agents in panes beside it")
	lead.Flags().String("model", "", "model for the lead Claude Code")

	theme := cmd("theme", "show the theme")
	theme.AddCommand(cmd("use", "use a theme preset"), cmd("reset", "go back to the default theme"))

	caps := cmd("caps", "the guest types this machine can run")
	caps.Flags().Bool("refresh", false, "detect them again")

	root.AddCommand(open, cmd("tui", "the authority TUI: the pack's hosts, projects, threads and sub-agents"), agent, lead,
		group("authority",
			cmd("start", "start the authority in the background"),
			cmd("stop", "stop the authority"),
			cmd("status", "whether the authority runs, and where"),
			caps,
			cmd("logs", "the authority's log"),
			cmd("rename", "name the authority")),
		group("project",
			cmd("ls", "list projects and their zones"),
			cmd("zone", "show or set which guest types a project's threads run on")),
		theme,
		group("skill", cmd("install", "install the rux skill for Claude Code and Codex")),
		cmd("version", "print rux's version"))
	authLogs := findCommand(root, "authority", "logs")
	authLogs.Flags().Bool("follow", false, "keep following it")
	rexbridge.AnnotateTree(root, rexbridge.RuxSpecs)
	return root
}

func findCommand(root *cobra.Command, path ...string) *cobra.Command {
	c := root
	for _, name := range path {
		var next *cobra.Command
		for _, sub := range c.Commands() {
			if sub.Name() == name {
				next = sub
			}
		}
		if next == nil {
			return nil
		}
		c = next
	}
	return c
}

func ruxBridgePrograms() []rexbridge.Program {
	if p, err := sys.R.LookPath("rex"); err == nil {
		rexbridge.RexBin = sys.Resolve(p)
	}
	bin := selfExe()
	if p, err := sys.R.LookPath("rux"); err == nil && sys.Resolve(p) == sys.Resolve(bin) {
		bin = sys.Resolve(p)
	}
	return []rexbridge.Program{{Name: "rux", Bin: bin, Category: "Rux", Root: ruxBridgeTree()}}
}

// RuxBridgeLua is rux.lua.
func RuxBridgeLua() string {
	programs := ruxBridgePrograms()
	return rexbridge.LuaWith(rexbridge.RuxHeader, programs, rexbridge.Actions(programs))
}

// RefreshRexBridge rewrites rux.lua after an update, if it's installed.
func RefreshRexBridge() { rexbridge.RefreshModule(ruxRexModule, RuxBridgeLua()) }

const rexUsage = `Usage: rux rex install [--no-reload] | uninstall | lua

  install     write rux.lua beside Rex's init.lua, load it from there, and reload Rex
  uninstall   remove rux.lua and its line in init.lua
  lua         print rux.lua

The actions open any rux agent in a Rex pane (Rux: Open an Agent…), as rux shows it or in
its own harness, and run rux's commands. See docs/rux/rex.md.
`

func runRex(args []string) {
	ui.SetProgram("rux")
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, rexUsage)
		os.Exit(2)
	}
	var err error
	switch args[0] {
	case "install":
		noReload := len(args) > 1 && (args[1] == "--no-reload" || args[1] == "-no-reload")
		err = installRexBridge(!noReload)
	case "uninstall":
		err = rexbridge.RemoveModule(ruxRexModule)
	case "lua":
		fmt.Print(RuxBridgeLua())
	case "-h", "--help", "help":
		fmt.Print(rexUsage)
	default:
		fmt.Fprint(os.Stderr, rexUsage)
		os.Exit(2)
	}
	if err != nil {
		ui.Failure(err)
		os.Exit(1)
	}
}

func installRexBridge(reload bool) error {
	ui.Header("rex install", "")
	programs := ruxBridgePrograms()
	actions := rexbridge.Actions(programs)
	module, err := rexbridge.WriteModule(ruxRexModule, ruxRequireLine, rexbridge.LuaWith(rexbridge.RuxHeader, programs, actions))
	if err != nil {
		return err
	}
	ui.Done("Wrote %d rux actions, 7 of them agent pickers, to %s", len(actions)+6, ui.Code(module))
	if filepath.Base(programs[0].Bin) != "rux" {
		ui.Warn("The actions run %s; install rux on PATH and rerun rux rex install if that moves", programs[0].Bin)
	}
	if !reload {
		ui.Hint("Run " + ui.Code("rex config reload") + " to load the actions")
		return nil
	}
	return rexbridge.Reload()
}
