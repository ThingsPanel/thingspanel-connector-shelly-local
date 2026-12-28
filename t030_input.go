package main

import (
	"errors"
	"fmt"
	"time"
)

// Only confirmed manufacturer identity pairs. i4 DC Gen3 omitted until exact identity is verified.
func isT030InputModel(gen int, model, prefix string) bool {
	return (gen == 2 && model == "SNSN-0024X" && prefix == "shellyplusi4") ||
		(gen == 2 && model == "SNSN-0D24X" && prefix == "shellyplusi4dc") ||
		(gen == 3 && model == "S3SN-0024X" && prefix == "shellyi4g3")
}

type inputObservation struct {
	Gen                    int
	Channel                int
	DeviceID, Model        string
	Mode                   string
	Enabled, Authenticated bool
	Count                  uint16
	CounterValid           bool
	Uptime                 int64
	UptimeValid            bool
	Code                   string
}

var gen1Event = map[string]string{"S": "single_push", "L": "long_push", "SS": "double_push", "SSS": "triple_push", "SL": "short_long_push", "LS": "long_short_push"}
var gen2Event = map[string]bool{"btn_down": true, "btn_up": true, "single_push": true, "double_push": true, "triple_push": true, "long_push": true}

func gen1InputSamples(mac, model string, status map[string]any, now time.Time) []sample {
	in := asList(status["inputs"])
	out := make([]sample, 0, 3)
	for i := 0; i < 3; i++ {
		s := newSample(mac, fmt.Sprintf("input:%d", i), model, now)
		if len(in) != 3 {
			s.Err = errors.New("invalid or absent i3 input list")
		} else {
			m := asMap(in[i])
			v, ok := number(m["input"])
			if !ok || (v != 0 && v != 1) || errorsPresent(m, "errors") {
				s.Err = errors.New("invalid i3 input state")
			} else {
				s.Values["input_state"] = v
				ob := &inputObservation{Gen: 1, Channel: i, DeviceID: "shellyix3-" + mac, Model: model, Enabled: true}
				if up, ok := number(status["uptime"]); ok && up >= 0 && up <= float64(1<<53) && up == float64(int64(up)) {
					ob.Uptime = int64(up)
					ob.UptimeValid = true
				}
				n, nok := number(m["event_cnt"])
				code, evok := m["event"].(string)
				if nok && n >= 0 && n <= 65535 && n == float64(uint16(n)) && evok && (code == "" || gen1Event[code] != "") {
					ob.Count = uint16(n)
					ob.CounterValid = true
					ob.Code = code
					s.Values["input_event_count"] = n
				}
				// Missing/expired event is not an event. last_sequence is historical and never replayed.
				s.Input = ob
			}
		}
		out = append(out, s)
	}
	return out
}

// Existing ordinary bool state remains usable; null requires fresh config. No dummy bool.
func gen2InputSamples(mac, model string, status map[string]any, now time.Time) []sample {
	return gen2ConfiguredInputSamples(mac, model, status, nil, now)
}
func gen2ConfiguredInputSamples(mac, model string, status map[string]any, configs map[int]map[string]any, now time.Time) []sample {
	out := make([]sample, 0, 4)
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("input:%d", i)
		s := newSample(mac, key, model, now)
		m := asMap(status[key])
		id, ok := number(m["id"])
		raw, present := m["state"]
		v, valid := raw.(bool)
		cfg := configs[i]
		cid, cok := number(cfg["id"])
		mode, mok := cfg["type"].(string)
		enabled, eok := cfg["enable"].(bool)
		if !ok || id != float64(i) || !present || errorsPresent(m, "errors") {
			s.Err = errors.New("invalid i4 input identity/status")
		} else if configs == nil {
			if valid {
				if v {
					s.Values["input_state"] = float64(1)
				} else {
					s.Values["input_state"] = float64(0)
				}
			} else {
				s.Err = errors.New("input mode not verified")
			}
		} else if !cok || cid != float64(i) || !mok || (mode != "button" && mode != "switch") || !eok {
			s.Err = errors.New("input config not verified")
		} else if !enabled && raw != nil {
			s.Err = errors.New("disabled input reports unexpected state")
		} else if enabled && mode == "switch" && !valid {
			s.Err = errors.New("invalid enabled switch state")
		} else if enabled && mode == "button" && raw != nil {
			s.Err = errors.New("stateless button reports unexpected state")
		} else {
			s.Values["input_enabled"] = enabled
			// Mode is literal vendor metadata, numeric code retained for platform compatibility.
			if mode == "button" {
				s.Values["input_mode_button"] = true
			} else {
				s.Values["input_mode_button"] = false
			}
			if enabled && mode == "switch" {
				if v {
					s.Values["input_state"] = float64(1)
				} else {
					s.Values["input_state"] = float64(0)
				}
			}
			s.Input = &inputObservation{Channel: i, Model: model, Mode: mode, Enabled: enabled}
		}
		out = append(out, s)
	}
	return out
}
