package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ThingsPanel/thingspanel-connector-shelly-local/internal/fixture"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func TestT220ExactHostTemperatureAndLegacy(t *testing.T) {
	for prefix, model := range temperatureHosts {
		t.Run(prefix, func(t *testing.T) {
			d := &fixture.Device{Mode: "temperature-addon", IDPrefix: prefix, Model: model}
			srv := httptest.NewServer(d)
			defer srv.Close()
			c := conf(t, srv.URL)
			legacy, e := poll(context.Background(), c, client(c), time.Now())
			if e != nil || len(legacy) != 1 || legacy[0].ID != fixture.MAC+"/switch:0" {
				t.Fatalf("legacy scope changed: %v %v", legacy, e)
			}
			c.TemperatureAddon = true
			got, e := poll(context.Background(), c, client(c), time.Now())
			if e != nil || len(got) != 3 {
				t.Fatalf("unexpected external sensor count %d %v", len(got), e)
			}
			for _, want := range []struct {
				id   string
				c, f float64
			}{{"temperature:100", -7.5, 18.5}, {"temperature:101", 0, 32}} {
				s := findSample(t, got, want.id)
				if s.Err != nil || len(s.Values) != 2 || s.Values["temperature_c"] != want.c || s.Values["temperature_f"] != want.f {
					t.Fatalf("incorrect temperature %v", s)
				}
			}
			invalid := findSample(t, got, "temperature:102")
			if invalid.Err == nil || len(invalid.Values) != 0 {
				t.Fatal("invalid sensor emitted a reading")
			}
			// Existing fixture verifies full Digest response; exactly 3 requests per poll.
			if d.Requests.Load() != 6 {
				t.Fatalf("unexpected request count %d", d.Requests.Load())
			}
		})
	}
}
func TestT220RejectBadIdentityAndAuth(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		modify                  func(map[string]any)
		noChallenge, missingMAC bool
	}{
		{"wrong generation", func(m map[string]any) { m["gen"] = 3 }, false, false},
		{"wrong model", func(m map[string]any) { m["model"] = "SNSW-001P8EU" }, false, false},
		{"wrong prefix", func(m map[string]any) { m["id"] = "shellyplus1-" + fixture.MAC }, false, false},
		{"not authenticated", func(m map[string]any) { m["auth_en"] = false }, false, false},
		{"wrong realm", func(m map[string]any) { m["auth_domain"] = "other" }, false, false},
		{"absent digest challenge", nil, true, false},
		{"status MAC absent", nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &fixture.Device{Mode: "temperature-addon"}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/shelly" && tc.modify != nil {
					m := map[string]any{"id": "shellyplus1pm-" + fixture.MAC, "mac": fixture.MAC, "model": "SNSW-001P16EU", "gen": 2, "auth_en": true, "auth_domain": "shellyplus1pm-" + fixture.MAC}
					tc.modify(m)
					_ = json.NewEncoder(w).Encode(m)
					return
				}
				if r.URL.Path == "/rpc/Shelly.GetStatus" && tc.noChallenge {
					_ = json.NewEncoder(w).Encode(map[string]any{"sys": map[string]any{"mac": fixture.MAC}})
					return
				}
				if tc.missingMAC && r.URL.Path == "/rpc/Shelly.GetStatus" && r.Header.Get("Authorization") != "" {
					_ = json.NewEncoder(w).Encode(map[string]any{"temperature:100": map[string]any{"id": 100, "tC": 0, "tF": 32}})
					return
				}
				d.ServeHTTP(w, r)
			}))
			defer srv.Close()
			c := conf(t, srv.URL)
			c.TemperatureAddon = true
			if got, e := poll(context.Background(), c, client(c), time.Now()); e == nil || len(got) != 0 {
				t.Fatalf("bad scope accepted: %v %v", got, e)
			}
		})
	}
	srv := httptest.NewServer(&fixture.Device{Mode: "temperature-addon"})
	defer srv.Close()
	v := voucher(srv.URL)
	v["temperature_addon"] = true
	v["password"] = ""
	if _, e := parseConfig(v); e == nil {
		t.Fatal("empty password accepted")
	}
	v["temperature_addon"] = "true"
	if _, e := parseConfig(v); e == nil {
		t.Fatal("nonboolean opt-in accepted")
	}
}
func TestT220InvalidTemperatureAndSentinels(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"id mismatch", func(m map[string]any) { m["id"] = float64(101) }},
		{"null", func(m map[string]any) { m["tC"] = nil }},
		{"missing", func(m map[string]any) { delete(m, "tF") }},
		{"string", func(m map[string]any) { m["tC"] = "0" }},
		{"nan", func(m map[string]any) { m["tC"] = math.NaN() }},
		{"infinity", func(m map[string]any) { m["tF"] = math.Inf(1) }},
		{"sensor read error", func(m map[string]any) { m["errors"] = []any{"read"} }},
		{"malformed errors", func(m map[string]any) { m["errors"] = "read" }},
		{"out of range", func(m map[string]any) { m["tC"] = float64(-127); m["tF"] = float64(-196.6) }},
		{"reset ambiguity", func(m map[string]any) { m["tC"] = float64(85); m["tF"] = float64(185) }},
		{"bad units", func(m map[string]any) { m["tF"] = float64(0) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]any{"id": float64(100), "tC": float64(0), "tF": float64(32)}
			tc.mutate(m)
			got := temperatureAddonSamples(fixture.MAC, "SNSW-001P16EU", map[string]any{"temperature:100": m}, time.Now())
			if len(got) != 1 || got[0].Err == nil || len(got[0].Values) != 0 {
				t.Fatalf("bad value emitted: %v", got)
			}
		})
	}
}
func TestT220DiscoveryBindAndNoLegacyMixing(t *testing.T) {
	d := &fixture.Device{Mode: "temperature-addon"}
	srv := httptest.NewServer(d)
	defer srv.Close()
	h := newHandler(sdk.ConnectorInfo{})
	v := voucher(srv.URL)
	v["temperature_addon"] = true
	list, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(v), Page: 1, PageSize: 10})
	if e != nil || list.Total != 3 {
		t.Fatalf("discovery %v %v", list, e)
	}
	info := map[string]any{}
	for _, dev := range list.List {
		m := map[string]any{}
		if e := json.Unmarshal([]byte(dev.ProtocolConfig), &m); e != nil {
			t.Fatal(e)
		}
		if m["remote_id"] == fixture.MAC+"/temperature:100" {
			info = m
		}
		if len(m) != 2 {
			t.Fatal("unexpected discovery metadata")
		}
	}
	if len(info) == 0 {
		t.Fatal("missing temperature identity")
	}
	for k, n := range info {
		v[k] = n
	}
	req := sdk.DeviceAddRequest{DeviceID: "synthetic-device", AccessToken: "synthetic-token", DeviceConfig: v}
	if e = h.OnDeviceAdd(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	v["temperature_addon"] = false
	if e = h.OnDeviceAdd(context.Background(), req); e == nil {
		t.Fatal("legacy allowed external temperature bind")
	}
	v["temperature_addon"] = true
	v["remote_id"] = fixture.MAC + "/switch:0"
	v["device_number"] = deviceNumber(pollConfig{}, v["remote_id"].(string))
	if e = h.OnDeviceAdd(context.Background(), req); e == nil {
		t.Fatal("temperature mode accepted old relay binding")
	}
}

