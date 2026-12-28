package management

import (
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ysya/runscaler/internal/health"
)

func TestVisibleReads(t *testing.T) {
	cfg := testHTTPSConfig(t)
	store, err := OpenStore(t.Context(), cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, store)
	g := Grants{Actions: []string{"config:read", "status:read"}, Groups: []string{"alpha", "beta", "pending"}, Fields: []string{"min_runners", "log_level"}}
	token, err := store.Issue(t.Context(), "reader", time.Now().Add(time.Hour), g)
	if err != nil {
		t.Fatal(err)
	}
	limited, err := store.Issue(t.Context(), "limited", time.Now().Add(time.Hour), Grants{Actions: []string{"status:read"}, Groups: []string{"beta"}})
	if err != nil {
		t.Fatal(err)
	}
	sample := health.HealthResponse{ScaleSets: []health.ScaleSetStatus{
		{Name: "alpha", Ready: true, Busy: 2}, {Name: "beta", LastError: "sentinel"}, {Name: "hidden", Idle: 35},
	}}
	api := ReadAPI{Config: Config{LogLevel: "sentinel", ScaleSets: []ScaleSet{
		{Name: "alpha", MinRunners: "auto", MaxRunners: 55}, {Name: "beta", MinRunners: 0}, {Name: "pending", MinRunners: 1}, {Name: "hidden", MinRunners: 9},
	}}, Snapshot: func() health.HealthResponse { return sample }}
	handler := store.protect(cfg, slog.Default(), api.handler(store.managerID))
	request := func(method, path, key string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v2/"+path, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s %s: %d want %d", method, path, rec.Code, want)
		}
		data := rec.Body.String()
		for _, forbidden := range []string{"hidden", "sentinel", "max_runners"} {
			if strings.Contains(data, forbidden) {
				t.Fatal("hidden data", data)
			}
		}
		return data
	}
	request("GET", "status", "", 401)
	request("POST", "config", token, 405)
	request("GET", "config", limited, 403)
	if strings.Contains(request("GET", "status", limited, 200), "config_revision") {
		t.Fatal("revision exposed")
	}
	if caps := request("GET", "capabilities", limited, 200); strings.Contains(caps, "config:read") || strings.Contains(caps, "alpha") || !strings.Contains(caps, "status:read") {
		t.Fatal(caps)
	}
	config := request("GET", "config", token, 200)
	status := request("GET", "status", token, 200)
	var response struct {
		Config   any
		Revision string
	}
	var observed map[string]any
	var fixture map[string]any
	raw, err := os.ReadFile("testdata/visible.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{json.Unmarshal(raw, &fixture), json.Unmarshal([]byte(config), &response), json.Unmarshal([]byte(status), &observed)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if response.Revision == "" || observed["config_revision"] != response.Revision {
		t.Fatal("inconsistent revision")
	}
	delete(observed, "config_revision")
	if !reflect.DeepEqual(response.Config, fixture["config"]) || !reflect.DeepEqual(observed, fixture["status"]) {
		t.Fatalf("%s %s", config, status)
	}
	api.Config.ScaleSets[3].MinRunners = 888
	sample.ScaleSets[2].Idle = 999
	sample.Status = "degraded"
	if request("GET", "status", token, 200) != status || request("GET", "config", token, 200) != config {
		t.Fatal("hidden group changed visible response")
	}
}
