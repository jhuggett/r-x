package rux

import (
	"github.com/rex-agents/r-x/internal/rux/authapi"

	"encoding/json"
	"net/http"
	"time"
)

// POST /api/threads/{id}/native hands a thread's session to its native harness, and
// POST /api/threads/{id}/native/release hands it back (see native.go). Both send the runner a
// request and wait for its rux_native answer in the thread's events. Being under
// /api/threads/{id}/, both reach a thread on another authority of the pack through federate.

// NativeHandoff is the wire type of both answers.
type NativeHandoff = authapi.NativeHandoff

var nativeWait = 90 * time.Second

func (s *server) handleNative(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
	}
	json.NewDecoder(r.Body).Decode(&body)
	info := map[string]string{}
	if body.Force {
		info["force"] = "1"
	}
	s.nativeRequest(w, r, wireMsg{T: "native", Info: info})
}

func (s *server) handleNativeRelease(w http.ResponseWriter, r *http.Request) {
	s.nativeRequest(w, r, wireMsg{T: "native_release"})
}

func (s *server) nativeRequest(w http.ResponseWriter, r *http.Request, m wireMsg) {
	t := s.get(r.PathValue("id"))
	if t == nil {
		httpErr(w, 404, "no such thread")
		return
	}
	m.ID = "n-" + randHex(6)
	sub := make(chan sseItem, 256)
	t.mu.Lock()
	send, meta := t.send, t.meta
	if send == nil {
		t.mu.Unlock()
		why := "the thread's runner isn't connected; send it a message to start it, then open it natively"
		if asleepStatus(meta.Status) {
			why = "the thread is asleep; send it a message to wake it, then open it natively"
		}
		httpErr(w, 409, why)
		return
	}
	if t.subs == nil {
		t.subs = map[chan sseItem]struct{}{}
	}
	t.subs[sub] = struct{}{}
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		if _, ok := t.subs[sub]; ok {
			delete(t.subs, sub)
			close(sub)
		}
		t.mu.Unlock()
	}()
	select {
	case send <- m:
	default:
		httpErr(w, 503, "runner busy")
		return
	}
	out := NativeHandoff{Thread: meta.ID, Guest: meta.Guest, Backend: meta.Backend, Authority: s.authName()}
	timeout := time.After(nativeWait)
	for {
		select {
		case it, ok := <-sub:
			if !ok {
				httpErr(w, 504, "lost the thread's events while waiting for its runner")
				return
			}
			var se struct {
				Ev json.RawMessage `json:"ev"`
			}
			var ev struct {
				Type     string   `json:"type"`
				ID       string   `json:"id"`
				State    string   `json:"state"`
				Error    string   `json:"error"`
				Harness  string   `json:"harness"`
				Session  string   `json:"session"`
				Attach   []string `json:"attach"`
				Dir      string   `json:"dir"`
				Already  bool     `json:"already"`
				Imported int      `json:"imported"`
			}
			if json.Unmarshal(it.line, &se) != nil || json.Unmarshal(se.Ev, &ev) != nil || ev.Type != "rux_native" || ev.ID != m.ID {
				continue
			}
			out.State, out.Error, out.Harness, out.Session, out.Attach, out.Dir, out.Already, out.Imported =
				ev.State, ev.Error, ev.Harness, ev.Session, ev.Attach, ev.Dir, ev.Already, ev.Imported
			code := 200
			switch ev.State {
			case "busy", "attached":
				code = 409
			case "error":
				code = 422
			}
			writeJSONResp(w, code, out)
			return
		case <-timeout:
			httpErr(w, 504, "the thread's runner didn't answer; it may predate native handoff (it upgrades when it reconnects)")
			return
		case <-r.Context().Done():
			return
		}
	}
}
