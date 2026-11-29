package rux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// leadSleepServer: today is 2026-11-28; a past lead (yesterday's) and today's lead, both idle
// in rox guests, with status changes wired as they are in serve.
func leadSleepServer(t *testing.T) (*server, *thread, *thread, string) {
	t.Helper()
	s, _, _ := testServer(t)
	atZone(t, time.UTC, time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC))
	log := fakeRoxOK(t, s)
	past := addLeadThread(t, s, threadMeta{ID: "Lpast", Kind: "lead", Day: "2026-11-27", Created: dayNow().Add(-24 * time.Hour)})
	today := addLeadThread(t, s, threadMeta{ID: "Ltoday", Kind: "lead", Day: "2026-11-28", Created: dayNow()})
	return s, past, today, log
}

func addLeadThread(t *testing.T, s *server, m threadMeta) *thread {
	t.Helper()
	if m.Status == "" {
		m.Status = "idle"
	}
	m.Backend, m.Guest, m.Token = "rox", "rv-"+m.ID, m.ID+"-tok"
	th, err := openThread(filepath.Join(s.dataDir, "threads", m.ID), &m)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.threads[m.ID] = th
	s.mu.Unlock()
	s.attach(th)
	return th
}

func waitLeadStatus(t *testing.T, th *thread, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for th.view().Status != want {
		if time.Now().After(deadline) {
			t.Fatalf("%s: status %s, want %s", th.meta.ID, th.view().Status, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A past lead without workers sleeps straight away; today's lead doesn't.
func TestPastLeadWithoutWorkersSleeps(t *testing.T) {
	s, past, today, log := leadSleepServer(t)
	if !s.pastLeadSleepy(past) || s.pastLeadSleepy(today) {
		t.Fatal("the past lead should be sleepy and today's not")
	}
	s.checkPastLead(past)
	waitLeadStatus(t, past, "asleep")
	if n := countCalls(log, "stop"); n != 1 {
		t.Fatalf("rox stop calls: %d", n)
	}
	s.checkPastLead(today)
	if today.view().Status != "idle" {
		t.Fatal("today's lead was put to sleep")
	}
}

// A past lead keeps running while a worker works, and sleeps when the last one is done.
func TestPastLeadSleepsWhenWorkersAreDone(t *testing.T) {
	s, past, _, log := leadSleepServer(t)
	w1 := addLeadThread(t, s, threadMeta{ID: "w1", Parent: "Lpast", Status: "running"})
	w2 := addLeadThread(t, s, threadMeta{ID: "w2", Parent: "Lpast", Status: "running"})
	addLeadThread(t, s, threadMeta{ID: "other", Parent: "Ltoday", Status: "running"}) // not its worker
	if s.pastLeadSleepy(past) {
		t.Fatal("sleepy with workers running")
	}
	w1.setStatus("destroyed")
	time.Sleep(50 * time.Millisecond)
	if past.view().Status != "idle" {
		t.Fatal("slept with a worker still running")
	}
	// Idle with a message waiting is still working.
	w2.mu.Lock()
	w2.outbox = append(w2.outbox, outItem{})
	w2.setStatusLocked("idle")
	w2.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	if past.view().Status != "idle" {
		t.Fatal("slept with a worker's message waiting")
	}
	w2.mu.Lock()
	w2.outbox = nil
	w2.mu.Unlock()
	w2.setStatus("failed")
	waitLeadStatus(t, past, "asleep")
	if n := countCalls(log, "stop"); n != 1 {
		t.Fatalf("rox stop calls: %d", n)
	}
}

// Archived and asleep workers are done; a lead mid-turn isn't put to sleep.
func TestPastLeadWorkerStates(t *testing.T) {
	s, past, _, _ := leadSleepServer(t)
	addLeadThread(t, s, threadMeta{ID: "a", Parent: "Lpast", Status: "running", Archived: true})
	addLeadThread(t, s, threadMeta{ID: "b", Parent: "Lpast", Status: "asleep"})
	past.setStatus("running")
	if s.pastLeadSleepy(past) {
		t.Fatal("sleepy mid-turn")
	}
	past.setStatus("idle") // its turn ends: the status change checks it
	waitLeadStatus(t, past, "asleep")
}

// A worker reporting to a sleeping past lead wakes it as usual; once its turn ends and the
// workers are done, it sleeps again.
func TestPastLeadWakesForReportThenSleeps(t *testing.T) {
	s, past, _, log := leadSleepServer(t)
	w := addLeadThread(t, s, threadMeta{ID: "w", Parent: "Lpast", Status: "running"})
	past.setStatus("asleep")
	s.wake("Lpast", "[rux] worker w (\"w\") finished a turn after 10s.")
	if st := past.view().Status; st == "asleep" {
		t.Fatal("the report didn't wake the lead")
	}
	waitFor(t, "rox start", func() bool { return countCalls(log, "start") > 0 })
	// The woken lead takes the report and finishes its turn; the worker finished too.
	past.mu.Lock()
	past.outbox = nil
	past.meta.Status = "running"
	past.mu.Unlock()
	w.setStatus("idle")
	time.Sleep(50 * time.Millisecond)
	if past.view().Status != "running" {
		t.Fatal("slept mid-turn")
	}
	past.setStatus("idle")
	waitLeadStatus(t, past, "asleep")
}

// A stop that fails sets the lead back to idle, which checks again: it must not retry in a loop.
func TestPastLeadFailedStopDoesNotLoop(t *testing.T) {
	s, past, _, _ := leadSleepServer(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	bin := filepath.Join(dir, "rox")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.roxBin = bin
	s.checkPastLead(past)
	time.Sleep(300 * time.Millisecond)
	if n := countCalls(log, "stop"); n != 1 {
		t.Fatalf("rox stop calls after a failure: %d, want 1", n)
	}
	if past.view().Status != "idle" {
		t.Fatalf("status %s", past.view().Status)
	}
	// Ten minutes on, it tries again.
	atZone(t, time.UTC, dayNow().Add(11*time.Minute))
	s.checkPastLead(past)
	waitFor(t, "a retry, recorded", func() bool {
		past.mu.Lock()
		defer past.mu.Unlock()
		n := 0
		for _, l := range past.events {
			if strings.Contains(string(l), "couldn't stop the guest") {
				n++
			}
		}
		return n == 2 && past.meta.Status == "idle"
	})
	if n := countCalls(log, "stop"); n != 2 {
		t.Fatalf("rox stop calls: %d, want 2", n)
	}
	// The clock goes back to real time in cleanup; keep late status hooks from retrying then.
	past.mu.Lock()
	past.meta.Status = "destroyed"
	past.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
}
