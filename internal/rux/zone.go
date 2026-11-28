package rux

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"
)

// A project's zone limits the kinds of guest its threads run on. Each kind is a rox runtime,
// and for containers the engine that runs them:
//
//	macos, linux            Tart VMs (on a Mac)
//	container:apple         Apple's container CLI (rox's engine "container")
//	container:docker        Docker
//	container:podman        Podman
//	container               a container on any engine
//	fly, railway            cloud guests, over Tailscale
//
// An empty zone allows every kind, which is how projects behave without one. New threads,
// the manager's start_thread, and existing guests a thread is attached to are all checked
// against it; a thread that doesn't name a runtime gets the first one the zone allows.

// zoneEngines are rox's container engines (rox.Engines), by the name a zone gives them.
var zoneEngines = []struct{ zone, rox string }{{"apple", "container"}, {"docker", "docker"}, {"podman", "podman"}}

// guestKinds is every kind of guest, in the order a zoned project's default is picked from:
// local containers first, then Tart VMs, then the cloud.
var guestKinds = []string{"container:apple", "container:docker", "container:podman", "linux", "macos", "fly", "railway"}

// zoneValues is what a zone may list, for messages.
const zoneValues = "macos, linux, container, container:apple, container:docker, container:podman, fly or railway"

// parseZone checks and normalizes a zone: lower case, no duplicates, in guestKinds' order,
// with "container" standing for every engine. Values may also be comma-separated.
func parseZone(values []string) ([]string, error) {
	seen := map[string]bool{}
	for _, v := range values {
		for _, f := range strings.Split(v, ",") {
			f = strings.ToLower(strings.TrimSpace(f))
			if f == "" {
				continue
			}
			if rt, eng, ok := strings.Cut(f, ":"); ok && rt == "container" && eng == "container" {
				f = "container:apple" // rox's own name for Apple's engine
			}
			if f != "container" && !slices.Contains(guestKinds, f) {
				return nil, fmt.Errorf("unknown guest type %q: use %s", f, zoneValues)
			}
			seen[f] = true
		}
	}
	var out []string
	if seen["container"] {
		out = append(out, "container")
	}
	for _, k := range guestKinds {
		if seen[k] && !(seen["container"] && strings.HasPrefix(k, "container:")) {
			out = append(out, k)
		}
	}
	return out, nil
}

// zoneKinds expands a zone to the guest kinds it allows; nil means all of them.
func zoneKinds(zone []string) map[string]bool {
	if len(zone) == 0 {
		return nil
	}
	out := map[string]bool{}
	for _, z := range zone {
		if z == "container" {
			for _, e := range zoneEngines {
				out["container:"+e.zone] = true
			}
		} else {
			out[z] = true
		}
	}
	return out
}

// intersectZones is the zone both a and b allow; an empty one allows everything. ok is false
// when both are set and share nothing.
func intersectZones(a, b []string) (zone []string, ok bool) {
	if len(a) == 0 {
		return b, true
	}
	if len(b) == 0 {
		return a, true
	}
	ka, kb := zoneKinds(a), zoneKinds(b)
	for _, k := range guestKinds {
		if ka[k] && kb[k] {
			zone = append(zone, k)
		}
	}
	if zoneAllows(a, "container") && zoneAllows(b, "container") {
		zone = append(zone, "container") // both allow every engine, so keep rox's default
	}
	zone, _ = parseZone(zone)
	return zone, len(zone) > 0
}

// guestKind names the kind of a guest from rox's backend and engine ("" when rox didn't say).
func guestKind(backend, engine string) string {
	if backend != "container" {
		return backend
	}
	for _, e := range zoneEngines {
		if engine == e.rox || engine == e.zone {
			return "container:" + e.zone
		}
	}
	return "container"
}

// zoneAllows reports whether zone allows a guest of kind. A container whose engine isn't
// known is only allowed when every engine is.
func zoneAllows(zone []string, kind string) bool {
	ks := zoneKinds(zone)
	if ks == nil {
		return true
	}
	if kind == "container" {
		for _, e := range zoneEngines {
			if !ks["container:"+e.zone] {
				return false
			}
		}
		return true
	}
	return ks[kind]
}

// hostEngine is rox's default container engine on this machine (rox.DefaultEngine), by its zone name.
func hostEngine() string {
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		return "apple"
	}
	return "docker"
}

