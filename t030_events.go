package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

type inputEventState struct {
	ready          *inputObservation
	readyUntil     time.Time
	seen           map[string]time.Time
	authUntil      time.Time
	authSince      time.Time
	number, tenant string
	baseline       bool
	lastCount      uint16
	lastUptime     int64
	epoch          string
}

func (s *inputEventState) resetBaseline() { s.baseline = false; s.epoch = "" }
func (s *inputEventState) clear()         { *s = inputEventState{} }
func (h *handler) disableInputEvents() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, b := range h.bound {
		b.input.clear()
	}
	for origin := range h.inputSessions {
		h.cancelInputOriginLocked(origin)
	}
}
func (h *handler) applyInputEntitlement(id string, dev, cfg map[string]any, token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bound[id]
	if b == nil {
		return
	}
	remote := value(cfg, "remote_id")
	if h.platform == nil || h.info.ServiceIdentifier != "shelly-local" || !strings.Contains(remote, "/input:") || !remotePattern.MatchString(remote) || cfg["input_events_enabled"] != true || dev["is_enabled"] != "enabled" || dev["activate_flag"] != "active" || value(dev, "tenant_id") == "" || !controlTopicID.MatchString(value(dev, "device_number")) || token == "" || b.token != token || !sameConfig(b.raw, cfg) {
		b.input.clear()
		h.stopIdleInputSessionLocked(b.config.Endpoint)
		return
	}
	// Fresh signed/managed access-list, renewed by stock reconciliation. Fail closed on loss.
	number, tenant := value(dev, "device_number"), value(dev, "tenant_id")
	if b.input.number != number || b.input.tenant != tenant {
		b.input.clear()
		h.cancelInputOriginLocked(b.config.Endpoint)
		b.input.number = number
		b.input.tenant = tenant
	}
	if b.input.authUntil.IsZero() || time.Now().After(b.input.authUntil) {
		b.input.authSince = time.Now()
		b.input.resetBaseline()
		b.input.ready = nil
	}
	b.input.authUntil = time.Now().Add(90 * time.Second)
}

type nativeInputEvent struct {
	SourceID string         `json:"source_event_id"`
	Method   string         `json:"method"`
	Params   map[string]any `json:"params"`
}

// Gen1 best-effort observation only: no event replay after initial bind, upstream
// loss, counter wrap/reset, or network loss. A jump denotes unobserved counters,
// not fabricated presses. A still-live code represents only the latest one.
func (st *inputEventState) observeGen1(remote string, ob *inputObservation, now time.Time) *nativeInputEvent {
	if ob == nil || ob.Gen != 1 || !ob.Authenticated || !ob.CounterValid || !ob.UptimeValid || !ob.Enabled || now.After(st.authUntil) || now.Before(st.authSince) {
		st.resetBaseline()
		return nil
	}
	if !st.baseline || ob.Count < st.lastCount || ob.Uptime < st.lastUptime {
		var nonce [16]byte
		if _, e := rand.Read(nonce[:]); e != nil {
			st.resetBaseline()
			return nil
		}
		st.epoch = hex.EncodeToString(nonce[:])
		st.baseline = true
		st.lastCount = ob.Count
		st.lastUptime = ob.Uptime
		return nil
	}
	if ob.Count == st.lastCount {
		st.lastUptime = ob.Uptime
		return nil
	}
	delta := int(ob.Count) - int(st.lastCount)
	st.lastCount = ob.Count
	st.lastUptime = ob.Uptime
	method := gen1Event[ob.Code]
	if method == "" {
		return nil
	}
	id := hash(remote + "\x00" + st.epoch + "\x00" + fmt.Sprint(ob.Count))
	return &nativeInputEvent{SourceID: id, Method: "input_" + method, Params: map[string]any{"channel": ob.Channel, "counter": ob.Count, "event_code": ob.Code, "unobserved_before": delta - 1, "observed_at": now.UTC().Format(time.RFC3339Nano)}}
}
func (h *handler) publishGen1InputLocked(id string, b *binding, s sample) {
	if !h.uniqueInputRemoteLocked(id, b.remoteID) || b.remoteID != s.ID || b.client == nil || !b.client.IsConnected() {
		b.input.resetBaseline()
		return
	}
	ev := b.input.observeGen1(b.remoteID, s.Input, s.Observed)
	if ev == nil {
		return
	}
	if !h.publishInputEventLocked(b, ev) {
		b.input.resetBaseline()
	}
}
func (h *handler) publishInputEventLocked(b *binding, ev *nativeInputEvent) bool {
	if ev == nil || b.client == nil || !b.client.IsConnected() || time.Now().After(b.input.authUntil) {
		return false
	}
	raw, e := json.Marshal(ev)
	if e != nil {
		return false
	}
	pub := b.client.Publish("devices/event/"+ev.SourceID, 1, false, raw)
	if !pub.WaitTimeout(3*time.Second) || pub.Error() != nil {
		slog.Warn("input event publish unavailable; no replay")
		return false
	}
	return true
}
