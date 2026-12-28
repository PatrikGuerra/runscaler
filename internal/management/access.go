package management

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type authorizedHandler func(http.ResponseWriter, *http.Request, Client) int

// Only authenticated client IDs enter this map. Expire inactive clients and
// reject new entries at capacity instead of evicting an active client's budget.
type clientLimits struct {
	mu      sync.Mutex
	entries map[string]*requestBudget
	rate    float64
}

func (limits *clientLimits) allow(id string) bool {
	limits.mu.Lock()
	defer limits.mu.Unlock()
	budget := limits.entries[id]
	if budget == nil {
		now := time.Now()
		if len(limits.entries) >= 1024 {
			for key, entry := range limits.entries {
				if now.Sub(entry.last) >= time.Minute {
					delete(limits.entries, key)
				}
			}
			if len(limits.entries) >= 1024 {
				return false
			}
		}
		budget = &requestBudget{last: now, tokens: limits.rate, capacity: limits.rate}
		limits.entries[id] = budget
	}
	return budget.allow()
}

func (s *Store) protect(cfg HTTPSConfig, logger *slog.Logger, next authorizedHandler) http.Handler {
	limits := clientLimits{entries: make(map[string]*requestBudget), rate: float64(min(60, cfg.RequestsPerMinute))}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		client, err := s.authenticate(r)
		if errors.Is(err, errUnauthorized) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if !limits.allow(client.ID) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		requestID := uuid.NewString()
		w.Header().Set("X-Request-ID", requestID)
		status := next(w, r, client)
		// Retain at most 4096 authenticated results. Never store a raw URL,
		// body, supplied request ID, or credential in the audit trail.
		_, err = s.db.ExecContext(r.Context(), `INSERT INTO audit(actor,request_id,operation,at,outcome)
            VALUES(?,?,?,?,?)`, client.ID, requestID, operationName(r), time.Now().Unix(), status)
		if err != nil {
			logger.Warn("Management audit write failed")
		}
	})
}

func operationName(r *http.Request) string {
	if strings.HasPrefix(r.URL.Path, "/api/v2/operations/") {
		return "operations:read"
	}
	switch r.URL.Path {
	case "/api/v2/capabilities", "/api/v2/status", "/api/v2/config", "/api/v2/actions/restart", "/api/v2/settings":
		return r.URL.Path
	default:
		return "unknown"
	}
}
