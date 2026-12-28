package main

// Vendor control core. Platform integration uses only the scoped, authenticated MQTT
// route in platform_control_candidate.go. No SDK HTTP command callback.
import (
	"context"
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
)

var gen1RelayChannels = map[string]int{"SHSW-1": 1, "SHSW-PM": 1, "SHSW-25": 2, "SHPLG-S": 1}
var gen2SwitchChannels = map[string]int{"shellyplus1": 1, "shellyplus1pm": 1, "shellyplus2pm": 2, "shellyplus1mini": 1, "shellyplus1pmmini": 1, "shellypro1": 1, "shellypro1pm": 1, "shellypro2": 2, "shellypro2pm": 2, "shellypro3": 3, "shellypro4pm": 4, "shellyplusplugs": 1, "shellyplusplugm": 1, "shellyplugs": 1, "shellyplugm": 1, "shelly1minig3": 1, "shelly1pmminig3": 1, "shellyplugsg3": 1, "shellyplugmg3": 1}

type relayIdentity struct {
	mac, id, model string
	gen, channel   int
}

func relayTarget(info map[string]any, remote string) (relayIdentity, error) {
	mac, id, model, gen, e := identity(info)
	out := relayIdentity{mac: mac, id: id, model: model, gen: gen}
	if e != nil || !remotePattern.MatchString(remote) || !strings.HasPrefix(remote, mac+"/") {
		return out, errors.New("control identity mismatch")
	}
	parts := strings.Split(strings.TrimPrefix(remote, mac+"/"), ":")
	n, e := strconv.Atoi(parts[1])
	if e != nil {
		return out, errors.New("invalid channel")
	}
	out.channel = n
	if gen == 1 {
		if info["auth"] != true || parts[0] != "relay" || n >= gen1RelayChannels[model] {
			return out, errors.New("not an authenticated in-scope relay")
		}
	} else {
		name := strings.TrimSuffix(id, "-"+mac)
		if info["auth_en"] != true || parts[0] != "switch" || n >= gen2SwitchChannels[name] || gen == 4 {
			return out, errors.New("not an authenticated in-scope switch")
		}
	}
	return out, nil
}

func observedRelay(status map[string]any, target relayIdentity) (bool, error) {
	if target.gen == 1 {
		// A cover/roller profile is never a relay control target even on a dual-output device.
		if len(asList(status["rollers"])) > 0 || status["overtemperature"] == true {
			return false, errors.New("roller profile not supported")
		}
		relays := asList(status["relays"])
		if target.channel >= len(relays) {
			return false, errors.New("missing bound relay")
		}
		m := asMap(relays[target.channel])
		if m == nil || m["overpower"] == true || m["overtemperature"] == true || errorsPresent(m, "errors") {
			return false, errors.New("relay unavailable")
		}
		b, ok := m["ison"].(bool)
		if !ok {
			return false, errors.New("invalid relay state")
		}
		return b, nil
	}
	m := asMap(status[fmt.Sprintf("switch:%d", target.channel)])
	id, ok := number(m["id"])
	if !ok || int(id) != target.channel || id != float64(target.channel) || errorsPresent(m, "errors") {
		return false, errors.New("switch missing, mismatched or faulted")
	}
	b, ok := m["output"].(bool)
	if !ok {
		return false, errors.New("invalid switch state")
	}
	return b, nil
}

func controlResponse(resp *http.Response) (map[string]any, error) {
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("control HTTP rejected")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if e != nil || len(b) > 65536 {
		return nil, errors.New("control response invalid size")
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	m := map[string]any{}
	start, e := d.Token()
	if e != nil || start != json.Delim('{') {
		return nil, errors.New("control response is not an object")
	}
	for d.More() {
		k, e := d.Token()
		key, ok := k.(string)
		if e != nil || !ok {
			return nil, errors.New("control response field malformed")
		}
		if _, dup := m[key]; dup {
			return nil, errors.New("duplicate control response field")
		}
		var value any
		if d.Decode(&value) != nil {
			return nil, errors.New("control response field malformed")
		}
		m[key] = value
	}
	end, e := d.Token()
	if e != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil, errors.New("control response invalid")
	}
	if _, exists := m["error"]; exists {
		return nil, errors.New("control upstream error")
	}
	return m, nil
}

