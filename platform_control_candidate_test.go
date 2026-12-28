package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func TestStrictSwitchCommand(t *testing.T) {
	for _, p := range []string{`{"method":"set_power","params":{"value":false}}`, `{"params":{"value":true},"method":"set_power"}`} {
		if _, e := parseSwitchCommand([]byte(p)); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range []string{`{"method":"set_power","params":{"value":1}}`, `{"method":"set_power","params":{"value":"true"}}`, `{"method":"toggle","params":{"value":true}}`, `{"method":"set_power","params":{"value":true,"id":3}}`, `{"method":"set_power","params":{"value":true,"value":false}}`, `{"method":"set_power","method":"set_power","params":{"value":true}}`, `{"method":"set_power"}`, `{"method":"set_power","params":null}`, `{"method":"set_power","params":{"value":true},"device_id":"other"}`} {
		if _, e := parseSwitchCommand([]byte(p)); e == nil {
			t.Fatal("accepted", p)
		}
	}
}
func localControlBroker(t *testing.T) string {
	t.Helper()
	p, e := exec.LookPath("mosquitto")
	if e != nil {
		t.Skip("local test-only broker unavailable")
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := l.Addr().String()
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	conf := filepath.Join(dir, "mosquitto.conf")
	acl := filepath.Join(dir, "broker.acl")
	content := "user platform-publisher\ntopic write plugin/shelly-local/devices/command/+/+\ntopic read devices/command/response/+\ntopic read devices/telemetry\ntopic read devices/event/+\nuser token-a\ntopic read plugin/shelly-local/devices/command/actual-a/+\ntopic write devices/command/response/+\ntopic write devices/telemetry\ntopic write devices/status/platform-a\ntopic write devices/event/+\n"
	if e = os.WriteFile(acl, []byte(content), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(conf, []byte(fmt.Sprintf("listener %d 127.0.0.1\nallow_anonymous true\npersistence false\nacl_file %s\n", port, acl)), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, p, "-c", conf)
	if e = cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	deadline := time.Now().Add(3 * time.Second)
	for {
		c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if e == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("broker startup")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return "tcp://" + addr
}
func TestScopedControlMQTTAndFreshAuthorization(t *testing.T) {
	broker := localControlBroker(t)
	fixture := &relayFixture{gen: 1, model: "SHSW-1"}
	u := httptest.NewServer(fixture)
	defer u.Close()
	remote := ctrlMAC + "/relay:0"
	v := map[string]any{"base_url": u.URL, "password": ctrlPass, "timeout_seconds": 2}
	pc, _ := parseConfig(v)
	protocol := map[string]any{"remote_id": remote, "device_number": deviceNumber(pc, remote), "control_enabled": true}
	var fault atomic.Int64
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/plugin/service/access/list" || r.Header.Get("Authorization") != "Bearer fixture-runtime" {
			w.WriteHeader(403)
			return
		}
		dev := map[string]any{"id": "platform-a", "device_number": "actual-a", "tenant_id": "tenant-a", "is_enabled": "enabled", "activate_flag": "active", "protocol_config": protocol, "voucher": map[string]any{"username": "token-a"}}
		devs := []any{dev}
		switch fault.Load() {
		case 1:
			dev["tenant_id"] = "different-tenant"
		case 2:
			dev["is_enabled"] = "disabled"
		case 3:
			dev["device_number"] = "other-number"
		case 4:
			devs = nil
		case 5:
			w.WriteHeader(403)
			return
		case 6:
			devs = append(devs, dev)
		case 7:
			dev["activate_flag"] = "inactive"
		case 8:
			dev["protocol_config"] = map[string]any{"remote_id": remote, "device_number": deviceNumber(pc, remote)}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"voucher": v, "devices": devs}}})
	}))
	defer backend.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "shelly-local", InstanceID: "fixture", BackendURL: backend.URL, RuntimeToken: "fixture-runtime", MQTTBroker: broker}
	h := newHandler(info)
	defer h.clearBindings()
	srv := sdk.NewServer(info, h)
	h.platform = srv.Platform()
	if e := reconcileOnce(context.Background(), h.platform, h); e != nil {
		t.Fatal(e)
	}
	// Actual device_number differs intentionally from discovered/stable remote identity.
	if h.bound["platform-a"].control.number != "actual-a" {
		t.Fatal("actual platform number not preserved")
	}
	received := make(chan string, 30)
	pub := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(broker).SetUsername("platform-publisher").SetClientID("fixture-publisher").SetAutoReconnect(false))
	ct := pub.Connect()
	if !ct.WaitTimeout(3*time.Second) || ct.Error() != nil {
		t.Fatal("publisher connection")
	}
	defer pub.Disconnect(100)
	for _, topic := range []string{"devices/command/response/+", "devices/telemetry"} {
		st := pub.Subscribe(topic, 1, func(_ mqtt.Client, m mqtt.Message) { received <- m.Topic() + " " + string(m.Payload()) })
		if !st.WaitTimeout(3*time.Second) || st.Error() != nil {
			t.Fatal("publisher subscription")
		}
	}
	send := func(number, id, body string, retained bool) {
		t.Helper()
		tk := pub.Publish(controlPrefix+number+"/"+id, 1, retained, body)
		if !tk.WaitTimeout(3*time.Second) || tk.Error() != nil {
			t.Fatal("send")
		}
	}
	await := func(id string, want bool) {
		t.Helper()
		expected := "devices/command/response/" + id + " "
		timer := time.After(3 * time.Second)
		for {
			select {
			case s := <-received:
				if strings.HasPrefix(s, expected) {
					if strings.Contains(s, `"result":0`) != want {
						t.Fatal(s)
					}
					return
				}
			case <-timer:
				t.Fatal("missing ack", id)
			}
		}
	}
	good := `{"method":"set_power","params":{"value":true}}`
	bad := `{"method":"set_power","params":{"value":1}}`
	send("actual-a", "retained-old", good, true) // retained prior subscription must never actuate
	h.runJob(context.Background(), h.jobs()[0])
	time.Sleep(200 * time.Millisecond)
	if fixture.writes.Load() != 0 {
		t.Fatal("retained write")
	}
	send("not-actual-a", "wrong-binding", good, false)
	time.Sleep(150 * time.Millisecond)
	if fixture.writes.Load() != 0 {
		t.Fatal("cross binding write")
	}
	send("actual-a", "good-command", good, false)
	await("good-command", true)
	if fixture.writes.Load() != 1 || fixture.state.Load() != 1 {
		t.Fatal("no verified write")
	}
	// No downlink-derived telemetry: ACK path submits no telemetry. A later
	// independent poll observes output=1 and retains normal telemetry contract.
	select {
	case got := <-received:
		if strings.HasPrefix(got, "devices/telemetry ") {
			t.Fatal("unsolicited command-derived telemetry", got)
		}
	case <-time.After(100 * time.Millisecond):
	}
	h.runJob(context.Background(), h.jobs()[0])
	select {
	case got := <-received:
		if !strings.HasPrefix(got, "devices/telemetry ") || !strings.Contains(got, `"output":1`) {
			t.Fatal("missing observed post-control telemetry", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing independent poll")
	}
	send("actual-a", "good-command", good, false)
	time.Sleep(150 * time.Millisecond)
	if fixture.writes.Load() != 1 {
		t.Fatal("duplicate command wrote twice")
	}
	send("actual-a", "bad-command", bad, false)
	await("bad-command", false)
	if fixture.writes.Load() != 1 {
		t.Fatal("invalid payload wrote")
	}
	for i := int64(1); i <= 8; i++ {
		fault.Store(i)
		send("actual-a", fmt.Sprintf("invalid-auth-%d", i), good, false)
		time.Sleep(130 * time.Millisecond)
		if fixture.writes.Load() != 1 {
			t.Fatal("fresh authorization rejection failed", i)
		}
	}
	fault.Store(0)
	fixture.fault.Store(6)
	send("actual-a", "readback-failure", `{"method":"set_power","params":{"value":false}}`, false)
	await("readback-failure", false)
	if fixture.writes.Load() != 2 {
		t.Fatal("write count")
	}
	fixture.fault.Store(0)
	// Simulated connection replacement causes fresh exact-scope subscription; old command ID remains deduped.
	h.mu.Lock()
	h.bound["platform-a"].client.Disconnect(100)
	h.bound["platform-a"].client = nil
	h.mu.Unlock()
	st, _ := h.stateFor(pc)
	st.mu.Lock()
	st.next = time.Time{}
	st.mu.Unlock()
	h.runJob(context.Background(), h.jobs()[0])
	send("actual-a", "reconnected", good, false)
	await("reconnected", true)
	if fixture.writes.Load() != 3 {
		t.Fatal("reconnect")
	}
	fault.Store(4)
	if e := reconcileOnce(context.Background(), h.platform, h); e != nil {
		t.Fatal(e)
	}
	send("actual-a", "deleted", good, false)
	time.Sleep(150 * time.Millisecond)
	if fixture.writes.Load() != 3 || len(h.jobs()) != 0 {
		t.Fatal("deleted device accepted")
	}
}

func TestControlSubscriptionGranted(t *testing.T) {
	f := controlPrefix + "actual-a/+"
	for _, r := range []map[string]byte{nil, {}, {f: 0x80}, {f: 0}, {f: 1, "other": 1}, {"other": 1}} {
		if controlSubscriptionGranted(f, r) {
			t.Fatal("ungranted exact filter accepted")
		}
	}
	if !controlSubscriptionGranted(f, map[string]byte{f: 1}) {
		t.Fatal("exact QoS1 denied")
	}
}
