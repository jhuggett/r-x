package authapi

import (
	"regexp"
	"strings"
)

// Agent links: a parent agent points the user at a child's conversation. In text an agent writes
// a markdown link whose target is rux:REF,
//
//	[what the worker did](rux:thread/k3f9a2 "the excerpt it points at")
//
// and the web app and the TUI draw it as a card: the agent's kind, title, project, live status,
// the quote (the link's optional title) and its last activity, with "open ›". A rux ui
// AgentLink element ({ref, title?, summary?}) is the same card inside a spec. REF is:
//
//	lead                today's lead
//	project/PROJECT     a project's manager (by id, name or repo)
//	thread/THREAD       a thread (id, id prefix or title)
//	thread/THREAD/SUB   a thread's sub-agent (id, id prefix or name)
//	anything else       what `rux agent REF` would open
//
// GET /api/links?ref=REF[&ref=...] resolves them.

// AgentLink is a resolved link: what the card shows and what opening it opens.
type AgentLink struct {
	Ref string `json:"ref"`
	// State is ok, archived (the thread or project is archived) or missing (nothing matches).
	State string `json:"state"`
	// Kind is lead, manager, worker or sub-agent.
	Kind string `json:"kind,omitempty"`
	// Thread is the conversation to open (empty for a manager that hasn't started); Sub a
	// sub-agent of it, which opens read-only.
	Thread      string `json:"thread,omitempty"`
	Sub         string `json:"sub,omitempty"`
	Title       string `json:"title,omitempty"`
	Project     string `json:"project,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
	Status      string `json:"status,omitempty"`
	Updated     string `json:"updated,omitempty"` // RFC 3339
	// Error says why it's missing (no match, or several).
	Error string `json:"error,omitempty"`
}

// Link states.
const (
	LinkOK       = "ok"
	LinkArchived = "archived"
	LinkMissing  = "missing"
)

// LinkScheme starts an agent link's target.
const LinkScheme = "rux:"

// LinkSpan is an agent link found in markdown: s[Start:End] is the whole [text](rux:REF "quote").
type LinkSpan struct {
	Start, End int
	Text, Ref  string
	Quote      string
}

var linkRE = regexp.MustCompile(`\[([^\]\n]+)\]\(rux:([^\s)]+)(?:\s+"([^"\n]*)")?\)`)

// FindLinks returns the agent links in markdown s, in order. Ordinary links aren't matched.
func FindLinks(s string) []LinkSpan {
	var out []LinkSpan
	for _, m := range linkRE.FindAllStringSubmatchIndex(s, -1) {
		l := LinkSpan{Start: m[0], End: m[1], Text: s[m[2]:m[3]], Ref: strings.TrimRight(s[m[4]:m[5]], ".,;")}
		if m[6] >= 0 {
			l.Quote = s[m[6]:m[7]]
		}
		out = append(out, l)
	}
	return out
}

// StripLinks replaces each agent link in s with its text, for renderers that draw the cards
// themselves: the URL would only be noise.
func StripLinks(s string) string {
	return linkRE.ReplaceAllString(s, "$1")
}

// LinkRef is a ref split into its form: kind is lead, project, thread or "" (a bare ref, as
// `rux agent` takes); a and b are its parts (b: a thread's sub-agent).
func LinkRef(ref string) (kind, a, b string) {
	ref = strings.TrimPrefix(strings.TrimSpace(ref), LinkScheme)
	if strings.EqualFold(ref, "lead") {
		return "lead", "", ""
	}
	if rest, ok := strings.CutPrefix(ref, "project/"); ok {
		return "project", rest, ""
	}
	if rest, ok := strings.CutPrefix(ref, "thread/"); ok {
		a, b, _ = strings.Cut(rest, "/")
		return "thread", a, b
	}
	return "", ref, ""
}

// ThreadLink is the ref of a thread, or of its sub-agent when sub isn't empty.
func ThreadLink(id, sub string) string {
	if sub != "" {
		return "thread/" + id + "/" + sub
	}
	return "thread/" + id
}
