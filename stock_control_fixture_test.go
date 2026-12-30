package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ThingsPanel/thingspanel-connector-shelly-local/internal/fixture"
)

// Exercise exact CI simulator, not merely the unit-control-specific fixture.
func TestStockFixtureControlLabRoundTrip(t *testing.T) {
	for _, tc := range []struct{ mode, remote string }{{"gen1pm", "relay:0"}, {"switch", "switch:0"}, {"multi", "switch:3"}} {
		t.Run(tc.mode, func(t *testing.T) {
			f := &fixture.Device{Mode: tc.mode, ControlLab: true}
			srv := httptest.NewServer(f)
			defer srv.Close()
			config, err := parseConfig(map[string]any{"base_url": srv.URL, "username": "admin", "password": fixture.Password, "timeout_seconds": 3})
			if err != nil {
				t.Fatal(err)
			}
			cidrs, _ := parseAllowCIDRs("127.0.0.0/8")
			mac := fixture.MAC
			if tc.mode == "multi" {
				mac = fixture.Pro4PMMAC
			}
			for j, want := range []bool{false, true} {
				got, err := performRelayCandidate(context.Background(), config, cidrs, mac+"/"+tc.remote, true, want)
				off, writes := f.OutputOff.Load(), f.Writes.Load()
				if tc.mode == "multi" {
					off, writes = f.MultiOutputOff[3].Load(), f.MultiWrites[3].Load()
				}
				if err != nil || got != want || off == want || writes != int64(j+1) {
					t.Fatalf("candidate/CI fixture control round trip not observed: got=%v err=%v writes=%d", got, err, writes)
				}
			}
		})
	}
}

// Fixture must support all four authenticated writes, not reject unintended
// channels itself and thereby hide production binding-scope regressions.
func TestStockPro4PMChannelIsolation(t *testing.T) {
	f := &fixture.Device{Mode: "multi", ControlLab: true}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, err := parseConfig(voucher(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	cidrs, _ := parseAllowCIDRs("127.0.0.0/8")
	type observation struct {
		Output bool
		Writes int64
	}
	snapshot := func() map[string]observation {
		t.Helper()
		resp, err := http.Get(srv.URL + "/__lab/pro4pm-observation")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var result map[string]observation
		if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&result) != nil || len(result) != 4 {
			t.Fatal("invalid observation")
		}
		return result
	}
	for i := 0; i < 4; i++ {
		remote := fmt.Sprintf("%s/switch:%d", fixture.Pro4PMMAC, i)
		before := snapshot()
		if _, err := performRelayCandidate(context.Background(), c, cidrs, remote, false, false); err == nil {
			t.Fatal("opt out accepted")
		}
		for k, old := range before {
			if snapshot()[k] != old {
				t.Fatal("opt out mutated")
			}
		}
		for _, want := range []bool{false, true} {
			before = snapshot()
			got, err := performRelayCandidate(context.Background(), c, cidrs, remote, true, want)
			if err != nil || got != want {
				t.Fatalf("channel %d: %v", i, err)
			}
			after := snapshot()
			for k, old := range before {
				expected := old
				if k == fmt.Sprint(i) {
					expected.Output = want
					expected.Writes++
				}
				if after[k] != expected {
					t.Fatalf("wrong channel %s mutation", k)
				}
			}
		}
	}
	before := snapshot()
	for _, remote := range []string{fixture.Pro4PMMAC + "/switch:4", fixture.MAC + "/switch:0", fixture.Pro4PMMAC + "/pm1:0"} {
		if _, err := performRelayCandidate(context.Background(), c, cidrs, remote, true, false); err == nil {
			t.Fatal("invalid target accepted")
		}
	}
	for k, old := range before {
		if snapshot()[k] != old {
			t.Fatal("invalid target mutated")
		}
	}
}