// zoneRuntime picks the runtime and container engine for a new guest. want is the request's
// runtime: "", a rox runtime, or container:ENGINE. It returns rox up's runtime and, for a
// container, the engine to pass rox up --engine ("" leaves it to rox's config, which only an
// unzoned project or a zone allowing every engine does). A runtime the zone doesn't allow
// is an error that names the zone.
func zoneRuntime(zone []string, want, projectID string) (rt, engine string, err error) {
	want = strings.ToLower(strings.TrimSpace(want))
	rt, eng, _ := strings.Cut(want, ":")
	if rt == "" {
		rt = "container"
	}
	if !runtimes[rt] || eng != "" && rt != "container" {
		return "", "", &reqError{400, "runtime must be container, container:apple, container:docker, container:podman, linux, macos, fly or railway"}
	}
	if eng != "" {
		kind := guestKind("container", eng)
		if kind == "container" {
			return "", "", &reqError{400, fmt.Sprintf("unknown container engine %q: use apple, docker or podman", eng)}
		}
		eng = strings.TrimPrefix(kind, "container:")
	}
	ks := zoneKinds(zone)
	roxEngine := func(z string) string {
		for _, e := range zoneEngines {
			if e.zone == z {
				return e.rox
			}
		}
		return ""
	}
	if ks == nil {
		return rt, roxEngine(eng), nil
	}
	notAllowed := func(what string) error {
		return &reqError{400, fmt.Sprintf("project %s is zoned to %s, so its threads can't run on %s", projectID, strings.Join(zone, ", "), what)}
	}
	switch {
	case want == "":
		// No runtime asked for: a container on the host's engine if the zone allows it, else
		// the first kind it does.
		if zoneAllows(zone, "container") {
			return "container", "", nil
		}
		if ks["container:"+hostEngine()] {
			return "container", roxEngine(hostEngine()), nil
		}
		for _, k := range guestKinds {
			if ks[k] {
				rt, eng, _ := strings.Cut(k, ":")
				return rt, roxEngine(eng), nil
			}
		}
	case rt == "container" && eng == "":
		// A container on whichever engine the zone allows, the host's first.
		if zoneAllows(zone, "container") {
			return "container", "", nil
		}
		if ks["container:"+hostEngine()] {
			return "container", roxEngine(hostEngine()), nil
		}
		for _, e := range zoneEngines {
			if ks["container:"+e.zone] {
				return "container", e.rox, nil
			}
		}
		return "", "", notAllowed("containers")
	case rt == "container":
		if !ks["container:"+eng] {
			return "", "", notAllowed("container:" + eng)
		}
		return "container", roxEngine(eng), nil
	case !ks[rt]:
		return "", "", notAllowed(rt)
	}
	return rt, "", nil
}

// zoneHostOS is the OS an authority must run for a zone, when every kind it allows needs a
// Mac (Tart VMs and Apple's container); "" when any host will do.
func zoneHostOS(zone []string) string {
	ks := zoneKinds(zone)
	if ks == nil {
		return ""
	}
	for k := range ks {
		if k != "macos" && k != "linux" && k != "container:apple" {
			return ""
		}
	}
	return "darwin"
}

// projectZone is a project's zone, or nil for an unknown or unzoned project.
func (s *server) projectZone(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.projects[id]; p != nil {
		return slices.Clone(p.Zone)
	}
	return nil
}

// inspectGuestKind asks rox what kind an existing guest is.
var inspectGuestKind = func(roxBin, name string) (string, error) {
	var record struct {
		Backend string `json:"backend"`
		Engine  string `json:"engine"`
	}
	if err := runJSON(30*time.Second, &record, roxBin, "inspect", name, "--json"); err != nil {
		return "", err
	}
	return guestKind(record.Backend, record.Engine), nil
}

// checkGuestZone refuses an existing guest whose kind the zone doesn't allow.
func (s *server) checkGuestZone(zone []string, guest, projectID string) error {
	if len(zone) == 0 {
		return nil
	}
	kind, err := inspectGuestKind(s.roxBin, guest)
	if err != nil {
		return &reqError{400, fmt.Sprintf("couldn't check guest %s against project %s's zone: %v", guest, projectID, err)}
	}
	if !zoneAllows(zone, kind) {
		return &reqError{400, fmt.Sprintf("project %s is zoned to %s, and guest %s is %s", projectID, strings.Join(zone, ", "), guest, kind)}
	}
	return nil
}

// projectZoneFor checks a zone for project p: its values, and that a local-directory project
// keeps a runtime that can take a copy of the checkout.
func projectZoneFor(p *project, values []string) ([]string, error) {
	zone, err := parseZone(values)
	if err != nil {
		return nil, err
	}
	if p.Dir != "" && len(zone) > 0 && !slices.ContainsFunc(zone, func(k string) bool { return !remoteRuntime(k) }) {
		return nil, fmt.Errorf("project %s is a local directory, which fly and railway guests can't take a copy of; zone it to a local runtime too", p.ID)
	}
	return zone, nil
}
