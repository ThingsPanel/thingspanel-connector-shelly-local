package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// Explicit authenticated, inbound-device websocket. Read-only RPC only. No
// MQTT credential reuse, device changes, arbitrary path or user-supplied method.
func openInputWS(ctx context.Context, c pollConfig, allowed []*net.IPNet, deviceID string) (*websocket.Conn, string, float64, error) {
	if c.Username != "admin" || c.Password == "" || len(allowed) == 0 {
		return nil, "", 0, errors.New("authenticated WS required")
	}
	u, e := url.Parse(c.Endpoint)
	if e != nil {
		return nil, "", 0, e
	}
	if u.Scheme == "http" {
		u.Scheme = "ws"
	} else if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		return nil, "", 0, errors.New("invalid WS origin")
	}
	u.Path = "/rpc"
	transport := makeHTTPClient(c, allowed...).Transport.(*http.Transport)
	d := websocket.Dialer{NetDialContext: transport.DialContext, HandshakeTimeout: time.Duration(c.TimeoutSeconds) * time.Second, Proxy: nil}
	ws, resp, e := d.DialContext(ctx, u.String(), nil)
	if e != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return nil, "", 0, errors.New("WS dial failed")
	}
	handshakeDone := make(chan struct{})
	defer close(handshakeDone)
	go func() {
		select {
		case <-ctx.Done():
			ws.Close()
		case <-handshakeDone:
		}
	}()
	ok := false
	defer func() {
		if !ok {
			ws.Close()
		}
	}()
	ws.SetReadLimit(65536)
	var nonce [8]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return nil, "", 0, e
	}
	src := "tp-input-" + hex.EncodeToString(nonce[:])
	send := func(id int, auth map[string]any) error {
		req := map[string]any{"id": id, "src": src, "method": "Shelly.GetStatus"}
		if auth != nil {
			req["auth"] = auth
		}
		ws.SetWriteDeadline(time.Now().Add(time.Duration(c.TimeoutSeconds) * time.Second))
		return ws.WriteJSON(req)
	}
	read := func() (map[string]any, error) {
		ws.SetReadDeadline(time.Now().Add(time.Duration(c.TimeoutSeconds) * time.Second))
		_, raw, e := ws.ReadMessage()
		if e != nil {
			return nil, e
		}
		return wsObject(raw)
	}
	if send(1, nil) != nil {
		return nil, "", 0, errors.New("WS challenge request failed")
	}
	challenge, e := read()
	if e != nil {
		return nil, "", 0, e
	}
	if !responseIdentity(challenge, deviceID, src, 1) {
		return nil, "", 0, errors.New("WS challenge identity rejected")
	}
	errFrame := asMap(challenge["error"])
	code, valid := number(errFrame["code"])
	if !valid || code != 401 {
		return nil, "", 0, errors.New("WS authentication challenge required")
	}
	challengeObj, e := wsObject([]byte(stringv(errFrame["message"])))
	if e != nil {
		return nil, "", 0, e
	}
	auth, e := wsDigestAuth(challengeObj, deviceID, c.Password)
	if e != nil {
		return nil, "", 0, e
	}
	if send(2, auth) != nil {
		return nil, "", 0, errors.New("WS authentication request failed")
	}
	result, e := read()
	if e != nil || !responseIdentity(result, deviceID, src, 2) || result["error"] != nil {
		return nil, "", 0, errors.New("WS authentication failed")
	}
	sys := asMap(asMap(result["result"])["sys"])
	mac := strings.ToLower(strings.ReplaceAll(stringv(sys["mac"]), ":", ""))
	floor, valid := number(sys["unixtime"])
	// UTC device clock is required for truthful live observation boundaries.
	// Reject stale/unsynced clocks, do not set device time or infer events.
	if !macPattern.MatchString(mac) || !strings.HasSuffix(deviceID, "-"+mac) || !valid || floor <= 0 || absSeconds(float64(time.Now().Unix())-floor) > 120 {
		return nil, "", 0, errors.New("WS status identity/clock rejected")
	}
	for i := 0; i < 4; i++ {
		m := asMap(asMap(result["result"])[fmt.Sprintf("input:%d", i)])
		id, idok := number(m["id"])
		if !idok || id != float64(i) {
			return nil, "", 0, errors.New("WS status channel identity rejected")
		}
	}
	if ctx.Err() != nil {
		return nil, "", 0, ctx.Err()
	}
	ok = true
	return ws, src, floor + 1, nil
}
func absSeconds(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
func wsObject(raw []byte) (map[string]any, error) {
	if len(raw) > 65536 {
		return nil, errors.New("WS frame too large")
	}
	scan := json.NewDecoder(strings.NewReader(string(raw)))
	scan.UseNumber()
	if !uniqueWSJSON(scan, 0) {
		return nil, errors.New("invalid or duplicate WS fields")
	}
	if _, e := scan.Token(); e != io.EOF {
		return nil, errors.New("trailing WS JSON")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var obj map[string]any
	if dec.Decode(&obj) != nil || obj == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid WS object")
	}
	return obj, nil
}
func uniqueWSJSON(d *json.Decoder, depth int) bool {
	if depth > 16 {
		return false
	}
	t, e := d.Token()
	if e != nil {
		return false
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			s, ok := k.(string)
			if e != nil || !ok || seen[s] {
				return false
			}
			seen[s] = true
			if !uniqueWSJSON(d, depth+1) {
				return false
			}
		}
		end, e := d.Token()
		return e == nil && end == json.Delim('}')
	case json.Delim('['):
		for d.More() {
			if !uniqueWSJSON(d, depth+1) {
				return false
			}
		}
		end, e := d.Token()
		return e == nil && end == json.Delim(']')
	default:
		return t != json.Delim('}') && t != json.Delim(']')
	}
}
func responseIdentity(v map[string]any, device, src string, id int) bool {
	n, ok := number(v["id"])
	return ok && n == float64(id) && v["src"] == device && v["dst"] == src && v["method"] == nil
}
func wsDigestAuth(ch map[string]any, device, password string) (map[string]any, error) {
	if ch["auth_type"] != "digest" || ch["realm"] != device || ch["algorithm"] != "SHA-256" || password == "" {
		return nil, errors.New("unsupported WS digest challenge")
	}
	n := ch["nonce"]
	var nonce string
	switch v := n.(type) {
	case string:
		if !digestSafe.MatchString(v) {
			return nil, errors.New("invalid WS nonce")
		}
		nonce = v
	case json.Number:
		if z, e := v.Int64(); e != nil || z < 0 {
			return nil, errors.New("invalid legacy nonce")
		}
		nonce = v.String()
		if nc, ok := number(ch["nc"]); !ok || nc != 1 {
			return nil, errors.New("invalid legacy counter")
		}
	default:
		return nil, errors.New("unsupported WS nonce")
	}
	var r [4]byte
	if _, e := rand.Read(r[:]); e != nil {
		return nil, e
	}
	cn := binary.BigEndian.Uint32(r[:]) & 0x7fffffff
	response := hash(hash("admin:"+device+":"+password) + ":" + nonce + ":00000001:" + strconv.FormatUint(uint64(cn), 10) + ":auth:" + hash("dummy_method:dummy_uri"))
	return map[string]any{"realm": device, "username": "admin", "nonce": n, "cnonce": cn, "nc": "00000001", "response": response, "algorithm": "SHA-256"}, nil
}

