// Package management serves the fork's optional, read-only local API.
package management

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ysya/runscaler/internal/health"
	"github.com/ysya/runscaler/internal/metrics"
)

// Config contains only settings that may be disclosed to local clients.
// Never serialize the source configuration, which also holds credentials.
type Config struct {
	Concurrent   int        `json:"concurrent"`
	DrainTimeout string     `json:"drain_timeout"`
	LogLevel     string     `json:"log_level"`
	DiskGuard    bool       `json:"disk_guard"`
	ScaleSets    []ScaleSet `json:"scale_sets"`
}

type ScaleSet struct {
	Name       string        `json:"name"`
	Provider   string        `json:"provider"`
	MinRunners any           `json:"min_runners"` // integer or the upstream automatic mode
	MaxRunners int           `json:"max_runners"`
	Retry      RetrySettings `json:"retry"`
	Docker     *DockerLimits `json:"docker,omitempty"`
}

type RetrySettings struct {
	Initial       string `json:"initial"`
	Max           string `json:"max"`
	CooldownAfter int    `json:"cooldown_after"`
	Cooldown      string `json:"cooldown"`
}

type DockerLimits struct {
	MemoryMB  int   `json:"memory_mb"`
	CPU       int   `json:"cpu"`
	PidsLimit int64 `json:"pids_limit"`
}

// Keep raw upstream error strings and filesystem paths out of management responses.
type groupStatus struct {
	Name          string                 `json:"name"`
	Ready         bool                   `json:"ready"`
	LastConnected string                 `json:"last_connected,omitempty"`
	Idle          int                    `json:"idle"`
	Busy          int                    `json:"busy"`
	Provisioning  int                    `json:"provisioning"`
	Removing      int                    `json:"removing"`
	Metrics       *health.MetricsStatus  `json:"metrics,omitempty"`
	Runtime       *metrics.RuntimeStatus `json:"runtime,omitempty"`
}

type diskStatus struct {
	FreePercent float64 `json:"free_percent"`
	FreeBytes   uint64  `json:"free_bytes"`
	TotalBytes  uint64  `json:"total_bytes"`
}

func status(h health.HealthResponse, revision string, expected int) map[string]any {
	groups := make([]groupStatus, 0, len(h.ScaleSets))
	for _, group := range h.ScaleSets {
		groups = append(groups, groupStatus{
			Name: group.Name, Ready: group.Ready, LastConnected: group.LastConnected,
			Idle: group.Idle, Busy: group.Busy, Provisioning: group.Provisioning, Removing: group.Removing,
			Metrics: group.Metrics, Runtime: group.Runtime,
		})
	}
	if h.Status == "ok" && (len(groups) == 0 || len(groups) < expected) {
		h.Status = "initializing"
	}
	result := map[string]any{
		"status": h.Status, "version": h.Version, "uptime": h.Uptime,
		"config_revision": revision, "scale_sets": groups,
	}
	if h.Capacity != nil {
		result["capacity"] = h.Capacity
	}
	if h.Cache != nil {
		result["cache"] = h.Cache
	}
	if len(h.Disk) > 0 {
		disks := make([]diskStatus, 0, len(h.Disk))
		for _, d := range h.Disk {
			disks = append(disks, diskStatus{FreePercent: d.FreePercent, FreeBytes: d.FreeBytes, TotalBytes: d.TotalBytes})
		}
		result["disk"] = disks
	}
	return result
}

// NewHandler freezes the public config at startup. Polling status only reads
// the same cheap providers used by /healthz.
func NewHandler(cfg Config, snapshot func() health.HealthResponse) (http.Handler, error) {
	expected := len(cfg.ScaleSets)
	public, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	revision := fmt.Sprintf("%x", sha256.Sum256(public))
	capabilities := map[string]any{
		"api_version":       "v1",
		"read_only":         true,
		"resources":         []string{"status", "capabilities", "config"},
		"editable_fields":   []string{},
		"min_runners_types": []string{"integer", "auto"},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/capabilities", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, capabilities)
	})
	mux.HandleFunc("GET /api/v1/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", fmt.Sprintf("%q", revision))
		writeJSON(w, map[string]any{"revision": revision, "config": json.RawMessage(public)})
	})
	mux.HandleFunc("GET /api/v1/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, status(snapshot(), revision, expected))
	})
	return mux, nil
}

func writeJSON(w http.ResponseWriter, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		http.Error(w, "cannot encode management response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
