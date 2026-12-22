package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/dchest/captcha"
	"github.com/redis/go-redis/v9"
	"github.com/rpbox/server/internal/config"
)

const (
	CaptchaVerify = "verify"
	CaptchaReset  = "reset"
	captchaTTL    = 3 * time.Minute
)

// EmailChallenge carries only the rendered challenge; the solution stays server-side.
type EmailChallenge struct {
	Required  bool   `json:"required"`
	ID        string `json:"captcha_id,omitempty"`
	Media     string `json:"media,omitempty"`
	ExpiresIn int    `json:"expires_in,omitempty"`
}

func mailRequestID() string {
	var id [16]byte
	// Go 1.25 crypto/rand.Read always fills the buffer or aborts the process.
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func captchaDigest(id, address, purpose, ip, answer string) []byte {
	hash := sha256.Sum256([]byte(strings.Join([]string{id, address, purpose, ip, answer}, "\x00")))
	return hash[:]
}

// NewEmailChallenge generates a fresh five-digit PNG or spoken alternative.
func (s *VerificationService) NewEmailChallenge(ctx context.Context, address, purpose, ip, format, language string) (EmailChallenge, error) {
	id := mailRequestID()
	digits := captcha.RandomDigits(5)
	var data bytes.Buffer
	var err error
	prefix := "data:image/png;base64,"
	if format == "audio" {
		prefix = "data:audio/wav;base64,"
		_, err = captcha.NewAudio(id, digits, language).WriteTo(&data)
	} else {
		_, err = captcha.NewImage(id, digits, captcha.StdWidth, captcha.StdHeight).WriteTo(&data)
	}
	if err != nil {
		return EmailChallenge{}, err
	}
	for i := range digits {
		digits[i] += '0'
	}
	digest := captchaDigest(id, address, purpose, ip, string(digits))
	if err = s.redis.Set(ctx, "verification:captcha:"+id, digest, captchaTTL).Err(); err != nil {
		return EmailChallenge{}, err
	}
	return EmailChallenge{Required: true, ID: id, Media: prefix + base64.StdEncoding.EncodeToString(data.Bytes()), ExpiresIn: int(captchaTTL.Seconds())}, nil
}

// Atomic GETDEL equivalent for installations running Redis 5.
var takeChallenge = redis.NewScript(`
local digest = redis.call('GET', KEYS[1])
if digest then redis.call('DEL', KEYS[1]) end
return digest
`)

// ConsumeEmailChallenge allows exactly one attempt, including failed guesses.
func (s *VerificationService) ConsumeEmailChallenge(ctx context.Context, id, address, purpose, ip, answer string) (bool, error) {
	if len(id) != 32 {
		return false, nil
	}
	if _, err := hex.DecodeString(id); err != nil {
		return false, nil
	}
	stored, err := takeChallenge.Run(ctx, s.redis, []string{"verification:captcha:" + id}).Text()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare([]byte(stored), captchaDigest(id, address, purpose, ip, answer)) == 1, nil
}

// All senders reserve capacity in one script before SMTP. ZSETs are bounded by
// the policy and expire even if no more messages are requested. Rejections
// never spend a slot. SMTP errors still cost one attempt to prevent retry storms.
var reserveMail = redis.NewScript(`
local cooldown = redis.call('TTL', KEYS[1])
if cooldown ~= -2 then return math.max(1,cooldown) end
local now = tonumber(redis.call('TIME')[1])
local function check(key, seconds, limit)
  local since = '(' .. (now-seconds)
  local count = redis.call('ZCOUNT',key,since,'+inf')
  if count < limit then return 0 end
  local first = redis.call('ZRANGEBYSCORE',key,since,'+inf','WITHSCORES','LIMIT',count-limit,1)
  return tonumber(first[2])+seconds-now
end
local wait = math.max(check(KEYS[2],3600,tonumber(ARGV[1])),
                      check(KEYS[2],86400,tonumber(ARGV[2])),
                      check(KEYS[3],3600,tonumber(ARGV[3])),
                      check(KEYS[4],3600,tonumber(ARGV[4])),
                      check(KEYS[4],86400,tonumber(ARGV[5])))
local ordinary = ARGV[8] == 'verify'
if ordinary then
  wait = math.max(wait,check(KEYS[5],3600,tonumber(ARGV[6])),check(KEYS[5],86400,tonumber(ARGV[7])))
end
if wait > 0 then return wait end
for i=2,ordinary and 5 or 4 do
  local duration = (i==3) and 3600 or 86400
  redis.call('ZREMRANGEBYSCORE',KEYS[i],'-inf',now-duration)
  redis.call('ZADD',KEYS[i],now,ARGV[9])
  redis.call('EXPIRE',KEYS[i],duration)
end
redis.call('SET',KEYS[1],'1','EX',60)
return 0
`)

// ReserveEmailSend returns the wait in seconds, or zero for a reserved send.
func (s *VerificationService) ReserveEmailSend(ctx context.Context, address, ip, purpose string, policy config.MailGuardConfig) (int, error) {
	address = strings.ToLower(address)
	if !policy.LimitsEnabled {
		allowed, err := s.CheckRateLimit(ctx, address)
		if err != nil {
			return 0, err
		}
		if !allowed {
			return 60, nil
		}
		return 0, nil
	}
	if addr, err := netip.ParseAddr(ip); err == nil && addr.Unmap().Is6() {
		ip = netip.PrefixFrom(addr, 64).Masked().String()
	}
	const prefix = "verification:budget:"
	keys := []string{"verification:ratelimit:" + address,
		fmt.Sprintf("%semail:%x", prefix, sha256.Sum256([]byte(address))),
		fmt.Sprintf("%sip:%x", prefix, sha256.Sum256([]byte(ip))),
		prefix + "all", prefix + "ordinary",
	}
	ordinary := func(limit int) int { return limit - limit*policy.ResetReservePercent/100 }
	return reserveMail.Run(ctx, s.redis, keys, policy.EmailHourly, policy.EmailDaily, policy.IPHourly,
		policy.GlobalHourly, policy.GlobalDaily, ordinary(policy.GlobalHourly), ordinary(policy.GlobalDaily), purpose, mailRequestID()).Int()
}
