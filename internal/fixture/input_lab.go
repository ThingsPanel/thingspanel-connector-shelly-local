// Pure synthetic fixture instrumentation, compile only in mock target. No real device or network calls.
package fixture

import (
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type labInputState struct {
	mu                                     sync.Mutex
	startedAt                              int64
	lastEventAt, lastStatusAt, statusReads atomic.Int64
	lastReportedCounter, liveStatusReads   atomic.Int64
	generated, delivered, authCount        int
	ses                                    map[*websocket.Conn]string
	last                                   map[string]any
}

func (d *Device) EnableInputLab() {
	d.InputLab = true
	d.inputLab.startedAt = time.Now().Unix()
	d.inputLab.ses = map[*websocket.Conn]string{}
	if d.Mode == "gen1i3" {
		d.InputCount.Store(10)
		d.InputCode.Store("")
	}
}
func (d *Device) handleInputLab(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/rpc" && d.Mode != "gen1i3" {
		d.inputLabWS(w, r)
		return true
	}
	if r.URL.Path != "/__lab/input-observation" && r.URL.Path != "/__lab/input-press" {
		return false
	}
	host, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		w.WriteHeader(403)
		return true
	}
	l := &d.inputLab
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.URL.Path == "/__lab/input-observation" && r.Method == "GET" {
		_ = json.NewEncoder(w).Encode(map[string]any{"generated": l.generated, "delivered": l.delivered, "auth_count": l.authCount, "sessions": len(l.ses), "status_reads": l.statusReads.Load(), "last_status_ms": l.lastStatusAt.Load(), "counter": d.InputCount.Load(), "writes": d.Writes.Load(), "reported_counter": l.lastReportedCounter.Load(), "live_status_reads": l.liveStatusReads.Load()})
		return true
	}
	if r.URL.Path != "/__lab/input-press" || r.Method != "POST" {
		w.WriteHeader(405)
		return true
	}
	raw, e := io.ReadAll(io.LimitReader(r.Body, 512))
	var p struct {
		Channel int    `json:"channel"`
		Event   string `json:"event"`
		Replay  bool   `json:"replay"`
	}
	if e != nil || json.Unmarshal(raw, &p) != nil || p.Channel < 0 || p.Channel > 3 {
		w.WriteHeader(400)
		return true
	}
	if d.Mode == "gen1i3" {
		if p.Channel != 0 || p.Event != "S" || p.Replay {
			w.WriteHeader(400)
			return true
		}
		d.InputCode.Store("S")
		d.InputCount.Add(1)
		l.lastEventAt.Store(time.Now().UnixMilli())
		l.generated++
	} else {
		if p.Event != "single_push" {
			w.WriteHeader(400)
			return true
		}
		if !p.Replay {
			ts := float64(time.Now().UnixNano()) / 1e9
			l.last = map[string]any{"ts": ts, "events": []any{map[string]any{"component": fmt.Sprintf("input:%d", p.Channel), "id": p.Channel, "event": p.Event, "ts": ts}}}
			l.generated++
		} else if l.last == nil {
			w.WriteHeader(400)
			return true
		}
		_, device, _ := d.identity()
		for ws, src := range l.ses {
			_ = ws.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if ws.WriteJSON(map[string]any{"src": device, "dst": src, "method": "NotifyEvent", "params": l.last}) == nil {
				l.delivered++
			} else {
				ws.Close()
				delete(l.ses, ws)
			}
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"generated": l.generated, "delivered": l.delivered})
	return true
}
func (d *Device) inputLabWS(w http.ResponseWriter, r *http.Request) {
	u := websocket.Upgrader{}
	ws, e := u.Upgrade(w, r, nil)
	if e != nil {
		return
	}
	defer ws.Close()
	_, device, _ := d.identity()
	var q map[string]any
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	if ws.ReadJSON(&q) != nil || q["method"] != "Shelly.GetStatus" || q["id"] != float64(1) || q["auth"] != nil {
		return
	}
	src, _ := q["src"].(string)
	if src == "" {
		return
	}
	challenge, _ := json.Marshal(map[string]any{"auth_type": "digest", "nonce": Nonce, "realm": device, "algorithm": "SHA-256"})
	_ = ws.WriteJSON(map[string]any{"id": 1, "src": device, "dst": src, "error": map[string]any{"code": 401, "message": string(challenge)}})
	q = map[string]any{}
	if ws.ReadJSON(&q) != nil {
		return
	}
	auth, _ := q["auth"].(map[string]any)
	cn, _ := auth["cnonce"].(float64)
	expected := hash(hash("admin:"+device+":"+Password) + ":" + Nonce + ":00000001:" + fmt.Sprintf("%.0f", cn) + ":auth:" + hash("dummy_method:dummy_uri"))
	if q["method"] != "Shelly.GetStatus" || q["id"] != float64(2) || q["src"] != src || auth["realm"] != device || auth["username"] != "admin" || auth["nonce"] != Nonce || auth["algorithm"] != "SHA-256" || auth["nc"] != "00000001" || auth["response"] != expected {
		return
	}
	if ws.WriteJSON(map[string]any{"id": 2, "src": device, "dst": src, "result": d.state()}) != nil {
		return
	}
	_ = ws.SetReadDeadline(time.Time{})
	l := &d.inputLab
	l.mu.Lock()
	l.ses[ws] = src
	l.authCount++
	l.mu.Unlock()
	defer func() { l.mu.Lock(); delete(l.ses, ws); l.mu.Unlock() }()
	// Connector must never send write/trigger methods (or any post-handshake RPC).
	q = map[string]any{}
	if ws.ReadJSON(&q) == nil {
		d.Writes.Add(1)
	}
}
