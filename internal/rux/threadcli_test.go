package rux

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

// fakeAuthority serves the thread and project routes rux thread uses, from fixed lists, and
// records what's posted. RUX_AUTHORITY_URL points the CLI at it.
type fakeAuthority struct {
	mu       sync.Mutex
	threads  []threadView
	projects []projectView
	created  []map[string]any
	archived []string
}

func newFakeAuthority(t *testing.T) *fakeAuthority {
	now := time.Now()
	f := &fakeAuthority{
		threads: []threadView{
			{threadMeta: threadMeta{ID: "abc123", Title: "Fix the login bug", Project: "acme-widget", Status: "running", Guest: "rux-abc123", Updated: now.Add(-3 * time.Minute)}, Authority: "mac"},
			{threadMeta: threadMeta{ID: "abd456", Title: "Write docs", Project: "acme-widget", Status: "idle", Updated: now.Add(-2 * time.Hour)}, Authority: "mac",
				SubAgents: []authapi.SubAgentSummary{{ID: "sub999", Name: "tester", Status: "idle"}}},
			{threadMeta: threadMeta{ID: "xyz789", Title: "fix the login bug", Project: "other", Status: "destroyed", Archived: true, Updated: now.Add(-72 * time.Hour)}, Authority: "mac"},
			{threadMeta: threadMeta{ID: "mgr001", Title: "Manager", Kind: "manager", Project: "other", Status: "idle", Updated: now}, Authority: "mac"},
		},
		projects: []projectView{
			{project: project{ID: "acme-widget", Name: "widget", Repo: "https://github.com/acme/widget.git"}},
			{project: project{ID: "other", Name: "Other"}},
			{project: project{ID: "otter", Name: "Otter"}},
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/threads", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		writeJSONResp(w, 200, f.threads)
	})
	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) { writeJSONResp(w, 200, f.projects) })
	mux.HandleFunc("POST /api/threads", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.created = append(f.created, body)
		f.mu.Unlock()
		// Decode it as the real handler does, to check the request reaches createReq.
		b, _ := json.Marshal(body)
		var req createReq
		json.Unmarshal(b, &req)
		writeJSONResp(w, 201, threadView{threadMeta: threadMeta{ID: "new001", Title: cmpOr(req.Title, req.Prompt), Project: req.Project, Branch: req.Branch, Model: req.Model, Runtime: req.Runtime}})
	})
	mux.HandleFunc("POST /api/threads/{id}/archive", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.archived = append(f.archived, r.PathValue("id"))
		f.mu.Unlock()
		writeJSONResp(w, 200, map[string]string{"id": r.PathValue("id")})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("RUX_AUTHORITY_URL", srv.URL)
	t.Setenv("RUX_UI_URL", "") // not inside a thread, even when the tests run in one
	t.Setenv("RUX_CRED_TOKEN", "")
	return f
}

func TestResolveThread(t *testing.T) {
	f := newFakeAuthority(t)
	cases := []struct{ ref, want, err string }{
		{"abc123", "abc123", ""},
		{"xyz789", "xyz789", ""},            // an exact id, archived too
		{"abc", "abc123", ""},               // a unique prefix
		{"ab", "", "matches 2 threads"},     // ambiguous: lists them
		{"FIX THE LOGIN BUG", "abc123", ""}, // a title, the live one over the archived one
		{"write docs", "abd456", ""},
		{"nope", "", `there's no thread "nope"`},
		{"", "", "there's no thread"},
	}
	for _, c := range cases {
		got, err := resolveThread(c.ref, f.threads)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("resolveThread(%q) = %s, %v; want error %q", c.ref, got.ID, err, c.err)
			}
			continue
		}
		if err != nil || got.ID != c.want {
			t.Errorf("resolveThread(%q) = %s, %v; want %s", c.ref, got.ID, err, c.want)
		}
	}
	if _, err := resolveThread("ab", f.threads); !strings.Contains(err.Error(), "abc123  Fix the login bug") || !strings.Contains(err.Error(), "abd456  Write docs") {
		t.Errorf("ambiguous error doesn't list the candidates: %v", err)
	}

	th, sub, err := resolveThreadRef("abd/tester", f.threads)
	if err != nil || th.ID != "abd456" || sub != "sub999" {
		t.Errorf("resolveThreadRef(abd/tester) = %s %s %v", th.ID, sub, err)
	}
	if _, _, err := resolveThreadRef("abd/nobody", f.threads); err == nil || !strings.Contains(err.Error(), "sub-agent of abd456") {
		t.Errorf("resolveThreadRef(abd/nobody): %v", err)
	}
}

