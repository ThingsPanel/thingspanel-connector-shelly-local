// Package fixture contains synthetic examples only, not captured real devices.
package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const Password = "lab-shelly-password"
const MAC = "aabbccddeeff"
const Pro4PMMAC = "aabbccddee40"
const Nonce = "fixtureNonce0123"

type Device struct {
	InputLab                 bool
	TemperatureLab           bool
	TemperatureMAC           string
	TemperatureReads         atomic.Int64
	TemperatureChallenges    atomic.Int64
	TemperatureRejected      atomic.Int64
	TemperatureWriteAttempts atomic.Int64
	inputLab                 labInputState
	Mode                     string
	Model                    string
	IDPrefix                 string
	Fault                    atomic.Int64
	Requests                 atomic.Int64
	// Explicitly enabled only in the disposable CI synthetic device.
	ControlLab     bool
	OutputOff      atomic.Bool
	Writes         atomic.Int64
	MultiOutputOff [4]atomic.Bool
	MultiWrites    [4]atomic.Int64
	InputCount     atomic.Int64
	InputCode      atomic.Value
	ButtonMode     atomic.Bool
	DisabledInput  atomic.Bool
}

func hash(s string) string { x := sha256.Sum256([]byte(s)); return hex.EncodeToString(x[:]) }

var param = regexp.MustCompile(`([a-z]+)=(?:"([^"]*)"|([^,\s]+))`)

