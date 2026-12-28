package management

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/ysya/runscaler/internal/settings"
)

func TestSettingsPreconditions(t *testing.T) {
	cfg := testHTTPSConfig(t)
	store, err := OpenStore(t.Context(), cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, store)
	client := Client{ID: uuid.NewString(), Grants: Grants{Actions: []string{"settings:read", "settings:write", "restart"}, Groups: []string{"*"}, Fields: []string{"min_runners", "max_runners", "log_level"}}}
	if _, err := store.db.Exec("INSERT INTO clients(id,name,grants) VALUES(?,?,?)", client.ID, "editor", "{}"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	source := "name='alpha'\nmin-runners='auto'\nmax-runners=1\nlog-level='info'\ndrain-timeout='20m'\n[other]\nsecret='sentinel'\n"
	save := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save(source)
	var drains atomic.Int32
	api := ReadAPI{Config: Config{ScaleSets: []ScaleSet{{Name: "alpha"}}}, RequestDrain: func() { drains.Add(1) }, Settings: settings.File{Path: path, Validate: func(context.Context, string) error { return nil }}}
	api.operations, err = store.startOperations(true, api, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	request := func(c Client, body, etag, key string) *httptest.ResponseRecorder {
		method := "PATCH"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/v2/settings", strings.NewReader(body))
		r.Header.Set("If-Match", etag)
		r.Header.Set("Idempotency-Key", key)
		rec := httptest.NewRecorder()
		api.handler(store.managerID)(rec, r, c)
		return rec
	}
	initial := request(client, "", "", "")
	tag := initial.Header().Get("ETag")
	if initial.Code != 200 || tag == "" || !strings.Contains(initial.Body.String(), `"auto"`) || strings.Contains(initial.Body.String(), "sentinel") || strings.Contains(initial.Body.String(), "drain_timeout") {
		t.Fatal(initial)
	}
	key := uuid.NewString()
	patch := `{"max_runners":2}`
	denied := client
	denied.Grants.Actions = []string{"settings:read", "settings:write"}
	if request(denied, patch, tag, key).Code != 403 {
		t.Fatal("missing drain grant")
	}
	for body, want := range map[string]int{`{"min_runners":null}`: 400, `{"max_runners":3}`: 422, `{"log_level":"secret"}`: 422, `{"drain_timeout":"3m"}`: 403, `{"max_runners":1,"max_runners":2}`: 400, `{}`: 400, `{}{}`: 400} {
		if code := request(client, body, tag, key).Code; code != want {
			t.Fatalf("%s: %d, want %d", body, code, want)
		}
	}
	if request(client, patch, "", key).Code != 428 {
		t.Fatal("missing precondition")
	}
	manual := strings.Replace(source, "'info'", "'warn'", 1)
	save(manual)
	if request(client, patch, tag, key).Code != 412 {
		t.Fatal("accepted stale revision")
	}
	tag = request(client, "", "", "").Header().Get("ETag")
	if err := os.Mkdir(path+".bak", 0700); err != nil {
		t.Fatal(err)
	}
	if request(client, patch, tag, key).Code != 503 || drains.Load() != 0 {
		t.Fatal("backup failure caused a drain")
	}
	if err := os.Remove(path + ".bak"); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	api.Settings.Validate = func(context.Context, string) error {
		close(entered)
		<-release
		return nil
	}
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- request(client, patch, tag, key) }()
	select {
	case <-entered:
	case <-first:
		t.Fatal("candidate skipped validation")
	}
	second := request(client, `{"log_level":"error"}`, tag, uuid.NewString())
	close(release)
	accepted := <-first
	if accepted.Code != 202 || second.Code != 409 {
		t.Fatalf("concurrent edits: %d %d", accepted.Code, second.Code)
	}
	retry := request(client, patch, tag, key)
	if retry.Code != 202 || retry.Header().Get("Location") != accepted.Header().Get("Location") || drains.Load() != 1 {
		t.Fatal("duplicate write")
	}
	tree, _, err := api.Settings.Read()
	backup, backupErr := os.ReadFile(path + ".bak")
	if err != nil || backupErr != nil || string(backup) != manual || tree["min-runners"] != "auto" || tree["max-runners"] != int64(2) || tree["other"].(map[string]any)["secret"] != "sentinel" {
		t.Fatal("settings failed to round trip")
	}
	if request(client, "", "", "").Header().Get("ETag") == tag {
		t.Fatal("revision unchanged")
	}
	if matchesActive(api.Config, patch) {
		t.Fatal("premature success")
	}
	api.Config.ScaleSets[0].MaxRunners = 2
	if !matchesActive(api.Config, patch) {
		t.Fatal("active state mismatch")
	}
}
