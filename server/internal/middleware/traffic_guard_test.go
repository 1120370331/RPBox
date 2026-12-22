package middleware

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rpbox/server/internal/config"
)

const mib = 1 << 20
const source = "192.0.2.42"

func testGuard() (*TrafficGuard, *gin.Engine, *time.Time) {
	gin.SetMode(gin.TestMode)
	cfg := config.TrafficGuardConfig{Enabled: true, IPTenMinuteMiB: 1, IPDayMiB: 2, BanMinutes: 30, RateRejections: 3, BurstMiB: 4, RefillMiBPerDay: 24}
	g := NewTrafficGuard(cfg, "")
	now := time.Now()
	g.now = func() time.Time { return now }
	r := gin.New()
	if err := r.SetTrustedProxies([]string{"10.1.2.0/24"}); err != nil {
		panic(err)
	}
	r.Use(g.Handler(), gin.Recovery())
	r.GET("/ping", func(c *gin.Context) { c.String(200, "ok") })
	return g, r, &now
}

func hit(r http.Handler, method, route, ip string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, route, nil)
	req.RemoteAddr = net.JoinHostPort(ip, "4321")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestTrafficRangeAndTemporaryBan(t *testing.T) {
	g, r, now := testGuard()
	data := bytes.Repeat([]byte("x"), 2*mib)
	hits := 0
	serve := func(c *gin.Context) {
		hits++
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
		c.Header("ETag", `"version"`)
		http.ServeContent(c.Writer, c.Request, "app.zip", time.Time{}, bytes.NewReader(data))
	}
	r.GET("/releases/*path", serve)
	r.HEAD("/releases/*path", serve)
	const path = "/releases/v/app.zip"
	if res := hit(r, "HEAD", path, source); res.Code != 200 || res.Body.Len() != 0 {
		t.Fatal(res.Code)
	}
	if res := hit(r, "GET", path, source, "If-None-Match", `"version"`); res.Code != 304 {
		t.Fatal(res.Code)
	}
	if g.clients[source].Daily.Bytes != 0 {
		t.Fatal("headers charged as download")
	}
	if res := hit(r, "GET", path, source, "Range", "bytes=0-786431"); res.Code != 206 || res.Body.Len() != 786432 {
		t.Fatal(res.Code)
	}
	res := hit(r, "GET", path+"?cache=2", source, "Range", "bytes=0-524287")
	if res.Code != 429 || res.Body.Len() != 0 || res.Header().Get("Retry-After") != "1800" ||
		res.Header().Get("Cache-Control") != "no-store" || res.Header().Get("Content-Length") != "" || res.Header().Get("ETag") != "" || res.Header().Get("Content-Range") != "" {
		t.Fatalf("bad denial: %d %v", res.Code, res.Header())
	}
	if g.clients[source].Daily.Bytes != 786432 || g.clients[source].Block.Reason != "burst_bytes" {
		t.Fatal("wrong usage or reason")
	}
	if hit(r, "GET", path, source, "X-Forwarded-For", "203.0.113.5").Code != 429 || hits != 4 {
		t.Fatal("blocked request reached handler")
	}
	if hit(r, "GET", "/ping", "203.0.113.5").Code != 200 {
		t.Fatal("unrelated user blocked")
	}
	*now = now.Add(31 * time.Minute)
	if hit(r, "GET", "/ping", source).Code != 200 {
		t.Fatal("ban did not expire")
	}
}

func TestTrafficDailyLimitAndSharedBudget(t *testing.T) {
	g, r, now := testGuard()
	body := strings.Repeat("a", mib)
	r.GET("/large", func(c *gin.Context) { _, _ = c.Writer.WriteString(body) })
	for i := 0; i < 2; i++ {
		if h := hit(r, "GET", "/large", source); h.Code != 200 {
			t.Fatal(h.Code)
		}
		if i == 0 {
			*now = now.Add(31 * time.Minute)
		}
	}
	if b := g.clients[source].Block; b == nil || b.Reason != "daily_bytes" {
		t.Fatal("missing daily ban")
	}
	*now = now.Add(31 * time.Minute)
	if hit(r, "GET", "/ping", source).Code != 429 {
		t.Fatal("daily ban expired early")
	}
	*now = now.Add(day)
	if hit(r, "GET", "/ping", source).Code != 200 {
		t.Fatal("daily ban still active")
	}

	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4"} {
		if h := hit(r, "GET", "/large", ip); h.Code != 200 {
			t.Fatal(h.Code)
		}
	}
	if h := hit(r, "GET", "/large", "192.0.2.5"); h.Code != 429 || h.Header().Get("Retry-After") != "3600" {
		t.Fatalf("global budget: %d %v", h.Code, h.Header())
	}
	if hit(r, "GET", "/ping", "192.0.2.5").Code != 200 {
		t.Fatal("global limit affected small API or banned unrelated user")
	}
	*now = now.Add(time.Hour)
	if h := hit(r, "GET", "/large", "192.0.2.5"); h.Code != 200 {
		t.Fatal("refill failed")
	}
}

