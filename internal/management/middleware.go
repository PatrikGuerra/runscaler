package management

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

// One shared bucket bounds pre-authentication traffic without tracking remote identities.
type requestBudget struct {
	mu       sync.Mutex
	last     time.Time
	tokens   float64
	capacity float64
}

func (b *requestBudget) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.tokens = min(b.capacity, b.tokens+now.Sub(b.last).Minutes()*b.capacity)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func limitRequests(cfg HTTPSConfig, next http.Handler) http.Handler {
	slots := make(chan struct{}, cfg.Concurrency)
	rate := float64(cfg.RequestsPerMinute)
	budget := requestBudget{last: time.Now(), tokens: rate, capacity: rate}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !budget.allow() {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.ContentLength > cfg.BodyBytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		if r.Body != http.NoBody && r.Body != nil {
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, cfg.BodyBytes))
			if err != nil {
				var large *http.MaxBytesError
				if errors.As(err, &large) {
					w.WriteHeader(http.StatusRequestEntityTooLarge)
				} else {
					w.WriteHeader(http.StatusBadRequest)
				}
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
		}
		next.ServeHTTP(w, r)
	})
}
