package rux

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rex-agents/r-x/internal/rux/authapi"
	"github.com/rex-agents/r-x/internal/rux/authtui"
)

func samplePack() (authapi.Pack, []authtui.Project) {
	th := func(id, title, project, kind, parent string) authapi.ThreadSummary {
		return authapi.ThreadSummary{ID: id, Title: title, Project: project, Kind: kind, Parent: parent, Status: "idle", Guest: "rv-" + id}
	}
	return authapi.Pack{Authorities: []authapi.AuthorityInfo{
			{Name: "mac", Local: true, URL: "http://127.0.0.1:7700", Threads: []authapi.ThreadSummary{
				th("w2", "fix login", "p-web", "", "m1"),
				th("s1", "write tests", "p-web", "", "w2"),
				th("m1", "manager", "p-web", "manager", ""),
				th("l1", "lead", "", "lead", ""),
				th("h1", "by hand", "p-api", "", ""),
				{ID: "old", Title: "old", Project: "p-api", Status: "archived", Archived: true},
				th("x1", "scratch work", "", "", ""),
			}},
			{Name: "nuc", URL: "http://nuc.tail1.ts.net:7700", Threads: []authapi.ThreadSummary{
				th("s2", "nested", "p-web", "", "s1"),
				{ID: "hh", Title: "on the host", Project: "p-api", Status: "running", Placement: authapi.Placement{Local: true}},
			}},
		}}, []authtui.Project{
			{ID: "p-web", Name: "web"}, {ID: "p-api", Name: "api"},
		}
}

func TestPackAgentsOrderAndKinds(t *testing.T) {
	pack, projects := samplePack()
	agents := packAgents(pack, projects, false)
	var got []string
	for _, a := range agents {
		got = append(got, a.ID+":"+a.Kind)
	}
	want := []string{"l1:lead", "h1:worker", "hh:worker", "m1:manager", "w2:worker", "s1:subagent", "s2:subagent", "x1:worker"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("agents\n got %v\nwant %v", got, want)
	}
	byID := map[string]openAgent{}
	for _, a := range agents {
		byID[a.ID] = a
	}
	if a := byID["s2"]; a.Authority != "nuc" || a.Project != "web" || a.Guest != "rv-s2" {
		t.Errorf("s2 %+v", a)
	}
	if !byID["hh"].Host {
		t.Error("a host thread isn't marked")
	}
	if all := packAgents(pack, projects, true); len(all) != len(agents)+1 {
		t.Errorf("archived: %d agents", len(all))
	}
}

func TestNativeThreadID(t *testing.T) {
	ts := []threadView{
		{threadMeta: threadMeta{ID: "l1", Kind: "lead", Status: "idle"}},
		{threadMeta: threadMeta{ID: "m0", Kind: "manager", Project: "p-web", Status: "destroyed"}},
		{threadMeta: threadMeta{ID: "m1", Kind: "manager", Project: "p-web", Status: "idle"}},
	}
	for name, c := range map[string]struct {
		tg   authtui.Target
		want string
	}{
		"thread":    {authtui.Target{Thread: "w2"}, "w2"},
		"sub-agent": {authtui.Target{Thread: "w2", Sub: "s1"}, "s1"},
		"lead":      {authtui.Target{Lead: true}, "l1"},
		"manager":   {authtui.Target{Project: "p-web"}, "m1"},
	} {
		if got, err := nativeThreadID(c.tg, ts); err != nil || got != c.want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	if _, err := nativeThreadID(authtui.Target{Project: "p-api", ProjectName: "api"}, ts); err == nil || !strings.Contains(err.Error(), "api has no manager yet") {
		t.Errorf("no manager: %v", err)
	}
	if _, err := nativeThreadID(authtui.Target{Lead: true}, nil); err == nil || !strings.Contains(err.Error(), "no lead yet") {
		t.Errorf("no lead: %v", err)
	}
}

func TestNativeArgv(t *testing.T) {
	attach := []string{"/home/u/.rux/bin/rux", "__attach", "--state", "/home/u/.rux/t1"}
	guest := authapi.NativeHandoff{Thread: "t1", Guest: "rv-web-0123456789ab", Authority: "mac", Attach: attach}
	got, err := nativeArgv(guest, true, "")
	if want := append([]string{"rox", "shell", "rv-web-0123456789ab", "--"}, attach...); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("guest here: %v %v", got, err)
	}
	guest.Authority = "nuc"
	got, _ = nativeArgv(guest, false, "http://nuc.tail1.ts.net:7700")
	if strings.Join(got[:5], " ") != "rox shell -S nuc rv-web-0123456789ab" {
		t.Errorf("guest elsewhere: %v", got)
	}
	host := authapi.NativeHandoff{Thread: "t2", Backend: "local", Authority: "mac", Attach: []string{"/opt/rux", "__attach", "--state", "/a b"}}
	if got, _ := nativeArgv(host, true, ""); !reflect.DeepEqual(got, host.Attach) {
		t.Errorf("host here: %v", got)
	}
	got, err = nativeArgv(host, false, "http://nuc.tail1.ts.net:7700")
	if err != nil || strings.Join(got, " ") != `ssh -t nuc.tail1.ts.net -- '/opt/rux' '__attach' '--state' '/a b'` {
		t.Errorf("host elsewhere: %v %v", got, err)
	}
	if _, err := nativeArgv(host, false, "http://127.0.0.1:7700"); err == nil {
		t.Error("ssh to a loopback address")
	}
	if _, err := nativeArgv(authapi.NativeHandoff{Thread: "t3", Attach: attach}, true, ""); err == nil {
		t.Error("a guest thread with no guest")
	}
}

func TestAttachIsLocal(t *testing.T) {
	pack, _ := samplePack()
	if !attachIsLocal(pack, "http://127.0.0.1:7700", "mac") || attachIsLocal(pack, "http://127.0.0.1:7700", "nuc") {
		t.Error("local authority")
	}
	if attachIsLocal(pack, "http://mac.tail1.ts.net:7700", "mac") {
		t.Error("an authority reached over the network isn't this machine")
	}
}

func TestPaneArgsAndAgentArgv(t *testing.T) {
	argv := agentArgv("/opt/rux", "t1", true, true, "http://127.0.0.1:7700")
	if got := strings.Join(argv, " "); got != "/opt/rux agent t1 --native --force --authority http://127.0.0.1:7700" {
		t.Errorf("argv %s", got)
	}
	if got := strings.Join(agentArgv("", "web", false, true, ""), " "); got != "rux agent web" {
		t.Errorf("view argv %s", got)
	}
	if got := strings.Join(paneArgs("block:1", "right", "t1 · native", argv[:4]), " "); got != "split -b block:1 --split=right --label t1 · native --json -- /opt/rux agent t1 --native" {
		t.Errorf("split: %s", got)
	}
	if got := paneArgs("", "right", "x", argv); got[0] != "run" {
		t.Errorf("outside Rex: %v", got)
	}
}