func TestResolveProject(t *testing.T) {
	f := newFakeAuthority(t)
	cases := []struct{ ref, want, err string }{
		{"acme-widget", "acme-widget", ""},
		{"Widget", "acme-widget", ""},      // a name, ignoring case
		{"acme/widget", "acme-widget", ""}, // the repo's project
		{"git@github.com:acme/widget.git", "acme-widget", ""},
		{"acme", "acme-widget", ""}, // a unique id prefix
		{"ot", "", "matches 2 projects"},
		{"other", "other", ""}, // an exact id wins over a prefix of otter's... and its name
		{"zzz", "", `there's no project "zzz"`},
	}
	for _, c := range cases {
		got, err := resolveProject(c.ref, f.projects)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("resolveProject(%q) = %s, %v; want error %q", c.ref, got.ID, err, c.err)
			}
			continue
		}
		if err != nil || got.ID != c.want {
			t.Errorf("resolveProject(%q) = %s, %v; want %s", c.ref, got.ID, err, c.want)
		}
	}
}

// gitCheckout makes a git checkout with origin set to remote, and cds into it for the test.
func gitCheckout(t *testing.T, remote string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", remote}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	sub := filepath.Join(dir, "pkg")
	os.Mkdir(sub, 0o755)
	t.Chdir(sub)
	return dir
}

func TestProjectForDir(t *testing.T) {
	f := newFakeAuthority(t)
	dir := gitCheckout(t, "git@github.com:acme/widget.git")
	if p, ok := projectForDir(".", f.projects); !ok || p.ID == "" || p.ID != "acme-widget" {
		t.Errorf("projectForDir by origin = %q %v", p.ID, ok)
	}
	// A local-directory project of the checkout wins over the origin's.
	ps := append([]projectView{{project: project{ID: "widget-2", Name: "widget-2", Dir: dir}}}, f.projects...)
	if p, ok := projectForDir(".", ps); !ok || p.ID != "widget-2" {
		t.Errorf("projectForDir by dir = %q %v", p.ID, ok)
	}
	t.Chdir(t.TempDir())
	if p, ok := projectForDir(".", f.projects); ok {
		t.Errorf("projectForDir outside a checkout = %q", p.ID)
	}
}

func TestThreadLs(t *testing.T) {
	newFakeAuthority(t)
	var b bytes.Buffer
	if err := threadLs(&b, "", false, false); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, w := range []string{"ID", "TITLE", "PROJECT", "STATUS", "WHERE", "UPDATED", "abc123", "mac/rux-abc123", "3m ago", "[manager] Manager"} {
		if !strings.Contains(out, w) {
			t.Errorf("rux thread ls: no %q in\n%s", w, out)
		}
	}
	if strings.Contains(out, "xyz789") {
		t.Errorf("rux thread ls lists an archived thread:\n%s", out)
	}
	b.Reset()
	threadLs(&b, "", true, false)
	if !strings.Contains(b.String(), "xyz789") || !strings.Contains(b.String(), "archived") {
		t.Errorf("rux thread ls --all:\n%s", b.String())
	}
	b.Reset()
	threadLs(&b, "widget", false, true)
	var ts []threadView
	if err := json.Unmarshal(b.Bytes(), &ts); err != nil || len(ts) != 2 || ts[0].ID != "abc123" || ts[1].ID != "abd456" {
		t.Errorf("rux thread ls --project widget --json = %v %v", ts, err)
	}
	if err := threadLs(&b, "zzz", false, false); err == nil {
		t.Error("rux thread ls --project zzz: no error")
	}
}

