package rux

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rex-agents/r-x/internal/contract"
	"github.com/rex-agents/r-x/internal/rux/authapi"
)

// roxGuest is an existing guest for the "where" step and the monitor.
type roxGuest struct {
	Name     string `json:"name"`
	Backend  string `json:"backend"`
	Phase    string `json:"phase"`
	Projects string `json:"projects"`
	Tailnet  string `json:"tailnet"`
	// Funnels are public (rox funnel); Serves reach only the tailnet (rox serve).
	Funnels []contract.FunnelEntry `json:"funnels"`
	Serves  []contract.FunnelEntry `json:"serves"`
}

func listRoxGuests() ([]roxGuest, error) {
	var out struct {
		Guests []roxGuest `json:"guests"`
	}
	err := runJSON(30*time.Second, &out, "rox", "ls", "--json", "--all-projects")
	return out.Guests, err
}

// exposed lists the guest's serves, then its funnels, for the monitor.
func (g roxGuest) exposed() []authapi.Exposure {
	var out []authapi.Exposure
	for _, list := range []struct {
		access  string
		entries []contract.FunnelEntry
	}{{"tailnet", g.Serves}, {"public", g.Funnels}} {
		for _, e := range list.entries {
			out = append(out, exposureOf(e, list.access))
		}
	}
	return out
}

// exposureOf fills in the HTTPS port and path from the URL when an older rox left them out.
func exposureOf(e contract.FunnelEntry, access string) authapi.Exposure {
	x := authapi.Exposure{Port: e.Port, HTTPS: e.HTTPS, Path: e.Path, URL: e.URL, Access: access}
	if u, err := url.Parse(e.URL); err == nil && u.Host != "" {
		if x.HTTPS == 0 {
			x.HTTPS = 443
			if p, err := strconv.Atoi(u.Port()); err == nil {
				x.HTTPS = p
			}
		}
		if x.Path == "" {
			x.Path = cmpOr(u.Path, "/")
		}
	}
	x.Path = cmpOr(strings.TrimSpace(x.Path), "/")
	return x
}