func TestTrafficConcurrentReservationAndRefund(t *testing.T) {
	g, r, _ := testGuard()
	started, finish := make(chan struct{}), make(chan struct{})
	r.GET("/uploads/:name", func(c *gin.Context) {
		if c.Param("name") == "slow" {
			c.Header("Content-Length", "1048576")
			_, _ = c.Writer.Write([]byte("one"))
			close(started)
			<-finish
			return
		}
		c.String(200, "more")
	})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); hit(r, "GET", "/uploads/slow", source) }()
	<-started
	res := hit(r, "GET", "/uploads/b", source)
	close(finish)
	wg.Wait()
	if res.Code != 429 || g.clients[source].Block != nil {
		t.Fatal("concurrent transfer was not safely throttled")
	}
	if g.available != 4*mib-3 || g.clients[source].Daily.Bytes != 3 {
		t.Fatalf("failed to refund %v", g.available)
	}
	if hit(r, "GET", "/uploads/b", source).Code != 200 {
		t.Fatal("reservation leaked")
	}
}

func TestTrafficRateAbuseAndProxyBoundary(t *testing.T) {
	g, r, now := testGuard()
	r.GET("/limited", RateLimit(.001, 1), func(c *gin.Context) { c.Status(204) })
	for i := 0; i < 4; i++ {
		hit(r, "GET", "/limited", "10.1.2.3", "X-Forwarded-For", "203.0.113.6, "+source)
	}
	if b := g.clients[source].Block; b == nil || b.Reason != "request_flood" {
		t.Fatal("rate rejection strikes missing")
	}
	if hit(r, "GET", "/ping", "::ffff:192.0.2.42").Code != 429 {
		t.Fatal("IPv4-mapped form escaped ban")
	}
	if hit(r, "GET", "/ping", "10.1.2.3", "X-Forwarded-For", "203.0.113.6").Code != 200 {
		t.Fatal("blocked proxy")
	}
	*now = now.Add(31 * time.Minute)
	if hit(r, "GET", "/ping", source).Code != 200 {
		t.Fatal("expired rate ban retained")
	}
}

func TestTrafficStreamStopsOnExhaustion(t *testing.T) {
	g, r, _ := testGuard()
	r.GET("/uploads/stream", func(c *gin.Context) {
		_, _ = c.Writer.Write(make([]byte, mib-2))
		_, _ = c.Writer.WriteString("more")
	})
	func() {
		defer func() {
			if v := recover(); v != http.ErrAbortHandler {
				t.Fatalf("incomplete stream must be an error: %v", v)
			}
		}()
		hit(r, "GET", "/uploads/stream", source)
	}()
	if g.clients[source].Daily.Bytes != mib-2 || g.clients[source].reserved != 0 {
		t.Fatal("stream accounting")
	}
}

func TestTrafficCheckpointHonorsBansAndUnblock(t *testing.T) {
	g, _, _ := testGuard()
	root := t.TempDir()
	g = NewTrafficGuard(g.cfg, root)
	if err := g.SetBlock(source, time.Hour); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	if g.pending != nil {
		g.pending.Stop()
	}
	g.mu.Unlock()
	restored := NewTrafficGuard(g.cfg, root)
	if _, wait := restored.begin(source); wait <= 0 {
		t.Fatal("ban lost on restart")
	}
	if err := restored.SetBlock(source, 0); err != nil {
		t.Fatal(err)
	}
	again := NewTrafficGuard(g.cfg, root)
	if _, wait := again.begin(source); wait > 0 {
		t.Fatal("manual unblock lost on restart")
	}
	if err := again.SetBlock("192.0.2.0/24", time.Hour); err == nil {
		t.Fatal("unexpected broad ban")
	}
	if err := os.WriteFile(g.path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	broken := NewTrafficGuard(g.cfg, root)
	if !broken.persistError {
		t.Fatal("silent corruption")
	}
}

func TestTrafficOverHTTPNormalReleaseAndRetry(t *testing.T) {
	g, r, _ := testGuard()
	data := bytes.Repeat([]byte("z"), 600<<10)
	r.GET("/releases/*path", func(c *gin.Context) {
		http.ServeContent(c.Writer, c.Request, "release.exe", time.Time{}, bytes.NewReader(data))
	})
	server := httptest.NewServer(r)
	defer server.Close()
	for i, want := range []int{200, 429, 429, 200} {
		if i == 3 {
			if err := g.SetBlock("127.0.0.1", 0); err != nil {
				t.Fatal(err)
			}
		}
		res, err := server.Client().Get(server.URL + "/releases/new.exe")
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != want {
			t.Fatalf("download %d status %d, err %v", i, res.StatusCode, err)
		}
		if want == 200 && !bytes.Equal(body, data) {
			t.Fatal("valid package corrupted")
		}
		if want == 429 && (len(body) != 0 || res.Header.Get("Retry-After") == "") {
			t.Fatal("expected empty, retryable denial")
		}
	}
}
