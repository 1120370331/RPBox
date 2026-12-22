package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rpbox/server/internal/config"
	"github.com/rpbox/server/internal/database"
	"github.com/rpbox/server/internal/model"
	"github.com/rpbox/server/internal/testutil"
	"github.com/rpbox/server/pkg/auth"
)

func TestTrafficGuardAdminAndReleaseRoutes(t *testing.T) {
	db := testutil.NewTestDB(t, &model.User{}, &model.AdminActionLog{})
	users := []model.User{
		{Username: "traffic-admin", Email: "admin@example.com", PassHash: "test", Role: "admin"},
		{Username: "traffic-mod", Email: "mod@example.com", PassHash: "test", Role: "moderator"},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	cfg := testutil.NewTestConfig(t)
	cfg.TrafficGuard = config.TrafficGuardConfig{Enabled: true, IPTenMinuteMiB: 1, IPDayMiB: 3, BanMinutes: 30, RateRejections: 5, BurstMiB: 4, RefillMiBPerDay: 24}
	cfg.Storage.Path = ""
	auth.Init(cfg.JWT.Secret)
	database.DB = db
	s := NewServer(cfg)
	admin, mod := newTestToken(t, users[0]), newTestToken(t, users[1])
	const report = "/api/v1/admin/traffic"
	const block = report + "/blocks/203.0.113.9"
	payload := map[string]int{"minutes": 30}
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		route := block
		if method == "GET" {
			route = report
		}
		for token, want := range map[string]int{"": 401, mod: 403} {
			if r := performRequest(s.router, method, route, payload, token); r.Code != want {
				t.Fatalf("%s denied with %d, want %d", method, r.Code, want)
			}
		}
	}
	for _, path := range []string{report + "/blocks/invalid", report + "/blocks/192.0.2.1"} {
		if r := performRequest(s.router, "PUT", path, payload, admin); r.Code != 400 {
			t.Errorf("invalid/self block %s returned %d", path, r.Code)
		}
	}
	if r := performRequest(s.router, "PUT", block, map[string]int{"minutes": 0}, admin); r.Code != 400 {
		t.Fatal("invalid TTL accepted")
	}
	if r := performRequest(s.router, "PUT", block, payload, admin); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	r := performRequest(s.router, "GET", report, nil, admin)
	var result struct {
		Blocks []struct {
			IP     string
			Reason string
		}
	}
	if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil || len(result.Blocks) != 1 || result.Blocks[0].IP != "203.0.113.9" || result.Blocks[0].Reason != "manual" {
		t.Fatal(r.Body.String())
	}
	download := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "203.0.113.9:4567"
		req.Header.Set("X-Forwarded-For", "192.0.2.1")
		rec := httptest.NewRecorder()
		s.router.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/releases/client.exe", "/uploads/foo.png", "/api/v1/addon/download/1.0", "/api/v1/ws/notifications", "/api/v1/images/item/42", "/emotes/pack"} {
		if res := download(path); res.Code != 429 || res.Header().Get("Retry-After") == "" {
			t.Fatalf("%s bypassed ban: %d", path, res.Code)
		}
	}
	if r := performRequest(s.router, "DELETE", block, nil, admin); r.Code != 200 {
		t.Fatal(r.Code)
	}
	t.Chdir(t.TempDir())
	writeReleaseFile(t, "1.0.7", "client.exe", strings.Repeat("z", 600<<10))
	const client = "/releases/1.0.7/client.exe"
	if res := download(client); res.Code != 200 || res.Body.Len() != 600<<10 {
		t.Fatal("release unavailable after unblock", res.Code)
	}
	if res := download(client + "?fresh=1"); res.Code != 429 || res.Body.Len() != 0 {
		t.Fatal("second download passed budget", res.Code)
	}
	if r := performRequest(s.router, "GET", report, nil, admin); r.Code != 200 || !strings.Contains(r.Body.String(), "burst_bytes") {
		t.Fatal("automatic ban missing", r.Body.String())
	}
	var count int64
	if err := db.Model(&model.AdminActionLog{}).Where("target_type = ?", "ip").Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("audit entries=%d err=%v", count, err)
	}
}
