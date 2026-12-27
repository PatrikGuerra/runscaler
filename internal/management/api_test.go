package management

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/ysya/runscaler/internal/health"
	"github.com/ysya/runscaler/internal/metrics"
)

func TestReadContract(t *testing.T) {
	cfg := Config{Concurrent: 2, ScaleSets: []ScaleSet{
		{Name: "alpha", MinRunners: "auto", MaxRunners: 2},
		{Name: "beta", MinRunners: 0, MaxRunners: 1},
	}}
	sample := health.HealthResponse{Status: "ok"}
	api, err := NewHandler(cfg, func() health.HealthResponse { return sample })
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/"+path, nil))
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	var caps struct {
		Version   string   `json:"api_version"`
		ReadOnly  bool     `json:"read_only"`
		Resources []string `json:"resources"`
		Editable  []string `json:"editable_fields"`
	}
	if err := json.Unmarshal(get("capabilities").Body.Bytes(), &caps); err != nil || caps.Version != "v1" || !caps.ReadOnly || !reflect.DeepEqual(caps.Resources, []string{"status", "capabilities", "config"}) || caps.Editable == nil || len(caps.Editable) != 0 {
		t.Fatalf("capabilities: %+v, %v", caps, err)
	}
	response := get("config")
	var saved struct {
		Revision string
		Config   Config
	}
	if err := json.Unmarshal(response.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Revision == "" || response.Header().Get("ETag") != `"`+saved.Revision+`"` || len(saved.Config.ScaleSets) != 2 || saved.Config.ScaleSets[0].MinRunners != "auto" || saved.Config.ScaleSets[1].MinRunners != float64(0) {
		t.Fatalf("config: %s", response.Body)
	}
	if !strings.Contains(get("status").Body.String(), `"status":"initializing"`) {
		t.Fatal("empty startup incorrectly reported healthy")
	}
	sample.Status = "degraded"
	sample.ScaleSets = []health.ScaleSetStatus{
		{Name: "alpha", Busy: 1, Ready: true},
		{Name: "beta", LastError: "secret", Runtime: &metrics.RuntimeStatus{StartFailures: 2, WaitingForCapacity: true}},
	}
	sample.Capacity = &health.CapacityStatus{Limit: 2}
	sample.Disk = []health.DiskStatus{{Filesystem: "/secret", TotalBytes: 1234}}
	sample.Cache = &health.CacheStatus{Enabled: true, Degraded: true}
	body := get("status").Body.String()
	if strings.Contains(body, "secret") {
		t.Fatal("raw error or local path disclosed")
	}
	for _, want := range []string{saved.Revision, `"status":"degraded"`, `"name":"alpha"`, `"name":"beta"`, `"start_failures":2`, `"waiting_for_capacity":true`, `"limit":2`, `"total_bytes":1234`, `"degraded":true`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s in %s", want, body)
		}
	}
	for _, method := range []string{"PATCH", "POST", "DELETE", "PUT"} {
		for _, resource := range caps.Resources {
			w := httptest.NewRecorder()
			api.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/"+resource, nil))
			if w.Code != 405 {
				t.Errorf("%s %s returned %d", method, resource, w.Code)
			}
		}
	}
	w := httptest.NewRecorder()
	api.ServeHTTP(w, httptest.NewRequest("GET", "/api/v2/config", nil))
	if w.Code != 404 {
		t.Fatalf("unknown version returned %d", w.Code)
	}
}
