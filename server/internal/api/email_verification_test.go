package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/rpbox/server/internal/config"
	"github.com/rpbox/server/internal/database"
	"github.com/rpbox/server/internal/model"
	"github.com/rpbox/server/internal/service"
	"github.com/rpbox/server/internal/testutil"
)

type mailbox struct {
	calls int
	fail  bool
}

func (m *mailbox) SendVerificationCode(address, code string) error {
	m.calls++
	if m.fail {
		return errors.New("SMTP unavailable")
	}
	return nil
}

func mailServer(t *testing.T, required bool) (*Server, *miniredis.Miniredis, *mailbox) {
	t.Helper()
	r := miniredis.RunT(t)
	cfg := testutil.NewTestConfig(t)
	cfg.Redis.Host, cfg.Redis.Port = r.Host(), r.Port()
	cfg.MailGuard = config.MailGuardConfig{CaptchaRequired: required, LimitsEnabled: true, EmailHourly: 2, EmailDaily: 5, IPHourly: 10, GlobalHourly: 20, GlobalDaily: 60, ResetReservePercent: 20}
	database.DB = testutil.NewTestDB(t, &model.User{})
	if err := database.DB.Create(&model.User{Username: "existing", Email: "known@site.com", EmailVerified: true, PassHash: "test"}).Error; err != nil {
		t.Fatal(err)
	}
	s := NewServer(cfg)
	out := &mailbox{}
	s.emailClient = out
	return s, r, out
}

const challengePath = "/api/v1/auth/captcha"
const verifyPath = "/api/v1/auth/send-code"
const forgotPath = "/api/v1/auth/forgot-password"

// Exercise the production limits with the legacy payload and a fake SMTP sink.
func TestEmailGuardBudgetWithoutCaptcha(t *testing.T) {
	s, r, out := mailServer(t, false)
	s.cfg.MailGuard = config.MailGuardConfig{
		LimitsEnabled: true, EmailHourly: 3, EmailDaily: 6, IPHourly: 15,
		GlobalHourly: 30, GlobalDaily: 120, ResetReservePercent: 20,
	}
	now := time.Unix(1780000000, 0)
	r.SetTime(now)
	try := func(path string, id, want int) {
		t.Helper()
		address := fmt.Sprintf("test%d@example.com", id)
		if path == forgotPath {
			address = "known@site.com"
		}
		req := httptest.NewRequest("POST", path, strings.NewReader(fmt.Sprintf(`{"email":%q}`, address)))
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", id)
		resp := httptest.NewRecorder()
		s.router.ServeHTTP(resp, req)
		if resp.Code != want || (want == 429 && resp.Header().Get("Retry-After") == "") {
			t.Fatalf("path=%s id=%d got=%d want=%d", path, id, resp.Code, want)
		}
	}
	for hour := 0; hour < 4; hour++ {
		for i := 1; i <= 24; i++ {
			try(verifyPath, hour*24+i, 200)
		}
		try(verifyPath, 150, 429)
		if hour == 0 {
			try(forgotPath, 151, 200)
		}
		now = now.Add(time.Hour)
		r.SetTime(now)
		r.FastForward(time.Hour)
	}
	try(verifyPath, 160, 429)
	try(forgotPath, 161, 200)
	if out.calls != 98 {
		t.Fatalf("unexpected SMTP attempts: %d", out.calls)
	}
}

