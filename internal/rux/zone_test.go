package rux

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rex-agents/r-x/internal/rox"
	"github.com/rex-agents/r-x/internal/rux/authapi"
)

func TestParseZone(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want []string
	}{
		{nil, nil},
		{[]string{" "}, nil},
		{[]string{"fly", "MacOS", "fly"}, []string{"macos", "fly"}},
		{[]string{"railway,container:docker"}, []string{"container:docker", "railway"}},
		{[]string{"container:container"}, []string{"container:apple"}},
		{[]string{"container:podman", "container", "linux"}, []string{"container", "linux"}}, // container covers every engine
	} {
		got, err := parseZone(tc.in)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("parseZone(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"windows", "container:lxc", "tart", "fly:docker"} {
		if _, err := parseZone([]string{bad}); err == nil || !strings.Contains(err.Error(), "unknown guest type") || !strings.Contains(err.Error(), "container:podman") {
			t.Errorf("parseZone(%q): %v", bad, err)
		}
	}
}

// The zone's kinds must be the runtimes and engines rox really has.
func TestZoneKindsMatchRox(t *testing.T) {
	for _, b := range rox.Backends {
		if !runtimes[b] {
			t.Errorf("rox backend %s isn't a rux runtime", b)
		}
	}
	if len(runtimes) != len(rox.Backends) {
		t.Errorf("runtimes %v, rox has %v", runtimes, rox.Backends)
	}
	var engines []string
	for _, e := range zoneEngines {
		engines = append(engines, e.rox)
	}
	if !slices.Equal(engines, rox.Engines) {
		t.Errorf("zone engines %v, rox has %v", engines, rox.Engines)
	}
	for _, b := range rox.Backends {
		if b == "container" {
			continue
		}
		if !slices.Contains(guestKinds, b) {
			t.Errorf("guestKinds lacks %s", b)
		}
	}
}

func TestZoneAllows(t *testing.T) {
	if !zoneAllows(nil, "macos") || !zoneAllows(nil, "container") {
		t.Error("an empty zone allows everything")
	}
	z := []string{"container:docker", "fly"}
	for kind, want := range map[string]bool{"container:docker": true, "fly": true, "container:apple": false, "macos": false, "container": false} {
		if zoneAllows(z, kind) != want {
			t.Errorf("zone %v allows %s: want %v", z, kind, want)
		}
	}
	// A container on an engine rox didn't name is only allowed when every engine is.
	if !zoneAllows([]string{"container"}, "container") || !zoneAllows([]string{"container:apple", "container:docker", "container:podman"}, "container") {
		t.Error("all engines should allow an unknown one")
	}
	if guestKind("container", "container") != "container:apple" || guestKind("container", "podman") != "container:podman" ||
		guestKind("container", "") != "container" || guestKind("macos", "") != "macos" {
		t.Error("guestKind")
	}
}

func TestIntersectZones(t *testing.T) {
	if z, ok := intersectZones(nil, nil); !ok || z != nil {
		t.Errorf("none: %v %v", z, ok)
	}
	if z, ok := intersectZones([]string{"fly"}, nil); !ok || !slices.Equal(z, []string{"fly"}) {
		t.Errorf("one side: %v %v", z, ok)
	}
	if z, ok := intersectZones([]string{"container", "fly"}, []string{"container:docker", "macos"}); !ok || !slices.Equal(z, []string{"container:docker"}) {
		t.Errorf("overlap: %v %v", z, ok)
	}
	if z, ok := intersectZones([]string{"container", "macos"}, []string{"linux", "macos", "container"}); !ok || !slices.Equal(z, []string{"container", "macos"}) {
		t.Errorf("wildcards: %v %v", z, ok)
	}
	if _, ok := intersectZones([]string{"fly"}, []string{"railway"}); ok {
		t.Error("disjoint zones should fail")
	}
}

