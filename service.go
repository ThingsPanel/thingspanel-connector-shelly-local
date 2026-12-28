// Derived from ThingsPanel HTTP Poll Connector (Apache-2.0); modified for P045 Shelly. See NOTICE.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

type pollState struct {
	mu       sync.Mutex
	client   *http.Client
	next     time.Time
	seq      uint64
	failures int
	samples  []sample
	err      error
}
type binding struct {
	config     pollConfig
	raw        map[string]any
	token      string
	remoteID   string
	generation uint64
	lastSeq    uint64
	client     mqtt.Client
	control    controlBinding
	input      inputEventState
}
type handler struct {
	allowedCIDRs    []*net.IPNet
	info            sdk.ConnectorInfo
	mu              sync.Mutex
	bound           map[string]*binding
	states          map[string]*pollState
	active          map[string]bool
	reconcile       chan struct{}
	nextGeneration  uint64
	publishOverride func(string, string, map[string]any, bool) error
	platform        *sdk.PlatformClient
	controlSlots    chan struct{}
	controlSeen     map[string]time.Time
	controlBusy     map[string]bool
	inputSessions   map[string]*inputSession
	inputNext       map[string]time.Time
}

func newHandler(info sdk.ConnectorInfo) *handler {
	allowed, _ := parseAllowCIDRs("127.0.0.0/8,::1/128")
	return &handler{info: info, allowedCIDRs: allowed, bound: map[string]*binding{}, states: map[string]*pollState{}, active: map[string]bool{}, reconcile: make(chan struct{}, 1), controlSlots: make(chan struct{}, 8), controlSeen: make(map[string]time.Time), controlBusy: make(map[string]bool), inputSessions: map[string]*inputSession{}, inputNext: map[string]time.Time{}}
}
func value(m map[string]any, key string) string { s, _ := m[key].(string); return strings.TrimSpace(s) }
func marshal(v any) string                      { b, _ := json.Marshal(v); return string(b) }
func clone(m map[string]any) map[string]any {
	// Preserve isolation between platform responses and poll workers.
	b, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if out == nil {
		return map[string]any{}
	}
	return out
}
func (h *handler) FormConfig(context.Context) (sdk.FormConfig, error) {
	return sdk.FormConfig{Schema: map[string]any{"type": "object", "title": "Shelly 本地组件监测（可授权开关）", "properties": map[string]any{
		"base_url":          map[string]any{"type": "string", "title": "设备地址，仅 origin"},
		"username":          map[string]any{"type": "string", "title": "设备账号（Gen2+ 固定 admin）", "default": "admin"},
		"password":          map[string]any{"type": "string", "title": "已授权密码（设备未启用认证时留空）", "inputType": "password"},
		"temperature_addon": map[string]any{"type": "boolean", "title": "Plus Add-on 外置温度（仅已核 Gen2 EU 型号和授权 Digest），独立采集模式", "default": false},
		"interval_seconds":  map[string]any{"type": "integer", "title": "采集周期（秒）", "minimum": 10, "maximum": 86400, "default": 30},
		"timeout_seconds":   map[string]any{"type": "integer", "title": "每轮超时（秒）", "minimum": 1, "maximum": 30, "default": 8},
	}, "required": []string{"base_url"}, "x-order": []string{"base_url", "username", "password", "temperature_addon", "interval_seconds", "timeout_seconds"}},
		UISchema: map[string]any{"password": map[string]any{"ui:widget": "password"}}}, nil
}
func (h *handler) FormConfigFor(ctx context.Context, req sdk.FormConfigRequest) (sdk.FormConfig, error) {
	if req.FormType == "CFG" {
		return sdk.FormConfig{Schema: map[string]any{"type": "object", "title": "Shelly MAC + component 绑定", "properties": map[string]any{"remote_id": map[string]any{"type": "string"}, "device_number": map[string]any{"type": "string"}, "control_enabled": map[string]any{"type": "boolean", "title": "允许本组件继电器开关（仅已授权开关负载）", "default": false}, "input_events_enabled": map[string]any{"type": "boolean", "title": "允许接收本输入通道实际按钮事件（被动观察）", "default": false}}, "required": []string{"remote_id", "device_number"}}}, nil
	}
	return h.FormConfig(ctx)
}
func (h *handler) RawFormDataFor(_ context.Context, req sdk.FormConfigRequest) (any, bool, error) {
	if req.FormType == "VCRT" {
		return map[string]any{}, true, nil
	}
	return nil, false, nil
}
func (h *handler) stateFor(c pollConfig) (*pollState, error) {
	key := groupKey(c)
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.states[key]; s != nil {
		return s, nil
	}
	if len(h.states) >= 512 {
		// Bounded state, reclaim only idle, expired, unbound states.
		used := map[string]bool{}
		for _, b := range h.bound {
			used[groupKey(b.config)] = true
		}
		for k, s := range h.states {
			if used[k] || h.active[k] || !s.mu.TryLock() {
				continue
			}
			if time.Now().After(s.next.Add(10 * time.Minute)) {
				s.client.CloseIdleConnections()
				delete(h.states, k)
			}
			s.mu.Unlock()
		}
		if len(h.states) >= 512 {
			return nil, errors.New("poll state capacity reached")
		}
	}
	s := &pollState{client: makeHTTPClient(c, h.allowedCIDRs...)}
	h.states[key] = s
	return s, nil
}
func (s *pollState) samplesDue(ctx context.Context, c pollConfig) ([]sample, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Now().Before(s.next) {
		return s.samples, s.seq, s.err
	}
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	now := time.Now()
	result, err := poll(ctx, c, s.client, now)
	s.seq++
	s.samples = result
	s.err = err
	delay := time.Duration(c.IntervalSeconds) * time.Second
	if err != nil {
		s.failures++
		n := s.failures
		if n > 6 {
			n = 6
		}
		backoff := time.Second * time.Duration(1<<n)
		if backoff > delay {
			delay = backoff
		}
		var pe *pollError
		if errors.As(err, &pe) && pe.retryAfter > delay {
			delay = pe.retryAfter
		}
	} else {
		s.failures = 0
	}
	if delay > 24*time.Hour {
		delay = 24 * time.Hour
	}
	s.next = time.Now().Add(delay)
	return s.samples, s.seq, s.err
}
func (h *handler) ListDevices(ctx context.Context, req sdk.DeviceListRequest) (sdk.DeviceListResponse, error) {
	var voucher map[string]any
	if err := json.Unmarshal([]byte(req.Voucher), &voucher); err != nil {
		return sdk.DeviceListResponse{}, errors.New("invalid access-point voucher")
	}
	c, err := parseConfig(voucher)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	state, err := h.stateFor(c)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	samples, _, err := state.samplesDue(ctx, c)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	var found []sdk.DiscoveredDevice
	for _, s := range samples {
		desc := "Shelly REST monitoring-only component"
		if strings.Contains(s.ID, "/relay:") || strings.Contains(s.ID, "/switch:") {
			desc = "Shelly REST monitoring; control is supported-model/auth gated and off by default"
		}
		if s.Err != nil {
			desc += "; mapping incomplete"
		}
		number := deviceNumber(c, s.ID)
		found = append(found, sdk.DiscoveredDevice{DeviceName: s.Name, DeviceNumber: number, Description: desc, ProtocolConfig: marshal(map[string]any{"remote_id": s.ID, "device_number": number})})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].DeviceNumber < found[j].DeviceNumber })
	page, size := req.Page, req.PageSize
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 10
	}
	if size > 100 {
		size = 100
	}
	if found == nil {
		found = []sdk.DiscoveredDevice{}
	}
	start := len(found)
	if page-1 <= len(found)/size {
		start = (page - 1) * size
	}
	if start > len(found) {
		start = len(found)
	}
	end := start + size
	if end > len(found) {
		end = len(found)
	}
	return sdk.DeviceListResponse{Total: len(found), List: found[start:end]}, nil
}
func (h *handler) OnDeviceAdd(ctx context.Context, req sdk.DeviceAddRequest) error {
	c, err := parseConfig(req.DeviceConfig)
	if err != nil {
		return err
	}
	remote := value(req.DeviceConfig, "remote_id")
	if req.DeviceID == "" || req.AccessToken == "" || remote == "" {
		return errors.New("binding requires device ID, device MQTT credential and remote ID")
	}
	if !validComponentBinding(c, remote) || value(req.DeviceConfig, "device_number") != deviceNumber(c, remote) {
		return errors.New("static identity mismatch")
	}
	if strings.ContainsAny(req.DeviceID, "/# +\x00\r\n") {
		return errors.New("invalid platform device ID")
	}
	if strings.Contains(remote, "/input:") {
		st, err := h.stateFor(c)
		if err != nil {
			return err
		}
		samples, _, err := st.samplesDue(ctx, c)
		if err != nil {
			return errors.New("input binding identity unavailable")
		}
		found := false
		for _, s := range samples {
			if s.ID == remote {
				found = true
				break
			}
		}
		if !found {
			return errors.New("input channel not discovered on exact supported model")
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if old := h.bound[req.DeviceID]; old != nil {
		old.control.clear()
		old.input.clear()
		h.cancelInputOriginLocked(old.config.Endpoint)
		if old.client != nil {
			old.client.Disconnect(100)
		}
	}
	h.nextGeneration++
	h.bound[req.DeviceID] = &binding{config: c, raw: clone(req.DeviceConfig), remoteID: remote, token: req.AccessToken, generation: h.nextGeneration}
	return nil
}
func (h *handler) OnConfigUpdate(ctx context.Context, req sdk.ConfigUpdateRequest) error {
	h.mu.Lock()
	b := h.bound[req.DeviceID]
	token := ""
	if b != nil {
		token = b.token
	}
	h.mu.Unlock()
	if b == nil {
		return errors.New("binding not found")
	}
	return h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: req.DeviceID, DeviceConfig: req.DeviceConfig, AccessToken: token})
}
func (h *handler) OnDeviceDelete(_ context.Context, req sdk.DeviceDeleteRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if old := h.bound[req.DeviceID]; old != nil {
		old.control.clear()
		old.input.clear()
		h.cancelInputOriginLocked(old.config.Endpoint)
		if old.client != nil {
			old.client.Disconnect(100)
		}
	}
	delete(h.bound, req.DeviceID)
	return nil
}
func (h *handler) OnEvent(context.Context, sdk.EventNotification) error {
	h.disableControl()
	h.disableInputEvents()
	select {
	case h.reconcile <- struct{}{}:
	default:
	}
	return nil
}
func (h *handler) snapshot() (map[string]map[string]any, map[string]string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cfg := map[string]map[string]any{}
	tok := map[string]string{}
	for id, b := range h.bound {
		cfg[id] = clone(b.raw)
		tok[id] = b.token
	}
	return cfg, tok
}
func (h *handler) clearBindings() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, b := range h.bound {
		b.control.clear()
		b.input.clear()
		h.cancelInputOriginLocked(b.config.Endpoint)
		if b.client != nil {
			b.client.Disconnect(100)
		}
		delete(h.bound, id)
	}
}