// The newer stock baseline includes opt-in relay controls; temperature
// discovery must never expand, inherit or mix that entitlement.
func TestT220ControlAndModeIsolation(t *testing.T) {
	v := voucher("http://192.0.2.10")
	legacy, e := parseConfig(v)
	if e != nil {
		t.Fatal(e)
	}
	v["temperature_addon"] = true
	temp, e := parseConfig(v)
	if e != nil {
		t.Fatal(e)
	}
	if groupKey(legacy) == groupKey(temp) {
		t.Fatal("shared polling mode key")
	}
	v["remote_id"] = fixture.MAC + "/temperature:100"
	v["device_number"] = deviceNumber(temp, v["remote_id"].(string))
	v["control_enabled"] = true
	if _, e := parseConfig(v); e == nil {
		t.Fatal("temperature accepted control flag")
	}
	dev := map[string]any{"device_number": "platform-synthetic", "tenant_id": "synthetic-tenant", "is_enabled": "enabled", "activate_flag": "active"}
	if _, _, ok := validEntitlement(dev, v, "synthetic"); ok {
		t.Fatal("temperature command entitlement")
	}
	h := newHandler(sdk.ConnectorInfo{})
	if e := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "synthetic", AccessToken: "synthetic", DeviceConfig: v}); e == nil {
		t.Fatal("temperature control binding accepted")
	}
	v["control_enabled"] = false
	if e := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "synthetic", AccessToken: "synthetic", DeviceConfig: v}); e != nil {
		t.Fatal(e)
	}
	v["remote_id"] = fixture.MAC + "/switch:0"
	v["device_number"] = deviceNumber(temp, v["remote_id"].(string))
	v["control_enabled"] = true
	if e := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "synthetic", AccessToken: "synthetic", DeviceConfig: v}); e == nil {
		t.Fatal("mixed mode relay control binding accepted")
	}
	v["temperature_addon"] = false
	if e := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "synthetic", AccessToken: "synthetic", DeviceConfig: v}); e != nil {
		t.Fatal("existing relay regression", e)
	}
	if _, _, ok := validEntitlement(dev, v, "synthetic"); !ok {
		t.Fatal("existing entitlement regression")
	}
}