type wsInputEvent struct {
	Channel   int
	Type      string
	Timestamp float64
}

func decodeInputEvents(obj map[string]any, device, src string, floor, now float64) []wsInputEvent {
	if obj["src"] != device || obj["dst"] != src || obj["method"] != "NotifyEvent" || obj["error"] != nil || obj["id"] != nil {
		return nil
	}
	params := asMap(obj["params"])
	ts, ok := number(params["ts"])
	if !ok || ts < floor || absSeconds(ts-now) > 120 {
		return nil
	}
	list := asList(params["events"])
	if len(list) > 80 {
		return nil
	}
	out := make([]wsInputEvent, 0, len(list))
	for _, v := range list {
		m := asMap(v)
		id, ok := number(m["id"])
		et, eok := number(m["ts"])
		kind := stringv(m["event"])
		if !ok || id < 0 || id > 3 || id != float64(int(id)) || stringv(m["component"]) != fmt.Sprintf("input:%d", int(id)) || !gen2Event[kind] || !eok || et < floor || et > ts || absSeconds(et-now) > 120 {
			continue
		}
		out = append(out, wsInputEvent{Channel: int(id), Type: kind, Timestamp: et})
	}
	return out
}

type inputSession struct {
	cancel        context.CancelFunc
	group, device string
}

