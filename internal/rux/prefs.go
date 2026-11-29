package rux

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/rex-agents/r-x/internal/rux/authapi"
	"github.com/rex-agents/r-x/internal/rux/transcript"
)

// The display preferences (wire types: authapi/prefs.go): how the web app and the terminal UI
// draw things, shared like the theme. They live in ~/.rux/prefs.json; every change goes out on
// the pack feed as a "prefs" event, so open screens redraw without a reload.
//
//	GET /api/prefs
//	PUT /api/prefs   authapi.PrefsUpdate

func prefsPath(dir string) string { return filepath.Join(dir, "prefs.json") }

// loadPrefs reads the saved preferences; a missing or broken file is the defaults.
func loadPrefs(dir string) authapi.Prefs {
	p := authapi.DefaultPrefs()
	if b, err := os.ReadFile(prefsPath(dir)); err == nil {
		json.Unmarshal(b, &p)
	}
	return p.Normalize()
}

// savePrefs writes p; the defaults remove the file.
func savePrefs(dir string, p authapi.Prefs) error {
	p = p.Normalize()
	if p == authapi.DefaultPrefs() {
		if err := os.Remove(prefsPath(dir)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	return writeFileAtomic(prefsPath(dir), append(b, '\n'))
}

func (s *server) handlePrefs(w http.ResponseWriter, r *http.Request) {
	writeJSONResp(w, 200, loadPrefs(s.dataDir))
}

func (s *server) handlePrefsUpdate(w http.ResponseWriter, r *http.Request) {
	var u authapi.PrefsUpdate
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&u); err != nil {
		httpErr(w, 400, `bad request: send {"tree": "all"|"focused"} or {"view": "daily"|"all"}`)
		return
	}
	s.prefsMu.Lock()
	defer s.prefsMu.Unlock()
	p, err := loadPrefs(s.dataDir).Apply(u)
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	if err := savePrefs(s.dataDir, p); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	p = loadPrefs(s.dataDir)
	s.hub.publish(authapi.PackEvent{Type: authapi.EventPrefs, Data: p})
	writeJSONResp(w, 200, p)
}

// authorityTree is `rux authority tree [all|focused]`: show or set how the WORK tree is drawn.
func authorityTree(args []string) {
	var p authapi.Prefs
	switch {
	case len(args) == 0:
		if err := callAuthority("GET", "/api/prefs", nil, &p); err != nil {
			fmt.Fprintln(os.Stderr, "rux:", err)
			os.Exit(1)
		}
		fmt.Printf("tree: %s\n", p.Tree)
		return
	case len(args) == 1 && (args[0] == authapi.TreeAll || args[0] == authapi.TreeFocused):
	default:
		helpExit("authority", "tree")
	}
	if err := callAuthority("PUT", "/api/prefs", authapi.PrefsUpdate{Tree: args[0]}, &p); err != nil {
		fmt.Fprintln(os.Stderr, "rux:", err)
		os.Exit(1)
	}
	what := "every branch open"
	if p.Tree == authapi.TreeFocused {
		what = "only the selected branch open"
	}
	fmt.Printf("%s Tree: %s (%s). Open screens redraw now.\n", transcript.StAccent.Render("◆"), p.Tree, what)
}

// authorityView is `rux authority view [daily|all]`: show or set what the list shows.
func authorityView(args []string) {
	var p authapi.Prefs
	switch {
	case len(args) == 0:
		if err := callAuthority("GET", "/api/prefs", nil, &p); err != nil {
			fmt.Fprintln(os.Stderr, "rux:", err)
			os.Exit(1)
		}
		fmt.Printf("view: %s\n", p.View)
		return
	case len(args) == 1 && (args[0] == authapi.ViewDaily || args[0] == authapi.ViewAll):
	default:
		helpExit("authority", "view")
	}
	if err := callAuthority("PUT", "/api/prefs", authapi.PrefsUpdate{View: args[0]}, &p); err != nil {
		fmt.Fprintln(os.Stderr, "rux:", err)
		os.Exit(1)
	}
	what := "today, then earlier days one row each"
	if p.View == authapi.ViewAll {
		what = "every project and thread, for all time"
	}
	fmt.Printf("%s View: %s (%s). Open screens redraw now.\n", transcript.StAccent.Render("◆"), p.View, what)
}