// performRelayCandidate requires opt-in from the *bound* asset and a fresh authenticated
// observed state. No arbitrary operation, channel, URL, toggle, timer, or device credentials
// can be supplied in a downlink. Failure after sending is unknown, never retried as success.
func performRelayCandidate(parent context.Context, c pollConfig, cidrs []*net.IPNet, remote string, optIn bool, want bool) (bool, error) {
	if !optIn || c.Password == "" {
		return false, errors.New("control opt-in and explicit authentication required")
	}
	u, e := url.Parse(c.Endpoint)
	if e != nil || net.ParseIP(u.Hostname()) == nil {
		return false, errors.New("control requires explicit fixed IP endpoint")
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(c.TimeoutSeconds)*time.Second)
	defer cancel()
	client := makeHTTPClient(c, cidrs...)
	client.Transport.(*http.Transport).DisableKeepAlives = true
	defer client.CloseIdleConnections()
	info, e := fetchJSON(ctx, c, client, "/shelly", 1, "", time.Now())
	if e != nil {
		return false, e
	}
	tgt, e := relayTarget(info, remote)
	if e != nil {
		return false, e
	}
	statusPath := "/status"
	if tgt.gen > 1 {
		statusPath = "/rpc/Shelly.GetStatus"
		if c.Username != "admin" {
			return false, errors.New("Gen2 requires admin")
		}
	}
	s, e := fetchJSON(ctx, c, client, statusPath, tgt.gen, tgt.id, time.Now())
	if e != nil {
		return false, e
	}
	prior, e := observedRelay(s, tgt)
	if e != nil {
		return false, e
	}
	var path string
	if tgt.gen == 1 {
		path = fmt.Sprintf("/relay/%d?turn=%s", tgt.channel, map[bool]string{true: "on", false: "off"}[want])
	} else {
		path = fmt.Sprintf("/rpc/Switch.Set?id=%d&on=%t", tgt.channel, want)
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, c.Endpoint+path, nil)
	if e != nil {
		return false, errors.New("control request invalid")
	}
	req.Header.Set("Accept", "application/json")
	if tgt.gen == 1 {
		req.SetBasicAuth(c.Username, c.Password)
	} else {
		// Challenge using read endpoint only. Never send an unauthenticated mutation or repeat one.
		authReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.Endpoint+statusPath, nil)
		authResp, e := client.Do(authReq)
		if e != nil {
			return false, errors.New("control challenge unavailable")
		}
		authResp.Body.Close()
		if authResp.StatusCode != 401 {
			return false, errors.New("control requires active digest authentication")
		}
		hdr, e := digestHeader(authResp.Header.Get("WWW-Authenticate"), tgt.id, path, c.Password)
		if e != nil {
			return false, e
		}
		req.Header.Set("Authorization", hdr)
	}
	resp, e := client.Do(req)
	if e != nil {
		return false, errors.New("control outcome unknown; no retry")
	}
	ack, e := controlResponse(resp)
	if e != nil {
		return false, e
	}
	if tgt.gen == 1 {
		b, ok := ack["ison"].(bool)
		if !ok || b != want || ack["overpower"] == true || errorsPresent(ack, "errors") {
			return false, errors.New("relay acknowledgment mismatch")
		}
	} else {
		b, ok := ack["was_on"].(bool)
		if !ok || b != prior {
			return false, errors.New("switch acknowledgment mismatch")
		}
	}
	// Reconfirm identity then retrieve a new authenticated status. Never return requested
	// state or acknowledgement as telemetry. No synthesized measurements.
	info, e = fetchJSON(ctx, c, client, "/shelly", 1, "", time.Now())
	if e != nil {
		return false, e
	}
	latest, e := relayTarget(info, remote)
	if e != nil || latest != tgt {
		return false, errors.New("control readback identity changed")
	}
	s, e = fetchJSON(ctx, c, client, statusPath, tgt.gen, tgt.id, time.Now())
	if e != nil {
		return false, e
	}
	got, e := observedRelay(s, tgt)
	if e != nil || got != want {
		return false, errors.New("control readback unconfirmed")
	}
	return got, nil
}
