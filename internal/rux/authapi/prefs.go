package authapi

import "fmt"

// Prefs are the authority's display preferences, shared by the web app and the terminal UI the
// way the theme is. They're kept by the authority in ~/.rux/prefs.json.
//
//	GET /api/prefs   Prefs
//	PUT /api/prefs   PrefsUpdate; answers Prefs
//
// A change is also sent on the pack feed as a "prefs" event carrying the new Prefs.
type Prefs struct {
	// Tree is how the WORK tree is drawn: TreeAll (every branch open) or TreeFocused (only the
	// selected branch's children; other branches show a count of what's hidden).
	Tree string `json:"tree"`
	// View is what the list shows: ViewDaily (today's lead, today's projects and threads, and
	// earlier days one row each) or ViewAll (the lead, every project and every thread, all time).
	View string `json:"view"`
}

// PrefsUpdate is the body of PUT /api/prefs. Empty fields are left as they are.
type PrefsUpdate struct {
	Tree string `json:"tree,omitempty"`
	View string `json:"view,omitempty"`
}

// The tree rendering modes.
const (
	TreeAll     = "all"
	TreeFocused = "focused"
)

// TreeModes lists the tree rendering modes, the default first.
var TreeModes = []string{TreeAll, TreeFocused}

// The list's views.
const (
	ViewDaily = "daily"
	ViewAll   = "all"
)

// Views lists the list's views, the default first.
var Views = []string{ViewDaily, ViewAll}

// DefaultPrefs are an authority's preferences until someone changes them.
func DefaultPrefs() Prefs { return Prefs{Tree: TreeAll, View: ViewDaily} }

// Normalize fills in defaults for unknown or missing values.
func (p Prefs) Normalize() Prefs {
	if p.Tree != TreeFocused {
		p.Tree = TreeAll
	}
	if p.View != ViewAll {
		p.View = ViewDaily
	}
	return p
}

// Apply returns p changed by u, or why u can't apply.
func (p Prefs) Apply(u PrefsUpdate) (Prefs, error) {
	out := p.Normalize()
	if u.Tree != "" {
		if u.Tree != TreeAll && u.Tree != TreeFocused {
			return p, fmt.Errorf("tree is %q or %q, not %q", TreeAll, TreeFocused, u.Tree)
		}
		out.Tree = u.Tree
	}
	if u.View != "" {
		if u.View != ViewDaily && u.View != ViewAll {
			return p, fmt.Errorf("view is %q or %q, not %q", ViewDaily, ViewAll, u.View)
		}
		out.View = u.View
	}
	return out, nil
}
