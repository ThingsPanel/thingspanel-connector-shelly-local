// Runs synthetic Gen1 and Gen2 fixtures, only on loopback unless CI explicitly selects container bind.
package main

import (
	"fmt"
	"github.com/ThingsPanel/thingspanel-connector-shelly-local/internal/fixture"
	"log"
	"net/http"
	"os"
)

func main() {
	host := os.Getenv("MOCK_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	modes := []string{"gen1pm", "gen1em", "switch", "pm1", "em1", "em", "gen1relay", "multi", "gen1multi", "switchbare", "gen1i3", "plusi4", "plusi4dc", "i4g3", "temperature-addon", "temperature-plus1pm", "temperature-plus2pm"}
	for i, m := range modes {
		addr := fmt.Sprintf("%s:%d", host, 18081+i)
		go func() {
			d := &fixture.Device{Mode: m, ControlLab: os.Getenv("MOCK_CONTROL_LAB") == "1" && (m == "gen1pm" || m == "switch" || m == "multi")}
			if os.Getenv("MOCK_TEMPERATURE_LAB") == "1" && i >= 14 && i <= 16 {
				d.Mode = "temperature-addon"
				d.TemperatureLab = true
				d.IDPrefix = []string{"shellyplus1", "shellyplus1pm", "shellyplus2pm"}[i-14]
				d.TemperatureMAC = fmt.Sprintf("aabbccddee%02x", 5+i-14)
			} else if i >= 15 {
				return
			}
			if os.Getenv("MOCK_INPUT_LAB") == "1" && (m == "gen1i3" || m == "plusi4" || m == "plusi4dc" || m == "i4g3") {
				d.EnableInputLab()
				if m == "plusi4" || m == "plusi4dc" {
					d.ButtonMode.Store(true)
				}
				if m == "plusi4dc" {
					d.DisabledInput.Store(true)
				}
			}
			log.Fatal(http.ListenAndServe(addr, d))
		}()
	}
	select {}
}
