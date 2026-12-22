package service

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/rpbox/server/internal/config"
)

func mailFixture(t *testing.T) (*VerificationService, *miniredis.Miniredis) {
	t.Helper()
	r := miniredis.RunT(t)
	r.SetTime(time.Unix(1780000000, 0))
	client := redis.NewClient(&redis.Options{Addr: r.Addr(), MaxRetries: -1})
	t.Cleanup(func() { client.Close() })
	return NewVerificationService(client), r
}

func TestCaptchaSingleAttemptAndBinding(t *testing.T) {
	for _, tc := range []struct {
		name, email, purpose, ip, answer string
		expired, valid                   bool
	}{
		{"valid", "u@site.com", "verify", "192.0.2.1", "01234", false, true},
		{"wrong", "u@site.com", "verify", "192.0.2.1", "01235", false, false},
		{"expired", "u@site.com", "verify", "192.0.2.1", "01234", true, false},
		{"purpose", "u@site.com", "reset", "192.0.2.1", "01234", false, false},
		{"email", "other@site.com", "verify", "192.0.2.1", "01234", false, false},
		{"ip", "u@site.com", "verify", "192.0.2.2", "01234", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, r := mailFixture(t)
			ctx := context.Background()
			id := mailRequestID()
			if err := svc.redis.Set(ctx, "verification:captcha:"+id, captchaDigest(id, "u@site.com", "verify", "192.0.2.1", "01234"), captchaTTL).Err(); err != nil {
				t.Fatal(err)
			}
			if tc.expired {
				r.FastForward(captchaTTL)
			}
			valid, err := svc.ConsumeEmailChallenge(ctx, id, tc.email, tc.purpose, tc.ip, tc.answer)
			if valid != tc.valid || err != nil {
				t.Fatal(valid, err)
			}
			if valid, err = svc.ConsumeEmailChallenge(ctx, id, "u@site.com", "verify", "192.0.2.1", "01234"); valid || err != nil {
				t.Fatal("replay accepted", err)
			}
		})
	}
}

func mailPolicy() config.MailGuardConfig {
	return config.MailGuardConfig{LimitsEnabled: true, EmailHourly: 2, EmailDaily: 3, IPHourly: 3, GlobalHourly: 5, GlobalDaily: 10, ResetReservePercent: 20}
}

func TestMailBudgetRollingWindowAndRecoveryReserve(t *testing.T) {
	svc, r := mailFixture(t)
	policy := mailPolicy()
	var now = time.Unix(1780000000, 0)
	advance := func(d time.Duration) { now = now.Add(d); r.SetTime(now); r.FastForward(d) }
	send := func(email, ip, purpose string, want int) {
		t.Helper()
		wait, err := svc.ReserveEmailSend(context.Background(), email, ip, purpose, policy)
		if err != nil || wait != want {
			t.Fatalf("email=%s ip=%s purpose=%s wait=%d want=%d err=%v", email, ip, purpose, wait, want, err)
		}
	}
	send("a@site.com", "2001:db8::1", "verify", 0)
	send("A@SITE.COM", "203.0.113.4", "reset", 60)
	advance(time.Minute)
	send("a@site.com", "2001:db8::2", "verify", 0)
	advance(time.Minute)
	send("a@site.com", "203.0.113.4", "verify", 3480)
	send("b@site.com", "2001:db8::3", "verify", 0)
	send("c@site.com", "2001:db8::4", "verify", 3480)
	send("c@site.com", "203.0.113.4", "verify", 0)
	send("d@site.com", "203.0.113.4", "verify", 3480)
	send("d@site.com", "203.0.113.4", "reset", 0)
	send("e@site.com", "203.0.113.5", "reset", 3480)
	advance(58 * time.Minute)
	send("a@site.com", "203.0.113.5", "verify", 0)
	advance(time.Hour)
	send("a@site.com", "203.0.113.5", "verify", 22*3600)
	advance(22 * time.Hour)
	send("a@site.com", "203.0.113.5", "verify", 0)
}

func TestMailBudgetConcurrentSenders(t *testing.T) {
	for _, sameEmail := range []bool{true, false} {
		svc, _ := mailFixture(t)
		policy := mailPolicy()
		var count atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				addr := fmt.Sprintf("name%d@site.com", i)
				if sameEmail {
					addr = "one@site.com"
				}
				wait, err := svc.ReserveEmailSend(context.Background(), addr, fmt.Sprintf("192.0.2.%d", i+1), "verify", policy)
				if err != nil {
					t.Error(err)
				} else if wait == 0 {
					count.Add(1)
				}
			}()
		}
		wg.Wait()
		if sameEmail && count.Load() != 1 || !sameEmail && count.Load() != 4 {
			t.Fatalf("same=%t accepted %d", sameEmail, count.Load())
		}
	}
}