func TestZoneRuntime(t *testing.T) {
	host := map[string]string{"apple": "container", "docker": "docker"}[hostEngine()]
	for _, tc := range []struct {
		zone       []string
		want       string
		rt, engine string
		err        string
	}{
		// Unzoned: today's behaviour, and rox's own engine unless one is named.
		{nil, "", "container", "", ""},
		{nil, "macos", "macos", "", ""},
		{nil, "container:podman", "container", "podman", ""},
		{nil, "container:apple", "container", "container", ""},
		{nil, "container:lxc", "", "", "unknown container engine"},
		{nil, "windows", "", "", "runtime must be"},
		{nil, "fly:docker", "", "", "runtime must be"},
		// Zoned, allowed.
		{[]string{"macos", "fly"}, "fly", "fly", "", ""},
		{[]string{"container:podman"}, "container:podman", "container", "podman", ""},
		{[]string{"container"}, "container:docker", "container", "docker", ""},
		{[]string{"container"}, "container", "container", "", ""},
		// Zoned, a container on whichever engine the zone allows.
		{[]string{"container:podman", "fly"}, "container", "container", "podman", ""},
		{[]string{"container:podman", "container:" + hostEngine()}, "container", "container", host, ""},
		// Zoned, defaults: an allowed container first, then the zone's first kind.
		{[]string{"container"}, "", "container", "", ""},
		{[]string{"container:podman", "macos"}, "", "container", "podman", ""},
		{[]string{"railway", "linux"}, "", "linux", "", ""},
		{[]string{"fly"}, "", "fly", "", ""},
		// Zoned, refused.
		{[]string{"macos", "fly"}, "linux", "", "", "zoned to macos, fly, so its threads can't run on linux"},
		{[]string{"macos"}, "container", "", "", "can't run on containers"},
		{[]string{"container:docker"}, "container:podman", "", "", "can't run on container:podman"},
		{[]string{"container:docker"}, "railway", "", "", "zoned to container:docker"},
	} {
		rt, engine, err := zoneRuntime(tc.zone, tc.want, "acme-app")
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) || errorCode(err) != 400 {
				t.Errorf("zone %v runtime %q: err %v, want %q", tc.zone, tc.want, err, tc.err)
			}
			continue
		}
		if err != nil || rt != tc.rt || engine != tc.engine {
			t.Errorf("zone %v runtime %q = %q %q %v; want %q %q", tc.zone, tc.want, rt, engine, err, tc.rt, tc.engine)
		}
	}
}

func TestZoneHostOS(t *testing.T) {
	for zone, want := range map[string]string{"": "", "macos": "darwin", "macos,linux,container:apple": "darwin", "macos,container:docker": "", "fly": ""} {
		z, _ := parseZone([]string{zone})
		if got := zoneHostOS(z); got != want {
			t.Errorf("zoneHostOS(%q) = %q, want %q", zone, got, want)
		}
	}
}

// zonedServer is a server with a fake rox and a project for acme/app.
func zonedServer(t *testing.T, zone ...string) (*server, string) {
	t.Helper()
	homeDir(t)
	s := dirServer(t)
	log := fakeRoxCwd(t)
	s.roxBin = filepath.Join(filepath.Dir(log), "rox")
	s.proxy = newModelProxy(s)
	repo, _ := normalizeRepo("acme/app")
	p := s.ensureProjectLocked(repo)
	p.Zone = zone
	return s, log
}

