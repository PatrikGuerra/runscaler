package management

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProtectedRequests(t *testing.T) {
	cfg := testHTTPSConfig(t)
	s, err := OpenStore(t.Context(), cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, s)
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	handler := s.protect(cfg, logger, func(w http.ResponseWriter, r *http.Request, c Client) int {
		status := http.StatusForbidden
		if c.Grants.Allows("status:read", "alpha", "") {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		return status
	})
	issue := func(name string) string {
		key, err := s.Issue(t.Context(), name, time.Now().Add(time.Hour), Grants{Actions: []string{"status:read"}, Groups: []string{name}})
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	a, b := issue("alpha"), issue("beta")
	check := func(token string, want int) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v2/status?ignore="+a, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Request-ID", b)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("got %d want %d", rec.Code, want)
		}
	}
	check("invalid", 401)
	check(a, 200)
	check(b, 403)
	if err := s.Revoke(t.Context(), "alpha"); err != nil {
		t.Fatal(err)
	}
	check(a, 401)
	check(b, 403)
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM audit").Scan(&count); err != nil || count != 3 {
		t.Fatalf("audit count %d %v", count, err)
	}
	raw, err := os.ReadFile(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	checkClose(t, s)
	check(b, 503)
	for _, key := range []string{a, b} {
		if strings.Contains(logs.String(), key) || bytes.Contains(raw, []byte(key)) {
			t.Fatal("credential exposed")
		}
	}
}

func TestPostAuthenticationLimit(t *testing.T) {
	limits := clientLimits{rate: 1, entries: make(map[string]*requestBudget)}
	if !limits.allow("a") || limits.allow("a") || !limits.allow("b") {
		t.Fatal("clients share a budget")
	}
	g := Grants{Actions: []string{"settings:write"}, Groups: []string{"alpha"}, Fields: []string{"min_runners"}}
	if !g.Allows("settings:write", "alpha", "min_runners") || g.Allows("settings:write", "beta", "min_runners") || g.Allows("settings:write", "alpha", "max_runners") {
		t.Fatal("field or group isolation failed")
	}
}
