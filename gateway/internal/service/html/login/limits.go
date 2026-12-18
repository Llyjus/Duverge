package login

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// Both sliding windows use the Redis clock. A denied attempt adds no keys
// and does not extend the lockout. All Gateways share the same limits.
var admitRequest = redis.NewScript(`
local t = redis.call('TIME')
local now = t[1]*1000 + math.floor(t[2]/1000)
local retry = 0
for i,key in ipairs(KEYS) do
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now-60000)
  local count = redis.call('ZCARD',key)
  local limit = tonumber(ARGV[i])
  if count >= limit then
    local first = redis.call('ZRANGE',key,count-limit,count-limit,'WITHSCORES')
    retry = math.max(retry,tonumber(first[2])+60000-now)
  end
end
if retry > 0 then return math.ceil(retry/1000) end
for _,key in ipairs(KEYS) do
  redis.call('ZADD',key,now,ARGV[3])
  redis.call('EXPIRE',key,60)
end
return 0
`)

type rateLimits struct {
	db                  *redis.Client
	loginIP, registerIP int
}

func positiveEnv(key string, fallback int) int {
	n, err := strconv.Atoi(os.Getenv(key))
	if err != nil || n < 1 || n > 100000 {
		return fallback
	}
	return n
}

func (h *Handler) WithRateLimits(db *redis.Client) *Handler {
	h.limits = &rateLimits{db, positiveEnv("LOGIN_IP_RPM", 120), positiveEnv("REGISTER_IP_RPM", 30)}
	return h
}

func (l *rateLimits) admit(w http.ResponseWriter, r *http.Request, op, account string) bool {
	// Never accept a caller-supplied forwarding header as an identity.
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	ipLimit, accountLimit := l.loginIP, 10
	if op == "register" {
		ipLimit, accountLimit = l.registerIP, 5
	}
	prefix := "auth_limit:" + op + ":"
	keys := []string{prefix + "ip:" + host, fmt.Sprintf("%saccount:%x", prefix, sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(account)))))}
	wait, err := admitRequest.Run(r.Context(), l.db, keys, ipLimit, accountLimit, uuid.NewString()).Int()
	if err != nil {
		writeResult(w, textResponse(http.StatusServiceUnavailable, "Authentication rate limiter unavailable"))
		return false
	}
	if wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(wait))
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Too many requests", http.StatusTooManyRequests)
		return false
	}
	return true
}
