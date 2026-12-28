package main

import (
	"context"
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
			for j, want := range []bool{false, true} {
				got, err := performRelayCandidate(context.Background(), config, cidrs, fixture.MAC+"/"+tc.remote, true, want)
				if err != nil || got != want || f.OutputOff.Load() == want || f.Writes.Load() != int64(j+1) {
					t.Fatalf("candidate/CI fixture control round trip not observed: got=%v err=%v writes=%d", got, err, f.Writes.Load())
				}
			}
		})
	}
}
