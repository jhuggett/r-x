package chatview

import (
	"strings"

	"github.com/rex-agents/r-x/internal/harness"
	"github.com/rex-agents/r-x/internal/rux/transcript"
)

// Agent links in the conversation: ctrl+g walks the cards (newest first), enter opens the focused
// one, esc lets go; a click opens one too. Opening is the host's (Action OpenLink), and so is
// going back.

// Links is the agent links the transcript shows, in order.
func (v *View) Links() []transcript.Link { return v.Tr.Found }

// LinkSel is the focused link, -1 for none.
func (v *View) LinkSel() int { return v.linkSel }

// Highlight marks the message that contains quote (the excerpt a link pointed at) and scrolls to
// it, once the conversation shown next has entries.
func (v *View) Highlight(quote string) {
	v.quote = strings.TrimSpace(quote)
	v.refresh()
}

// cycleLink focuses the link before the focused one, from the newest, and scrolls to it.
func (v *View) cycleLink() {
	n := len(v.Tr.Found)
	if n == 0 {
		v.Flash = "No agent links in this conversation"
		return
	}
	if v.linkSel < 0 || v.linkSel >= n {
		v.linkSel = n - 1
	} else {
		v.linkSel = (v.linkSel - 1 + n) % n
	}
	v.Follow = false
	v.refresh()
	l := v.Tr.Found[v.linkSel]
	if l.Line < v.VP.YOffset || l.Line+4 > v.VP.YOffset+v.VP.Height {
		v.VP.SetYOffset(max(l.Line-2, 0))
	}
}

// linkLabel is a link as the palette lists it: "worker · fix the login bug".
func (v *View) linkLabel(l transcript.Link) string {
	kind, title := "agent", l.Text
	if v.c.Links != nil {
		if info, ok := v.c.Links(l.Ref); ok {
			kind = cmpOr(info.Kind, kind)
			title = cmpOr(title, info.Title)
		}
	}
	return kind + " · " + cmpOr(title, l.Ref)
}

// findQuote is the last entry whose text contains quote (ignoring case and spacing), else -1.
func findQuote(es []harness.Entry, quote string) int {
	md := strings.NewReplacer("**", "", "__", "", "`", "")
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(md.Replace(s)), " ")) }
	q := norm(quote)
	if len(q) > 80 {
		q = q[:80]
	}
	if q == "" {
		return -1
	}
	for i := len(es) - 1; i >= 0; i-- {
		if k := es[i].Kind; (k == "text" || k == "user") && strings.Contains(norm(es[i].Text), q) {
			return i
		}
	}
	return -1
}

// FocusLink focuses link i (as on the way back to the conversation it was opened from) and
// scrolls to it; out of range lets go.
func (v *View) FocusLink(i int) {
	v.linkSel = -1
	v.refresh()
	if i < 0 || i >= len(v.Tr.Found) {
		return
	}
	v.linkSel = i
	v.Follow = false
	v.refresh()
	v.VP.SetYOffset(max(v.Tr.Found[i].Line-2, 0))
}
