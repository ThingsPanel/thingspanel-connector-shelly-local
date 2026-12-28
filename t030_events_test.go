package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThingsPanel/thingspanel-connector-shelly-local/internal/fixture"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/gorilla/websocket"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func TestGen1EventCounterObservations(t *testing.T) {
	now := time.Now()
	st := inputEventState{authUntil: now.Add(time.Minute)}
	o := &inputObservation{Gen: 1, Enabled: true, Authenticated: true, CounterValid: true, UptimeValid: true, Channel: 0, Count: 10, Uptime: 100, Code: "S"}
	if st.observeGen1("mac/input:0", o, now) != nil {
		t.Fatal("first observation fabricated event")
	}
	o.Count++
	a := st.observeGen1("mac/input:0", o, now)
	if a == nil || a.Method != "input_single_push" {
		t.Fatal(a)
	}
	if st.observeGen1("mac/input:0", o, now) != nil {
		t.Fatal("same counter replay")
	}
	o.Count++
	b := st.observeGen1("mac/input:0", o, now)
	if b == nil || b.SourceID == a.SourceID {
		t.Fatal("repeat press collapsed")
	}
	o.Count += 3
	o.Code = "LS"
	c := st.observeGen1("mac/input:0", o, now)
	if c == nil || c.Params["unobserved_before"] != 2 || c.Method != "input_long_short_push" {
		t.Fatal(c)
	}
	o.Count++
	o.Code = ""
	if st.observeGen1("mac/input:0", o, now) != nil {
		t.Fatal("expired event fabricated")
	}
	o.Count = 1
	o.Uptime = 2
	o.Code = "S"
	if st.observeGen1("mac/input:0", o, now) != nil {
		t.Fatal("reboot event fabricated")
	}
	o.Count++
	o.Uptime++
	d := st.observeGen1("mac/input:0", o, now)
	if d == nil || d.SourceID == a.SourceID {
		t.Fatal("new epoch failed")
	}
	st.resetBaseline()
	o.Count = 8
	if st.observeGen1("mac/input:0", o, now) != nil {
		t.Fatal("reconnect replay")
	}
	o.CounterValid = false
	if st.observeGen1("mac/input:0", o, now) != nil {
		t.Fatal("bad counter")
	}
	o.CounterValid = true
	o.Count = 11
	if st.observeGen1("mac/input:0", o, now) != nil {
		t.Fatal("missing counter recovery replay")
	}
	o.Authenticated = false
	o.Count++
	if st.observeGen1("mac/input:0", o, now) != nil {
		t.Fatal("unauthenticated event")
	}
}
func TestT030EnabledNullAndWrongChannel(t *testing.T) {
	f := &fixture.Device{Mode: "plusi4"}
	f.ButtonMode.Store(true)
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := conf(t, srv.URL)
	rows, e := poll(context.Background(), c, client(c), time.Now())
	if e != nil || len(rows) != 4 || rows[0].Err != nil || rows[0].Values["input_enabled"] != true || rows[0].Values["input_mode_button"] != true {
		t.Fatal(rows, e)
	}
	if _, ok := rows[0].Values["input_state"]; ok {
		t.Fatal("button null fabricated state")
	}
	f.DisabledInput.Store(true)
	rows, e = poll(context.Background(), c, client(c), time.Now())
	if e != nil || rows[0].Err != nil || rows[0].Values["input_enabled"] != false {
		t.Fatal(rows, e)
	}
	if _, ok := rows[0].Values["input_state"]; ok {
		t.Fatal("disabled input fabricated state")
	}
	gen1 := httptest.NewServer(&fixture.Device{Mode: "gen1i3"})
	defer gen1.Close()
	h := newHandler(sdk.ConnectorInfo{})
	defer h.clearBindings()
	cfg := map[string]any{"base_url": gen1.URL, "password": fixture.Password, "remote_id": "aabbccddee01/input:3", "device_number": deviceNumber(pollConfig{}, "aabbccddee01/input:3")}
	if h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "invalid", AccessToken: "token", DeviceConfig: cfg}) == nil {
		t.Fatal("i3 nonexistent channel bound")
	}
}

