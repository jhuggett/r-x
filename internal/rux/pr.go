package rux

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// rux pr: a thread opens a pull request for its branch. The guest pushes with git (the
// credential helper hands git the host's GitHub token for the push); the server works out where
// to push (the thread's repo, or the user's fork of it when they can't push there) and opens the
// pull request with the token, which never enters the guest. A thread can only open pull
// requests against its own repo.

// repoSlug is owner/name of a thread's GitHub repo, or "" when it isn't on GitHub.
func repoSlug(repo string) string {
	u, err := normalizeRepo(repo)
	if err != nil {
		return ""
	}
	rest, ok := strings.CutPrefix(u, "https://github.com/")
	if !ok {
		return ""
	}
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	if !ghShort.MatchString(rest) {
		return ""
	}
	return rest
}

// ghDo is a GitHub API call with a JSON body; it returns the status, and an error with
// GitHub's message for anything but 2xx.
func ghDo(token, method, path string, body, v any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, ghAPIBase+strings.TrimPrefix(path, "/"), rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := ghClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("GitHub: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Message string
			Errors  []struct{ Message string }
		}
		_ = json.Unmarshal(data, &e)
		msg := cmpOr(e.Message, resp.Status)
		for _, x := range e.Errors {
			if x.Message != "" {
				msg += ": " + x.Message
			}
		}
		return resp.StatusCode, fmt.Errorf("GitHub: %s", msg)
	}
	if v != nil {
		if err := json.Unmarshal(data, v); err != nil {
			return resp.StatusCode, fmt.Errorf("GitHub: %w", err)
		}
	}
	return resp.StatusCode, nil
}

// prTarget is where a thread's branch goes for a pull request.
type prTarget struct {
	Repo    string `json:"repo"`     // owner/name the pull request is opened on
	Base    string `json:"base"`     // its default branch
	PushURL string `json:"push_url"` // where to push the branch: the repo, or the user's fork
	Owner   string `json:"owner"`    // the pushed branch's owner (head is OWNER:BRANCH)
	Fork    bool   `json:"fork"`
}

// prTargetFor finds where thread t's branch goes, forking the repo to the user's account
// (GitHub returns the existing fork when there is one) when they can't push to it.
func (s *server) prTargetFor(t *thread) (string, *prTarget, error) {
	if !s.gh.enabled() {
		return "", nil, errors.New("GitHub access is off (rux serve --github=false)")
	}
	slug := repoSlug(t.view().Repo)
	if slug == "" {
		return "", nil, errors.New("this thread's repo isn't on GitHub")
	}
	token, ident, err := s.gh.credential()
	if err != nil {
		return "", nil, err
	}
	var repo struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
		Permissions   struct{ Push bool }
	}
	if _, err := ghDo(token, "GET", "repos/"+slug, nil, &repo); err != nil {
		return "", nil, err
	}
	pt := &prTarget{Repo: cmpOr(repo.FullName, slug), Base: repo.DefaultBranch}
	if repo.Permissions.Push {
		pt.PushURL, pt.Owner = "https://github.com/"+pt.Repo+".git", strings.Split(pt.Repo, "/")[0]
		return token, pt, nil
	}
	var fork struct {
		FullName string `json:"full_name"`
		CloneURL string `json:"clone_url"`
		Owner    struct{ Login string }
	}
	if _, err := ghDo(token, "POST", "repos/"+slug+"/forks", map[string]any{}, &fork); err != nil {
		return "", nil, fmt.Errorf("you can't push to %s, and forking it failed: %w", slug, err)
	}
	pt.Fork, pt.PushURL, pt.Owner = true, fork.CloneURL, cmpOr(fork.Owner.Login, ident.Login)
	if pt.PushURL == "" {
		pt.PushURL = "https://github.com/" + fork.FullName + ".git"
	}
	return token, pt, nil
}

// handlePRTarget is POST /pr/target?thread=ID (guest listener): where to push for a pull request.
func (s *server) handlePRTarget(w http.ResponseWriter, r *http.Request) {
	t := s.guestThread(w, r)
	if t == nil {
		return
	}
	_, pt, err := s.prTargetFor(t)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	writeJSONResp(w, 200, pt)
}