func (h *handler) cancelInputOriginLocked(origin string) {
	if s := h.inputSessions[origin]; s != nil {
		s.cancel()
	}
}
func (h *handler) uniqueInputRemoteLocked(id, remote string) bool {
	for other, b := range h.bound {
		if other != id && b.remoteID == remote {
			return false
		}
	}
	return true
}
func (h *handler) readyForInputLocked(id string, b *binding, origin, group, device string, now time.Time) bool {
	o := b.input.ready
	return o != nil && o.Enabled && o.Authenticated && o.Mode == "button" && o.DeviceID == device && b.config.Endpoint == origin && groupKey(b.config) == group && now.Before(b.input.readyUntil) && now.Before(b.input.authUntil) && h.uniqueInputRemoteLocked(id, b.remoteID) && b.client != nil && b.client.IsConnected()
}
func (h *handler) stopIdleInputSessionLocked(origin string) {
	s := h.inputSessions[origin]
	if s == nil {
		return
	}
	for id, b := range h.bound {
		if h.readyForInputLocked(id, b, origin, s.group, s.device, time.Now()) {
			return
		}
	}
	s.cancel()
}

// Only one authenticated device WS per origin. No session without a current
// exact discovered enabled button with per-device authenticated entitlement.
func (h *handler) refreshWSInputLocked(ctx context.Context, b *binding, s sample) {
	o := s.Input
	b.input.ready = nil
	if o == nil || o.Mode != "button" || !o.Enabled || !o.Authenticated || b.remoteID != s.ID || time.Now().After(b.input.authUntil) || b.config.IntervalSeconds > 60 || s.Observed.Before(b.input.authSince) {
		return
	}
	cp := *o
	b.input.ready = &cp
	b.input.readyUntil = s.Observed.Add(time.Duration(b.config.IntervalSeconds+b.config.TimeoutSeconds+5) * time.Second)
	origin := b.config.Endpoint
	for k, t := range h.inputNext {
		if time.Now().After(t) {
			delete(h.inputNext, k)
		}
	}
	key := groupKey(b.config)
	if h.inputSessions[origin] != nil || time.Now().Before(h.inputNext[origin]) || len(h.inputSessions) >= 16 || (h.inputNext[origin].IsZero() && len(h.inputNext) >= 512) {
		return
	}
	// No duplicate configuration groups using the same device origin.
	for _, other := range h.bound {
		if other.config.Endpoint == origin && groupKey(other.config) != key {
			return
		}
	}
	cctx, cancel := context.WithCancel(ctx)
	sess := &inputSession{cancel: cancel, group: key, device: o.DeviceID}
	h.inputSessions[origin] = sess
	go h.runInputWS(cctx, b.config, sess)
}
func (h *handler) runInputWS(ctx context.Context, c pollConfig, s *inputSession) {
	delay := time.Minute
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.inputSessions[c.Endpoint] == s {
			delete(h.inputSessions, c.Endpoint)
			h.inputNext[c.Endpoint] = time.Now().Add(delay)
		}
		// Bound inactive cooldown entries to avoid an unbounded map.
		for k, v := range h.inputNext {
			if time.Now().After(v) {
				delete(h.inputNext, k)
			}
		}
	}()
	ws, src, floor, e := openInputWS(ctx, c, h.allowedCIDRs, s.device)
	if e != nil {
		return
	}
	delay = 10 * time.Second
	defer ws.Close()
	// Context cancel closes read immediately; no background receive after unbind.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			ws.Close()
		case <-done:
		}
	}()
	gate := wsEventRate{}
	for ctx.Err() == nil {
		ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		typ, raw, e := ws.ReadMessage()
		if e != nil {
			return
		}
		if typ != websocket.TextMessage {
			continue
		}
		if !gate.allow(time.Now(), 1) {
			delay = time.Minute
			return
		}
		obj, e := wsObject(raw)
		if e != nil {
			continue
		}
		if obj["src"] == s.device && obj["dst"] == src && obj["method"] == "NotifyEvent" {
			changed := false
			for _, v := range asList(asMap(obj["params"])["events"]) {
				if asMap(v)["event"] == "config_changed" {
					changed = true
				}
			}
			if changed {
				h.mu.Lock()
				for _, b := range h.bound {
					if b.config.Endpoint == c.Endpoint {
						b.input.ready = nil
					}
				}
				h.mu.Unlock()
				return
			}
		}
		now := time.Now()
		events := decodeInputEvents(obj, s.device, src, floor, float64(now.UnixNano())/1e9)
		if len(events) > 1 && !gate.allow(now, len(events)-1) {
			delay = time.Minute
			return
		}
		for _, event := range events {
			if ctx.Err() != nil {
				return
			}
			h.mu.Lock()
			if h.inputSessions[c.Endpoint] != s {
				h.mu.Unlock()
				return
			}
			for id, b := range h.bound {
				if !h.readyForInputLocked(id, b, c.Endpoint, s.group, s.device, now) || b.input.ready.Channel != event.Channel {
					continue
				}
				// Dedup tuple is stable across websocket reconnect, not a vendor UUID:
				// indistinguishable identical timestamps are conservatively coalesced.
				key := hash(s.device + "\x00" + fmt.Sprint(event.Channel) + "\x00" + event.Type + "\x00" + strconv.FormatFloat(event.Timestamp, 'g', -1, 64))
				if b.input.seen == nil {
					b.input.seen = map[string]time.Time{}
				}
				for k, t := range b.input.seen {
					if now.Sub(t) > 10*time.Minute {
						delete(b.input.seen, k)
					}
				}
				if _, dup := b.input.seen[key]; dup || len(b.input.seen) >= 1024 {
					continue
				}
				b.input.seen[key] = now
				// No event retransmission or stored backlog; the direct credential
				// scopes the platform ingress to this actual device. Native CE dedup
				// also keys on source event ID, device and tenant.
				h.publishInputEventLocked(b, &nativeInputEvent{SourceID: key, Method: "input_" + event.Type, Params: map[string]any{"channel": event.Channel, "source_timestamp": event.Timestamp, "observed_at": now.UTC().Format(time.RFC3339Nano)}})
			}
			h.mu.Unlock()
		}
	}
}

// Bound observed frames/events per rolling minute; on overload close session and
// back off, do not synthesize or queue missing events.
type wsEventRate struct{ times []time.Time }

func (g *wsEventRate) allow(now time.Time, n int) bool {
	if n < 0 || n > 80 {
		return false
	}
	i := 0
	for i < len(g.times) && now.Sub(g.times[i]) >= time.Minute {
		i++
	}
	g.times = g.times[i:]
	if len(g.times)+n > 80 {
		return false
	}
	for j := 0; j < n; j++ {
		g.times = append(g.times, now)
	}
	return true
}
