package middleware

import (
	"fmt"
	"log"
	"math"
	"net/netip"
	"sort"
	"sync"
	"time"

	"github.com/rpbox/server/internal/config"
)

const (
	maxClients       = 32768
	day              = 24 * time.Hour
	rateRejectionKey = "rpbox.rate_rejected"
)

// TrafficGuard shares budgets across all routes of one RPBox instance.
type TrafficGuard struct {
	cfg          config.TrafficGuardConfig
	now          func() time.Time
	mu           sync.Mutex
	clients      map[string]*clientTraffic
	available    float64
	lastRefill   time.Time
	lastWarning  time.Time
	rejected     uint64
	limited      uint64
	path         string
	persistMu    sync.Mutex
	pending      *time.Timer
	urgent       bool
	persistError bool
}

type window struct {
	End   time.Time `json:"until"`
	Bytes int64     `json:"bytes"`
}

type clientTraffic struct {
	Short    window        `json:"ten_minutes"`
	Daily    window        `json:"day"`
	Block    *TrafficBlock `json:"block,omitempty"`
	rejects  int
	reset    time.Time
	active   int
	reserved int64
}

// TrafficBlock identifies one temporary denial, with no request tokens or query strings.
type TrafficBlock struct {
	IP     string    `json:"ip"`
	Reason string    `json:"reason"`
	Until  time.Time `json:"until"`
}

func (s *clientTraffic) advance(now time.Time) {
	if !now.Before(s.Short.End) {
		s.Short = window{End: now.Add(10 * time.Minute)}
	}
	if !now.Before(s.Daily.End) {
		s.Daily = window{End: now.Add(day)}
	}
	if !now.Before(s.reset) {
		s.rejects = 0
		s.reset = now.Add(time.Minute)
	}
	if s.Block != nil && !now.Before(s.Block.Until) {
		s.Block = nil
	}
}

// CanonicalIP returns one representation for IPv4, mapped IPv4 and IPv6 addresses.
func CanonicalIP(raw string) string {
	ip, err := netip.ParseAddr(raw)
	if err != nil || ip.Zone() != "" {
		return ""
	}
	return ip.Unmap().String()
}

func (g *TrafficGuard) client(ip string, now time.Time) *clientTraffic {
	s := g.clients[ip]
	if s == nil {
		if len(g.clients) >= maxClients {
			// Prefer cold, low-volume entries. Never evict a live ban or an in-flight transfer.
			victim := ""
			checked := 0
			for k, x := range g.clients {
				if x.active == 0 && (x.Block == nil || !now.Before(x.Block.Until)) {
					if victim == "" || x.Daily.Bytes < g.clients[victim].Daily.Bytes {
						victim = k
					}
					if !now.Before(x.Daily.End) || x.Daily.Bytes == 0 {
						victim = k
						break
					}
				}
				checked++
				if checked >= 64 && victim != "" {
					break
				}
			}
			if victim == "" {
				return nil
			}
			delete(g.clients, victim)
		}
		s = &clientTraffic{}
		g.clients[ip] = s
	}
	s.advance(now)
	return s
}

func (g *TrafficGuard) refill(now time.Time) {
	if now.After(g.lastRefill) {
		g.available = min(float64(g.cfg.BurstMiB<<20), g.available+float64(g.cfg.RefillMiBPerDay<<20)*now.Sub(g.lastRefill).Seconds()/day.Seconds())
		g.lastRefill = now
	}
}

func (g *TrafficGuard) block(s *clientTraffic, ip, reason string, until time.Time) {
	s.Block = &TrafficBlock{IP: ip, Reason: reason, Until: until}
	log.Printf("[TrafficGuard] block ip=%s reason=%s until=%s ten_min_bytes=%d day_bytes=%d", ip, reason, until.Format(time.RFC3339), s.Short.Bytes, s.Daily.Bytes)
	g.scheduleSave(time.Second)
}

func (g *TrafficGuard) begin(ip string) (*clientTraffic, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	s := g.client(ip, now)
	if s == nil {
		g.rejected++
		return nil, time.Minute
	}
	if s.Block != nil {
		g.rejected++
		return nil, s.Block.Until.Sub(now)
	}
	s.active++
	return s, 0
}