func TestThreadStart(t *testing.T) {
	f := newFakeAuthority(t)
	stdout, stderr, code := runMain(t, "thread", "start", "--project", "Widget", "--title", "Login", "--model", "codex", "--runtime", "linux", "--branch", "dev", "fix", "the", "login")
	if code != 0 || strings.TrimSpace(stdout) != "new001" {
		t.Fatalf("rux thread start: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	got := f.created[0]
	want := map[string]any{"Project": "acme-widget", "title": "Login", "Model": "codex", "Runtime": "linux", "Branch": "dev", "Prompt": "fix the login"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("POST /api/threads %s = %v, want %v (body %v)", k, got[k], v, got)
		}
	}

	// In a checkout: its project; in a checkout of a repo with no project yet: the repo.
	gitCheckout(t, "https://github.com/acme/widget.git")
	if req, err := threadStartReq("", "go"); err != nil || req.Project != "acme-widget" {
		t.Errorf("threadStartReq in the checkout = %+v %v", req, err)
	}
	gitCheckout(t, "git@github.com:acme/new.git")
	if req, err := threadStartReq("", "go"); err != nil || req.Project != "" || req.Repo != "https://github.com/acme/new.git" {
		t.Errorf("threadStartReq in a new repo's checkout = %+v %v", req, err)
	}
	t.Chdir(t.TempDir())
	if _, err := threadStartReq("", "go"); err == nil || !strings.Contains(err.Error(), "--project") {
		t.Errorf("threadStartReq outside a checkout: %v", err)
	}
}

func TestThreadPrompt(t *testing.T) {
	file := filepath.Join(t.TempDir(), "p.md")
	os.WriteFile(file, []byte("  from a file\n"), 0o644)
	cases := []struct {
		args       []string
		file, want string
		err        bool
	}{
		{[]string{"fix", "it"}, "", "fix it", false},
		{[]string{"-"}, "", "from stdin", false},
		{nil, "-", "from stdin", false},
		{nil, file, "from a file", false},
		{[]string{"x"}, file, "", true},
		{nil, "", "", true},
	}
	for _, c := range cases {
		got, err := threadPrompt(c.args, c.file, strings.NewReader("from stdin\n"))
		if (err != nil) != c.err || got != c.want {
			t.Errorf("threadPrompt(%q, %q) = %q, %v", c.args, c.file, got, err)
		}
	}
}

func TestThreadArchive(t *testing.T) {
	f := newFakeAuthority(t)
	var b bytes.Buffer
	if err := threadArchive(&b, []string{"abc", "nope"}); err == nil || len(f.archived) != 0 {
		t.Errorf("a typo archived %v (err %v)", f.archived, err)
	}
	stdout, _, code := runMain(t, "thread", "archive", "abc", "Write docs")
	if code != 0 || strings.Join(f.archived, ",") != "abc123,abd456" || !strings.Contains(stdout, "archived abc123") {
		t.Errorf("rux thread archive: exit %d, archived %v, stdout %q", code, f.archived, stdout)
	}
}

func TestThreadOpen(t *testing.T) {
	newFakeAuthority(t)
	var got string
	save := openThreadFn
	t.Cleanup(func() { openThreadFn = save })
	openThreadFn = func(ref string) { got = ref }
	for ref, want := range map[string]string{"abc": "abc123", "write docs": "abd456", "abd/tester": "abd456/sub999"} {
		got = ""
		if _, stderr, code := runMain(t, "thread", "open", ref); code != 0 || got != want {
			t.Errorf("rux thread open %q → %q (exit %d, %s), want %q", ref, got, code, stderr, want)
		}
	}
	// open is rux agent THREAD: the chat (runAgentChat) on the resolved id.
	_, gotArgs := stubEntryPoints(t)
	openThreadFn = save
	runMain(t, "thread", "open", "abc")
	if strings.Join(*gotArgs, " ") != "abc123" {
		t.Errorf("rux thread open abc → rux agent %q", *gotArgs)
	}
}
