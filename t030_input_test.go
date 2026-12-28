package main

import (
	"context"
	"github.com/ThingsPanel/thingspanel-connector-shelly-local/internal/fixture"
	"net/http/httptest"
	"testing"
	"time"
)

func TestT030InputProfiles(t *testing.T) {
	for _, r := range []struct {
		mode, mac string
		n         int
	}{{"gen1i3", "aabbccddee01", 3}, {"plusi4", "aabbccddee02", 4}, {"plusi4dc", "aabbccddee03", 4}, {"i4g3", "aabbccddee04", 4}} {
		t.Run(r.mode, func(t *testing.T) {
			srv := httptest.NewServer(&fixture.Device{Mode: r.mode})
			defer srv.Close()
			c := conf(t, srv.URL)
			rows, e := poll(context.Background(), c, client(c), time.Now())
			if e != nil || len(rows) != r.n {
				t.Fatal(rows, e)
			}
			for i, row := range rows {
				if row.Err != nil || len(row.Values) != 1 || row.Values["input_state"] != float64(i%2) {
					t.Fatal(row)
				}
				if !remotePattern.MatchString(row.ID) || row.ID[:12] != r.mac {
					t.Fatal("external identity", row.ID)
				}
			}
			c.Password = "wrong-fixture"
			if _, e = poll(context.Background(), c, client(c), time.Now()); e == nil {
				t.Fatal("bad credential accepted")
			}
		})
	}
}
func TestT030NullAndMalformed(t *testing.T) {
	v := gen2InputSamples("aabbccddee04", "S3SN-0024X", map[string]any{"input:0": map[string]any{"id": float64(0), "state": nil}, "input:1": map[string]any{"id": float64(9), "state": true}}, time.Now())
	for _, s := range v {
		if s.Err == nil || len(s.Values) != 0 {
			t.Fatal("invalid input became telemetry", s)
		}
	}
	v = gen1InputSamples("aabbccddee01", "SHIX3-1", map[string]any{"inputs": []any{map[string]any{"input": float64(2)}, map[string]any{"input": float64(0)}, map[string]any{"input": nil}}}, time.Now())
	if v[0].Err == nil || v[2].Err == nil || v[1].Err != nil || v[1].Values["input_state"] != float64(0) {
		t.Fatal(v)
	}
	if isT030InputModel(3, "S3SN-0D24X", "shellyi4dcg3") || isT030InputModel(2, "SNSN-0024X", "shellytopac") {
		t.Fatal("unverified product admitted")
	}
}
