package management

import (
	"errors"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIndependentTokens(t *testing.T) {
	store, err := OpenStore(t.Context(), testHTTPSConfig(t).Database)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, store)
	issue := func(name string) string {
		key, err := store.Issue(t.Context(), name, time.Now().Add(time.Hour), Grants{Actions: []string{"status:read"}, Groups: []string{name}})
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	a, b := issue("alpha"), issue("beta")
	auth := func(key string) (Client, error) {
		req := httptest.NewRequest("GET", "/api/v2/status", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		return store.authenticate(req)
	}
	first, err := auth(a)
	if err != nil || !first.Grants.Allows("status:read", "alpha", "") || first.Grants.Allows("status:read", "beta", "") || first.Grants.Allows("restart", "", "") {
		t.Fatal("grant isolation failed", err)
	}
	if a == b {
		t.Fatal("repeated key")
	}
	for _, bad := range []string{"", a[:37] + b[37:], a + "x"} {
		if _, err := auth(bad); !errors.Is(err, errUnauthorized) {
			t.Fatal("bad key", err)
		}
	}
	if err := store.Revoke(t.Context(), "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := auth(a); !errors.Is(err, errUnauthorized) {
		t.Fatal("revoked", err)
	}
	if _, err := auth(b); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("UPDATE tokens SET expires_at=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := auth(b); !errors.Is(err, errUnauthorized) {
		t.Fatal("expired", err)
	}
	checkClose(t, store)
	if _, err := auth(b); err == nil || errors.Is(err, errUnauthorized) {
		t.Fatal("unavailable store", err)
	}
}
