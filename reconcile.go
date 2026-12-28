// Derived from ThingsPanel HTTP Poll Connector (Apache-2.0); modified for P045 Shelly. See NOTICE.
package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"time"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func startReconciliation(ctx context.Context, platform *sdk.PlatformClient, h *handler) {
	if h.info.BackendURL == "" {
		slog.Warn("binding reconciliation disabled: THINGSPANEL_BACKEND_URL is empty")
		return
	}
	interval := 60 * time.Second
	if raw := strings.TrimSpace(getenv("SERVICE_SYNC_INTERVAL")); raw != "" {
		if d, e := time.ParseDuration(raw); e == nil && d >= 5*time.Second {
			interval = d
		}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := reconcileOnce(ctx, platform, h); err != nil {
			h.disableControl()
			h.disableInputEvents()
			if sdk.IsAuthFailure(err) {
				slog.Error("reconciliation stopped: managed runtime identity rejected")
				h.clearBindings()
				return
			}
			slog.Warn("binding reconciliation failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-h.reconcile:
		}
	}
}

func reconcileOnce(ctx context.Context, platform *sdk.PlatformClient, h *handler) error {
	raw, err := platform.ServiceAccessList(ctx)
	if err != nil {
		return err
	}
	var accesses []map[string]any
	if len(raw) > 0 && string(raw) != "null" {
		if err = json.Unmarshal(raw, &accesses); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	inputRowCount := map[string]int{}
	for _, access := range accesses {
		for _, item := range asList(access["devices"]) {
			if id := value(asMap(item), "id"); id != "" {
				inputRowCount[id]++
			}
		}
	}
	current, tokens := h.snapshot()
	for _, access := range accesses {
		voucher := parseMap(access["voucher"])
		devices, _ := access["devices"].([]any)
		for _, item := range devices {
			dev, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id, _ := dev["id"].(string)
			if id == "" {
				continue
			}
			cfg := clone(voucher)
			delete(cfg, "control_enabled")
			delete(cfg, "input_events_enabled")
			protocol := parseMap(dev["protocol_config"])
			// Device protocol JSON supplies identity and explicit per-asset control opt-in; credentials and site origin remain in tenant voucher.
			cfg["remote_id"] = protocol["remote_id"]
			cfg["device_number"] = protocol["device_number"]
			if protocol["control_enabled"] == true {
				cfg["control_enabled"] = true
			}
			if protocol["input_events_enabled"] == true {
				cfg["input_events_enabled"] = true
			}
			deviceVoucher := parseMap(dev["voucher"])
			token, _ := deviceVoucher["username"].(string)
			if old, ok := current[id]; !ok || tokens[id] != token {
				err = h.OnDeviceAdd(ctx, sdk.DeviceAddRequest{DeviceID: id, DeviceConfig: cfg, AccessToken: token})
			} else if !sameConfig(old, cfg) {
				err = h.OnConfigUpdate(ctx, sdk.ConfigUpdateRequest{DeviceID: id, DeviceConfig: cfg})
			} else {
				err = nil
			}
			if err != nil {
				slog.Warn("could not apply binding")
				continue
			}
			h.applyControlEntitlement(id, dev, cfg, token)
			if inputRowCount[id] == 1 {
				h.applyInputEntitlement(id, dev, cfg, token)
			} else {
				h.applyInputEntitlement(id, nil, cfg, token)
			}
			seen[id] = true
		}
	}
	for id := range current {
		if !seen[id] {
			_ = h.OnDeviceDelete(ctx, sdk.DeviceDeleteRequest{DeviceID: id})
		}
	}
	return nil
}

func parseMap(v any) map[string]any {
	out := map[string]any{}
	switch x := v.(type) {
	case string:
		_ = json.Unmarshal([]byte(x), &out)
	case map[string]any:
		for k, v := range x {
			out[k] = v
		}
	}
	return out
}
func sameConfig(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
func getenv(k string) string { return strings.TrimSpace(os.Getenv(k)) }
