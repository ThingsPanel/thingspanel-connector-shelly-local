// SPDX-License-Identifier: Apache-2.0
package main

import (
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// T220 opted-in external sensor scope, not internal board or relay temperatures.
var temperatureComponent = regexp.MustCompile("^temperature:(1[0-9]{2})$")
var temperatureRemote = regexp.MustCompile("^[0-9a-f]{12}/temperature:1[0-9]{2}$")

func validComponentBinding(c pollConfig, remote string) bool {
	if c.TemperatureAddon {
		return temperatureRemote.MatchString(remote)
	}
	return remotePattern.MatchString(remote)
}

// Only their exact EU product codes and Gen2 prefixes have been corroborated
// with the official Plus Sensor Add-on supported host list.
var temperatureHosts = map[string]string{
	"shellyplus1":   "SNSW-001X16EU",
	"shellyplus1pm": "SNSW-001P16EU",
	"shellyplus2pm": "SNSW-002P16EU",
}

func temperatureAddonIdentity(info map[string]any, mac, id, model string, gen int) error {
	prefix := strings.TrimSuffix(id, "-"+mac)
	host, known := temperatureHosts[prefix]
	if gen != 2 || !known || model != host || !macPattern.MatchString(mac) || id != prefix+"-"+mac {
		return errors.New("temperature add-on host model not in verified Gen2 EU scope")
	}
	if info["auth_en"] != true || stringv(info["auth_domain"]) != id {
		return errors.New("temperature add-on requires configured Digest identity")
	}
	return nil
}

func temperatureAddonSamples(mac, model string, status map[string]any, now time.Time) []sample {
	keys := make([]string, 0, len(status))
	for key := range status {
		if temperatureComponent.MatchString(key) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	out := make([]sample, 0, len(keys))
	for _, key := range keys {
		m := asMap(status[key])
		s := newSample(mac, key, model, now)
		index, _ := strconv.Atoi(strings.TrimPrefix(key, "temperature:"))
		id, idOK := number(m["id"])
		tc, cOK := number(m["tC"])
		tf, fOK := number(m["tF"])
		// Official null/error status is never a measured zero. Conservative
		// DS18B20 range envelope excludes impossible/sentinel values; 85 C is
		// ambiguous with its documented reset value, so withhold that sample
		// rather than guess. This filters even legitimate 85 C readings.
		switch {
		case !idOK || id != float64(index):
			s.Err = errors.New("temperature component identity mismatch")
		case errorsPresent(m, "errors"):
			s.Err = errors.New("temperature sensor error")
		case !cOK || !fOK:
			s.Err = errors.New("missing or invalid temperature")
		case tc < -55 || tc > 125 || tc == 85:
			s.Err = errors.New("temperature outside reference envelope or ambiguous reset")
		case math.Abs(tf-(tc*1.8+32)) > .25:
			s.Err = errors.New("temperature units inconsistent")
		default:
			s.Values["temperature_c"] = tc
			s.Values["temperature_f"] = tf
		}
		out = append(out, s)
	}
	return out
}
