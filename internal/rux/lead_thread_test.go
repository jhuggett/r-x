package rux

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The lead reaches every thread, managers included, and starts workers in the project it names.
func TestLeadThreadScope(t *testing.T) {
	s, w1, _ := testServer(t)
	w1.meta.Project = "p"
	add := func(id, kind, project string) *thread {
		th, err := openThread(filepath.Join(s.dataDir, "threads", id), &threadMeta{ID: id, Token: id + "-tok", Status: "idle", Kind: kind, Project: project, Backend: "rox"})
		if err != nil {
			t.Fatal(err)
		}
		s.threads[id] = th
		return th
	}
	mgr := add("m1", "manager", "p")
	lead := add("L", "lead", "")
	if !s.inScope(lead, mgr) || !s.inScope(lead, w1) || s.inScope(lead, lead) || s.inScope(mgr, lead) {
		t.Fatal("scope: the lead reaches managers and workers, not itself; managers don't reach the lead")
	}
	if s.leadThread() != lead {
		t.Fatal("leadThread didn't find the lead")
	}
	out, err := s.callManagerTool(lead, "list_threads", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(out)
	if !strings.Contains(string(b), "m1") || !strings.Contains(string(b), "the project's manager") || !strings.Contains(string(b), "project p") {
		t.Fatalf("list_threads: %s", b)
	}
	if _, err := s.callManagerTool(lead, "start_thread", json.RawMessage(`{"prompt":"x"}`)); err == nil || !strings.Contains(err.Error(), "which project") {
		t.Fatalf("start_thread without a project: %v", err)
	}
}

// A project can be deleted once it has no threads.
func TestProjectDelete(t *testing.T) {
	s, th, _ := testServer(t)
	th.meta.Project = "p1"
	s.projects = map[string]*project{"p1": {ID: "p1", Name: "one"}, "p2": {ID: "p2", Name: "two"}}
	s.mu.Lock()
	s.saveProjectLocked(s.projects["p2"])
	s.mu.Unlock()
	del := func(id string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("DELETE", "/api/projects/"+id, nil)
		r.SetPathValue("id", id)
		s.handleProjectDelete(w, r)
		return w.Code
	}
	if c := del("p1"); c != 409 {
		t.Fatalf("a project with threads: %d", c)
	}
	if c := del("p2"); c != 204 || s.projects["p2"] != nil {
		t.Fatalf("delete: %d", c)
	}
	if _, err := os.Stat(filepath.Join(s.projectsDir(), "p2.json")); !os.IsNotExist(err) {
		t.Fatal("the project file is still there")
	}
	if c := del("nope"); c != 404 {
		t.Fatalf("unknown project: %d", c)
	}
}

// Removing a worker's guest archives it: with no guest it can't take a message. A manager
// stays unarchived.
func TestDestroyArchivesWorkers(t *testing.T) {
	s, th, _ := testServer(t)
	for _, kind := range []string{"", "manager"} {
		th.mu.Lock()
		th.meta.Kind, th.meta.Backend, th.meta.Archived, th.meta.Status = kind, "local", false, "idle"
		th.mu.Unlock()
		s.destroyThread(th)
		deadline := time.Now().Add(5 * time.Second)
		for th.view().Status != "destroyed" && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		v := th.view()
		if v.Status != "destroyed" || v.Archived != (kind == "") {
			t.Fatalf("kind %q: status %s archived %v", kind, v.Status, v.Archived)
		}
	}
}
