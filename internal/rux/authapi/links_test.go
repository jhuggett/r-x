package authapi

import "testing"

func TestFindLinks(t *testing.T) {
	s := `Done: [fix the login bug](rux:thread/t-fix01 "pushed fix/login, tests pass"). See also [the api manager](rux:project/api), [a doc](https://x.dev) and [tests](rux:thread/t-fix01/tests).`
	ls := FindLinks(s)
	if len(ls) != 3 {
		t.Fatalf("%d links: %+v", len(ls), ls)
	}
	want := []LinkSpan{
		{Text: "fix the login bug", Ref: "thread/t-fix01", Quote: "pushed fix/login, tests pass"},
		{Text: "the api manager", Ref: "project/api"},
		{Text: "tests", Ref: "thread/t-fix01/tests"},
	}
	for i, w := range want {
		g := ls[i]
		if g.Text != w.Text || g.Ref != w.Ref || g.Quote != w.Quote {
			t.Errorf("link %d: %+v, want %+v", i, g, w)
		}
		if s[g.Start] != '[' || s[g.End-1] != ')' {
			t.Errorf("link %d spans %q", i, s[g.Start:g.End])
		}
	}
	if got := StripLinks(s); got != "Done: fix the login bug. See also the api manager, [a doc](https://x.dev) and tests." {
		t.Errorf("StripLinks: %q", got)
	}
}

func TestLinkRef(t *testing.T) {
	for _, c := range []struct{ ref, kind, a, b string }{
		{"lead", "lead", "", ""}, {"rux:lead", "lead", "", ""},
		{"project/acme/api", "project", "acme/api", ""},
		{"thread/abc", "thread", "abc", ""}, {"rux:thread/abc/sub1", "thread", "abc", "sub1"},
		{"abc", "", "abc", ""},
	} {
		k, a, b := LinkRef(c.ref)
		if k != c.kind || a != c.a || b != c.b {
			t.Errorf("%q: %q %q %q", c.ref, k, a, b)
		}
	}
	if ThreadLink("a", "") != "thread/a" || ThreadLink("a", "b") != "thread/a/b" {
		t.Error("ThreadLink")
	}
}
