package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ysya/runscaler/internal/config"
	"github.com/ysya/runscaler/internal/health"
)

func TestManagementSocket(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "runner.sock")
	cfg := config.Config{HealthPort: 0, LogLevel: "warn"}
	ss := config.ScaleSetConfig{
		ScaleSetName: "ci", Provider: "docker", MaxRunners: 5,
		Token: "credential-sentinel", RegistrationURL: "https://example.org/private-sentinel",
	}
	ss.Docker.Socket = "/private-sentinel/docker.sock"
	ss.Docker.Memory = 768
	ss.MinRunners.Auto = true
	rt := &scaleSetRuntime{config: ss, maxRunners: 2}
	h := health.NewHealthServer(0, "test", slog.Default())
	public := publicManagementConfig(cfg, []*scaleSetRuntime{rt}, 2)
	stop, err := startManagementAPI(socket, public, h, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 3 * time.Second}
	for _, resource := range []string{"config", "capabilities", "status"} {
		response, err := client.Get("http://localhost/api/v1/" + resource)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != 200 || !json.Valid(data) || strings.Contains(string(data), "sentinel") {
			t.Fatalf("invalid or unfiltered %s response: HTTP %d, error %v", resource, response.StatusCode, err)
		}
		if resource == "config" {
			for _, part := range []string{`"min_runners":"auto"`, `"max_runners":2`, `"memory_mb":768`, `"log_level":"warn"`} {
				if !strings.Contains(string(data), part) {
					t.Errorf("missing %s in %s", part, data)
				}
			}
		}
	}
}