type wsTestConn struct {
	src    string
	socket *websocket.Conn
}

func newInputWSTestServer(t *testing.T, legacy bool) (*httptest.Server, *fixture.Device, chan wsTestConn) {
	t.Helper()
	f := &fixture.Device{Mode: "plusi4"}
	f.ButtonMode.Store(true)
	sessions := make(chan wsTestConn, 2)
	u := websocket.Upgrader{}
	device := "shellyplusi4-aabbccddee02"
	hashIndependent := func(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rpc" {
			f.ServeHTTP(w, r)
			return
		}
		ws, e := u.Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer ws.Close()
		var q map[string]any
		if ws.ReadJSON(&q) != nil {
			return
		}
		if q["method"] != "Shelly.GetStatus" || q["auth"] != nil || q["id"] != float64(1) {
			t.Error("unexpected WS method")
			return
		}
		src, _ := q["src"].(string)
		if src == "" {
			t.Error("empty src")
			return
		}
		var nonce any = "fixtureNonce0123"
		if legacy {
			nonce = float64(123456789)
		}
		challenge := map[string]any{"auth_type": "digest", "nonce": nonce, "realm": device, "algorithm": "SHA-256"}
		if legacy {
			challenge["nc"] = 1
		}
		encoded, _ := json.Marshal(challenge)
		_ = ws.WriteJSON(map[string]any{"id": 1, "src": device, "dst": src, "error": map[string]any{"code": 401, "message": string(encoded)}})
		q = map[string]any{}
		if ws.ReadJSON(&q) != nil {
			return
		}
		auth, _ := q["auth"].(map[string]any)
		cn, _ := auth["cnonce"].(float64)
		n := fmt.Sprint(nonce)
		if legacy {
			n = "123456789"
		}
		expect := hashIndependent(hashIndependent("admin:"+device+":"+fixture.Password) + ":" + n + ":00000001:" + fmt.Sprintf("%.0f", cn) + ":auth:" + hashIndependent("dummy_method:dummy_uri"))
		if q["method"] != "Shelly.GetStatus" || q["id"] != float64(2) || q["src"] != src || auth["realm"] != device || auth["username"] != "admin" || auth["nonce"] != nonce || auth["algorithm"] != "SHA-256" || auth["response"] != expect || auth["nc"] != "00000001" {
			_ = ws.WriteJSON(map[string]any{"id": 2, "src": device, "dst": src, "error": map[string]any{"code": 401}})
			return
		}
		result := map[string]any{"sys": map[string]any{"mac": "AABBCCDDEE02", "unixtime": time.Now().Unix()}}
		for i := 0; i < 4; i++ {
			result[fmt.Sprintf("input:%d", i)] = map[string]any{"id": i, "state": nil}
		}
		if ws.WriteJSON(map[string]any{"id": 2, "src": device, "dst": src, "result": result}) != nil {
			return
		}
		sessions <- wsTestConn{src: src, socket: ws}
		// Independent tester sends synthetic device notifications via separate writer.
		// The plugin must not send any write/trigger methods after GetStatus.
		for {
			if ws.ReadJSON(&q) != nil {
				return
			}
			t.Error("unexpected RPC after subscription")
			return
		}
	})
	return httptest.NewServer(mux), f, sessions
}
func TestT030WSModernLegacyAuthAndMalformed(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			srv, _, _ := newInputWSTestServer(t, legacy)
			defer srv.Close()
			c := conf(t, srv.URL)
			allowed, _ := parseAllowCIDRs("127.0.0.1/32")
			ws, _, floor, e := openInputWS(context.Background(), c, allowed, "shellyplusi4-aabbccddee02")
			if e != nil || floor <= 0 {
				t.Fatal(e)
			}
			ws.Close()
			c.Password = "wrong"
			if w, _, _, e := openInputWS(context.Background(), c, allowed, "shellyplusi4-aabbccddee02"); e == nil {
				w.Close()
				t.Fatal("bad password accepted")
			}
			c.Password = fixture.Password
			if w, _, _, e := openInputWS(context.Background(), c, allowed, "other-aabbccddee02"); e == nil {
				w.Close()
				t.Fatal("wrong device accepted")
			}
		})
	}
	if _, e := wsObject([]byte(`{"src":"x","src":"y"}`)); e == nil {
		t.Fatal("duplicate fields accepted")
	}
	if _, e := wsObject([]byte(`{"params":{"events":[{"id":1,"id":0}]}}`)); e == nil {
		t.Fatal("duplicate nested fields accepted")
	}
}
func TestT030NativeEventMQTTAndLiveWS(t *testing.T) {
	broker := localControlBroker(t)
	srv, f, sessions := newInputWSTestServer(t, false)
	defer srv.Close()
	v := map[string]any{"base_url": srv.URL, "password": fixture.Password, "interval_seconds": 10, "timeout_seconds": 5}
	pc, _ := parseConfig(v)
	remote := "aabbccddee02/input:0"
	protocol := map[string]any{"remote_id": remote, "device_number": deviceNumber(pc, remote), "input_events_enabled": true, "control_enabled": true}
	var revoked atomic.Bool
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer fixture-runtime" {
			w.WriteHeader(403)
			return
		}
		p := clone(protocol)
		if revoked.Load() {
			p["input_events_enabled"] = false
		}
		dev := map[string]any{"id": "platform-a", "device_number": "actual-a", "tenant_id": "tenant-a", "is_enabled": "enabled", "activate_flag": "active", "protocol_config": marshal(p), "voucher": marshal(map[string]any{"username": "token-a"})}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"voucher": marshal(v), "devices": []any{dev}}}})
	}))
	defer backend.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "shelly-local", InstanceID: "fixture", BackendURL: backend.URL, RuntimeToken: "fixture-runtime", MQTTBroker: broker}
	h := newHandler(info)
	defer h.clearBindings()
	h.platform = sdk.NewServer(info, h).Platform()
	if e := reconcileOnce(context.Background(), h.platform, h); e != nil {
		t.Fatal(e)
	}
	if h.bound["platform-a"].control.ctx != nil {
		t.Fatal("input granted relay control")
	}
	got := make(chan nativeInputEvent, 10)
	pub := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(broker).SetClientID("fixture-event-reader").SetUsername("platform-publisher").SetAutoReconnect(false))
	tok := pub.Connect()
	if !tok.WaitTimeout(2*time.Second) || tok.Error() != nil {
		t.Fatal("connect")
	}
	defer pub.Disconnect(100)
	tt := pub.Subscribe("devices/event/+", 1, func(_ mqtt.Client, m mqtt.Message) {
		var ev nativeInputEvent
		if json.Unmarshal(m.Payload(), &ev) == nil && m.Topic() == "devices/event/"+ev.SourceID && !m.Retained() && m.Qos() == 1 {
			got <- ev
		}
	})
	if !tt.WaitTimeout(2*time.Second) || tt.Error() != nil {
		t.Fatal("sub")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, _ := h.stateFor(pc)
	st.mu.Lock()
	st.next = time.Time{}
	st.mu.Unlock()
	h.runJob(ctx, h.jobs()[0])
	var sess wsTestConn
	select {
	case sess = <-sessions:
	case <-time.After(4 * time.Second):
		t.Fatal("no live WS")
	}
	time.Sleep(1200 * time.Millisecond) // conservative post-auth timestamp floor
	send := func(device, dst, method, component, kind string, ch int, ts float64) {
		if e := sess.socket.WriteJSON(map[string]any{"src": device, "dst": dst, "method": method, "params": map[string]any{"ts": ts, "events": []any{map[string]any{"component": component, "id": ch, "event": kind, "ts": ts}}}}); e != nil {
			t.Fatal(e)
		}
	}
	device := "shellyplusi4-aabbccddee02"
	ts := float64(time.Now().UnixNano()) / 1e9
	send("wrong", sess.src, "NotifyEvent", "input:0", "single_push", 0, ts)
	send(device, "wrong", "NotifyEvent", "input:0", "single_push", 0, ts)
	send(device, sess.src, "NotifyEvent", "input:1", "single_push", 1, ts)
	send(device, sess.src, "NotifyEvent", "input:0", "single_push", 1, ts)
	send(device, sess.src, "NotifyEvent", "input:0", "fabricated", 0, ts)
	send(device, sess.src, "NotifyEvent", "input:0", "single_push", 0, ts-30)
	select {
	case ev := <-got:
		t.Fatal("invalid input event", ev)
	case <-time.After(250 * time.Millisecond):
	}
	send(device, sess.src, "NotifyEvent", "input:0", "single_push", 0, ts)
	var ev1 nativeInputEvent
	select {
	case ev1 = <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("event not published")
	}
	if ev1.Method != "input_single_push" || ev1.Params["channel"] != float64(0) {
		t.Fatal(ev1)
	}
	send(device, sess.src, "NotifyEvent", "input:0", "single_push", 0, ts)
	select {
	case ev := <-got:
		t.Fatal("redelivery duplicated", ev)
	case <-time.After(200 * time.Millisecond):
	}
	ts2 := float64(time.Now().UnixNano()) / 1e9
	send(device, sess.src, "NotifyEvent", "input:0", "single_push", 0, ts2)
	select {
	case ev2 := <-got:
		if ev2.SourceID == ev1.SourceID {
			t.Fatal("distinct press collapsed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second press missing")
	}
	// Real connection loss and normal cooldown/reconnect, no buffered replay.
	sess.socket.Close()
	deadline := time.Now().Add(20 * time.Second)
	var reconnected bool
	for !reconnected && time.Now().Before(deadline) {
		st.mu.Lock()
		st.next = time.Time{}
		st.mu.Unlock()
		h.runJob(ctx, h.jobs()[0])
		select {
		case sess = <-sessions:
			reconnected = true
		case <-time.After(time.Second):
		}
	}
	if !reconnected {
		t.Fatal("WS did not reconnect")
	}
	time.Sleep(1200 * time.Millisecond)
	send(device, sess.src, "NotifyEvent", "input:0", "single_push", 0, ts2)
	select {
	case ev := <-got:
		t.Fatal("old session event replayed", ev)
	case <-time.After(200 * time.Millisecond):
	}
	ts3 := float64(time.Now().UnixNano()) / 1e9
	send(device, sess.src, "NotifyEvent", "input:0", "single_push", 0, ts3)
	select {
	case ev3 := <-got:
		if ev3.SourceID == ev1.SourceID {
			t.Fatal("new event after reconnect collapsed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fresh event after reconnect missing")
	}
	revoked.Store(true)
	if e := reconcileOnce(ctx, h.platform, h); e != nil {
		t.Fatal(e)
	}
	time.Sleep(100 * time.Millisecond)
	h.mu.Lock()
	ready := h.bound["platform-a"].input.ready
	h.mu.Unlock()
	if ready != nil || f.Writes.Load() != 0 {
		t.Fatal("revoke/physical write")
	}
	select {
	case ev := <-got:
		t.Fatal("event after revoke", ev)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestT030WSRateAndReconnectFloor(t *testing.T) {
	now := time.Now()
	g := wsEventRate{}
	if !g.allow(now, 80) || g.allow(now.Add(time.Second), 1) || !g.allow(now.Add(time.Minute), 1) {
		t.Fatal("rolling rate gate")
	}
	f := float64(now.UnixNano()) / 1e9
	event := map[string]any{"src": "device", "dst": "session", "method": "NotifyEvent", "params": map[string]any{"ts": f, "events": []any{map[string]any{"id": float64(0), "component": "input:0", "event": "single_push", "ts": f}}}}
	if len(decodeInputEvents(event, "device", "session", f-1, f)) != 1 {
		t.Fatal("fresh event rejected")
	}
	if len(decodeInputEvents(event, "device", "session", f+1, f+1)) != 0 {
		t.Fatal("old event replay across new connection")
	}
}
func TestT030Gen1RealNativeEventMQTTAndLoss(t *testing.T) {
	broker := localControlBroker(t)
	f := &fixture.Device{Mode: "gen1i3"}
	f.InputCount.Store(10)
	f.InputCode.Store("S")
	srv := httptest.NewServer(f)
	defer srv.Close()
	v := map[string]any{"base_url": srv.URL, "password": fixture.Password, "interval_seconds": 10}
	pc, _ := parseConfig(v)
	remote := "aabbccddee01/input:0"
	protocol := map[string]any{"remote_id": remote, "device_number": deviceNumber(pc, remote), "input_events_enabled": true}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer fixture-runtime" {
			w.WriteHeader(403)
			return
		}
		dev := map[string]any{"id": "platform-a", "device_number": "actual-a", "tenant_id": "tenant-a", "is_enabled": "enabled", "activate_flag": "active", "protocol_config": marshal(protocol), "voucher": marshal(map[string]any{"username": "token-a"})}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"voucher": marshal(v), "devices": []any{dev}}}})
	}))
	defer backend.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "shelly-local", InstanceID: "fixture", BackendURL: backend.URL, RuntimeToken: "fixture-runtime", MQTTBroker: broker}
	h := newHandler(info)
	defer h.clearBindings()
	h.platform = sdk.NewServer(info, h).Platform()
	if e := reconcileOnce(context.Background(), h.platform, h); e != nil {
		t.Fatal(e)
	}
	got := make(chan nativeInputEvent, 10)
	sub := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(broker).SetClientID("fixture-gen1-event-reader").SetUsername("platform-publisher").SetAutoReconnect(false))
	tok := sub.Connect()
	if !tok.WaitTimeout(2*time.Second) || tok.Error() != nil {
		t.Fatal("connect")
	}
	defer sub.Disconnect(100)
	tt := sub.Subscribe("devices/event/+", 1, func(_ mqtt.Client, m mqtt.Message) {
		var ev nativeInputEvent
		if json.Unmarshal(m.Payload(), &ev) == nil && m.Topic() == "devices/event/"+ev.SourceID {
			got <- ev
		}
	})
	if !tt.WaitTimeout(2*time.Second) || tt.Error() != nil {
		t.Fatal("sub")
	}
	force := func() {
		st, _ := h.stateFor(pc)
		st.mu.Lock()
		st.next = time.Time{}
		st.mu.Unlock()
		h.runJob(context.Background(), h.jobs()[0])
	}
	quiet := func() {
		select {
		case ev := <-got:
			t.Fatal("unexpected event", ev)
		case <-time.After(120 * time.Millisecond):
		}
	}
	get := func() nativeInputEvent {
		select {
		case ev := <-got:
			return ev
		case <-time.After(3 * time.Second):
			t.Fatal("missing event")
			return nativeInputEvent{}
		}
	}
	force()
	quiet() // initial observed code already exists
	f.InputCount.Store(11)
	force()
	a := get()
	f.InputCount.Store(11)
	force()
	quiet()
	f.InputCount.Store(12)
	force()
	b := get()
	if a.SourceID == b.SourceID || a.Method != "input_single_push" || b.Method != a.Method {
		t.Fatal(a, b)
	}
	f.InputCount.Store(15)
	f.InputCode.Store("")
	force()
	quiet()
	f.Fault.Store(1)
	force()
	quiet()
	f.Fault.Store(0)
	f.InputCount.Store(18)
	f.InputCode.Store("L")
	force()
	quiet() // no missed-event reconstruction
	f.InputCount.Store(19)
	force()
	if ev := get(); ev.Method != "input_long_push" {
		t.Fatal(ev)
	}
	// reconnect to platform broker deliberately: baseline only
	h.mu.Lock()
	h.bound["platform-a"].client.Disconnect(100)
	h.bound["platform-a"].client = nil
	h.mu.Unlock()
	f.InputCount.Store(20)
	force()
	quiet()
	f.InputCount.Store(21)
	force()
	get()
	if f.Writes.Load() != 0 {
		t.Fatal("physical mutation")
	}
}
