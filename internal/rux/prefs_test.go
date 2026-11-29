package rux

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

func prefsServer(t *testing.T) (*server, *httptest.Server) {
	t.Helper()
	s, _, _ := testServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/prefs", s.handlePrefs)
	mux.HandleFunc("PUT /api/prefs", s.handlePrefsUpdate)
	mux.HandleFunc("/settings/{path...}", s.handleGuestSettings)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return s, srv
}

func TestPrefsAPI(t *testing.T) {
	s, srv := prefsServer(t)
	var p authapi.Prefs
	if code := call(t, "GET", srv.URL+"/api/prefs", nil, &p); code != 200 || p.Tree != authapi.TreeAll {
		t.Fatalf("default: %d %+v", code, p)
	}

	ch, cancel := s.hub.subscribe()
	defer cancel()
	if code := call(t, "PUT", srv.URL+"/api/prefs", authapi.PrefsUpdate{Tree: "focused"}, &p); code != 200 || p.Tree != authapi.TreeFocused {
		t.Fatalf("set focused: %d %+v", code, p)
	}
	select {
	case ev := <-ch:
		if ev.Type != authapi.EventPrefs {
			t.Fatalf("event %q", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("no prefs event")
	}
	if b, err := os.ReadFile(prefsPath(s.dataDir)); err != nil || !strings.Contains(string(b), `"focused"`) {
		t.Fatalf("saved: %q %v", b, err)
	}
	// It survives a restart: a fresh read of the file.
	if got := loadPrefs(s.dataDir); got.Tree != authapi.TreeFocused {
		t.Fatalf("reload: %+v", got)
	}

	// An empty update changes nothing; a bad value is refused and changes nothing.
	call(t, "PUT", srv.URL+"/api/prefs", authapi.PrefsUpdate{}, &p)
	if p.Tree != authapi.TreeFocused {
		t.Fatalf("empty update: %+v", p)
	}
	if code := call(t, "PUT", srv.URL+"/api/prefs", authapi.PrefsUpdate{Tree: "some"}, nil); code != 400 {
		t.Fatalf("bad value: %d", code)
	}
	if got := loadPrefs(s.dataDir); got.Tree != authapi.TreeFocused {
		t.Fatalf("after bad value: %+v", got)
	}

	// Back to the default removes the file.
	call(t, "PUT", srv.URL+"/api/prefs", authapi.PrefsUpdate{Tree: "all"}, &p)
	if _, err := os.Stat(prefsPath(s.dataDir)); !os.IsNotExist(err) || p.Tree != authapi.TreeAll {
		t.Fatalf("default keeps a file: %v %+v", err, p)
	}
}

func TestLoadPrefsBroken(t *testing.T) {
	dir := t.TempDir()
	for _, body := range []string{"not json", `{"tree":"sideways"}`, `{}`} {
		os.WriteFile(prefsPath(dir), []byte(body), 0o600)
		if p := loadPrefs(dir); p.Tree != authapi.TreeAll {
			t.Fatalf("%q: %+v", body, p)
		}
	}
}

func TestGuestSettingsPrefs(t *testing.T) {
	_, srv := prefsServer(t)
	req, _ := http.NewRequest("PUT", srv.URL+"/settings/prefs?thread=t1", strings.NewReader(`{"tree":"focused"}`))
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("guest put: %d", resp.StatusCode)
	}
	var p authapi.Prefs
	call(t, "GET", srv.URL+"/api/prefs", nil, &p)
	if p.Tree != authapi.TreeFocused {
		t.Fatalf("guest change: %+v", p)
	}
}

// The list's view: daily by default, all time when picked; it's kept beside the tree mode.
func TestPrefsView(t *testing.T) {
	s, srv := prefsServer(t)
	var p authapi.Prefs
	if call(t, "GET", srv.URL+"/api/prefs", nil, &p); p.View != authapi.ViewDaily {
		t.Fatalf("default view: %+v", p)
	}
	if code := call(t, "PUT", srv.URL+"/api/prefs", authapi.PrefsUpdate{View: "all"}, &p); code != 200 || p.View != authapi.ViewAll || p.Tree != authapi.TreeAll {
		t.Fatalf("set all: %d %+v", code, p)
	}
	call(t, "PUT", srv.URL+"/api/prefs", authapi.PrefsUpdate{Tree: "focused"}, &p)
	if got := loadPrefs(s.dataDir); got.View != authapi.ViewAll || got.Tree != authapi.TreeFocused {
		t.Fatalf("reload: %+v", got)
	}
	if code := call(t, "PUT", srv.URL+"/api/prefs", authapi.PrefsUpdate{View: "weekly"}, nil); code != 400 {
		t.Fatalf("bad view: %d", code)
	}
	call(t, "PUT", srv.URL+"/api/prefs", authapi.PrefsUpdate{View: "daily", Tree: "all"}, &p)
	if _, err := os.Stat(prefsPath(s.dataDir)); !os.IsNotExist(err) {
		t.Fatalf("defaults keep a file: %v", err)
	}
}
