package management

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ysya/runscaler/internal/health"
)

func TestRestartRecovery(t *testing.T) {
	db := testHTTPSConfig(t).Database
	open := func() *Store {
		store, err := OpenStore(t.Context(), db)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { checkClose(t, store) })
		return store
	}
	s := open()
	drains := 0
	ready := false
	api := ReadAPI{Config: Config{ScaleSets: []ScaleSet{{Name: "a"}}}, Snapshot: func() health.HealthResponse {
		return health.HealthResponse{Status: "ok", ScaleSets: []health.ScaleSetStatus{{Name: "a", Ready: ready}}}
	}, RequestDrain: func() { drains++ }}
	start := func(supervised bool) *operations {
		ops, err := s.startOperations(supervised, api, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		return ops
	}
	owner := Client{ID: uuid.NewString(), Grants: Grants{Actions: []string{"restart"}, Groups: []string{"*"}}}
	other := Client{ID: uuid.NewString(), Grants: owner.Grants}
	for _, id := range []string{owner.ID, other.ID} {
		if _, err := s.db.Exec("INSERT INTO clients(id,name,grants) VALUES(?,?,?)", id, id, "{}"); err != nil {
			t.Fatal(err)
		}
	}
	key := uuid.NewString()
	ops := start(false)
	post := func(c Client, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v2/actions/restart", strings.NewReader(body))
		req.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		if code := ops.route(w, req, c); code != want {
			t.Fatalf("restart: %d want %d", code, want)
		}
		return w.Header().Get("Location")
	}
	post(owner, "{}", 403)
	ops = start(true)
	limited := owner
	limited.Grants.Groups = []string{"a"}
	post(limited, "{}", 403)
	post(owner, "{", 400)
	location := post(owner, "{}", 202)
	if location == "" || post(owner, "{}", 202) != location || drains != 1 {
		t.Fatal("duplicate drain")
	}
	post(owner, `{"different":true}`, 409)
	check := func(c Client, want int, state string) {
		t.Helper()
		w := httptest.NewRecorder()
		if got := ops.route(w, httptest.NewRequest("GET", location, nil), c); got != want || !strings.Contains(w.Body.String(), state) {
			t.Fatalf("operation %d %s", got, w.Body.String())
		}
	}
	check(other, 404, "")
	ready = true
	check(owner, 200, "draining")
	checkClose(t, s)
	s = open()
	ops = start(true)
	ready = false
	check(owner, 200, "draining")
	ready = true
	check(owner, 200, "succeeded")
	if post(owner, "{}", 202) != location || drains != 1 {
		t.Fatal("replayed after boot")
	}
	key = uuid.NewString()
	pending, created, code := ops.queue(t.Context(), owner.ID, key, []byte("{}"))
	if !created || code != 202 {
		t.Fatal(code)
	}
	location = "/api/v2/operations/" + pending.ID
	ops = start(true)
	check(owner, 200, "indeterminate")
	key = uuid.NewString()
	post(owner, "{}", 409)
	if drains != 1 {
		t.Fatal("replayed uncertain intent")
	}
}
