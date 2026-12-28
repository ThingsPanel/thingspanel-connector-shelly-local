package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type pollConfig struct {
	Endpoint, Username, Password    string
	IntervalSeconds, TimeoutSeconds int
	TemperatureAddon                bool
}
type sample struct {
	ID, Name string
	Values   map[string]any
	Observed time.Time
	Err      error
	Input    *inputObservation
}
type pollError struct {
	reason     string
	retryAfter time.Duration
}

func (e *pollError) Error() string { return e.reason }
func seconds(v map[string]any, k string, defaultValue, min, max int) (int, error) {
	raw, ok := v[k]
	if !ok || raw == nil {
		return defaultValue, nil
	}
	var i int
	switch n := raw.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n || n < float64(min) || n > float64(max) {
			return 0, fmt.Errorf("invalid %s", k)
		}
		i = int(n)
	case int:
		i = n
	case string:
		var e error
		i, e = strconv.Atoi(n)
		if e != nil {
			return 0, fmt.Errorf("invalid %s", k)
		}
	case json.Number:
		n64, e := n.Int64()
		if e != nil || n64 < int64(min) || n64 > int64(max) {
			return 0, fmt.Errorf("invalid %s", k)
		}
		i = int(n64)
	default:
		return 0, fmt.Errorf("invalid %s", k)
	}
	if i < min || i > max {
		return 0, fmt.Errorf("invalid %s", k)
	}
	return i, nil
}
func parseConfig(v map[string]any) (pollConfig, error) {
	c := pollConfig{Username: value(v, "username")}
	if c.Username == "" {
		c.Username = "admin"
	}
	c.Password, _ = v["password"].(string)
	endpoint := value(v, "base_url")
	u, e := url.Parse(endpoint)
	if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.Opaque != "" {
		return c, errors.New("base_url must be an absolute HTTP(S) origin only; no path, query, credentials, fragment")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && blockedAddress(ip) {
		return c, errors.New("forbidden address")
	}
	if len(endpoint) > 512 || strings.ContainsAny(endpoint, "\r\n\t ") {
		return c, errors.New("invalid base_url")
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return c, errors.New("invalid port")
		}
	}
	c.Endpoint = u.Scheme + "://" + strings.ToLower(u.Host)
	if len(c.Password) > 1024 || len(c.Username) > 256 || strings.ContainsAny(c.Username, ":\r\n") || strings.ContainsAny(c.Password, "\r\n") {
		return c, errors.New("invalid Basic authentication credentials")
	}
	if c.IntervalSeconds, e = seconds(v, "interval_seconds", 30, 10, 86400); e != nil {
		return c, e
	}
	if c.TimeoutSeconds, e = seconds(v, "timeout_seconds", 8, 1, 30); e != nil {
		return c, e
	}
	if raw, present := v["temperature_addon"]; present {
		flag, ok := raw.(bool)
		if !ok {
			return c, errors.New("invalid temperature_addon flag")
		}
		c.TemperatureAddon = flag
	}
	if c.TemperatureAddon && (v["control_enabled"] == true || v["input_events_enabled"] == true) {
		return c, errors.New("temperature mode is telemetry only")
	}
	if c.TemperatureAddon && (c.Password == "" || c.Username != "admin") {
		return c, errors.New("temperature add-on requires authorized admin Digest password")
	}
	return c, nil
}
func groupKey(c pollConfig) string {
	b, _ := json.Marshal(c)
	v := sha256.Sum256(b)
	return hex.EncodeToString(v[:])
}
func deviceNumber(_ pollConfig, id string) string {
	v := sha256.Sum256([]byte("shelly-local\x00" + id))
	return "shelly-" + hex.EncodeToString(v[:12])
}