type jobBinding struct {
	id, remote string
	generation uint64
}
type pollJob struct {
	key      string
	cfg      pollConfig
	bindings []jobBinding
}

func (h *handler) jobs() []pollJob {
	h.mu.Lock()
	defer h.mu.Unlock()
	groups := map[string]*pollJob{}
	for id, b := range h.bound {
		key := groupKey(b.config)
		if h.active[key] {
			continue
		}
		if groups[key] == nil {
			groups[key] = &pollJob{key: key, cfg: b.config}
		}
		groups[key].bindings = append(groups[key].bindings, jobBinding{id: id, remote: b.remoteID, generation: b.generation})
	}
	out := make([]pollJob, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	return out
}
func (h *handler) runTelemetry(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var workers sync.WaitGroup
	sem := make(chan struct{}, 8)
	defer func() { workers.Wait(); h.clearBindings() }()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if h.info.MQTTBroker == "" && h.publishOverride == nil {
				continue
			}
			for _, j := range h.jobs() {
				select {
				case sem <- struct{}{}:
					h.mu.Lock()
					h.active[j.key] = true
					h.mu.Unlock()
					workers.Add(1)
					go func(job pollJob) {
						defer workers.Done()
						defer func() { h.mu.Lock(); delete(h.active, job.key); h.mu.Unlock(); <-sem }()
						h.runJob(ctx, job)
					}(j)
				default:
				}
			}
		}
	}
}
func (h *handler) runJob(ctx context.Context, j pollJob) {
	st, err := h.stateFor(j.cfg)
	if err != nil {
		return
	}
	samples, seq, problem := st.samplesDue(ctx, j.cfg)
	if ctx.Err() != nil || seq == 0 {
		return
	}
	byID := map[string]sample{}
	for _, s := range samples {
		byID[s.ID] = s
	}
	for _, entry := range j.bindings {
		s, found := byID[entry.remote]
		online := problem == nil && found && s.Err == nil
		var payload map[string]any
		if online {
			payload = map[string]any{}
			for k, v := range s.Values {
				payload[k] = v
			}
			payload["observed_at"] = s.Observed.UTC().Format(time.RFC3339Nano)
		}
		h.mu.Lock()
		b := h.bound[entry.id]
		if b != nil && b.generation == entry.generation && b.lastSeq != seq {
			// Mark each attempt once. On later requests the next poll retries a failed MQTT session.
			b.lastSeq = seq
			wasConnected := b.client != nil && b.client.IsConnected()
			if !wasConnected || !online {
				b.input.resetBaseline()
				b.input.ready = nil
			}
			if err := h.publishLocked(entry.id, b, payload, online); err != nil {
				b.input.resetBaseline()
				b.input.ready = nil
				slog.Warn("MQTT telemetry/status publish failed")
			} else if !online {
				slog.Warn("upstream poll or mapping unavailable")
			} else if s.Input != nil && s.Input.Gen == 1 {
				h.publishGen1InputLocked(entry.id, b, s)
			} else if s.Input != nil && s.Input.Gen > 1 {
				h.refreshWSInputLocked(ctx, b, s)
			}
		}
		h.mu.Unlock()
	}
	h.mu.Lock()
	h.stopIdleInputSessionLocked(j.cfg.Endpoint)
	h.mu.Unlock()
}
func (h *handler) publishLocked(id string, b *binding, payload map[string]any, online bool) error {
	if h.publishOverride != nil {
		return h.publishOverride(id, b.token, payload, online)
	}
	if h.info.MQTTBroker == "" || b.token == "" {
		return errors.New("MQTT unavailable")
	}
	if b.client == nil || !b.client.IsConnected() {
		if b.client != nil {
			b.client.Disconnect(100)
			b.client = nil
		}
		opts := mqtt.NewClientOptions().AddBroker(h.info.MQTTBroker).SetClientID("shelly-local-" + id).SetUsername(b.token).SetConnectTimeout(5 * time.Second).SetAutoReconnect(false).SetCleanSession(true)
		c := mqtt.NewClient(opts)
		tok := c.Connect()
		if !tok.WaitTimeout(6*time.Second) || tok.Error() != nil {
			c.Disconnect(100)
			return errors.New("MQTT connect failed")
		}
		b.client = c
		b.control.subscribed = false
	}
	if err := h.ensureControlSubscriptionLocked(id, b); err != nil {
		slog.Warn("control subscription unavailable; monitoring continues")
	}
	send := func(topic string, msg []byte) error {
		t := b.client.Publish(topic, 1, false, msg)
		if !t.WaitTimeout(5*time.Second) || t.Error() != nil {
			b.client.Disconnect(100)
			b.client = nil
			return errors.New("MQTT publish failed")
		}
		return nil
	}
	status := []byte("0")
	if online {
		body, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("invalid telemetry")
		}
		if err := send("devices/telemetry", body); err != nil {
			return err
		}
		status = []byte("1")
	}
	return send("devices/status/"+id, status)
}