func TestZonedThreads(t *testing.T) {
	s, log := zonedServer(t, "container:podman", "fly")
	pid := projectIDFor("https://github.com/acme/app.git")

	// The default is an allowed container, on the engine the zone names.
	th, err := s.createThread(createReq{Project: pid, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "rox up", func() bool { return strings.Contains(readLog(log), "up ") })
	if args := readLog(log); !strings.Contains(args, "up container ") || !strings.Contains(args, "--engine podman") {
		t.Errorf("rox up: %s", args)
	}
	if th.meta.Runtime != "container" || th.meta.GuestEngine != "podman" {
		t.Errorf("meta: runtime %q engine %q", th.meta.Runtime, th.meta.GuestEngine)
	}

	// Refused: a runtime, an engine, and running on the host, all outside the zone. A request by
	// repo alone lands in the same project, so it keeps to the zone too.
	for name, req := range map[string]createReq{
		"macos":   {Project: pid, Runtime: "macos"},
		"docker":  {Project: pid, Runtime: "container:docker"},
		"by repo": {Repo: "acme/app", Runtime: "linux"},
		"host":    {Project: pid, Placement: authapi.Placement{Local: true}},
		"placed":  {Project: pid, Zone: []string{"railway"}}, // a placing authority's zone that shares nothing
	} {
		req.Prompt = "x"
		_, err := s.createThread(req)
		if err == nil || errorCode(err) != 400 || !strings.Contains(err.Error(), "zoned to") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := len(s.threads); n != 1 {
		t.Errorf("refused requests left %d threads", n-1)
	}

	// Unzoned projects behave as before: a container on rox's default engine.
	s.mu.Lock()
	s.projects[pid].Zone = nil
	s.mu.Unlock()
	th2, err := s.createThread(createReq{Project: pid, Prompt: "again"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second rox up", func() bool { return strings.Count(readLog(log), "up container") == 2 })
	last := strings.Split(strings.TrimSpace(readLog(log)), "\n")[1]
	if strings.Contains(last, "--engine") || th2.meta.GuestEngine != "" {
		t.Errorf("unzoned rox up names an engine: %s", last)
	}
}

func TestZonedExistingGuest(t *testing.T) {
	s, _ := zonedServer(t, "macos")
	pid := projectIDFor("https://github.com/acme/app.git")
	kinds := map[string]string{"rv-mac-0123456789ab": "macos", "rv-box-0123456789ab": "container:docker"}
	old := inspectGuestKind
	inspectGuestKind = func(_, name string) (string, error) {
		if k, ok := kinds[name]; ok {
			return k, nil
		}
		return "", errors.New("no such guest")
	}
	t.Cleanup(func() { inspectGuestKind = old })

	if _, err := s.createThread(createReq{Project: pid, Prompt: "x", Guest: "rv-box-0123456789ab"}); err == nil ||
		!strings.Contains(err.Error(), "zoned to macos, and guest rv-box-0123456789ab is container:docker") {
		t.Errorf("container guest in a macos zone: %v", err)
	}
	if _, err := s.createThread(createReq{Project: pid, Prompt: "x", Guest: "rv-gone-0123456789ab"}); err == nil || !strings.Contains(err.Error(), "couldn't check guest") {
		t.Errorf("missing guest: %v", err)
	}
	if _, err := s.createThread(createReq{Project: pid, Prompt: "x", Guest: "rv-mac-0123456789ab"}); err != nil {
		t.Errorf("macos guest in a macos zone: %v", err)
	}
}

func TestProjectZoneUpdate(t *testing.T) {
	s, _ := zonedServer(t)
	pid := projectIDFor("https://github.com/acme/app.git")
	patch := func(body string) (*httptest.ResponseRecorder, project) {
		r := httptest.NewRequest("PATCH", "/api/projects/"+pid, strings.NewReader(body))
		r.SetPathValue("id", pid)
		w := httptest.NewRecorder()
		s.handleProjectUpdate(w, r)
		var p project
		json.Unmarshal(w.Body.Bytes(), &p)
		return w, p
	}
	if w, p := patch(`{"zone":["Fly","container:docker","fly"]}`); w.Code != 200 || !slices.Equal(p.Zone, []string{"container:docker", "fly"}) {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	// Other settings leave it alone.
	if w, p := patch(`{"notes":"hi"}`); w.Code != 200 || !slices.Equal(p.Zone, []string{"container:docker", "fly"}) {
		t.Errorf("notes: %d %s", w.Code, w.Body)
	}
	if w, _ := patch(`{"zone":["vmware"]}`); w.Code != 400 || !strings.Contains(w.Body.String(), `unknown guest type \"vmware\"`) {
		t.Errorf("bad type: %d %s", w.Code, w.Body)
	}
	if s.projects[pid].Zone == nil {
		t.Error("a refused update changed the zone")
	}
	if w, p := patch(`{"zone":[]}`); w.Code != 200 || p.Zone != nil {
		t.Errorf("clear: %d %s", w.Code, w.Body)
	}
	// The zone is saved with the project.
	patch(`{"zone":["macos"]}`)
	if err := s.loadProjects(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.projects[pid].Zone, []string{"macos"}) {
		t.Errorf("reloaded zone: %v", s.projects[pid].Zone)
	}
	// A local-directory project needs a runtime that can take a copy of it.
	if _, err := projectZoneFor(&project{ID: "d", Dir: "/x"}, []string{"fly", "railway"}); err == nil {
		t.Error("dir project zoned to the cloud only")
	}
}
