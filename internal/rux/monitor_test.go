package rux

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rex-agents/r-x/internal/rux/authapi"
	"github.com/rex-agents/r-x/internal/rux/uispec"
)

func TestParseUsage(t *testing.T) {
	u := parseUsage([]byte(`{"five_hour":{"utilization":23,"resets_at":"2026-11-28T20:00:00Z"},"seven_day":{"utilization":61.5,"resets_at":"2026-12-01T00:00:00Z"},"seven_day_opus":null,"extra":{"x":1}}`))
	if len(u.Windows) != 2 || u.Windows[0].Name != "5-hour" || u.Windows[0].Utilization != 23 || u.Windows[1].Name != "weekly" || u.Windows[1].ResetsAt.IsZero() {
		t.Fatalf("%+v", u)
	}
	if u := parseUsage([]byte(`{}`)); u.Note == "" {
		t.Fatal("no windows should say so")
	}
}

// The dashboard is a valid spec with every section, built from the samples and the pack.
func TestMonitorSpec(t *testing.T) {
	s, _, _ := testServer(t)
	now := time.Now()
	p := authapi.Pack{Leader: "mac", Authorities: []authapi.AuthorityInfo{{Name: "mac", Status: "up",
		Host:   authapi.HostInfo{OS: "darwin", CPUs: 10, Mem: 32 << 30, MemUsed: 16 << 30, Disk: 460 << 30, DiskFree: 2 << 30, Load: 2.5, GuestsMax: 6, GuestsUsed: 1, Caps: []string{"container:apple", "macos", "host"}},
		Guests: []authapi.GuestInfo{{Name: "g1", Phase: "running", CPU: 40, MemBytes: 1 << 30, Thread: "t1"}}}},
		Clients: []authapi.ClientInfo{{ID: "c1", Kind: "web", Device: "phone", Authority: "mac", LastSeen: now.UTC().Format(time.RFC3339)}}}
	for i := 0; i < 5; i++ {
		s.mon.record(p, now.Add(time.Duration(i-5)*time.Minute))
	}
	s.SetPackSource(staticPack{p})
	raw, err := s.monitorSpec(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	d, err := uispec.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]int{}
	for _, e := range d.Elements {
		types[e.Type]++
	}
	for _, want := range []string{"Stat", "Card", "Graph", "Chart", "Meter", "Table"} {
		if types[want] == 0 {
			t.Errorf("no %s in the dashboard", want)
		}
	}
	b, _ := json.Marshal(d.Elements)
	if !strings.Contains(string(b), `"tone":"error"`) {
		t.Errorf("a nearly full disk isn't flagged")
	}
	for _, want := range []string{"phone", "Claude subscription", "Connections", "guest slots", "g1", "can run", "container:apple", "macos", "disk free", "disk %", "2 GB free of 460 GB · nearly full"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
}

type staticPack struct{ p authapi.Pack }

func (sp staticPack) Pack(context.Context) (authapi.Pack, error) { return sp.p, nil }
func (sp staticPack) Subscribe(context.Context) (<-chan authapi.PackEvent, error) {
	return make(chan authapi.PackEvent), nil
}
func (sp staticPack) Threads(context.Context, string) ([]authapi.ThreadSummary, error) {
	return nil, nil
}
