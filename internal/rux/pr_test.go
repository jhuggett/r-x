package rux

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRepoSlug(t *testing.T) {
	for in, want := range map[string]string{
		"rex-agents/r-x":                        "rex-agents/r-x",
		"https://github.com/rex-agents/r-x.git": "rex-agents/r-x",
		"git@github.com:rex-agents/r-x.git":     "rex-agents/r-x",
		"https://gitlab.com/someone/thing.git":  "",
		"":                                      "",
	} {
		if got := repoSlug(in); got != want {
			t.Errorf("repoSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

// A thread on a repo the user can't push to: rux pr forks it, and the pull request's head is
// the fork's branch. A second run finds the one already open.
func TestPRForksAndOpens(t *testing.T) {
	var pulls []map[string]any
	forked := 0
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghtok" {
			http.Error(w, `{"message":"Bad credentials"}`, 401)
			return
		}
		switch p := r.Method + " " + r.URL.Path; p {
		case "GET /repos/rex-agents/r-x":
			io.WriteString(w, `{"full_name":"rex-agents/r-x","default_branch":"main","permissions":{"push":false}}`)
		case "POST /repos/rex-agents/r-x/forks":
			forked++
			w.WriteHeader(202)
			io.WriteString(w, `{"full_name":"me/r-x","clone_url":"https://github.com/me/r-x.git","owner":{"login":"me"}}`)
		case "POST /repos/rex-agents/r-x/pulls":
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			if len(pulls) > 0 {
				w.WriteHeader(422)
				io.WriteString(w, `{"message":"Validation Failed","errors":[{"message":"A pull request already exists for me:feat."}]}`)
				return
			}
			pulls = append(pulls, b)
			w.WriteHeader(201)
			io.WriteString(w, `{"html_url":"https://github.com/rex-agents/r-x/pull/42","number":42,"title":"Add a thing"}`)
		case "GET /repos/rex-agents/r-x/pulls":
			if r.URL.Query().Get("head") != "me:feat" {
				io.WriteString(w, `[]`)
				return
			}
			io.WriteString(w, `[{"html_url":"https://github.com/rex-agents/r-x/pull/42","number":42,"title":"Add a thing"}]`)
		default:
			http.Error(w, `{"message":"Not Found: `+p+`"}`, 404)
		}
	}))
	defer gh.Close()
	old := ghAPIBase
	ghAPIBase = gh.URL + "/"
	defer func() { ghAPIBase = old }()

	s, th, _ := testServer(t)
	s.gh = &github{token: "ghtok", tokenAt: time.Now(), ident: &ghIdent{Login: "me"}}
	th.mu.Lock()
	th.meta.Repo = "https://github.com/rex-agents/r-x.git"
	th.mu.Unlock()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /pr/target", s.handlePRTarget)
	mux.HandleFunc("POST /pr", s.handlePR)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	call := func(path, tok, body string) (int, string) {
		req, _ := http.NewRequest("POST", srv.URL+path+"?thread=t1", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	if code, _ := call("/pr/target", "wrong", "{}"); code != 403 {
		t.Fatalf("wrong token: %d", code)
	}
	code, body := call("/pr/target", "tok", "{}")
	var pt prTarget
	json.Unmarshal([]byte(body), &pt)
	if code != 200 || !pt.Fork || pt.PushURL != "https://github.com/me/r-x.git" || pt.Owner != "me" || pt.Base != "main" {
		t.Fatalf("target: %d %s", code, body)
	}

	code, body = call("/pr", "tok", `{"branch":"feat","title":"Add a thing","body":"why"}`)
	if code != 200 || !strings.Contains(body, `"number":42`) {
		t.Fatalf("pr: %d %s", code, body)
	}
	if len(pulls) != 1 || pulls[0]["head"] != "me:feat" || pulls[0]["base"] != "main" || pulls[0]["body"] != "why" {
		t.Fatalf("opened %+v", pulls)
	}
	code, body = call("/pr", "tok", `{"branch":"feat","title":"Add a thing"}`)
	if code != 200 || !strings.Contains(body, `"existing":true`) {
		t.Fatalf("second pr: %d %s", code, body)
	}
	if code, _ := call("/pr", "tok", `{"branch":"","title":"x"}`); code != 400 {
		t.Fatalf("no branch: %d", code)
	}

	th.mu.Lock()
	var evs []string
	for _, l := range th.events {
		if strings.Contains(string(l), `"rux_pr"`) {
			evs = append(evs, string(l))
		}
	}
	th.mu.Unlock()
	if len(evs) != 2 || !strings.Contains(evs[0], "pull/42") || !strings.Contains(evs[1], `"existing":true`) {
		t.Fatalf("events: %v", evs)
	}
}