func TestEmailCaptchaActualMediaAndNoSMTP(t *testing.T) {
	s, r, out := mailServer(t, true)
	for _, mode := range []string{"image", "audio"} {
		payload := map[string]string{"email": "test@site.com", "purpose": "verify", "format": mode, "lang": "zh"}
		response := performRequest(s.router, http.MethodPost, challengePath, payload, "")
		var c service.EmailChallenge
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &c) != nil || !c.Required || len(c.ID) != 32 || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("invalid challenge", response.Code)
		}
		if c.ExpiresIn != 180 || r.TTL("verification:captcha:"+c.ID) != 3*time.Minute {
			t.Fatal("missing challenge TTL")
		}
		_, raw, ok := strings.Cut(c.Media, ";base64,")
		data, err := base64.StdEncoding.DecodeString(raw)
		if !ok || err != nil {
			t.Fatal("missing media")
		}
		if mode == "image" {
			if _, err = png.Decode(bytes.NewReader(data)); err != nil {
				t.Fatal(err)
			}
		} else if !bytes.HasPrefix(data, []byte("RIFF")) {
			t.Fatal("missing WAV")
		}
		if strings.Contains(response.Body.String(), "captcha_answer") {
			t.Fatal("answer disclosed")
		}
		res := performRequest(s.router, "POST", verifyPath, map[string]string{"email": "test@site.com", "captcha_id": c.ID, "captcha_answer": "invalid"}, "")
		if res.Code != 422 || r.Exists("verification:captcha:"+c.ID) {
			t.Fatal("invalid answer not consumed", res.Code)
		}
	}
	if out.calls != 0 || len(r.Keys()) != 0 {
		t.Fatal("invalid challenge consumed mail budget or delivered mail")
	}
}

func TestEmailCaptchaEnforcedBeforeAccountLookupAndSMTP(t *testing.T) {
	for _, tc := range []struct{ path, address, purpose string }{{verifyPath, "new@site.com", "verify"}, {forgotPath, "known@site.com", "reset"}} {
		t.Run(tc.purpose, func(t *testing.T) {
			s, r, out := mailServer(t, true)
			data := map[string]string{"email": tc.address}
			if res := performRequest(s.router, "POST", tc.path, data, ""); res.Code != 428 || out.calls != 0 || len(r.Keys()) != 0 {
				t.Fatal("missing proof was accepted", res.Code)
			}
			// Seed a deterministic, isolated challenge in the test Redis only.
			id := strings.Repeat("c", 32)
			digest := sha256.Sum256([]byte(strings.Join([]string{id, tc.address, tc.purpose, "192.0.2.1", "01234"}, "\x00")))
			if err := r.Set("verification:captcha:"+id, string(digest[:])); err != nil {
				t.Fatal(err)
			}
			data["captcha_id"] = id
			data["captcha_answer"] = "01234"
			if res := performRequest(s.router, "POST", tc.path, data, ""); res.Code != 200 || out.calls != 1 {
				t.Fatalf("send failed: %d %s", res.Code, res.Body.String())
			}
			if res := performRequest(s.router, "POST", tc.path, data, ""); res.Code != 422 || out.calls != 1 {
				t.Fatal("proof reused", res.Code)
			}
			if r.TTL("verification:email:"+tc.address) != 5*time.Minute {
				t.Fatal("OTP expiry changed")
			}
		})
	}
}

func TestEmailGuardRolloutAndSMTPFailure(t *testing.T) {
	s, r, out := mailServer(t, false)
	payload := map[string]string{"email": "new@site.com"}
	if res := performRequest(s.router, "POST", challengePath, payload, ""); res.Code != 200 || res.Body.String() != `{"required":false}` {
		t.Fatal("captcha flag ignored")
	}
	s.cfg.MailGuard.LimitsEnabled = false
	if res := performRequest(s.router, "POST", verifyPath, payload, ""); res.Code != 200 || out.calls != 1 {
		t.Fatal("legacy request rejected", res.Code)
	}
	if res := performRequest(s.router, "POST", verifyPath, payload, ""); res.Code != 429 || out.calls != 1 {
		t.Fatal("legacy cooldown broken")
	}
	s.cfg.MailGuard.LimitsEnabled = true
	out.fail = true
	payload["email"] = "other@site.com"
	if res := performRequest(s.router, "POST", verifyPath, payload, ""); res.Code != 500 || out.calls != 2 {
		t.Fatal("expected SMTP failure", res.Code)
	}
	if res := performRequest(s.router, "POST", verifyPath, payload, ""); res.Code != 429 || res.Header().Get("Retry-After") == "" || out.calls != 2 {
		t.Fatal("SMTP failure permitted repeated sends")
	}
	r.SetError("redis offline")
	payload["email"] = "last@site.com"
	if res := performRequest(s.router, "POST", verifyPath, payload, ""); res.Code != 503 || out.calls != 2 {
		t.Fatal("no budget backend must not send", res.Code)
	}
}
