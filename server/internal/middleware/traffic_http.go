package middleware

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const largeResponse = 64 << 10

var errBudget = errors.New("traffic budget exceeded")

// Handler must be outside gin.Recovery. A chunked response with no length that
// hits its limit after header commitment must end with a transport error.
func (g *TrafficGuard) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := CanonicalIP(c.ClientIP())
		if ip == "" {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		s, wait := g.begin(ip)
		if wait > 0 {
			denyTraffic(c, wait)
			return
		}
		w := &trafficWriter{ResponseWriter: c.Writer, ctx: c, guard: g, ip: ip, client: s, media: mediaRoute(c.FullPath())}
		c.Writer = w
		defer func() {
			c.Writer = w.ResponseWriter
			g.finish(w, c.GetBool(rateRejectionKey))
		}()
		c.Next()
		if w.truncated {
			panic(http.ErrAbortHandler)
		}
	}
}

func mediaRoute(route string) bool {
	return strings.HasPrefix(route, "/releases/") || strings.HasPrefix(route, "/uploads/") ||
		strings.HasPrefix(route, "/emotes/") || strings.HasPrefix(route, "/api/v1/images/") ||
		strings.HasPrefix(route, "/api/v1/icons/") || strings.Contains(route, "/download") ||
		strings.HasPrefix(route, "/api/v1/items/:id/images/")
}

func denyTraffic(c *gin.Context, wait time.Duration) {
	h := c.Writer.Header()
	for _, name := range []string{"ETag", "Content-Type", "Content-Length", "Content-Range", "Content-Disposition", "Content-Encoding", "Last-Modified", "Accept-Ranges", "Location", "Expires"} {
		h.Del(name)
	}
	h.Set("Cache-Control", "no-store")
	h.Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	c.AbortWithStatus(http.StatusTooManyRequests)
}

type trafficWriter struct {
	gin.ResponseWriter
	ctx          *gin.Context
	guard        *TrafficGuard
	client       *clientTraffic
	ip           string
	media        bool
	denied       bool
	truncated    bool
	reserved     int64
	bulkReserved int64
	sent         int64
}

func (w *trafficWriter) allow(size int) error {
	if w.denied {
		return errBudget
	}
	// Mutations can already be committed. Account for them in finish, never
	// report a false failure which would invite a destructive retry.
	if size == 0 || w.ctx.Request.Method != http.MethodGet || w.Status() < 200 ||
		w.Status() == http.StatusNoContent || w.Status() == http.StatusNotModified {
		return nil
	}
	needed := w.sent + int64(size)
	if needed <= w.reserved {
		return nil
	}
	if w.sent == 0 {
		if length, err := strconv.ParseInt(w.Header().Get("Content-Length"), 10, 64); err == nil && length > needed {
			needed = length
		}
	}
	bulk := w.media || (needed >= largeResponse && w.ctx.FullPath() != "/api/v1/admin/traffic")
	if wait := w.guard.reserve(w, needed-w.reserved, bulk); wait > 0 {
		w.denied = true
		if w.Written() {
			w.truncated = true
			w.ctx.Abort()
		} else {
			denyTraffic(w.ctx, wait)
		}
		return errBudget
	}
	return nil
}

func (w *trafficWriter) account(n int) {
	if w.ctx.Request.Method != http.MethodHead && w.Status() >= 200 && w.Status() != http.StatusNoContent && w.Status() != http.StatusNotModified {
		w.sent += int64(n)
	}
}

func (w *trafficWriter) Write(p []byte) (int, error) {
	if err := w.allow(len(p)); err != nil {
		return 0, err
	}
	n, err := w.ResponseWriter.Write(p)
	w.account(n)
	return n, err
}

func (w *trafficWriter) WriteString(p string) (int, error) {
	if err := w.allow(len(p)); err != nil {
		return 0, err
	}
	n, err := w.ResponseWriter.WriteString(p)
	w.account(n)
	return n, err
}
