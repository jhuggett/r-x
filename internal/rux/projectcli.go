package rux

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/rex-agents/r-x/internal/rux/authapi"
	"github.com/rex-agents/r-x/internal/rux/transcript"
)

const projectUsage = `usage: rux project ls                            the authority's projects and their zones
       rux project zone [PROJECT]               the guest types PROJECT's threads may run on
       rux project zone [PROJECT] TYPE...       zone PROJECT to these types (replacing its zone)
       rux project zone [PROJECT] --clear       unzone it: threads run on any type again
       rux project zone [PROJECT] --json        the project as JSON (GET /api/projects/ID)

PROJECT is a project id (rux project ls); the default is this checkout's, from its origin remote.
TYPE is one of: macos, linux (Tart VMs), container (any engine), container:apple,
container:docker, container:podman, fly, railway, or host: no guest, the thread runs unsandboxed
on the authority's machine (placement.local). host is off unless a zone lists it, unzoned too.
Threads that don't name a runtime get one the zone allows and their authority can run (rux
authority caps). Threads already running keep their guests; those outside a new zone are
flagged, and listed here.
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
		var ps []projectView
		projectCall("GET", "/api/projects", nil, &ps)
		for _, p := range ps {
			if p.Archived {
				continue
			}
			flag := ""
			if n := len(p.Flagged); n > 0 {
				flag = transcript.StAccent.Render(fmt.Sprintf("  ⚑ %d outside the zone", n))
			}
			fmt.Printf("%-32s %-28s %s%s\n", p.ID, p.Name, transcript.StDim.Render(zoneText(p.Zone)), flag)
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
	var p projectView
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
	for _, f := range p.Flagged {
		fmt.Printf("  %s %s  %s  %s\n", transcript.StAccent.Render("⚑"), f.ID, f.Title, transcript.StDim.Render(f.Flag))
	}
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

// authorityCaps is `rux authority caps`: the guest types this authority can run, and why not the rest.
func authorityCaps(args []string) {
	var refresh, asJSON bool
	for _, a := range args {
		switch a {
		case "--refresh":
			refresh = true
		case "--json":
			asJSON = true
		default:
			fmt.Fprint(os.Stderr, authorityUsage)
			os.Exit(2)
		}
	}
	var c authapi.Capabilities
	method := "GET"
	if refresh {
		method = "POST"
	}
	if err := callAuthority(method, "/api/capabilities", nil, &c); err != nil {
		fail("rux authority caps: %v", err)
	}
	if asJSON {
		b, _ := json.MarshalIndent(c, "", "  ")
		fmt.Println(string(b))
		return
	}
	if c.Checked == "" {
		fmt.Printf("%s hasn't finished checking yet; try again in a moment, or with --refresh\n", c.Authority)
		return
	}
	fmt.Printf("%s can run (checked %s):\n", transcript.StBold.Render(c.Authority), c.Checked)
	for _, k := range allKinds {
		if slices.Contains(c.Kinds, k) {
			fmt.Printf("  %s %s\n", transcript.StAccent.Render("✓"), k)
		} else {
			fmt.Printf("  %s %-17s %s\n", transcript.StDim.Render("·"), k, transcript.StDim.Render(c.Missing[k]))
		}
	}
}