func validDigest(s, realm, path string) bool {
	if !strings.HasPrefix(s, "Digest ") {
		return false
	}
	f := map[string]string{}
	for _, m := range param.FindAllStringSubmatch(s, -1) {
		v := m[2]
		if v == "" {
			v = m[3]
		}
		f[m[1]] = v
	}
	expected := hash(hash("admin:"+realm+":"+Password) + ":" + Nonce + ":00000001:" + f["cnonce"] + ":auth:" + hash("GET:"+path))
	return f["realm"] == realm && f["username"] == "admin" && f["nonce"] == Nonce && f["uri"] == path && f["nc"] == "00000001" && f["qop"] == "auth" && f["algorithm"] == "SHA-256" && f["cnonce"] != "" && f["response"] == expected
}
func (d *Device) identity() (map[string]any, string, bool) {
	if d.Mode == "gen1i3" {
		return map[string]any{"mac": "AABBCCDDEE01", "type": "SHIX3-1", "auth": true}, "", true
	}
	if d.Mode == "plusi4" || d.Mode == "plusi4dc" || d.Mode == "i4g3" {
		vals := map[string][]any{"plusi4": {"shellyplusi4", "SNSN-0024X", "aabbccddee02", 2}, "plusi4dc": {"shellyplusi4dc", "SNSN-0D24X", "aabbccddee03", 2}, "i4g3": {"shellyi4g3", "S3SN-0024X", "aabbccddee04", 3}}[d.Mode]
		id := vals[0].(string) + "-" + vals[2].(string)
		return map[string]any{"mac": strings.ToUpper(vals[2].(string)), "id": id, "model": vals[1], "gen": vals[3], "auth_en": true}, id, false
	}
	if strings.HasPrefix(d.Mode, "gen1") {
		model := d.Model
		if model == "" {
			model = "SHSW-PM"
			if d.Mode == "gen1relay" {
				model = "SHSW-1"
			} else if d.Mode == "gen1em" {
				model = "SHEM"
			} else if d.Mode == "gen1multi" {
				model = "SHSW-25"
			}
		}
		return map[string]any{"mac": strings.ToUpper(MAC), "type": model, "auth": true}, "", true
	}
	prefix := d.IDPrefix
	if prefix == "" {
		prefix = map[string]string{"switch": "shellyplus1pm", "switchbare": "shellyplus1", "pm1": "shellypluspmmini", "em1": "shellyproem", "em": "shellypro3em", "multi": "shellypro4pm", "paid": "shellytopac"}[d.Mode]
	}
	if d.Mode == "temperature-addon" {
		if d.IDPrefix == "" {
			prefix = "shellyplus1pm"
		}
		mac := MAC
		if d.TemperatureLab {
			mac = d.TemperatureMAC
		}
		id := prefix + "-" + mac
		model := d.Model
		if model == "" {
			model = map[string]string{"shellyplus1": "SNSW-001X16EU", "shellyplus1pm": "SNSW-001P16EU", "shellyplus2pm": "SNSW-002P16EU"}[prefix]
		}
		return map[string]any{"mac": strings.ToUpper(mac), "id": id, "model": model, "gen": 2, "auth_en": true, "auth_domain": id}, id, false
	}
	if d.Mode == "multi" {
		mac := MAC
		if d.ControlLab {
			mac = Pro4PMMAC
		}
		id := prefix + "-" + mac
		return map[string]any{"mac": strings.ToUpper(mac), "id": id, "model": "SPSW-004PE16EU", "gen": 2, "auth_en": true}, id, false
	}
	id := prefix + "-" + MAC
	return map[string]any{"mac": strings.ToUpper(MAC), "id": id, "model": "fixture-" + prefix, "gen": 2, "auth_en": true}, id, false
}
func meter(p, total float64) map[string]any {
	return map[string]any{"power": p, "total": total, "is_valid": true}
}
func sw(i int, p float64) map[string]any {
	return map[string]any{"id": i, "output": true, "apower": p, "aenergy": map[string]any{"total": 1000}, "ret_aenergy": map[string]any{"total": 250}, "voltage": 230.0, "current": 1.2}
}
func (d *Device) state() map[string]any {
	o := map[string]any{}
	switch d.Mode {
	case "gen1i3":
		if d.InputLab {
			d.inputLab.mu.Lock()
			defer d.inputLab.mu.Unlock()
		}
		code, _ := d.InputCode.Load().(string)
		if d.InputLab && time.Now().UnixMilli()-d.inputLab.lastEventAt.Load() > 5000 {
			code = ""
		}
		o["mac"] = "AABBCCDDEE01"
		o["uptime"] = 100
		if d.InputLab {
			o["uptime"] = time.Now().Unix() - d.inputLab.startedAt
		}
		o["inputs"] = []any{map[string]any{"input": 0, "event": code, "event_cnt": d.InputCount.Load()}, map[string]any{"input": 1, "event": "", "event_cnt": 0}, map[string]any{"input": 0, "event": "", "event_cnt": 0}}
	case "plusi4", "plusi4dc", "i4g3":
		info, _, _ := d.identity()
		o["sys"] = map[string]any{"mac": info["mac"], "unixtime": time.Now().Unix()}
		for i := 0; i < 4; i++ {
			var v any = i%2 == 1
			if i == 0 && (d.ButtonMode.Load() || d.DisabledInput.Load()) {
				v = nil
			}
			o[fmt.Sprintf("input:%d", i)] = map[string]any{"id": i, "state": v}
		}
	case "gen1relay":
		o["relays"] = []any{map[string]any{"ison": false}}
		o["meters"] = []any{meter(0, 0)}
	case "gen1pm":
		o["relays"] = []any{map[string]any{"ison": !d.OutputOff.Load()}}
		o["meters"] = []any{meter(0, 60000)}
	case "gen1multi":
		o["relays"] = []any{map[string]any{"ison": true}, map[string]any{"ison": false}}
		o["meters"] = []any{meter(0, 60000), meter(-80, 120000)}
	case "gen1em":
		o["relays"] = []any{map[string]any{"ison": false}}
		o["emeters"] = []any{map[string]any{"power": -80, "total": 1234, "total_returned": 500, "is_valid": true, "voltage": 231}}
	case "temperature-addon":
		o["switch:0"] = sw(0, 0)
		o["temperature:0"] = map[string]any{"id": 0, "tC": 40, "tF": 104}
		o["temperature:100"] = map[string]any{"id": 100, "tC": -7.5, "tF": 18.5}
		o["temperature:101"] = map[string]any{"id": 101, "tC": 0, "tF": 32}
		o["temperature:102"] = map[string]any{"id": 102, "tC": nil, "tF": nil, "errors": []string{"read"}}
		o["temperature:200"] = map[string]any{"id": 200, "tC": 30, "tF": 86}
		o["sys"] = map[string]any{"mac": strings.ToUpper(MAC)}
		if d.TemperatureLab {
			o["sys"] = map[string]any{"mac": strings.ToUpper(d.TemperatureMAC)}
			o["temperature:103"] = map[string]any{"id": 103, "tC": 85, "tF": 185}
			o["temperature:104"] = map[string]any{"id": 104, "tC": 22, "tF": 20}
			o["temperature:105"] = map[string]any{"id": 106, "tC": 22, "tF": 71.6}
		}
	case "switch":
		o["switch:0"] = sw(0, 0)
		o["switch:0"].(map[string]any)["output"] = !d.OutputOff.Load()
	case "switchbare":
		o["switch:0"] = map[string]any{"id": 0, "output": false}
	case "multi":
		for i := 0; i < 4; i++ {
			o[fmt.Sprintf("switch:%d", i)] = sw(i, float64(i))
			o[fmt.Sprintf("switch:%d", i)].(map[string]any)["output"] = !d.MultiOutputOff[i].Load()
		}
	case "pm1":
		m := sw(0, -50)
		delete(m, "output")
		o["pm1:0"] = m
	case "em1":
		o["em1:0"] = map[string]any{"id": 0, "act_power": -320, "voltage": 235.0}
		o["em1data:0"] = map[string]any{"id": 0, "total_act_energy": 1250, "total_act_ret_energy": 350}
	case "em":
		o["em:0"] = map[string]any{"id": 0, "total_act_power": 80, "a_act_power": -120, "b_act_power": 100, "c_act_power": 100}
		o["emdata:0"] = map[string]any{"id": 0, "a_total_act_energy": 1000, "a_total_act_ret_energy": 2000, "b_total_act_energy": 3000, "b_total_act_ret_energy": 4000, "c_total_act_energy": 5000, "c_total_act_ret_energy": 6000, "total_act": 9000, "total_act_ret": 12000}
	}
	return o
}
func (d *Device) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.Requests.Add(1)
	if d.TemperatureLab {
		if r.Method == http.MethodGet && r.URL.Path == "/__lab/temperature-observation" && r.URL.RawQuery == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"reads": d.TemperatureReads.Load(), "writes": d.TemperatureWriteAttempts.Load(), "challenges": d.TemperatureChallenges.Load(), "rejected": d.TemperatureRejected.Load()})
			return
		}
		if r.Method != http.MethodGet || (r.URL.Path != "/shelly" && r.URL.Path != "/rpc/Shelly.GetStatus") || r.URL.RawQuery != "" {
			d.TemperatureWriteAttempts.Add(1)
			w.WriteHeader(405)
			return
		}
	}
	if d.InputLab && d.handleInputLab(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	info, realm, gen1 := d.identity()
	w.Header().Set("Content-Type", "application/json")
	// Synthetic-only independent observer. No mutation; simulator has no host port.
	if d.ControlLab && d.Mode == "multi" && r.URL.Path == "/__lab/pro4pm-observation" && r.URL.RawQuery == "" {
		channels := make(map[string]any, 4)
		for i := 0; i < 4; i++ {
			channels[fmt.Sprint(i)] = map[string]any{"output": !d.MultiOutputOff[i].Load(), "writes": d.MultiWrites[i].Load()}
		}
		_ = json.NewEncoder(w).Encode(channels)
		return
	}
	if d.ControlLab && r.URL.Path == "/__lab/control-observation" && r.URL.RawQuery == "" {
		if d.Mode == "multi" {
			_ = json.NewEncoder(w).Encode(map[string]any{"output": !d.MultiOutputOff[3].Load(), "writes": d.MultiWrites[3].Load()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"output": !d.OutputOff.Load(), "writes": d.Writes.Load()})
		return
	}
	if d.ControlLab && ((gen1 && r.URL.Path == "/relay/0") || (!gen1 && r.URL.Path == "/rpc/Switch.Set")) {
		want := false
		id := 0
		if gen1 {
			u, p, ok := r.BasicAuth()
			if !ok || u != "admin" || p != Password {
				w.WriteHeader(401)
				return
			}
			if r.URL.RawQuery != "turn=on" && r.URL.RawQuery != "turn=off" {
				w.WriteHeader(400)
				return
			}
			want = r.URL.RawQuery == "turn=on"
		} else {
			// Exact digest request URI includes query; challenge itself cannot mutate.
			if !validDigest(r.Header.Get("Authorization"), realm, r.URL.RequestURI()) {
				w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Digest qop="auth", realm="%s", nonce="%s", algorithm=SHA-256`, realm, Nonce))
				w.WriteHeader(401)
				return
			}
			if d.Mode == "multi" {
				// All four synthetic channels accept legitimate writes so a wrong
				// channel is observable, not merely rejected by the fixture.
				n, err := strconv.Atoi(r.URL.Query().Get("id"))
				if err != nil || n < 0 || n >= 4 {
					w.WriteHeader(400)
					return
				}
				id = n
			}
			if r.URL.RawQuery != fmt.Sprintf("id=%d&on=true", id) && r.URL.RawQuery != fmt.Sprintf("id=%d&on=false", id) {
				w.WriteHeader(400)
				return
			}
			want = r.URL.Query().Get("on") == "true"
		}
		var old bool
		if d.Mode == "multi" {
			old = !d.MultiOutputOff[id].Swap(!want)
			d.MultiWrites[id].Add(1)
		} else {
			old = !d.OutputOff.Swap(!want)
			d.Writes.Add(1)
		}
		if gen1 {
			_ = json.NewEncoder(w).Encode(map[string]any{"ison": want})
		} else {
			_ = json.NewEncoder(w).Encode(map[string]any{"was_on": old})
		}
		return
	}
	isInputConfig := (d.Mode == "plusi4" || d.Mode == "plusi4dc" || d.Mode == "i4g3") && r.URL.Path == "/rpc/Input.GetConfig" && regexp.MustCompile(`^id=[0-3]$`).MatchString(r.URL.RawQuery)
	if r.URL.RawQuery != "" && !isInputConfig {
		w.WriteHeader(405)
		return
	}
	if r.URL.Path == "/shelly" {
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(info)
		return
	}
	if gen1 {
		if r.URL.Path != "/status" {
			w.WriteHeader(404)
			return
		}
		u, p, ok := r.BasicAuth()
		if !ok || u != "admin" || p != Password {
			w.WriteHeader(401)
			return
		}
	} else {
		if r.URL.Path != "/rpc/Shelly.GetStatus" && !isInputConfig {
			w.WriteHeader(404)
			return
		}
		if !validDigest(r.Header.Get("Authorization"), realm, r.URL.RequestURI()) {
			if d.TemperatureLab {
				if r.Header.Get("Authorization") == "" {
					d.TemperatureChallenges.Add(1)
				} else {
					d.TemperatureRejected.Add(1)
				}
			}
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Digest qop="auth", realm="%s", nonce="%s", algorithm=SHA-256`, realm, Nonce))
			w.WriteHeader(401)
			return
		}
	}
	if isInputConfig {
		i := int(r.URL.RawQuery[3] - '0')
		mode := "switch"
		enabled := true
		if i == 0 && d.ButtonMode.Load() {
			mode = "button"
		}
		if i == 0 && d.DisabledInput.Load() {
			enabled = false
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": i, "type": mode, "enable": enabled})
		return
	}
	f := d.Fault.Load()
	if f == 1 {
		w.WriteHeader(503)
		return
	}
	if f == 2 {
		w.Header().Set("Retry-After", "20")
		w.WriteHeader(429)
		return
	}
	state := d.state()
	if f == 3 {
		if m, ok := state["switch:0"].(map[string]any); ok {
			m["apower"] = nil
		}
		if a, ok := state["meters"].([]any); ok {
			a[0].(map[string]any)["is_valid"] = false
		}
	}
	if f == 4 {
		state["mac"] = "000000000000"
		state["sys"] = map[string]any{"mac": "000000000000"}
	}
	if err := json.NewEncoder(w).Encode(state); err == nil && d.TemperatureLab {
		d.TemperatureReads.Add(1)
	} else if err == nil && d.InputLab {
		// Only a completed authenticated status response, never an extra
		// observer GET or challenge, counts toward these isolated harness gates.
		if d.Mode == "gen1i3" && f == 0 {
			row := state["inputs"].([]any)[0].(map[string]any)
			count := row["event_cnt"].(int64)
			d.inputLab.lastReportedCounter.Store(count)
			if row["event"] == "S" {
				d.inputLab.liveStatusReads.Add(1)
			}
		}
		d.inputLab.lastStatusAt.Store(time.Now().UnixMilli())
		d.inputLab.statusReads.Add(1)
	}
}
