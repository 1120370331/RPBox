package middleware

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/rpbox/server/internal/config"
)

// Keep the checkpoint outside public storage roots. Rate-limit and active
// reservation bookkeeping are process-local and intentionally not serialized.
type trafficState struct {
	Clients   map[string]clientTraffic `json:"clients"`
	Available float64                  `json:"available_bytes"`
	Refilled  time.Time                `json:"refilled_at"`
}

// NewTrafficGuard restores single-instance traffic budgets and bans.
// The HTTP path never depends on external storage availability.
func NewTrafficGuard(cfg config.TrafficGuardConfig, root string) *TrafficGuard {
	g := &TrafficGuard{cfg: cfg, now: time.Now, clients: make(map[string]*clientTraffic), available: float64(cfg.BurstMiB << 20)}
	if root == "" {
		return g
	}
	g.path = filepath.Join(root, "private", "traffic-guard.json")
	data, err := os.ReadFile(g.path)
	if err == nil {
		var state trafficState
		if err = json.Unmarshal(data, &state); err == nil {
			now := g.now()
			g.available = max(0, min(state.Available, float64(cfg.BurstMiB<<20)))
			g.lastRefill = state.Refilled
			g.refill(now)
			for ip, s := range state.Clients {
				if ip == "" || CanonicalIP(ip) != ip || len(g.clients) >= maxClients {
					continue
				}
				if !now.Before(s.Daily.End) && (s.Block == nil || !now.Before(s.Block.Until)) {
					continue
				}
				s.advance(now)
				g.clients[ip] = &s
			}
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		g.persistError = true
		log.Printf("[TrafficGuard] cannot restore checkpoint: %v", err)
	}
	log.Printf("[TrafficGuard] active ip_mib=%d/10m,%d/day shared_mib=%d+%d/day restored=%d", cfg.IPTenMinuteMiB, cfg.IPDayMiB, cfg.BurstMiB, cfg.RefillMiBPerDay, len(g.clients))
	return g
}

// Caller holds mu. Coalesce hot-route writes, bringing forward a pending
// checkpoint for bans without pushing the deadline back on repeated abuse.
func (g *TrafficGuard) scheduleSave(delay time.Duration) {
	if g.path == "" {
		return
	}
	if g.pending != nil {
		if delay >= time.Minute || g.urgent {
			return
		}
		g.pending.Stop()
	}
	g.urgent = delay < time.Minute
	g.pending = time.AfterFunc(delay, func() {
		g.mu.Lock()
		g.pending = nil
		g.urgent = false
		g.mu.Unlock()
		if err := g.save(); err != nil {
			log.Printf("[TrafficGuard] checkpoint failed: %v", err)
		}
	})
}

func (g *TrafficGuard) save() error {
	if g.path == "" {
		return nil
	}
	g.persistMu.Lock()
	defer g.persistMu.Unlock()
	g.mu.Lock()
	now := g.now()
	g.refill(now)
	state := trafficState{Clients: make(map[string]clientTraffic), Available: g.available, Refilled: now}
	for ip, s := range g.clients {
		blocked := s.Block != nil && now.Before(s.Block.Until)
		if !blocked && s.active == 0 && !now.Before(s.Daily.End) {
			delete(g.clients, ip)
			continue
		}
		if blocked || s.Daily.Bytes >= 1<<20 {
			state.Clients[ip] = *s
		}
	}
	g.mu.Unlock()
	err := writeCheckpoint(g.path, state)
	g.mu.Lock()
	g.persistError = err != nil
	g.mu.Unlock()
	return err
}

func writeCheckpoint(file string, state trafficState) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".traffic-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(state)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}