type prRequest struct {
	Branch string `json:"branch"`
	Base   string `json:"base"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Draft  bool   `json:"draft"`
}

type prResult struct {
	URL      string `json:"url"`
	Number   int    `json:"number"`
	Title    string `json:"title"`
	Repo     string `json:"repo"`
	Base     string `json:"base"`
	Head     string `json:"head"`
	Existing bool   `json:"existing,omitempty"` // it was already open
}

// handlePR is POST /pr?thread=ID (guest listener): open a pull request for a pushed branch,
// or find the one already open for it, and show it in the thread.
func (s *server) handlePR(w http.ResponseWriter, r *http.Request) {
	t := s.guestThread(w, r)
	if t == nil {
		return
	}
	var req prRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "expected {branch, title, body, base, draft}", 400)
		return
	}
	req.Title, req.Branch = strings.TrimSpace(req.Title), strings.TrimSpace(req.Branch)
	if req.Title == "" || req.Branch == "" || strings.ContainsAny(req.Branch, ": ") {
		http.Error(w, "a pull request needs a branch and a title", 400)
		return
	}
	token, pt, err := s.prTargetFor(t)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	base := cmpOr(req.Base, pt.Base)
	head := pt.Owner + ":" + req.Branch
	var pr struct {
		HTMLURL string `json:"html_url"`
		Number  int    `json:"number"`
		Title   string `json:"title"`
	}
	res := prResult{Repo: pt.Repo, Base: base, Head: head}
	code, err := ghDo(token, "POST", "repos/"+pt.Repo+"/pulls",
		map[string]any{"title": req.Title, "body": req.Body, "head": head, "base": base, "draft": req.Draft}, &pr)
	if code == 422 { // one's already open for this branch?
		var open []struct {
			HTMLURL string `json:"html_url"`
			Number  int    `json:"number"`
			Title   string `json:"title"`
		}
		q := url.Values{"head": {head}, "state": {"open"}}
		if _, e := ghDo(token, "GET", "repos/"+pt.Repo+"/pulls?"+q.Encode(), nil, &open); e == nil && len(open) > 0 {
			pr.HTMLURL, pr.Number, pr.Title, res.Existing, err = open[0].HTMLURL, open[0].Number, open[0].Title, true, nil
		}
	}
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	res.URL, res.Number, res.Title = pr.HTMLURL, pr.Number, cmpOr(pr.Title, req.Title)
	t.event(ruxEv("rux_pr", "url", res.URL, "number", res.Number, "title", clipText(res.Title, 300),
		"repo", res.Repo, "base", res.Base, "head", res.Head, "existing", res.Existing))
	writeJSONResp(w, 200, res)
}

// ---- in the guest ----

// guestPRBase is the runner listener's /pr with the thread query, and the thread's token.
func guestPRBase() (base, query, tok string, err error) {
	u, tok := os.Getenv("RUX_UI_URL"), os.Getenv("RUX_CRED_TOKEN")
	i := strings.Index(u, "/ui")
	if u == "" || tok == "" || i < 0 {
		return "", "", "", errors.New("not running inside a rux thread (RUX_UI_URL isn't set)")
	}
	q := ""
	if j := strings.IndexByte(u, '?'); j >= 0 {
		q = u[j:]
	}
	return u[:i] + "/pr", q, tok, nil
}

func guestPRCall(path string, body, v any) error {
	base, q, tok, err := guestPRBase()
	if err != nil {
		return err
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", base+path+q, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return errors.New(strings.TrimSpace(string(data)))
	}
	return json.Unmarshal(data, v)
}

const prUsage = "usage: rux pr [--title TEXT] [--body TEXT | --body-file FILE|-] [--base BRANCH] [--draft]"

// runPR: rux pr [--title TEXT] [--body TEXT | --body-file FILE] [--base BRANCH] [--draft]
func runPR(args []string) {
	var req prRequest
	bodySet := false
	val := func(i int, flag string) string {
		if i >= len(args) {
			usageExit("rux pr: " + flag + " needs a value\n" + prUsage)
		}
		return args[i]
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, v, hasV := strings.Cut(a, "=")
		get := func() string {
			if hasV {
				return v
			}
			i++
			return val(i, name)
		}
		switch name {
		case "--title", "-t":
			req.Title = get()
		case "--body", "-b":
			req.Body, bodySet = get(), true
		case "--body-file", "-F":
			f := get()
			var data []byte
			var err error
			if f == "-" {
				data, err = io.ReadAll(os.Stdin)
			} else {
				data, err = os.ReadFile(f)
			}
			if err != nil {
				usageExit("rux pr: " + err.Error())
			}
			req.Body, bodySet = string(data), true
		case "--base":
			req.Base = get()
		case "--draft":
			req.Draft = true
		case "-h", "--help":
			fmt.Println(prUsage + `

Pushes the current branch and opens a GitHub pull request for it on this thread's repo, from
the user's fork when they can't push to the repo itself, and shows it in the thread. Commit
first. Run it again after more commits to push them; the open pull request is reused.

--title TEXT       the title (default: the last commit's subject)
--body TEXT        the description (default: the last commit's body)
--body-file FILE   the description from a file, or - for stdin
--base BRANCH      the branch to merge into (default: the repo's default branch)
--draft            open it as a draft`)
			return
		default:
			usageExit("rux pr: unknown argument " + a + "\n" + prUsage)
		}
	}
	fail := func(f string, a ...any) { fmt.Fprintf(os.Stderr, "rux pr: "+f+"\n", a...); os.Exit(1) }
	branch, err := gitOut(".", "symbolic-ref", "--short", "HEAD")
	if err != nil || branch == "" {
		fail("not on a branch (check out or create one first)")
	}
	if dirty, _ := gitOut(".", "status", "--porcelain", "--untracked-files=no"); dirty != "" {
		fmt.Fprintln(os.Stderr, "rux pr: note: you have uncommitted changes; only commits are pushed")
	}
	if req.Title == "" {
		req.Title, _ = gitOut(".", "log", "-1", "--format=%s")
	}
	if !bodySet {
		req.Body, _ = gitOut(".", "log", "-1", "--format=%b")
	}
	req.Branch = branch

	var pt prTarget
	if err := guestPRCall("/target", struct{}{}, &pt); err != nil {
		fail("%v", err)
	}
	if branch == cmpOr(req.Base, pt.Base) {
		fail("you're on %s, the branch it would merge into: create a branch for the change (git switch -c NAME) and commit there", branch)
	}
	// Push: to origin when it's the repo, else to a "fork" remote (added if missing).
	remote := pt.PushURL
	if !pt.Fork {
		if u, err := gitOut(".", "remote", "get-url", "origin"); err == nil && repoSlug(u) == pt.Repo {
			remote = "origin"
		}
	} else if u, err := gitOut(".", "remote", "get-url", "fork"); err != nil {
		if exec.Command("git", "remote", "add", "fork", pt.PushURL).Run() == nil {
			remote = "fork"
		}
	} else if repoSlug(u) == repoSlug(pt.PushURL) {
		remote = "fork"
	}
	where := pt.Repo
	if pt.Fork {
		where = "your fork " + repoSlug(pt.PushURL)
	}
	fmt.Fprintf(os.Stderr, "pushing %s to %s…\n", branch, where)
	push := []string{"push"}
	if remote == "origin" || remote == "fork" {
		push = append(push, "-u")
	}
	push = append(push, remote, "HEAD:refs/heads/"+branch)
	for try := 0; ; try++ {
		cmd := exec.Command("git", push...)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err == nil {
			break
		} else if !pt.Fork || try >= 4 { // a new fork takes a few seconds to appear
			fail("git push failed: %v", err)
		}
		time.Sleep(4 * time.Second)
	}
	var res prResult
	if err := guestPRCall("", req, &res); err != nil {
		fail("%v", err)
	}
	if res.Existing {
		fmt.Printf("pull request #%d is already open, now with your latest commits: %s\n", res.Number, res.URL)
	} else {
		fmt.Printf("opened pull request #%d: %s\n", res.Number, res.URL)
	}
}
