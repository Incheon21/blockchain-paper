package api

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(c int) {
	w.status = c
	w.ResponseWriter.WriteHeader(c)
}

// logging writes one structured line per request. It logs the route pattern,
// never the raw path (share tokens live in paths) or query string, and never
// the client address, headers or bodies.
func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		var rid [6]byte
		_, _ = rand.Read(rid[:])
		sw := &statusWriter{ResponseWriter: w, status: 200}
		sw.Header().Set("X-Request-Id", hex.EncodeToString(rid[:]))
		defer func() {
			if rec := recover(); rec != nil {
				s.Log.Error("panic", "reqId", sw.Header().Get("X-Request-Id"), "panic", rec)
				if sw.status == 200 {
					writeError(sw, http.StatusInternalServerError, "E_INTERNAL", "internal error")
				}
			}
			route := r.Pattern
			if route == "" {
				route = "unmatched"
			}
			s.Log.LogAttrs(r.Context(), slog.LevelInfo, "request",
				slog.String("reqId", sw.Header().Get("X-Request-Id")), slog.String("route", route),
				slog.Int("status", sw.status), slog.Int64("ms", time.Since(start).Milliseconds()))
		}()
		next.ServeHTTP(sw, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// cors allows only the configured origins (never "*"), because requests carry
// bearer tokens.
func (s *Server) cors(next http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, o := range s.Cfg.CORSOrigins {
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && allowed[origin] {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Add("Vary", "Origin")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Max-Age", "600")
			h.Set("Access-Control-Expose-Headers", "X-Request-Id, Retry-After")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) limitBody(max int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > max {
			writeError(w, http.StatusRequestEntityTooLarge, "E_TOO_LARGE", "request body too large")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, max)
		next.ServeHTTP(w, r)
	})
}

// rateLimiter is a per-client token bucket. The client key is the TCP peer
// address (or the first X-Forwarded-For hop when TrustProxy is set; only
// enable that behind a proxy that overwrites the header).
type rateLimiter struct {
	mu         sync.Mutex
	perMinute  float64
	burst      float64
	buckets    map[string]*bucket
	trustProxy bool
	now        func() time.Time
	lastSweep  time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(perMinute int, trustProxy bool) *rateLimiter {
	burst := float64(perMinute) / 2
	if burst < 5 {
		burst = 5
	}
	return &rateLimiter{perMinute: float64(perMinute), burst: burst, buckets: map[string]*bucket{}, trustProxy: trustProxy, now: time.Now}
}

func (l *rateLimiter) key(r *http.Request) string {
	if l.trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			return strings.TrimSpace(strings.Split(xff, ",")[0])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// allow returns whether the request may proceed and, if not, seconds to wait.
func (l *rateLimiter) allow(k string) (bool, int) {
	if l.perMinute <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) > 5*time.Minute {
		for key, b := range l.buckets {
			if now.Sub(b.last) > 10*time.Minute {
				delete(l.buckets, key)
			}
		}
		l.lastSweep = now
	}
	b := l.buckets[k]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[k] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * l.perMinute / 60
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.last = now
	if b.tokens < 1 {
		wait := int((1-b.tokens)*60/l.perMinute) + 1
		return false, wait
	}
	b.tokens--
	return true, 0
}

func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, wait := s.limiter.allow(s.limiter.key(r))
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(wait))
			writeError(w, http.StatusTooManyRequests, "E_RATE_LIMITED", "too many requests, slow down")
			return
		}
		next.ServeHTTP(w, r)
	})
}
