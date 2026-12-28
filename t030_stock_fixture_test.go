package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ThingsPanel/thingspanel-connector-shelly-local/internal/fixture"
)

func TestStockInputFixtureLiveWSAndReplay(t *testing.T) {
	f := &fixture.Device{Mode: "plusi4"}
	f.EnableInputLab()
	f.ButtonMode.Store(true)
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := conf(t, srv.URL)
	allowed, _ := parseAllowCIDRs("127.0.0.1/32")
	const device = "shellyplusi4-aabbccddee02"
	ws, src, floor, e := openInputWS(context.Background(), c, allowed, device)
	if e != nil {
		t.Fatal(e)
	}
	defer ws.Close()
	// Wait actual fixture post-auth registration and conservative timestamp floor.
	time.Sleep(1200 * time.Millisecond)
	press := func(replay bool) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"channel": 0, "event": "single_push", "replay": replay})
		r, e := http.Post(srv.URL+"/__lab/input-press", "application/json", strings.NewReader(string(body)))
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatal(r.StatusCode)
		}
	}
	read := func() wsInputEvent {
		t.Helper()
		ws.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, raw, e := ws.ReadMessage()
		if e != nil {
			t.Fatal(e)
		}
		obj, e := wsObject(raw)
		if e != nil {
			t.Fatal(e)
		}
		ev := decodeInputEvents(obj, device, src, floor, float64(time.Now().UnixNano())/1e9)
		if len(ev) != 1 || ev[0].Channel != 0 || ev[0].Type != "single_push" {
			t.Fatal("unexpected fixture event", ev)
		}
		return ev[0]
	}
	press(false)
	a := read()
	press(false)
	b := read()
	press(true)
	r := read()
	if b.Timestamp <= a.Timestamp || r != b {
		t.Fatal("synthetic replay identity incorrect")
	}
	if f.Writes.Load() != 0 {
		t.Fatal("unexpected vendor write")
	}
}
