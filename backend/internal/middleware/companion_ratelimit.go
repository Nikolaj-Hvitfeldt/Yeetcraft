package middleware

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"yeetcraft/backend/internal/handler"
)

// CompanionRateLimiter is an in-memory token bucket per client address for the
// companion ingest route. Excess requests get 429 rate_limit_exceeded with
// Retry-After. Keyed by the TCP peer address (X-Forwarded-For is not trusted), so
// clients behind one proxy share a bucket; that is acceptable for the fixed
// friend-group MVP. State is per process and resets on restart.
type CompanionRateLimiter struct {
	ratePerSecond float64
	burst         float64
	now           func() time.Time

	mutex   sync.Mutex
	buckets map[string]*tokenBucket
}

type tokenBucket struct {
	tokens   float64
	lastSeen time.Time
}

const maxTrackedClients = 1024

// NewCompanionRateLimiter allows requestsPerMinute sustained with the given burst.
func NewCompanionRateLimiter(requestsPerMinute int, burst int) *CompanionRateLimiter {
	if requestsPerMinute < 1 {
		requestsPerMinute = 1
	}
	if burst < 1 {
		burst = 1
	}

	return &CompanionRateLimiter{
		ratePerSecond: float64(requestsPerMinute) / 60,
		burst:         float64(burst),
		now:           time.Now,
		buckets:       make(map[string]*tokenBucket),
	}
}

// Middleware applies the limiter to a route.
func (limiter *CompanionRateLimiter) Middleware(nextHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		allowed, retryAfter := limiter.take(clientKey(request))
		if !allowed {
			responseWriter.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			handler.WriteCompanionError(responseWriter, handler.CompanionCodeRateLimitExceeded, "Companion ingest rate limit exceeded")
			return
		}

		nextHandler.ServeHTTP(responseWriter, request)
	})
}

func (limiter *CompanionRateLimiter) take(key string) (bool, int) {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()

	now := limiter.now()
	bucket, found := limiter.buckets[key]
	if !found {
		if len(limiter.buckets) >= maxTrackedClients {
			limiter.evictIdle(now)
		}
		bucket = &tokenBucket{tokens: limiter.burst, lastSeen: now}
		limiter.buckets[key] = bucket
	}

	elapsed := now.Sub(bucket.lastSeen).Seconds()
	if elapsed > 0 {
		bucket.tokens = math.Min(limiter.burst, bucket.tokens+elapsed*limiter.ratePerSecond)
	}
	bucket.lastSeen = now

	if bucket.tokens >= 1 {
		bucket.tokens--
		return true, 0
	}

	waitSeconds := (1 - bucket.tokens) / limiter.ratePerSecond
	return false, int(math.Ceil(waitSeconds))
}

// evictIdle drops buckets that have fully refilled; if none qualify, it resets.
func (limiter *CompanionRateLimiter) evictIdle(now time.Time) {
	refillSeconds := limiter.burst / limiter.ratePerSecond
	for key, bucket := range limiter.buckets {
		if now.Sub(bucket.lastSeen).Seconds() >= refillSeconds {
			delete(limiter.buckets, key)
		}
	}
	if len(limiter.buckets) >= maxTrackedClients {
		limiter.buckets = make(map[string]*tokenBucket)
	}
}

func clientKey(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		return request.RemoteAddr
	}
	return host
}