// Reserve before sending the first byte, including concurrent Range requests.
// In-flight reservations may throttle another request but cannot by themselves ban an IP.
func (g *TrafficGuard) reserve(w *trafficWriter, n int64, bulk bool) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	s := w.client
	s.advance(now)
	if s.Block != nil {
		g.rejected++
		return s.Block.Until.Sub(now)
	}
	if bulk {
		g.refill(now)
		if float64(n) > g.available {
			g.limited++
			if now.Sub(g.lastWarning) >= time.Minute {
				log.Printf("[TrafficGuard] shared budget limited route=%s available_bytes=%d", w.ctx.FullPath(), int64(g.available))
				g.lastWarning = now
			}
			seconds := math.Ceil((float64(n) - g.available) * day.Seconds() / float64(g.cfg.RefillMiBPerDay<<20))
			return time.Duration(min(seconds, day.Seconds())) * time.Second
		}
	}
	for _, check := range []struct {
		usage    window
		capacity int64
		reason   string
	}{
		{s.Daily, g.cfg.IPDayMiB << 20, "daily_bytes"},
		{s.Short, g.cfg.IPTenMinuteMiB << 20, "burst_bytes"},
	} {
		if n <= check.capacity-check.usage.Bytes-s.reserved {
			continue
		}
		g.rejected++
		if s.reserved > 0 && n <= check.capacity-check.usage.Bytes {
			return 5 * time.Second
		}
		if n > check.capacity {
			return check.usage.End.Sub(now)
		}
		until := check.usage.End
		if check.reason == "burst_bytes" {
			until = maxTime(until, now.Add(time.Duration(g.cfg.BanMinutes)*time.Minute))
		}
		g.block(s, w.ip, check.reason, until)
		return until.Sub(now)
	}
	s.reserved += n
	w.reserved += n
	if bulk {
		g.available -= float64(n)
		w.bulkReserved += n
	}
	return 0
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (g *TrafficGuard) finish(w *trafficWriter, rateRejected bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	s := w.client
	s.advance(now)
	s.active--
	s.reserved -= w.reserved
	// Only bytes handed to the underlying writer count. A failed download
	// releases its unused reservation even on panic/client disconnect.
	n := w.sent
	s.Short.Bytes += n
	s.Daily.Bytes += n
	if w.bulkReserved > 0 {
		g.refill(now)
		refund := min(w.bulkReserved, max(int64(0), w.reserved-n))
		g.available = min(float64(g.cfg.BurstMiB<<20), g.available+float64(refund))
	}
	if rateRejected {
		s.rejects++
	}
	if s.Block == nil {
		switch {
		case s.Daily.Bytes >= g.cfg.IPDayMiB<<20:
			g.block(s, w.ip, "daily_bytes", s.Daily.End)
		case s.Short.Bytes >= g.cfg.IPTenMinuteMiB<<20:
			g.block(s, w.ip, "burst_bytes", maxTime(s.Short.End, now.Add(time.Duration(g.cfg.BanMinutes)*time.Minute)))
		case s.rejects >= g.cfg.RateRejections:
			g.block(s, w.ip, "request_flood", now.Add(time.Duration(g.cfg.BanMinutes)*time.Minute))
		}
	}
	if n > 0 {
		g.scheduleSave(time.Minute)
	}
}

// SetBlock adds a timed manual block. Passing zero also clears the IP's counters
// so an administrator can immediately recover a falsely blocked shared connection.
func (g *TrafficGuard) SetBlock(ip string, duration time.Duration) error {
	ip = CanonicalIP(ip)
	if ip == "" || duration < 0 || duration > 30*day {
		return fmt.Errorf("invalid IP or block duration")
	}
	g.mu.Lock()
	now := g.now()
	s := g.client(ip, now)
	if s == nil {
		g.mu.Unlock()
		return fmt.Errorf("traffic state is full")
	}
	if duration == 0 {
		s.Block = nil
		s.Short = window{}
		s.Daily = window{}
		s.rejects = 0
		log.Printf("[TrafficGuard] unblocked ip=%s", ip)
	} else {
		g.block(s, ip, "manual", now.Add(duration))
	}
	g.mu.Unlock()
	return g.save()
}

// Report provides administrator-only diagnostics without raw request URLs.
func (g *TrafficGuard) Report() map[string]any {
	type usage struct {
		IP    string `json:"ip"`
		Day   int64  `json:"day_bytes"`
		Short int64  `json:"ten_minute_bytes"`
	}
	g.mu.Lock()
	now := g.now()
	g.refill(now)
	blocks := make([]TrafficBlock, 0)
	top := make([]usage, 0)
	for ip, s := range g.clients {
		if s.active == 0 && !now.Before(s.Daily.End) && (s.Block == nil || !now.Before(s.Block.Until)) {
			delete(g.clients, ip)
			continue
		}
		s.advance(now)
		if s.Block != nil {
			blocks = append(blocks, *s.Block)
		}
		if s.Daily.Bytes > 0 {
			top = append(top, usage{ip, s.Daily.Bytes, s.Short.Bytes})
		}
	}
	result := map[string]any{
		"policy":            g.cfg,
		"available_bytes":   int64(g.available),
		"blocked_requests":  g.rejected,
		"shared_limited":    g.limited,
		"persistence_error": g.persistError,
	}
	g.mu.Unlock()
	sort.Slice(top, func(i, j int) bool { return top[i].Day > top[j].Day })
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].Until.Before(blocks[j].Until) })
	result["blocks"] = blocks
	result["top"] = top[:min(10, len(top))]
	return result
}
