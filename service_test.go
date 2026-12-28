package main

import (
	"context"
	"encoding/json"
	"github.com/ThingsPanel/thingspanel-connector-shelly-local/internal/fixture"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func voucher(u string) map[string]any {
	return map[string]any{"base_url": u, "username": "admin", "password": fixture.Password, "interval_seconds": 10, "timeout_seconds": 4}
}
func conf(t *testing.T, u string) pollConfig {
	t.Helper()
	c, e := parseConfig(voucher(u))
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func client(c pollConfig) *http.Client {
	a, _ := parseAllowCIDRs("127.0.0.1/32")
	return makeHTTPClient(c, a...)
}
func findSample(t *testing.T, rows []sample, component string) sample {
	t.Helper()
	for _, r := range rows {
		if r.ID == fixture.MAC+"/"+component {
			return r
		}
	}
	t.Fatal("component not found", component)
	return sample{}
}
func TestSourceProfilesAndDirection(t *testing.T) {
	rows := []struct {
		mode, component string
		count           int
		want            map[string]float64
	}{
		{"gen1relay", "relay:0", 1, map[string]float64{"output": 0}},
		{"gen1pm", "relay:0", 1, map[string]float64{"active_power": 0, "energy_abs": 1, "output": 1}},
		{"gen1multi", "relay:1", 2, map[string]float64{"active_power": -80, "energy_abs": 2, "output": 0}},
		{"gen1em", "emeter:0", 2, map[string]float64{"active_power": -80, "energy_import": 1.234, "energy_returned": .5}},
		{"switch", "switch:0", 1, map[string]float64{"output": 1, "active_power": 0, "energy_abs": 1, "energy_returned": .25}},
		{"switchbare", "switch:0", 1, map[string]float64{"output": 0}},
		{"multi", "switch:3", 4, map[string]float64{"output": 1, "active_power": 3, "energy_abs": 1}},
		{"pm1", "pm1:0", 1, map[string]float64{"active_power": -50, "energy_abs": 1, "energy_returned": .25}},
		{"em1", "em1:0", 1, map[string]float64{"active_power": -320, "energy_import": 1.25, "energy_returned": .350}},
		{"em", "em:0", 1, map[string]float64{"active_power": 80, "a_active_power": -120, "b_active_power": 100, "c_active_power": 100, "a_energy_import": 1, "a_energy_returned": 2, "c_energy_returned": 6}},
	}
	for _, tt := range rows {
		t.Run(tt.mode, func(t *testing.T) {
			srv := httptest.NewServer(&fixture.Device{Mode: tt.mode})
			defer srv.Close()
			c := conf(t, srv.URL)
			got, e := poll(context.Background(), c, client(c), time.Now())
			if e != nil || len(got) != tt.count {
				t.Fatal(got, e)
			}
			s := findSample(t, got, tt.component)
			if s.Err != nil {
				t.Fatal(s.Err)
			}
			for k, v := range tt.want {
				n, ok := s.Values[k].(float64)
				if !ok || n-v > 1e-8 || v-n > 1e-8 {
					t.Errorf("%s got %v want %v", k, s.Values[k], v)
				}
			}
			if tt.mode == "gen1relay" || tt.mode == "switchbare" {
				if len(s.Values) != 1 {
					t.Fatal("fabricated non-meter readings")
				}
			}
			if tt.mode == "em" {
				if _, ok := s.Values["energy_import"]; ok {
					t.Fatal("invented phase-balanced import")
				}
			}
		})
	}
}
func TestFreeModelAllowlistAndNoPaid(t *testing.T) {
	// Model names mapped only to synthetic documented component layout families; not physical model tests.
	for key := range gen1Models {
		mode := "gen1pm"
		if key == "SHSW-1" {
			mode = "gen1relay"
		}
		if key == "SHSW-25" {
			mode = "gen1multi"
		}
		if strings.HasPrefix(key, "SHEM") {
			mode = "gen1em"
		}
		srv := httptest.NewServer(&fixture.Device{Mode: mode, Model: key})
		c := conf(t, srv.URL)
		_, e := poll(context.Background(), c, client(c), time.Now())
		srv.Close()
		if e != nil {
			t.Fatal(key, e)
		}
	}
	for key := range gen2Names {
		mode := "switchbare"
		if strings.Contains(key, "em") {
			mode = "em1"
			if strings.Contains(key, "3em") {
				mode = "em"
			}
		} else if strings.Contains(key, "pmmini") && !strings.Contains(key, "1pmmini") {
			mode = "pm1"
		} else if strings.Contains(key, "pm") || strings.Contains(key, "plug") {
			mode = "switch"
		}
		srv := httptest.NewServer(&fixture.Device{Mode: mode, IDPrefix: key})
		c := conf(t, srv.URL)
		got, e := poll(context.Background(), c, client(c), time.Now())
		srv.Close()
		if e != nil || len(got) == 0 || got[0].Err != nil {
			t.Fatal(key, e, got)
		}
	}
	paid := &fixture.Device{Mode: "paid"}
	srv := httptest.NewServer(paid)
	defer srv.Close()
	c := conf(t, srv.URL)
	if _, e := poll(context.Background(), c, client(c), time.Now()); e == nil || paid.Requests.Load() != 1 {
		t.Fatal("paid/unknown device status read")
	}
}
func TestDigestStrictAndFaults(t *testing.T) {
	realm := "shellyplus1pm-" + fixture.MAC
	for _, challenge := range []string{"Basic realm=x", `Digest qop="auth", realm="wrong", nonce="x", algorithm=SHA-256`, `Digest qop="auth", realm="` + realm + `", nonce="x", algorithm=MD5`, `Digest qop="auth-int", realm="` + realm + `", nonce="x", algorithm=SHA-256`, `Digest qop="auth", realm="` + realm + `", nonce="x", nonce="y", algorithm=SHA-256`} {
		if _, e := digestHeader(challenge, realm, "/rpc/Shelly.GetStatus", fixture.Password); e == nil {
			t.Fatal("unsafe digest challenge accepted", challenge)
		}
	}
	f := &fixture.Device{Mode: "switch"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := conf(t, srv.URL)
	s, e := poll(context.Background(), c, client(c), time.Now())
	if e != nil || len(s) != 1 || f.Requests.Load() != 3 {
		t.Fatal("digest request challenge flow not verified", s, e)
	}
	bad := c
	bad.Password = "bad"
	_, e = poll(context.Background(), bad, client(bad), time.Now())
	if e == nil {
		t.Fatal("incorrect digest accepted")
	}
	f.Fault.Store(3)
	s, e = poll(context.Background(), c, client(c), time.Now())
	if e != nil || len(s) != 1 || s[0].Err == nil {
		t.Fatal("invalid null power accepted")
	}
	f.Fault.Store(4)
	if _, e := poll(context.Background(), c, client(c), time.Now()); e == nil {
		t.Fatal("identity mismatch accepted")
	}
	f.Fault.Store(0)
	s, e = poll(context.Background(), c, client(c), time.Now())
	if e != nil || s[0].Err != nil {
		t.Fatal("recovery failed")
	}
}
func discover(t *testing.T, h *handler, v map[string]any, component string) sdk.DiscoveredDevice {
	return discoverMAC(t, h, v, fixture.MAC, component)
}
func discoverMAC(t *testing.T, h *handler, v map[string]any, mac, component string) sdk.DiscoveredDevice {
	t.Helper()
	res, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(v), Page: 1, PageSize: 100})
	if e != nil {
		t.Fatal(e)
	}
	for _, d := range res.List {
		if strings.Contains(d.ProtocolConfig, mac+"/"+component) {
			return d
		}
	}
	t.Fatal("no requested component", component)
	return sdk.DiscoveredDevice{}
}
func bindingCfg(t *testing.T, v map[string]any, d sdk.DiscoveredDevice) map[string]any {
	t.Helper()
	var m map[string]any
	_ = json.Unmarshal([]byte(d.ProtocolConfig), &m)
	if len(m) != 2 || m["device_number"] != d.DeviceNumber || strings.Contains(d.ProtocolConfig, fixture.Password) {
		t.Fatal("identity or credential leak", m)
	}
	c := clone(v)
	for k, x := range m {
		c[k] = x
	}
	return c
}
func TestBindingLifecycle(t *testing.T) {
	f := &fixture.Device{Mode: "switch"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	h := newHandler(sdk.ConnectorInfo{})
	defer h.clearBindings()
	v := voucher(srv.URL)
	d := discover(t, h, v, "switch:0")
	c := bindingCfg(t, v, d)
	ctx := context.Background()
	if d2 := discover(t, h, v, "switch:0"); d2.DeviceNumber != d.DeviceNumber || f.Requests.Load() != 3 {
		t.Fatal("cache or identity issue")
	}
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "platform-one", AccessToken: "fake", DeviceConfig: c}); e != nil {
		t.Fatal(e)
	}
	var statuses []bool
	var tokens []string
	h.publishOverride = func(id, tok string, m map[string]any, online bool) error {
		if id != "platform-one" {
			t.Fatal("wrong platform id")
		}
		if online && m["active_power"] != float64(0) {
			t.Fatal("zero lost")
		}
		statuses = append(statuses, online)
		tokens = append(tokens, tok)
		return nil
	}
	h.runJob(ctx, h.jobs()[0])
	h.runJob(ctx, h.jobs()[0])
	if len(statuses) != 1 || !statuses[0] {
		t.Fatal(statuses)
	}
	stale := h.jobs()[0]
	if e := h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "platform-one", AccessToken: "rotated", DeviceConfig: c}); e != nil {
		t.Fatal(e)
	}
	h.runJob(ctx, stale)
	if len(tokens) != 1 {
		t.Fatal("stale generation")
	}
	h.runJob(ctx, h.jobs()[0])
	if tokens[1] != "rotated" {
		t.Fatal(tokens)
	}
	st, _ := h.stateFor(conf(t, srv.URL))
	st.mu.Lock()
	st.next = time.Time{}
	st.mu.Unlock()
	f.Fault.Store(3)
	h.runJob(ctx, h.jobs()[0])
	if statuses[2] {
		t.Fatal("fault online")
	}
	f.Fault.Store(0)
	st.mu.Lock()
	st.next = time.Time{}
	st.mu.Unlock()
	h.runJob(ctx, h.jobs()[0])
	if !statuses[3] {
		t.Fatal("no recovery")
	}
	_ = h.OnDeviceDelete(ctx, sdk.DeviceDeleteRequest{DeviceID: "platform-one"})
	if len(h.jobs()) != 0 {
		t.Fatal("unbind failed")
	}
	bad := clone(c)
	bad["device_number"] = "svc-assigned"
	if h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: "bad", AccessToken: "fake", DeviceConfig: bad}) == nil {
		t.Fatal("invalid platform identity accepted")
	}
}
func TestSDKReadOnlyAndReconcile(t *testing.T) {
	f := &fixture.Device{Mode: "pm1"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	var access any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer fake-runtime" {
			w.WriteHeader(403)
			return
		}
		j := []any{}
		if access != nil {
			j = append(j, access)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": j})
	}))
	defer backend.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "shelly-local", InstanceID: "test", BackendURL: backend.URL, RuntimeToken: "fake-runtime"}
	h := newHandler(info)
	defer h.clearBindings()
	server := sdk.NewServer(info, h)
	httpSrv := httptest.NewServer(server)
	defer httpSrv.Close()
	for p, needle := range map[string]string{"/health": "ok", "/api/v1/form/config": "base_url", "/api/v1/form/config?form_type=CFG": "device_number", "/api/v1/plugin/device/list?voucher=" + url.QueryEscape(marshal(voucher(srv.URL))) + "&page=1&page_size=10": "device_number"} {
		r, e := http.Get(httpSrv.URL + p)
		if e != nil {
			t.Fatal(e)
		}
		var obj any
		_ = json.NewDecoder(r.Body).Decode(&obj)
		r.Body.Close()
		s := marshal(obj)
		if r.StatusCode != 200 || !strings.Contains(s, needle) || strings.Contains(s, fixture.Password) {
			t.Fatal("invalid sdk route", p)
		}
	}
	r, e := http.Post(httpSrv.URL+"/api/v1/device/command", "application/json", strings.NewReader(`{"device_id":"id","command":{"set":1}}`))
	if e != nil {
		t.Fatal(e)
	}
	r.Body.Close()
	if r.StatusCode >= 200 && r.StatusCode < 300 {
		t.Fatal("read-only command accepted")
	}
	v := voucher(srv.URL)
	d := discover(t, h, v, "pm1:0")
	access = map[string]any{"voucher": marshal(v), "devices": []any{map[string]any{"id": "platform-one", "device_number": "svc-assigned", "protocol_config": d.ProtocolConfig, "voucher": marshal(map[string]any{"username": "fake"})}}}
	if e := reconcileOnce(context.Background(), server.Platform(), h); e != nil {
		t.Fatal(e)
	}
	cfg, tok := h.snapshot()
	if cfg["platform-one"]["device_number"] != d.DeviceNumber || tok["platform-one"] != "fake" {
		t.Fatal("reconcile identity wrong")
	}
	access = nil
	if e := reconcileOnce(context.Background(), server.Platform(), h); e != nil || len(h.jobs()) != 0 {
		t.Fatal("reconcile deletion", e)
	}
}
func TestEgressRateCredentialIsolation(t *testing.T) {
	for _, u := range []string{"http://x:bad@localhost", "http://localhost/status", "http://localhost?token=x", "http://169.254.169.254", "file:///tmp/a"} {
		if _, e := parseConfig(voucher(u)); e == nil {
			t.Fatal("bad url", u)
		}
	}
	if _, e := parseAllowCIDRs("0.0.0.0/0"); e == nil {
		t.Fatal("allow-all")
	}
	f := &fixture.Device{Mode: "gen1pm"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := conf(t, srv.URL)
	a, _ := parseAllowCIDRs("192.0.2.10/32")
	if _, e := poll(context.Background(), c, makeHTTPClient(c, a...), time.Now()); e == nil {
		t.Fatal("egress boundary failed")
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, srv.URL, 302) }))
	defer redirect.Close()
	rconf := conf(t, redirect.URL)
	if _, e := poll(context.Background(), rconf, client(rconf), time.Now()); e == nil || f.Requests.Load() != 0 {
		t.Fatal("redirect followed")
	}
	h := newHandler(sdk.ConnectorInfo{})
	st, _ := h.stateFor(c)
	f.Fault.Store(2)
	_, _, e := st.samplesDue(context.Background(), c)
	if e == nil || time.Until(st.next) < 19*time.Second {
		t.Fatal("retry after")
	}
	_, _, _ = st.samplesDue(context.Background(), c)
	if f.Requests.Load() != 2 {
		t.Fatal("rate limit not cached")
	}
	c.Password = "different"
	different, _ := h.stateFor(c)
	if st == different {
		t.Fatal("secret cache shared")
	}
}
