package fixture

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestInputLabLoopbackFixtureOnly(t *testing.T) {
	d := &Device{Mode: "gen1i3"}
	d.EnableInputLab()
	r := httptest.NewRequest("POST", "http://fixture/__lab/input-press", strings.NewReader(`{"channel":0,"event":"S"}`))
	w := httptest.NewRecorder()
	d.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("nonloopback lab injection accepted")
	}
	server := httptest.NewServer(d)
	defer server.Close()
	resp, e := http.Post(server.URL+"/__lab/input-press", "application/json", strings.NewReader(`{"channel":0,"event":"S"}`))
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || d.InputCount.Load() != 11 {
		t.Fatal("synthetic count not incremented")
	}
	read := func() map[string]any {
		t.Helper()
		req, _ := http.NewRequest("GET", server.URL+"/status", nil)
		req.SetBasicAuth("admin", Password)
		r, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		var obj map[string]any
		if r.StatusCode != 200 || json.NewDecoder(r.Body).Decode(&obj) != nil {
			t.Fatal("status")
		}
		return obj["inputs"].([]any)[0].(map[string]any)
	}
	if p := read(); p["event"] != "S" || p["event_cnt"] != float64(11) {
		t.Fatal(p)
	}
	if d.inputLab.statusReads.Load() != 1 || d.inputLab.lastReportedCounter.Load() != 11 || d.inputLab.liveStatusReads.Load() != 1 {
		t.Fatal("actual authenticated live response evidence missing")
	}
	d.inputLab.lastEventAt.Store(time.Now().Add(-6 * time.Second).UnixMilli())
	if p := read(); p["event"] != "" || p["event_cnt"] != float64(11) {
		t.Fatal("expiry did not preserve count", p)
	}
	if d.inputLab.statusReads.Load() != 2 || d.inputLab.lastReportedCounter.Load() != 11 || d.inputLab.liveStatusReads.Load() != 1 {
		t.Fatal("expired code must not count as a live report")
	}
	if d.Writes.Load() != 0 {
		t.Fatal("fixture button injection treated as vendor write")
	}
}
func TestInputLabDisabledOutsideFlag(t *testing.T) {
	d := &Device{Mode: "plusi4"}
	s := httptest.NewServer(d)
	defer s.Close()
	resp, e := http.Get(s.URL + "/__lab/input-observation")
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	_, _ = io.ReadAll(resp.Body)
	if resp.StatusCode == 200 {
		t.Fatal("lab instrumentation enabled without flag")
	}
}