var macPattern = regexp.MustCompile("^[0-9a-f]{12}$")
var remotePattern = regexp.MustCompile("^[0-9a-f]{12}/((relay|emeter|switch|pm1|em1|em):([0-9]|[1-5][0-9]|6[0-3])|input:[0-3])$")
var componentPattern = regexp.MustCompile("^(switch|pm1|em1|em):([0-9]|[1-5][0-9]|6[0-3])$")
var digestToken = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*=\s*(?:"([^"\\\r\n]*)"|([^,\s"]+))\s*(?:,\s*|$)`)
var digestSafe = regexp.MustCompile(`^[A-Za-z0-9_./+=:-]{1,512}$`)

func hash(v string) string { b := sha256.Sum256([]byte(v)); return hex.EncodeToString(b[:]) }
func digestHeader(challenge, realm, uri, password string) (string, error) {
	// RFC 7616 SHA-256 qop=auth; no MD5, no downgrades or arbitrary methods.
	if len(challenge) > 4096 || !strings.HasPrefix(challenge, "Digest ") || password == "" {
		return "", errors.New("unsupported digest challenge")
	}
	rest := strings.TrimSpace(strings.TrimPrefix(challenge, "Digest "))
	fields := map[string]string{}
	for rest != "" {
		m := digestToken.FindStringSubmatch(rest)
		if m == nil {
			return "", errors.New("invalid digest challenge")
		}
		key := strings.ToLower(m[1])
		if _, dup := fields[key]; dup {
			return "", errors.New("duplicate digest field")
		}
		val := m[2]
		if val == "" {
			val = m[3]
		}
		fields[key] = val
		rest = strings.TrimSpace(rest[len(m[0]):])
	}
	if fields["realm"] != realm || !digestSafe.MatchString(realm) || !digestSafe.MatchString(fields["nonce"]) || !strings.EqualFold(fields["algorithm"], "SHA-256") || fields["qop"] != "auth" {
		return "", errors.New("unsupported digest realm/algorithm/qop")
	}
	if fields["userhash"] == "true" {
		return "", errors.New("unsupported digest username hash")
	}
	var random [16]byte
	if _, e := rand.Read(random[:]); e != nil {
		return "", errors.New("client nonce generation failed")
	}
	cn := hex.EncodeToString(random[:])
	n := fields["nonce"]
	nc := "00000001"
	response := hash(hash("admin:"+realm+":"+password) + ":" + n + ":" + nc + ":" + cn + ":auth:" + hash("GET:"+uri))
	header := fmt.Sprintf(`Digest username="admin", realm="%s", nonce="%s", uri="%s", algorithm=SHA-256, response="%s", qop=auth, nc=%s, cnonce="%s"`, realm, n, uri, response, nc, cn)
	if v := fields["opaque"]; v != "" {
		if !digestSafe.MatchString(v) {
			return "", errors.New("invalid digest opaque")
		}
		header += fmt.Sprintf(`, opaque="%s"`, v)
	}
	return header, nil
}

var inputConfigPath = regexp.MustCompile(`^/rpc/Input\.GetConfig\?id=[0-3]$`)

func fetchJSON(ctx context.Context, c pollConfig, client *http.Client, path string, gen int, realm string, now time.Time) (map[string]any, error) {
	if path != "/shelly" && path != "/status" && path != "/rpc/Shelly.GetStatus" && !(gen > 1 && inputConfigPath.MatchString(path)) {
		return nil, errors.New("read-only endpoint not allowed")
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, c.Endpoint+path, nil)
	if e != nil {
		return nil, errors.New("invalid request")
	}
	req.Header.Set("Accept", "application/json")
	// Public discovery never sends credentials. Gen1 only uses Basic to /status.
	if path == "/status" && gen == 1 && c.Password != "" {
		req.SetBasicAuth(c.Username, c.Password)
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("HTTP network/TLS/timeout")
	}
	authenticated := false
	if resp.StatusCode == 401 && gen > 1 && (path == "/rpc/Shelly.GetStatus" || inputConfigPath.MatchString(path)) && c.Password != "" && c.Username == "admin" {
		hdr, err := digestHeader(resp.Header.Get("WWW-Authenticate"), realm, path, c.Password)
		resp.Body.Close()
		if err != nil {
			return nil, &pollError{reason: "unsupported authentication challenge", retryAfter: time.Minute}
		}
		req.Header.Set("Authorization", hdr)
		authenticated = true
		resp, e = client.Do(req)
		if e != nil {
			return nil, errors.New("authenticated HTTP request failed")
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		pe := &pollError{reason: fmt.Sprintf("HTTP status %d", resp.StatusCode)}
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			pe.retryAfter = time.Minute
		}
		if resp.StatusCode == 429 || resp.StatusCode == 503 {
			raw := resp.Header.Get("Retry-After")
			if i, err := strconv.Atoi(raw); err == nil && i > 0 && i <= 86400 {
				pe.retryAfter = time.Duration(i) * time.Second
			} else if t, err := http.ParseTime(raw); err == nil && t.After(now) {
				pe.retryAfter = t.Sub(now)
			}
		}
		return nil, pe
	}
	if c.TemperatureAddon && path == "/rpc/Shelly.GetStatus" && !authenticated {
		return nil, &pollError{reason: "temperature add-on protected status did not authenticate", retryAfter: time.Minute}
	}
	const limit = 2 << 20
	bytes, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || len(bytes) > limit {
		return nil, errors.New("invalid response size")
	}
	dec := json.NewDecoder(strings.NewReader(string(bytes)))
	dec.UseNumber()
	var obj map[string]any
	if e := dec.Decode(&obj); e != nil || obj == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid JSON object")
	}
	if _, exists := obj["error"]; exists {
		return nil, errors.New("upstream reported error")
	}
	return obj, nil
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, e := n.Float64()
		return f, e == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	default:
		return 0, false
	}
}
func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func asList(v any) []any         { m, _ := v.([]any); return m }
func stringv(v any) string       { s, _ := v.(string); return s }
func errorsPresent(m map[string]any, key string) bool {
	v, exists := m[key]
	if !exists {
		return false
	}
	l, ok := v.([]any)
	return !ok || len(l) > 0
}
func setNum(s *sample, key string, m map[string]any, k string, scale float64, required bool, nonnegative bool) {
	raw, exists := m[k]
	if !exists && !required {
		return
	}
	n, ok := number(raw)
	if !ok || (nonnegative && n < 0) {
		s.Err = errors.New("invalid or absent measurement")
		return
	}
	s.Values[key] = n * scale
}
func setBool(s *sample, key string, m map[string]any, k string) {
	n, ok := m[k].(bool)
	if !ok {
		s.Err = errors.New("invalid relay state")
		return
	}
	if n {
		s.Values[key] = float64(1)
	} else {
		s.Values[key] = float64(0)
	}
}
func newSample(mac, component, name string, now time.Time) sample {
	return sample{ID: mac + "/" + component, Name: name + " " + component, Values: map[string]any{}, Observed: now.UTC()}
}

var gen1Models = map[string]bool{"SHIX3-1": false, "SHSW-1": false, "SHSW-PM": true, "SHSW-25": true, "SHPLG-S": true, "SHPLG-1": true, "SHPLG2-1": true, "SHEM": true, "SHEM-3": true}
var gen2Names = map[string]bool{
	"shellyplus1": true, "shellyplus1pm": true, "shellyplus2pm": true, "shellyplus1mini": true, "shellyplus1pmmini": true,
	"shellypluspmmini": true, "shellypro1": true, "shellypro1pm": true, "shellypro2": true, "shellypro2pm": true, "shellypro3": true, "shellypro4pm": true, "shellyproem": true, "shellyproem50": true, "shellypro3em": true, "shellyplusplugs": true, "shellyplusplugm": true, "shellyplugs": true, "shellyplugm": true,
	"shelly1g3": true, "shelly1pmg3": true, "shelly2pmg3": true, "shelly1minig3": true, "shelly1pmminig3": true, "shellymini1pmg3": true, "shellypmminig3": true, "shelly3em63g3": true, "shellyemg3": true, "shellyplugsg3": true, "shellyplugmg3": true,
}

func identity(obj map[string]any) (mac, id, model string, gen int, err error) {
	mac = strings.ToLower(strings.ReplaceAll(stringv(obj["mac"]), ":", ""))
	if !macPattern.MatchString(mac) {
		err = errors.New("invalid Shelly MAC")
		return
	}
	if _, exists := obj["gen"]; !exists {
		gen = 1
	} else {
		g, ok := number(obj["gen"])
		if !ok || (g != 1 && g != 2 && g != 3 && g != 4) {
			err = errors.New("unsupported generation")
			return
		}
		gen = int(g)
	}
	if gen == 1 {
		model = stringv(obj["type"])
		if _, ok := gen1Models[model]; !ok {
			err = errors.New("model not in free scope")
		}
		return
	}
	id = strings.ToLower(stringv(obj["id"]))
	model = stringv(obj["model"])
	suffix := "-" + mac
	if isT030InputModel(gen, model, strings.TrimSuffix(id, suffix)) && strings.HasSuffix(id, suffix) {
		return
	}
	if !strings.HasSuffix(id, suffix) || !gen2Names[strings.TrimSuffix(id, suffix)] || model == "" || len(model) > 100 {
		err = errors.New("model not in supported free scope")
	}
	return
}

func gen1Samples(mac, model string, status map[string]any, now time.Time) []sample {
	if model == "SHIX3-1" {
		return gen1InputSamples(mac, model, status, now)
	}
	relays := asList(status["relays"])
	meters := asList(status["meters"])
	emeters := asList(status["emeters"])
	var out []sample
	for i, raw := range relays {
		if i >= 64 {
			break
		}
		s := newSample(mac, fmt.Sprintf("relay:%d", i), model, now)
		setBool(&s, "output", asMap(raw), "ison")
		// Shelly1 exposes a placeholder meter; never claim measured zero on non-metered model.
		if gen1Models[model] && len(emeters) == 0 && model != "SHEM" && model != "SHEM-3" {
			if i >= len(meters) {
				s.Err = errors.New("missing expected relay meter")
			} else {
				m := asMap(meters[i])
				if m["is_valid"] != true {
					s.Err = errors.New("invalid Gen1 meter")
				}
				setNum(&s, "active_power", m, "power", 1, true, false)
				setNum(&s, "energy_abs", m, "total", 1.0/60000, true, true)
			}
		}
		out = append(out, s)
	}
	for i, raw := range emeters {
		if i >= 64 {
			break
		}
		s := newSample(mac, fmt.Sprintf("emeter:%d", i), model, now)
		m := asMap(raw)
		if m["is_valid"] != true {
			s.Err = errors.New("invalid Gen1 emeter")
		}
		setNum(&s, "active_power", m, "power", 1, true, false)
		setNum(&s, "energy_import", m, "total", .001, true, true)
		setNum(&s, "energy_returned", m, "total_returned", .001, true, true)
		setNum(&s, "voltage", m, "voltage", 1, false, true)
		setNum(&s, "current", m, "current", 1, false, true)
		setNum(&s, "power_factor", m, "pf", 1, false, false)
		out = append(out, s)
	}
	return out
}
func gen2Samples(mac, model, deviceID string, status map[string]any, now time.Time) []sample {
	if isT030InputModel(2, model, strings.TrimSuffix(deviceID, "-"+mac)) || isT030InputModel(3, model, strings.TrimSuffix(deviceID, "-"+mac)) {
		return gen2InputSamples(mac, model, status, now)
	}
	var out []sample
	keys := make([]string, 0, len(status))
	for k := range status {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		parts := componentPattern.FindStringSubmatch(key)
		if parts == nil {
			continue
		}
		m := asMap(status[key])
		s := newSample(mac, key, model, now)
		index, _ := strconv.Atoi(parts[2])
		id, ok := number(m["id"])
		if !ok || id != float64(index) {
			s.Err = errors.New("component id mismatch")
		}
		if errorsPresent(m, "errors") {
			s.Err = errors.New("component error")
		}
		switch parts[1] {
		case "switch", "pm1":
			if parts[1] == "switch" {
				setBool(&s, "output", m, "output")
			}
			_, metered := m["apower"]
			product := strings.TrimSuffix(deviceID, "-"+mac)
			if metered || parts[1] == "pm1" || strings.Contains(product, "pm") || strings.Contains(product, "plug") {
				setNum(&s, "active_power", m, "apower", 1, true, false)
				setNum(&s, "energy_abs", asMap(m["aenergy"]), "total", .001, true, true)
				if v, exists := m["ret_aenergy"]; exists {
					setNum(&s, "energy_returned", asMap(v), "total", .001, true, true)
				}
				setNum(&s, "voltage", m, "voltage", 1, false, true)
				setNum(&s, "current", m, "current", 1, false, true)
				setNum(&s, "frequency", m, "freq", 1, false, true)
			}
		case "em1":
			setNum(&s, "active_power", m, "act_power", 1, true, false)
			setNum(&s, "voltage", m, "voltage", 1, false, true)
			setNum(&s, "current", m, "current", 1, false, true)
			setNum(&s, "power_factor", m, "pf", 1, false, false)
			d := asMap(status["em1data:"+parts[2]])
			if d != nil {
				if did, ok := number(d["id"]); !ok || did != float64(index) || errorsPresent(d, "errors") {
					s.Err = errors.New("em1data invalid")
				}
				setNum(&s, "energy_import", d, "total_act_energy", .001, true, true)
				setNum(&s, "energy_returned", d, "total_act_ret_energy", .001, true, true)
			}
		case "em":
			setNum(&s, "active_power", m, "total_act_power", 1, true, false)
			for _, p := range []string{"a", "b", "c"} {
				if errorsPresent(m, p+"_errors") {
					s.Err = errors.New("phase measurement error")
				}
				setNum(&s, p+"_active_power", m, p+"_act_power", 1, true, false)
				setNum(&s, p+"_voltage", m, p+"_voltage", 1, false, true)
				setNum(&s, p+"_current", m, p+"_current", 1, false, true)
			}
			d := asMap(status["emdata:"+parts[2]])
			if d != nil {
				if did, ok := number(d["id"]); !ok || did != float64(index) || errorsPresent(d, "errors") {
					s.Err = errors.New("emdata invalid")
				}
				// Per-phase directional counters only: don't imply cross-phase net energy.
				for _, p := range []string{"a", "b", "c"} {
					setNum(&s, p+"_energy_import", d, p+"_total_act_energy", .001, true, true)
					setNum(&s, p+"_energy_returned", d, p+"_total_act_ret_energy", .001, true, true)
				}
			}
		}
		if len(s.Values) == 0 {
			s.Err = errors.New("no usable telemetry")
		}
		out = append(out, s)
	}
	return out
}
func poll(ctx context.Context, c pollConfig, client *http.Client, now time.Time) ([]sample, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSeconds)*time.Second)
	defer cancel()
	info, e := fetchJSON(ctx, c, client, "/shelly", 0, "", now)
	if e != nil {
		return nil, e
	}
	mac, id, model, gen, e := identity(info)
	if e != nil {
		return nil, e
	}
	if c.TemperatureAddon {
		if e = temperatureAddonIdentity(info, mac, id, model, gen); e != nil {
			return nil, e
		}
	}
	var path string
	if gen == 1 {
		path = "/status"
	} else {
		path = "/rpc/Shelly.GetStatus"
		if c.Password != "" && c.Username != "admin" {
			return nil, errors.New("Gen2+ requires admin username")
		}
	}
	stat, e := fetchJSON(ctx, c, client, path, gen, id, now)
	if e != nil {
		return nil, e
	}
	statusMAC := stat["mac"]
	if gen > 1 {
		statusMAC = asMap(stat["sys"])["mac"]
	}
	if c.TemperatureAddon && statusMAC == nil {
		return nil, errors.New("temperature add-on status MAC missing")
	}
	if statusMAC != nil && strings.ToLower(strings.ReplaceAll(stringv(statusMAC), ":", "")) != mac {
		return nil, errors.New("status MAC mismatch")
	}
	var out []sample
	if c.TemperatureAddon {
		out = temperatureAddonSamples(mac, model, stat, now)
	} else if gen == 1 {
		out = gen1Samples(mac, model, stat, now)
		if model == "SHIX3-1" {
			for k := range out {
				if out[k].Input != nil {
					out[k].Input.Authenticated = info["auth"] == true && c.Password != "" && statusMAC != nil
				}
			}
		}
	} else if isT030InputModel(gen, model, strings.TrimSuffix(id, "-"+mac)) {
		configs := map[int]map[string]any{}
		for i := 0; i < 4; i++ {
			cf, err := fetchJSON(ctx, c, client, fmt.Sprintf("/rpc/Input.GetConfig?id=%d", i), gen, id, now)
			if err != nil {
				return nil, err
			}
			configs[i] = cf
		}
		out = gen2ConfiguredInputSamples(mac, model, stat, configs, now)
		for k := range out {
			if out[k].Input != nil {
				out[k].Input.Gen = gen
				out[k].Input.DeviceID = id
				out[k].Input.Authenticated = info["auth_en"] == true && c.Password != "" && c.Username == "admin" && statusMAC != nil
			}
		}
	} else {
		out = gen2Samples(mac, model, id, stat, now)
	}
	if len(out) == 0 {
		return nil, errors.New("no supported free read-only components")
	}
	return out, nil
}
