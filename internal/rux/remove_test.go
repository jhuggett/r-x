package rux

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// removeServer is a server with a manager and one worker, t1, in project p1, and a rox
// that logs its calls.
func removeServer(t *testing.T) (s *server, mgr, worker *thread, log string) {
	t.Helper()
	s, worker, _ = testServer(t)
	log = fakeRoxOK(t, s)
	worker.mu.Lock()
	worker.meta.Project = "p1"
	worker.mu.Unlock()
	mgr, err := openThread(filepath.Join(s.dataDir, "threads", "m1"), &threadMeta{ID: "m1", Token: "mtok", Status: "idle", Kind: "manager", Project: "p1", Backend: "rox", Guest: "rv-m-0123456789ab"})
	if err != nil {
		t.Fatal(err)
	}
	s.threads["m1"] = mgr
	return s, mgr, worker, log
}

func callTool(t *testing.T, s *server, mgr *thread, name string, args map[string]any) string {
	t.Helper()
	raw, _ := json.Marshal(args)
	out, err := s.callManagerTool(mgr, name, raw)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return out[0].(map[string]any)["text"].(string)
}

// listsWorker reports whether list_threads and thread_stats show t1.
func listsWorker(t *testing.T, s *server, mgr *thread, includeRemoved bool) (list, stats bool) {
	t.Helper()
	args := map[string]any{"include_removed": includeRemoved}
	return strings.Contains(callTool(t, s, mgr, "list_threads", args), "t1"),
		strings.Contains(callTool(t, s, mgr, "thread_stats", args), `"t1"`)
}

func TestRemoveThreadArchives(t *testing.T) {
	s, mgr, w, log := removeServer(t)
	if list, stats := listsWorker(t, s, mgr, false); !list || !stats {
		t.Fatalf("a live worker should be listed: list %v stats %v", list, stats)
	}
	if text := callTool(t, s, mgr, "remove_thread", map[string]any{"thread_id": "t1"}); !strings.Contains(text, "Archived") {
		t.Errorf("remove_thread: %q", text)
	}
	if !w.view().Archived {
		t.Error("remove_thread should archive the worker")
	}
	waitStatus(t, w, "destroyed")
	if n := countCalls(log, "down"); n != 1 || !strings.Contains(readLog(log), "down rv-x-0123456789ab") {
		t.Errorf("rox down calls: %d\n%s", n, readLog(log))
	}
	if list, stats := listsWorker(t, s, mgr, false); list || stats {
		t.Errorf("an archived worker should be hidden by default: list %v stats %v", list, stats)
	}
	if list, stats := listsWorker(t, s, mgr, true); !list || !stats {
		t.Errorf("an archived worker should show with include_removed: list %v stats %v", list, stats)
	}
	// Again: nothing more to do, and its guest isn't downed twice.
	if text := callTool(t, s, mgr, "remove_thread", map[string]any{"thread_id": "t1"}); !strings.Contains(text, "Already archived") {
		t.Errorf("second remove_thread: %q", text)
	}
	if n := countCalls(log, "down"); n != 1 {
		t.Errorf("rox down ran %d times", n)
	}
	if !w.view().Archived || w.view().Status != "destroyed" {
		t.Errorf("after a second remove: %+v", w.view())
	}
}

func TestRemoveThreadArchivesDestroyedWorker(t *testing.T) {
	s, mgr, w, log := removeServer(t)
	w.mu.Lock()
	w.meta.Status = "destroyed"
	w.mu.Unlock()
	if text := callTool(t, s, mgr, "remove_thread", map[string]any{"thread_id": "t1"}); !strings.Contains(text, "Archived") {
		t.Errorf("remove_thread on a destroyed worker: %q", text)
	}
	if v := w.view(); !v.Archived || v.Status != "destroyed" {
		t.Errorf("a destroyed worker should be archived and stay destroyed: %+v", v)
	}
	if n := countCalls(log, "down"); n != 0 {
		t.Errorf("its guest is already gone, but rox down ran %d times", n)
	}
}
