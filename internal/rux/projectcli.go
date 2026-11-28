package rux

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/rex-agents/r-x/internal/rux/transcript"
)

const projectUsage = `usage: rux project ls                            the authority's projects and their zones
       rux project zone [PROJECT]               the guest types PROJECT's threads may run on
       rux project zone [PROJECT] TYPE...       zone PROJECT to these types (replacing its zone)
       rux project zone [PROJECT] --clear       unzone it: threads run on any type again
       rux project zone [PROJECT] --json        the project as JSON (GET /api/projects/ID)

PROJECT is a project id (rux project ls); the default is this checkout's, from its origin remote.
TYPE is one of: macos, linux (Tart VMs), container (any engine), container:apple,
container:docker, container:podman, fly or railway. Threads already running keep their guests.
A zoned project's threads that don't name a runtime get the first type the zone allows.
`

// runProject is `rux project`. It talks to the authority on this machine: a project's zone is
// the user's to set, so agents in threads can't change it.
func runProject(args []string) {
	usage := func() {
		fmt.Fprint(os.Stderr, projectUsage)
		os.Exit(2)
	}
	if len(args) == 0 {
		usage()
	}
	switch args[0] {
	case "ls", "list":
		var ps []project
		projectCall("GET", "/api/projects", nil, &ps)
		for _, p := range ps {
			if p.Archived {
				continue
			}
			fmt.Printf("%-32s %-28s %s\n", p.ID, p.Name, transcript.StDim.Render(zoneText(p.Zone)))
		}
	case "zone":
		projectZoneCmd(args[1:], usage)
	case "-h", "--help", "help":
		fmt.Print(projectUsage)
	default:
		usage()
	}
}

func projectZoneCmd(args []string, usage func()) {
	var clear, asJSON bool
	var pos []string
	for _, a := range args {
		switch a {
		case "--clear":
			clear = true
		case "--json":
			asJSON = true
		case "-h", "--help":
			fmt.Print(projectUsage)
			os.Exit(0)
		default:
			if strings.HasPrefix(a, "-") {
				usage()
			}
			pos = append(pos, a)
		}
	}
	// The first argument is the project when it names one; otherwise every argument is a type.
	var ps []project
	projectCall("GET", "/api/projects", nil, &ps)
	id := ""
	if len(pos) > 0 {
		for _, p := range ps {
			if p.ID == pos[0] {
				id, pos = p.ID, pos[1:]
				break
			}
		}
	}
	if id == "" {
		if len(pos) > 0 {
			if _, err := parseZone(pos[:1]); err != nil {
				fail("rux project zone: there's no project %q, and it isn't a guest type (rux project ls lists projects)", pos[0])
			}
		}
		if id = checkoutProject(); id == "" {
			fail("rux project zone: name a project (rux project ls); this directory has no origin remote to pick one from")
		}
		if !slices.ContainsFunc(ps, func(p project) bool { return p.ID == id }) {
			fail("rux project zone: this checkout's project, %s, isn't on the authority yet (rux project ls lists those that are)", id)
		}
	}
	if clear && len(pos) > 0 {
		fail("rux project zone: give types or --clear, not both")
	}
	path := "/api/projects/" + url.PathEscape(id)
	var p project
	if clear || len(pos) > 0 {
		zone, err := parseZone(pos)
		if err != nil {
			fail("rux project zone: %v", err)
		}
		if zone == nil {
			zone = []string{}
		}
		projectCall("PATCH", path, map[string]any{"zone": zone}, &p)
	} else {
		projectCall("GET", path, nil, &p)
	}
	if asJSON {
		b, _ := json.MarshalIndent(p, "", "  ")
		fmt.Println(string(b))
		return
	}
	mark := ""
	if clear || len(pos) > 0 {
		mark = transcript.StAccent.Render("◆") + " "
	}
	fmt.Printf("%s%s: %s\n", mark, p.ID, zoneText(p.Zone))
}

func zoneText(zone []string) string {
	if len(zone) == 0 {
		return "unzoned (any guest type)"
	}
	return "zoned to " + strings.Join(zone, ", ")
}

// checkoutProject is the project id for this directory's origin remote, or "".
func checkoutProject() string {
	out, err := exec.Command("git", "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	repo, err := normalizeRepo(strings.TrimSpace(string(out)))
	if err != nil {
		return ""
	}
	return projectIDFor(repo)
}

func projectCall(method, path string, in, out any) {
	if _, _, _, inThread := guestSettingsBase(); inThread {
		fail("rux project: a project's zone is set on the authority's machine or in the app, not from a thread")
	}
	if err := callAuthority(method, path, in, out); err != nil {
		fail("rux project: %v", err)
	}
}
