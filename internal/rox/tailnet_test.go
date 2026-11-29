package rox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rex-agents/r-x/internal/sys"
)

// fakeTailscale answers tailscale serve status and tailscale status from status and dns, records
// what else rox runs, and lets every other command succeed.
func fakeTailscale(t *testing.T, status map[string]any) *sys.Fake {
	t.Helper()
	fake := sys.NewFake()
	data, _ := json.Marshal(status)
	fake.Handle = func(c sys.Call) sys.Result {
		line := c.Line()
		switch {
		case strings.Contains(line, "tailscale serve status --json"):
			return sys.Result{Stdout: string(data)}
		case strings.Contains(line, "tailscale status --json"):
			return sys.Result{Stdout: `{"Self": {"DNSName": "mac.tail1.ts.net."}}`}
		}
		return sys.Result{}
	}
	t.Cleanup(fake.Install())
	return fake
}

func testGuest(t *testing.T, name string) *Guest {
	t.Helper()
	g := NewGuest(name, "container", "rox:linux", "workspace", "docker")
	g.Phase, g.Address = "ready", "127.0.0.1"
	if err := os.MkdirAll(g.Directory(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := g.Save(); err != nil {
		t.Fatal(err)
	}
	return g
}

func noResume(t *testing.T) {
	previous := resumeGuest
	resumeGuest = func(*Guest, time.Duration, bool) (bool, error) { return false, nil }
	t.Cleanup(func() { resumeGuest = previous })
}

func TestExposureArgv(t *testing.T) {
	e := &Exposure{Port: 3000, HTTPS: 8443, Path: "/api", Local: 41000}
	cases := map[string][]string{
		"serve --bg --yes --https=8443 --set-path=/api http://127.0.0.1:41000":  serveKind.onArgs(e),
		"serve --yes --https=8443 --set-path=/api off":                          serveKind.offArgs(e),
		"funnel --bg --yes --https=8443 --set-path=/api http://127.0.0.1:41000": funnelKind.onArgs(e),
		"funnel --yes --https=8443 --set-path=/api off":                         funnelKind.offArgs(e),
	}
	for want, got := range cases {
		if strings.Join(got, " ") != want {
			t.Errorf("got %q, want %q", strings.Join(got, " "), want)
		}
	}
	root := &Exposure{Port: 3000, HTTPS: 443, Path: "/", Local: 41000}
	if got := strings.Join(serveKind.onArgs(root), " "); got != "serve --bg --yes --https=443 http://127.0.0.1:41000" {
		t.Errorf("root path: %q", got)
	}
	if got := exposureURL("mac.tail1.ts.net", 443, "/"); got != "https://mac.tail1.ts.net/" {
		t.Errorf("url %q", got)
	}
	if got := exposureURL("mac.tail1.ts.net", 8443, "/api"); got != "https://mac.tail1.ts.net:8443/api" {
		t.Errorf("url %q", got)
	}
	if got := strings.Join(exposeAddArgv("serve", "g", "3000", 8443, "/api"), " "); got != "serve add g 3000 --https=8443 --path=/api" {
		t.Errorf("add argv %q", got)
	}
	if got := strings.Join(exposeLsArgv("serve", "g", true), " "); got != "serve ls g --json" {
		t.Errorf("ls argv %q", got)
	}
	if got := strings.Join(exposeRemoveArgv("serve", "g", 0, true), " "); got != "serve remove g --all" {
		t.Errorf("remove argv %q", got)
	}
}

// statusJSON is tailscale serve status --json with a public site on 443 and a tailnet site on 8443.
var statusJSON = map[string]any{
	"TCP": map[string]any{"443": map[string]any{"HTTPS": true}, "8443": map[string]any{"HTTPS": true}, "2222": map[string]any{"TCPForward": "127.0.0.1:22"}},
	"Web": map[string]any{
		"mac.tail1.ts.net:443":  map[string]any{"Handlers": map[string]any{"/": map[string]any{"Proxy": "http://127.0.0.1:5000"}}},
		"mac.tail1.ts.net:8443": map[string]any{"Handlers": map[string]any{"/docs": map[string]any{"Proxy": "http://127.0.0.1:6000"}}},
	},
	"AllowFunnel": map[string]any{"mac.tail1.ts.net:443": true},
}

func TestParseServeStatus(t *testing.T) {
	st := parseServeStatus(statusJSON)
	if h := st.handlers[handlerKey{443, "/"}]; h.proxy != "http://127.0.0.1:5000" || !h.public {
		t.Errorf("443: %+v", h)
	}
	if h := st.handlers[handlerKey{8443, "/docs"}]; h.proxy != "http://127.0.0.1:6000" || h.public {
		t.Errorf("8443: %+v", h)
	}
	if !st.public[443] || st.public[8443] || !st.tcp[2222] || st.tcp[443] {
		t.Errorf("ports: public %v tcp %v", st.public, st.tcp)
	}
	if empty := parseServeStatus(map[string]any{}); len(empty.handlers) != 0 {
		t.Errorf("empty status: %+v", empty)
	}
}

func TestCheckExposureConflicts(t *testing.T) {
	g := NewGuest("g", "container", "", "workspace", "docker")
	g.Funnels = []*Exposure{{Port: 3000, HTTPS: 443, Path: "/", Local: 5000, URL: "https://mac.tail1.ts.net/"}}
	g.Serves = []*Exposure{{Port: 4000, HTTPS: 8443, Path: "/docs", Local: 6000, URL: "https://mac.tail1.ts.net:8443/docs"}}
	other := NewGuest("h", "container", "", "workspace", "docker")
	other.Serves = []*Exposure{{Port: 80, HTTPS: 9000, Path: "/", Local: 7000, URL: "https://mac.tail1.ts.net:9000/"}}
	guests := []*Guest{g, other}
	st := parseServeStatus(statusJSON)
	st.handlers[handlerKey{9000, "/"}] = handler{proxy: "http://127.0.0.1:7000"}
	cases := []struct {
		name  string
		k     exposureKind
		guest string
		port  int
		https int
		path  string
		want  string // "" for no error, "previous" for replacing the guest's own
	}{
		{"serve a funneled guest port", serveKind, "g", 3000, 9443, "/", "Port 3000 of g is already funneled"},
		{"funnel a served guest port", funnelKind, "g", 4000, 10000, "/", "Port 4000 of g is already served"},
		{"serve on a funneled https port", serveKind, "h", 81, 443, "/other", "g already funnels HTTPS port 443"},
		{"funnel on a served https port", funnelKind, "h", 81, 8443, "/x", "g already serves HTTPS port 8443"},
		{"another guest's address", serveKind, "g", 5000, 9000, "/", "h already serves port 9000 at /"},
		{"raw TCP forward", serveKind, "g", 5000, 2222, "/", "forwards TCP port 2222"},
		{"foreign handler", serveKind, "h", 81, 7443, "/", ""},
		{"replace own serve", serveKind, "g", 4001, 8443, "/docs", "previous"},
		{"another path on own https port", serveKind, "g", 4000, 8443, "/more", ""},
	}
	for _, c := range cases {
		previous, err := checkExposure(c.k, c.guest, guests, st, c.port, c.https, c.path)
		switch {
		case c.want == "" && err != nil, c.want == "previous" && (err != nil || previous != g.Serves[0]):
			t.Errorf("%s: %v %v", c.name, previous, err)
		case c.want != "" && c.want != "previous" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	// Something outside rox: a tailnet-only handler, and a public one.
	foreign := parseServeStatus(map[string]any{
		"Web": map[string]any{
			"mac:7443":  map[string]any{"Handlers": map[string]any{"/": map[string]any{"Proxy": "http://127.0.0.1:1"}}},
			"mac:10000": map[string]any{"Handlers": map[string]any{"/": map[string]any{"Proxy": "http://127.0.0.1:2"}}},
		},
		"AllowFunnel": map[string]any{"mac:10000": true},
	})
	none := []*Guest{NewGuest("g", "container", "", "workspace", "docker")}
	for _, c := range []struct {
		k     exposureKind
		https int
		path  string
		want  string
	}{
		{serveKind, 7443, "/", "Tailscale already serves http://127.0.0.1:1 on port 7443 at /"},
		{funnelKind, 10000, "/", "Tailscale already serves http://127.0.0.1:2"},
		{funnelKind, 7443, "/api", "to the tailnet only, and Funnel would make it public"},
		{serveKind, 10000, "/api", "serving the port would take it off the internet"},
	} {
		if _, err := checkExposure(c.k, "g", none, foreign, 3000, c.https, c.path); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s on %d%s: got %v, want %q", c.k.command, c.https, c.path, err, c.want)
		}
	}
}

func TestLoadsRecordsFromBeforeServes(t *testing.T) {
	isolate(t)
	writeRecord(t, sampleName, map[string]any{"name": sampleName, "backend": "container", "phase": "ready",
		"funnels": []any{map[string]any{"port": 3000, "https": 443, "path": "/", "local": 41000, "url": "https://x/"}}})
	g, err := LoadGuest(sampleName)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Funnels) != 1 || g.Funnels[0].Local != 41000 || g.Serves == nil || len(g.Serves) != 0 {
		t.Fatalf("funnels %+v serves %+v", g.Funnels, g.Serves)
	}
	g.Serves = append(g.Serves, &Exposure{Port: 4000, HTTPS: 8443, Path: "/", Local: 42000, URL: "https://x:8443/"})
	if err := g.Save(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(g.Directory(), "guest.json"))
	var raw map[string]any
	_ = json.Unmarshal(data, &raw)
	funnels, _ := raw["funnels"].([]any)
	serves, _ := raw["serves"].([]any)
	if len(funnels) != 1 || len(serves) != 1 {
		t.Fatalf("saved %s", data)
	}
	again, err := LoadGuest(sampleName)
	if err != nil || len(again.Serves) != 1 || again.Serves[0].Port != 4000 || len(again.Funnels) != 1 {
		t.Errorf("reloaded %+v %v", again, err)
	}
	if e := again.Entry(); len(e.Serves) != 1 || e.Serves[0].Port != 4000 || len(e.Funnels) != 1 {
		t.Errorf("entry %+v", e)
	}
}

func TestRestoreExposuresReappliesMissingOnes(t *testing.T) {
	isolate(t)
	g := testGuest(t, sampleName)
	// The funnel is still where Tailscale has it; the serve went missing, as after a tailscaled reset.
	g.Funnels = []*Exposure{{Port: 3000, HTTPS: 443, Path: "/", Local: 5000, URL: "https://mac.tail1.ts.net/"}}
	g.Serves = []*Exposure{{Port: 4000, HTTPS: 8443, Path: "/", Local: 6000, URL: "https://mac.tail1.ts.net:8443/"}}
	fake := fakeTailscale(t, map[string]any{
		"Web":         map[string]any{"mac:443": map[string]any{"Handlers": map[string]any{"/": map[string]any{"Proxy": "http://127.0.0.1:5000"}}}},
		"AllowFunnel": map[string]any{"mac:443": true},
	})
	if !restoreExposures(g) {
		t.Error("restored nothing")
	}
	if len(fake.Ran("ssh", "-fNM", "127.0.0.1:5000:127.0.0.1:3000")) != 1 || len(fake.Ran("ssh", "-fNM", "127.0.0.1:6000:127.0.0.1:4000")) != 1 {
		t.Errorf("tunnels: %v", fake.Calls)
	}
	if len(fake.Ran("tailscale serve --bg --yes --https=8443 http://127.0.0.1:6000")) != 1 {
		t.Errorf("serve not restored: %v", fake.Calls)
	}
	if len(fake.Ran("tailscale funnel --bg")) != 0 {
		t.Errorf("funnel re-applied though Tailscale had it")
	}
	// A serve Tailscale funnels now is taken back to the tailnet.
	fake = fakeTailscale(t, map[string]any{
		"Web":         map[string]any{"mac:8443": map[string]any{"Handlers": map[string]any{"/": map[string]any{"Proxy": "http://127.0.0.1:6000"}}}},
		"AllowFunnel": map[string]any{"mac:8443": true},
	})
	g.Funnels = []*Exposure{}
	restoreExposures(g)
	if len(fake.Ran("tailscale serve --bg --yes --https=8443")) != 1 {
		t.Errorf("public serve not taken back: %v", fake.Calls)
	}
}

func TestRestoreMovesSharedTunnel(t *testing.T) {
	isolate(t)
	g := testGuest(t, sampleName)
	g.Serves = []*Exposure{
		{Port: 4000, HTTPS: 8443, Path: "/", Local: 6000, URL: "u1"},
		{Port: 4000, HTTPS: 8443, Path: "/api", Local: 6000, URL: "u2"},
	}
	fake := fakeTailscale(t, map[string]any{})
	handle := fake.Handle
	fake.Handle = func(c sys.Call) sys.Result {
		if strings.Contains(c.Line(), "127.0.0.1:6000:127.0.0.1:4000") {
			return sys.Result{Code: 255} // the launcher port was taken while the guest was away
		}
		return handle(c)
	}
	restoreExposures(g)
	if g.Serves[0].Local == 6000 || g.Serves[0].Local != g.Serves[1].Local {
		t.Fatalf("locals %d %d", g.Serves[0].Local, g.Serves[1].Local)
	}
	if n := len(fake.Ran("ssh", "-fNM")); n != 2 { // the failed attempt and one tunnel for both
		t.Errorf("%d tunnels: %v", n, fake.Calls)
	}
	if n := len(fake.Ran("tailscale serve --bg")); n != 2 {
		t.Errorf("%d serves reapplied", n)
	}
	saved, _ := LoadGuest(sampleName)
	if saved.Serves[1].Local != g.Serves[1].Local {
		t.Errorf("moved port not saved")
	}
}

func TestAddServeSavesAndPrintsTailnetURL(t *testing.T) {
	out, errs := isolate(t)
	testGuest(t, sampleName)
	noResume(t)
	fake := fakeTailscale(t, map[string]any{})
	url, err := addExposure(serveKind, sampleName, 3000, 8443, "api")
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://mac.tail1.ts.net:8443/api" || !strings.Contains(errs.String(), url) {
		t.Errorf("url %q, output %s", url, out.String())
	}
	g, _ := LoadGuest(sampleName)
	if len(g.Serves) != 1 || len(g.Funnels) != 0 || g.Serves[0].Path != "/api" {
		t.Fatalf("serves %+v funnels %+v", g.Serves, g.Funnels)
	}
	local := g.Serves[0].Local
	if len(fake.Ran("tailscale serve --bg --yes --https=8443 --set-path=/api", "127.0.0.1:")) != 1 || len(fake.Ran("tailscale funnel")) != 0 {
		t.Errorf("calls %v", fake.Calls)
	}
	// A second path on the same guest port shares the tunnel.
	if _, err := addExposure(serveKind, sampleName, 3000, 8443, "/docs"); err != nil {
		t.Fatal(err)
	}
	g, _ = LoadGuest(sampleName)
	if len(g.Serves) != 2 || g.Serves[1].Local != local {
		t.Errorf("second serve %+v", g.Serves)
	}
	// The same guest port can't be funneled while it's served.
	if _, err := addExposure(funnelKind, sampleName, 3000, 443, "/"); err == nil || !strings.Contains(err.Error(), "already served") {
		t.Errorf("funnel over a serve: %v", err)
	}
	if err := ListServes(sampleName, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"access": "tailnet"`) {
		t.Errorf("ls --json: %s", out.String())
	}
}

func TestRemoveAndStopExposures(t *testing.T) {
	isolate(t)
	g := testGuest(t, sampleName)
	g.Funnels = []*Exposure{{Port: 3000, HTTPS: 443, Path: "/", Local: 5000, URL: "f"}}
	g.Serves = []*Exposure{{Port: 4000, HTTPS: 8443, Path: "/", Local: 6000, URL: "s1"}, {Port: 4001, HTTPS: 8443, Path: "/b", Local: 6001, URL: "s2"}}
	if err := g.Save(); err != nil {
		t.Fatal(err)
	}
	fake := fakeTailscale(t, map[string]any{})
	if err := RemoveServes(sampleName, 4000); err != nil {
		t.Fatal(err)
	}
	g, _ = LoadGuest(sampleName)
	if len(g.Serves) != 1 || g.Serves[0].Port != 4001 || len(g.Funnels) != 1 {
		t.Fatalf("after remove: %+v %+v", g.Serves, g.Funnels)
	}
	if len(fake.Ran("tailscale serve --yes --https=8443 off")) != 1 || len(fake.Ran("funnel", "off")) != 0 {
		t.Errorf("remove calls %v", fake.Calls)
	}
	fake = fakeTailscale(t, map[string]any{})
	stopAllExposures(g)
	if len(fake.Ran("tailscale serve --yes --https=8443 --set-path=/b off")) != 1 || len(fake.Ran("tailscale funnel --yes --https=443 off")) != 1 {
		t.Errorf("stop calls %v", fake.Calls)
	}
	if err := RemoveServes(sampleName, 0); err != nil {
		t.Fatal(err)
	}
	g, _ = LoadGuest(sampleName)
	if len(g.Serves) != 0 || g.Serves == nil || len(g.Funnels) != 1 {
		t.Errorf("after --all: %+v %+v", g.Serves, g.Funnels)
	}
}
