package rux

import (
	"time"

	"github.com/rex-agents/r-x/internal/rux/authapi"
)

// An earlier day's lead (kind lead.past) is kept read-only, but its guest keeps running while
// the workers it started are still working, so they can report back to it. Once they're all
// done, it's put to sleep the way idle guests are, whatever --sleep-after says. A worker is done
// when it's idle with no turn in progress or message waiting (asleep counts), archived,
// destroyed or failed. A past lead without workers sleeps straight away.
//
// It's checked when a lead's day ends (pastLeadLoop, every minute) and whenever the lead or
// one of its workers changes status. A worker reporting back to a sleeping past lead wakes it
// as any message does (enqueueUser); when that turn ends and the workers are done, it sleeps
// again.

// workerDone reports whether a past lead's worker no longer needs the lead.
func workerDone(t *thread) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.meta.Archived {
		return true
	}
	switch t.meta.Status {
	case "destroyed", "destroying", "failed", "lost", "asleep", "sleeping":
		return true
	case "idle":
		return len(t.outbox) == 0
	}
	return false // running, starting, provisioning, waking…
}

// pastLeadDone reports whether lead is an earlier day's lead whose workers (the threads it
// started here) are all done.
func (s *server) pastLeadDone(lead *thread) bool {
	lead.mu.Lock()
	m := lead.meta
	lead.mu.Unlock()
	if m.Kind != "lead" || publicKind(&m) != authapi.LeadPastKind {
		return false
	}
	me := s.authName()
	for _, t := range s.allThreads() {
		t.mu.Lock()
		mine := t.meta.Parent == m.ID && (t.meta.ParentAuthority == "" || t.meta.ParentAuthority == me)
		t.mu.Unlock()
		if mine && !workerDone(t) {
			return false
		}
	}
	return true
}

// pastLeadSleepy reports whether lead is a past lead to put to sleep now: idle itself, nothing
// waiting for it, and its workers done.
func (s *server) pastLeadSleepy(lead *thread) bool {
	lead.mu.Lock()
	m := lead.meta
	pending := len(lead.outbox)
	if !lead.pastSleep.IsZero() && dayNow().Sub(lead.pastSleep) < pastSleepRetry && lead.meta.Status == "idle" {
		lead.mu.Unlock()
		return false // the last stop failed (it would be asleep otherwise): don't retry in a loop
	}
	lead.mu.Unlock()
	if s.backend != "rox" || m.Backend != "rox" || m.Guest == "" || m.SharedGuest || m.Status != "idle" || pending > 0 {
		return false
	}
	return s.pastLeadDone(lead) && !s.tools.activeFor(m.ID)
}

// checkPastLead puts t to sleep if it's a past lead that's done, or t's lead if t is one of its
// workers.
func (s *server) checkPastLead(t *thread) {
	t.mu.Lock()
	kind, parent := t.meta.Kind, t.meta.Parent
	t.mu.Unlock()
	lead := t
	if kind != "lead" {
		if lead = s.get(parent); lead == nil {
			return
		}
	}
	if s.pastLeadSleepy(lead) {
		s.sleepPastLead(lead)
	}
}

// pastLeadLoop catches leads whose day has ended.
func (s *server) pastLeadLoop() {
	if s.backend != "rox" {
		return
	}
	for range time.Tick(time.Minute) {
		for _, t := range s.allThreads() {
			if s.pastLeadSleepy(t) {
				go s.sleepPastLead(t)
			}
		}
	}
}

// pastSleepRetry is how long a past lead whose guest didn't stop waits before trying again.
const pastSleepRetry = 10 * time.Minute

// sleepPastLead puts a done past lead to sleep, noting when, so a stop that fails (and sets it
// back to idle, which checks again) isn't retried in a loop.
func (s *server) sleepPastLead(lead *thread) {
	lead.mu.Lock()
	if !lead.pastSleep.IsZero() && dayNow().Sub(lead.pastSleep) < pastSleepRetry && lead.meta.Status == "idle" {
		lead.mu.Unlock()
		return
	}
	lead.pastSleep = dayNow()
	lead.mu.Unlock()
	s.sleepThreadFor(lead, "an earlier day's lead with its workers done")
	lead.mu.Lock()
	if st := lead.meta.Status; st != "idle" {
		lead.pastSleep = time.Time{} // it stopped (or something else took over): no backoff
	}
	lead.mu.Unlock()
}
