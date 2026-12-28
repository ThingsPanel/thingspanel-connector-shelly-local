package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const ctrlMAC = "aabbccddeeff"
const ctrlPass = "fixture-password"
const ctrlNonce = "fixtureNonce0123"

type relayFixture struct {
	gen                                    int
	model                                  string
	channel                                int
	state, fault, writes, reads, discovery atomic.Int64
}

func (f *relayFixture) realm() string { return f.model + "-" + ctrlMAC }
func (f *relayFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	if r.URL.Path == "/shelly" {
		mac := ctrlMAC
		if f.fault.Load() == 8 && f.discovery.Load() > 0 {
			mac = "001122334455"
		}
		f.discovery.Add(1)
		if f.gen == 1 {
			json.NewEncoder(w).Encode(map[string]any{"mac": mac, "type": f.model, "auth": f.fault.Load() != 9})
		} else {
			json.NewEncoder(w).Encode(map[string]any{"mac": mac, "id": f.model + "-" + mac, "model": "fixture-model", "gen": f.gen, "auth_en": f.fault.Load() != 9})
		}
		return
	}
	if f.gen == 1 {
		u, p, ok := r.BasicAuth()
		if !ok || u != "admin" || p != ctrlPass {
			w.WriteHeader(401)
			return
		}
	} else {
		hdr := r.Header.Get("Authorization")
		if hdr == "" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Digest qop="auth", realm="%s", nonce="%s", algorithm=SHA-256`, f.realm(), ctrlNonce))
			w.WriteHeader(401)
			return
		}
		// Validate exact digest method, URI, password, nonce and cnonce as the actual device would.
		parts := map[string]string{}
		for _, pair := range strings.Split(strings.TrimPrefix(hdr, "Digest "), ", ") {
			kv := strings.SplitN(pair, "=", 2)
			if len(kv) == 2 {
				parts[kv[0]] = strings.Trim(kv[1], `"`)
			}
		}
		uri := r.URL.RequestURI()
		response := hash(hash("admin:"+f.realm()+":"+ctrlPass) + ":" + ctrlNonce + ":00000001:" + parts["cnonce"] + ":auth:" + hash("GET:"+uri))
		if parts["uri"] != uri || parts["response"] != response || parts["realm"] != f.realm() || parts["nonce"] != ctrlNonce {
			w.WriteHeader(401)
			return
		}
	}
	if r.URL.Path == "/status" || r.URL.Path == "/rpc/Shelly.GetStatus" {
		f.reads.Add(1)
		b := f.state.Load() != 0
		if f.fault.Load() == 6 && f.writes.Load() > 0 {
			b = !b
		}
		if f.fault.Load() == 10 {
			w.Write([]byte(`{}`))
			return
		}
		if f.gen == 1 {
			relays := []any{}
			for i := 0; i <= f.channel; i++ {
				m := map[string]any{"ison": false}
				if i == f.channel {
					m["ison"] = b
				}
				relays = append(relays, m)
			}
			json.NewEncoder(w).Encode(map[string]any{"relays": relays})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{fmt.Sprintf("switch:%d", f.channel): map[string]any{"id": f.channel, "output": b}})
		return
	}
	want := false
	if f.gen == 1 {
		if r.URL.Path != fmt.Sprintf("/relay/%d", f.channel) || (r.URL.RawQuery != "turn=on" && r.URL.RawQuery != "turn=off") {
			w.WriteHeader(400)
			return
		}
		want = r.URL.RawQuery == "turn=on"
	} else {
		if r.URL.Path != "/rpc/Switch.Set" || (r.URL.RawQuery != fmt.Sprintf("id=%d&on=true", f.channel) && r.URL.RawQuery != fmt.Sprintf("id=%d&on=false", f.channel)) {
			w.WriteHeader(400)
			return
		}
		want = r.URL.Query().Get("on") == "true"
	}
	f.writes.Add(1)
	old := f.state.Load() != 0
	if want {
		f.state.Store(1)
	} else {
		f.state.Store(0)
	}
	switch f.fault.Load() {
	case 1:
		w.WriteHeader(503)
		return
	case 2:
		w.Write([]byte(`{}`))
		return
	case 3:
		w.Write([]byte(`{"ison":"true","was_on":"false"}`))
		return
	case 4:
		w.Write([]byte(`{"error":null}`))
		return
	case 5:
		time.Sleep(1200 * time.Millisecond)
		return
	case 11:
		w.Write([]byte(`{"was_on":true,"was_on":false}`))
		return
	case 7:
		old = !old
		want = !want
	}
	if f.gen == 1 {
		json.NewEncoder(w).Encode(map[string]any{"ison": want})
	} else {
		json.NewEncoder(w).Encode(map[string]any{"was_on": old})
	}
}
func cfgForRelay(t *testing.T, s *httptest.Server) pollConfig {
	t.Helper()
	c, e := parseConfig(map[string]any{"base_url": s.URL, "password": ctrlPass, "timeout_seconds": 1})
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestControlCandidateIndependentReadback(t *testing.T) {
	for _, tc := range []struct {
		gen, ch int
		model   string
	}{{1, 0, "SHSW-1"}, {1, 1, "SHSW-25"}, {1, 0, "SHPLG-S"}, {2, 0, "shellyplus1pm"}, {2, 3, "shellypro4pm"}, {3, 0, "shelly1minig3"}} {
		t.Run(tc.model, func(t *testing.T) {
			f := &relayFixture{gen: tc.gen, model: tc.model, channel: tc.ch}
			s := httptest.NewServer(f)
			defer s.Close()
			c := cfgForRelay(t, s)
			cidrs, _ := parseAllowCIDRs("127.0.0.0/8")
			remote := fmt.Sprintf("%s/%s:%d", ctrlMAC, map[bool]string{true: "relay", false: "switch"}[tc.gen == 1], tc.ch)
			for i, want := range []bool{true, false} {
				got, e := performRelayCandidate(context.Background(), c, cidrs, remote, true, want)
				if e != nil || got != want || f.writes.Load() != int64(i+1) || f.reads.Load() != int64(2*(i+1)) {
					t.Fatalf("result=%v err=%v writes=%d reads=%d", got, e, f.writes.Load(), f.reads.Load())
				}
			}
		})
	}
}
func TestControlCandidateFailureNoReplay(t *testing.T) {
	for _, fault := range []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11} {
		t.Run(fmt.Sprint(fault), func(t *testing.T) {
			f := &relayFixture{gen: 2, model: "shellyplus1pm"}
			f.fault.Store(fault)
			s := httptest.NewServer(f)
			defer s.Close()
			c := cfgForRelay(t, s)
			cidrs, _ := parseAllowCIDRs("127.0.0.0/8")
			_, e := performRelayCandidate(context.Background(), c, cidrs, ctrlMAC+"/switch:0", true, true)
			if e == nil {
				t.Fatal("false success")
			}
			want := int64(1)
			if fault == 9 || fault == 10 {
				want = 0
			}
			if f.writes.Load() != want {
				t.Fatalf("expected %d writes, got %d", want, f.writes.Load())
			}
		})
	}
}
func TestControlCandidateScopeAndOptIn(t *testing.T) {
	for _, tc := range []struct {
		g             int
		model, remote string
		opt           bool
	}{{1, "SHEM", ctrlMAC + "/relay:0", true}, {2, "shellypro3em", ctrlMAC + "/switch:0", true}, {2, "shellyproem", ctrlMAC + "/switch:0", true}, {2, "shellypluspmmini", ctrlMAC + "/pm1:0", true}, {2, "shellytopac", ctrlMAC + "/switch:0", true}, {2, "shellyplus1", ctrlMAC + "/switch:1", true}, {2, "shellyplus1", "001122334455/switch:0", true}, {2, "shellyplus1", ctrlMAC + "/switch:0", false}} {
		t.Run(tc.model+tc.remote, func(t *testing.T) {
			f := &relayFixture{gen: tc.g, model: tc.model}
			s := httptest.NewServer(f)
			defer s.Close()
			c := cfgForRelay(t, s)
			cidrs, _ := parseAllowCIDRs("127.0.0.0/8")
			_, e := performRelayCandidate(context.Background(), c, cidrs, tc.remote, tc.opt, true)
			if e == nil || f.writes.Load() != 0 {
				t.Fatalf("scope not enforced %v %d", e, f.writes.Load())
			}
		})
	}
}
