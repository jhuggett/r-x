package rux

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// localReq sends a request to the web app's routes as if from remote (with optional headers),
// or over the unix socket when remote is "@".
func localReq(app http.Handler, method, path, body, remote, token string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = remote
	if remote == "@" {
		r = r.WithContext(context.WithValue(r.Context(), unixConnKey, true))
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	return w
}

func mintLocal(t *testing.T, app http.Handler, body string) localSessionView {
	t.Helper()
	w := localReq(app, "POST", "/api/local/sessions", body, "@", "", nil)
	if w.Code != 201 {
		t.Fatalf("minting: %d %s", w.Code, w.Body)
	}
	var v localSessionView
	json.Unmarshal(w.Body.Bytes(), &v)
	return v
}

func TestLocalSessionScope(t *testing.T) {
	home := homeDir(t)
	s := dirServer(t)
	now := time.Now()
	co := filepath.Join(home, "code", "app")
	s.projects["app"] = &project{ID: "app", Name: "app", Dir: co, Notes: "use make", Created: now}
	s.projects["acme-api"] = &project{ID: "acme-api", Name: "api", Repo: "https://github.com/acme/api.git", Created: now}
	app, _ := s.routes()

	cases := []struct {
		name, body, kind, project string
	}{
		{"no project here", `{"dir":"` + home + `"}`, "lead", ""},
		{"inside a directory project", `{"dir":"` + filepath.Join(co, "sub") + `"}`, "manager", "app"},
		{"origin remote", `{"dir":"` + home + `/x","repo":"git@github.com:acme/api.git"}`, "manager", "acme-api"},
		{"named by name", `{"project":"api"}`, "manager", "acme-api"},
		{"--lead wins", `{"lead":true,"dir":"` + co + `"}`, "lead", ""},
	}
	for _, c := range cases {
		v := mintLocal(t, app, c.body)
		if v.Kind != c.kind || v.Project != c.project || v.Token == "" || v.MCPPath != "/api/local/mcp" {
			t.Errorf("%s: %+v", c.name, v)
		}
		if c.project == "app" && (!strings.Contains(v.SystemPrompt, "use make") || !strings.Contains(v.SystemPrompt, "manager for the rux project app")) {
			t.Errorf("%s: prompt lacks the project's notes or role:\n%s", c.name, v.SystemPrompt)
		}
	}
	if w := localReq(app, "POST", "/api/local/sessions", `{"project":"nope"}`, "@", "", nil); w.Code != 404 {
		t.Errorf("unknown project: %d", w.Code)
	}
}

func TestLocalSessionMCPAuth(t *testing.T) {
	homeDir(t)
	s := dirServer(t)
	s.projects["app"] = &project{ID: "app", Name: "app", Repo: "https://github.com/acme/app.git", Notes: "n"}
	s.threads["w1"] = &thread{meta: threadMeta{ID: "w1", Title: "in app", Project: "app", Status: "idle", Token: "worker-token"}}
	s.threads["w2"] = &thread{meta: threadMeta{ID: "w2", Title: "elsewhere", Project: "web", Status: "idle"}}
	app, _ := s.routes()

	mgr := mintLocal(t, app, `{"project":"app"}`)
	lead := mintLocal(t, app, `{"lead":true}`)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_threads","arguments":{}}}`
	call := func(tok, remote string, hdr map[string]string) (int, string) {
		w := localReq(app, "POST", "/api/local/mcp", list, remote, tok, hdr)
		return w.Code, w.Body.String()
	}
	if code, body := call(mgr.Token, "127.0.0.1:5000", nil); code != 200 || !strings.Contains(body, "w1") || strings.Contains(body, "w2") {
		t.Errorf("manager scope: %d %s", code, body)
	}
	if code, body := call(lead.Token, "@", nil); code != 200 || !strings.Contains(body, "w1") || !strings.Contains(body, "w2") {
		t.Errorf("lead scope: %d %s", code, body)
	}
	refused := []struct {
		name, tok, remote string
		hdr               map[string]string
	}{
		{"no token", "", "127.0.0.1:5000", nil},
		{"wrong token", "nope", "127.0.0.1:5000", nil},
		{"a thread's token", "worker-token", "127.0.0.1:5000", nil},
		{"tailnet peer", mgr.Token, "100.64.0.9:5000", nil},
		{"tailscale serve", mgr.Token, "127.0.0.1:5000", map[string]string{"Tailscale-User-Login": "me@x"}},
		{"forwarded", mgr.Token, "127.0.0.1:5000", map[string]string{"X-Forwarded-For": "100.64.0.9"}},
	}
	for _, c := range refused {
		if code, body := call(c.tok, c.remote, c.hdr); code != 403 {
			t.Errorf("%s: %d %s", c.name, code, body)
		}
	}
	// Minting is local only too.
	for _, c := range refused[3:] {
		if w := localReq(app, "POST", "/api/local/sessions", `{}`, c.remote, "", c.hdr); w.Code != 403 {
			t.Errorf("minting from %s: %d", c.name, w.Code)
		}
	}
	// A local token isn't a thread token: the guest listener's /mcp refuses it.
	_, guest := s.routes()
	if w := localReq(guest, "POST", "/mcp", list, "127.0.0.1:5000", mgr.Token, nil); w.Code != 403 {
		t.Errorf("guest /mcp took a local token: %d", w.Code)
	}
	// Revoked, it stops working; idle, it lapses.
	if w := localReq(app, "DELETE", "/api/local/sessions", "", "@", mgr.Token, nil); w.Code != 204 {
		t.Errorf("revoke: %d", w.Code)
	}
	if code, _ := call(mgr.Token, "@", nil); code != 403 {
		t.Errorf("revoked token still works: %d", code)
	}
	s.local.mu.Lock()
	s.local.m[lead.Token].used = time.Now().Add(-localSessionIdle - time.Minute)
	s.local.mu.Unlock()
	if code, _ := call(lead.Token, "@", nil); code != 403 {
		t.Errorf("idle token still works: %d", code)
	}
}
