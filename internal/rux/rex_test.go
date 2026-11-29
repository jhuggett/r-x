package rux

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rex-agents/r-x/internal/rexbridge"
)

// mainCommands are the commands rux's Main routes: the string cases of its switch on os.Args[1].
func mainCommands(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Main" {
			return true
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			if idx, ok := sw.Tag.(*ast.IndexExpr); !ok || !strings.Contains(types(idx), "Args") {
				return true
			}
			for _, s := range sw.Body.List {
				for _, e := range s.(*ast.CaseClause).List {
					if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						v, _ := strconv.Unquote(lit.Value)
						out = append(out, v)
					}
				}
			}
			return false
		})
		return false
	})
	if len(out) < 20 {
		t.Fatalf("found only %d commands in Main: %v", len(out), out)
	}
	return out
}

func types(e *ast.IndexExpr) string {
	if sel, ok := e.X.(*ast.SelectorExpr); ok {
		return sel.Sel.Name
	}
	return ""
}

func isolateRex(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("REX_CONFIG", "")
	t.Setenv("PATH", "") // no rex to reload, no rux on PATH
	return dir
}

func TestEveryRuxCommandHasARexSpec(t *testing.T) {
	isolateRex(t)
	covered := func(name string) bool {
		if _, ok := rexbridge.RuxSpecs[name]; ok {
			return true
		}
		for k := range rexbridge.RuxSpecs {
			if strings.HasPrefix(k, name+" ") {
				return true
			}
		}
		return false
	}
	for _, name := range mainCommands(t) {
		if !covered(name) {
			t.Errorf("rux %s has no Rex spec in rexbridge.RuxSpecs (bridge it, or mark it Skip)", name)
		}
	}
	for name := range agentSubcommands {
		if _, ok := rexbridge.RuxSpecs["agent "+name]; !ok {
			t.Errorf("rux agent %s has no Rex spec", name)
		}
	}
	if missing := rexbridge.Missing(ruxBridgeTree(), rexbridge.RuxSpecs); len(missing) > 0 {
		t.Errorf("bridged rux commands without a spec: %v", missing)
	}
	lua := RuxBridgeLua()
	for _, name := range []string{`"rux_open"`, `"rux_open_view"`, `"rux_open_native"`, `"rux_open_lead"`, `"rux_open_manager"`,
		`"rux_open_thread"`, `"rux_open_subagent"`, `"rux_tui"`, `"rux_authority_status"`, `"rux_project_zone"`, `"rux_agent"`} {
		if !strings.Contains(lua, name) {
			t.Errorf("no action %s", name)
		}
	}
	for _, gone := range []string{`"rux_runner"`, `"rux_rex_install"`, `"rux_share"`, `"rux___attach"`, `"rux_agent_spawn"`, `"rux_serve"`} {
		if strings.Contains(lua, gone) {
			t.Errorf("action %s shouldn't exist", gone)
		}
	}
	if strings.Count(lua, `name = name, title = title`) != 1 || strings.Count(lua, "open_action(\"rux_open") != 7 {
		t.Error("the agent pickers are missing or doubled")
	}
}

func TestRuxRexInstallEditsInitOnceBesideRox(t *testing.T) {
	isolateRex(t)
	init := rexbridge.InitPath()
	os.MkdirAll(filepath.Dir(init), 0o755)
	os.WriteFile(init, []byte(`require("rox") -- rox and rix as Rex actions; managed by rox-rex install`), 0o644)
	for i := 0; i < 2; i++ {
		if err := installRexBridge(false); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(init)
	if strings.Count(string(data), `require("rux")`) != 1 || !strings.HasPrefix(string(data), `require("rox")`) {
		t.Errorf("init.lua:\n%s", data)
	}
	lua, _ := os.ReadFile(rexbridge.ModulePath("rux"))
	if !strings.Contains(string(lua), `rux = "`) || !strings.Contains(string(lua), "local function bridge(") {
		t.Errorf("rux.lua lacks the runtime:\n%.400s", lua)
	}
	if err := rexbridge.RemoveModule("rux"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(init)
	if strings.Contains(string(data), `require("rux")`) || !strings.Contains(string(data), `require("rox")`) || rexbridge.Installed("rux") {
		t.Errorf("uninstall left:\n%s", data)
	}
}