func TestT220InputEventIsolation(t *testing.T) {
	v := voucher("http://192.0.2.10")
	v["temperature_addon"] = true
	v["remote_id"] = fixture.MAC + "/temperature:100"
	v["device_number"] = deviceNumber(pollConfig{}, v["remote_id"].(string))
	v["input_events_enabled"] = true
	if _, err := parseConfig(v); err == nil {
		t.Fatal("temperature accepted event opt-in")
	}
	h := newHandler(sdk.ConnectorInfo{})
	if err := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "synthetic", AccessToken: "synthetic", DeviceConfig: v}); err == nil {
		t.Fatal("temperature event binding accepted")
	}
	v["input_events_enabled"] = false
	c, err := parseConfig(v)
	if err != nil || !validComponentBinding(c, fixture.MAC+"/temperature:100") || validComponentBinding(c, fixture.MAC+"/input:0") {
		t.Fatal("temperature vs input binding isolation")
	}
	v["temperature_addon"] = false
	v["input_events_enabled"] = true
	c, err = parseConfig(v)
	if err != nil || !validComponentBinding(c, fixture.MAC+"/input:0") || validComponentBinding(c, fixture.MAC+"/temperature:100") {
		t.Fatal("existing T030 regression")
	}
}

func TestT220LabDistinguishesDigestRefusalFromRead(t *testing.T) {
	d := &fixture.Device{Mode: "temperature-addon", IDPrefix: "shellyplus1", TemperatureLab: true, TemperatureMAC: "aabbccddee05"}
	srv := httptest.NewServer(d)
	defer srv.Close()
	c := conf(t, srv.URL)
	c.TemperatureAddon = true
	c.Password = "wrong-synthetic-password"
	if got, err := poll(context.Background(), c, client(c), time.Now()); err == nil || len(got) != 0 {
		t.Fatal("invalid Digest unexpectedly read")
	}
	if d.TemperatureChallenges.Load() != 1 || d.TemperatureRejected.Load() != 1 || d.TemperatureReads.Load() != 0 || d.TemperatureWriteAttempts.Load() != 0 {
		t.Fatal("wrong Digest counter gate")
	}
	c.Password = fixture.Password
	if got, err := poll(context.Background(), c, client(c), time.Now()); err != nil || len(got) != 6 {
		t.Fatal("authenticated fixture read failed", err)
	}
	if d.TemperatureChallenges.Load() != 2 || d.TemperatureRejected.Load() != 1 || d.TemperatureReads.Load() != 1 || d.TemperatureWriteAttempts.Load() != 0 {
		t.Fatal("authenticated read counter gate")
	}
}
