package main

import (
	"errors"
	"fmt"
	"time"
)

// Only confirmed manufacturer product model+generation+device-id prefix pairs.
// i4 DC Gen3 is intentionally excluded until its exact product identity is verified.
func isT030InputModel(gen int, model, prefix string) bool {
	return (gen == 2 && model == "SNSN-0024X" && prefix == "shellyplusi4") ||
		(gen == 2 && model == "SNSN-0D24X" && prefix == "shellyplusi4dc") ||
		(gen == 3 && model == "S3SN-0024X" && prefix == "shellyi4g3")
}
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
			}
		}
		out = append(out, s)
	}
	return out
}
func gen2InputSamples(mac, model string, status map[string]any, now time.Time) []sample {
	out := make([]sample, 0, 4)
	for i := 0; i < 4; i++ {
		key := fmt.Sprintf("input:%d", i)
		s := newSample(mac, key, model, now)
		m := asMap(status[key])
		id, ok := number(m["id"])
		v, valid := m["state"].(bool)
		// Button/stateless or disabled null is missing, never interpreted as false.
		if !ok || id != float64(i) || !valid || errorsPresent(m, "errors") {
			s.Err = errors.New("invalid i4 input state or identity")
		} else if v {
			s.Values["input_state"] = float64(1)
		} else {
			s.Values["input_state"] = float64(0)
		}
		out = append(out, s)
	}
	return out
}
