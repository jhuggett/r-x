package rux

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

// The web app's events leave out what it never shows, and a screenshot becomes a link.
func TestSlimEventsAndImages(t *testing.T) {
	s, th, _ := testServer(t)
	png := []byte("\x89PNG\r\n\x1a\nfake")
	th.event(json.RawMessage(`{"type":"system","subtype":"init","model":"opus"}`))
	th.event(json.RawMessage(`{"type":"system","subtype":"thinking_tokens","estimated_tokens":5}`))
	th.event(json.RawMessage(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"x","content":[` +
		`{"type":"text","text":"took a shot"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` +
		base64.StdEncoding.EncodeToString(png) + `"}}]}]},"tool_use_result":{"stdout":"` + strings.Repeat("x", 5000) + `"}}`))
	app, _ := s.routes()
	get := func(path string) (int, []byte) {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		b, _ := io.ReadAll(w.Result().Body)
		return w.Code, b
	}
	_, full := get("/api/threads/t1/events/page")
	code, slim := get("/api/threads/t1/events/page?slim=1")
	if code != 200 || len(slim) >= len(full)/2 {
		t.Fatalf("slim page %d: %d bytes vs %d", code, len(slim), len(full))
	}
	var pg struct {
		Events []storedEvent `json:"events"`
	}
	json.Unmarshal(slim, &pg)
	var types []string
	for _, se := range pg.Events {
		var e struct{ Type, Subtype string }
		json.Unmarshal(se.Ev, &e)
		types = append(types, e.Type+"/"+e.Subtype)
	}
	if strings.Join(types, " ") != "system/init user/" {
		t.Fatalf("slim events %v", types)
	}
	shot := string(pg.Events[1].Ev)
	if strings.Contains(shot, "base64") || strings.Contains(shot, "tool_use_result") || !strings.Contains(shot, "took a shot") {
		t.Fatalf("slim tool result %s", shot)
	}
	url := "/api/threads/t1/events/3/img/0"
	if !strings.Contains(shot, url) {
		t.Fatalf("no image link in %s", shot)
	}
	if code, b := get(url); code != 200 || string(b) != string(png) {
		t.Fatalf("image: %d %q", code, b)
	}
	if code, _ := get("/api/threads/t1/events/3/img/1"); code != 404 {
		t.Fatalf("a missing image: %d", code)
	}
}

// Where you are in a thread is kept by the authority, for every device.
func TestViewState(t *testing.T) {
	s, th, _ := testServer(t)
	for i := 1; i <= 10; i++ {
		ev := `{"type":"rux_note"}`
		if i == 4 {
			ev = `{"type":"rux_user","text":"hi"}` // a turn starts here
		}
		th.event(json.RawMessage(ev))
	}
	app, _ := s.routes()
	put := func(body string) (int, string) {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest("PUT", "/api/threads/t1/view", strings.NewReader(body)))
		b, _ := io.ReadAll(w.Result().Body)
		return w.Code, string(b)
	}
	if code, b := put(`{"seen":8,"pos":true,"ev":5,"off":12,"bottom":false}`); code != 200 {
		t.Fatalf("%d %s", code, b)
	}
	put(`{"seen":3}`) // another device that's seen less doesn't undo it
	v := th.view().View
	if v.Seen != 8 || v.Ev != 5 || v.Off != 12 || v.Bottom {
		t.Fatalf("view %+v", v)
	}
	put(`{"seen":99}`) // can't pass the end
	if th.view().View.Seen != 10 {
		t.Fatalf("seen past the end: %+v", th.view().View)
	}
	// A page can open at it: from the anchor (5), before the first unseen event, back to its turn.
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/api/threads/t1/events/page?resume=1&min=1", nil))
	var pg struct {
		Start int64      `json:"start"`
		View  *viewState `json:"view"`
	}
	json.NewDecoder(w.Body).Decode(&pg)
	if pg.Start != 4 || pg.View == nil || pg.View.Ev != 5 {
		t.Fatalf("resumed page start %d view %+v", pg.Start, pg.View)
	}
	// It survives a restart.
	th2, err := openThread(th.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if th2.view().View.Seen != 10 {
		t.Fatalf("not saved: %+v", th2.view().View)
	}
}
