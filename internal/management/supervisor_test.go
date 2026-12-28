package management

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ysya/runscaler/internal/health"
)

// Run a disposable management process. The parent owns restarts and the
// database. Only the scale-set provider is synthetic.
func TestSupervisedHTTPSRestart(t *testing.T) {
	if raw := os.Getenv("RUNSCALER_TEST_RESTART_CHILD"); raw != "" {
		var cfg HTTPSConfig
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			t.Fatal(err)
		}
		drained := make(chan struct{}, 1)
		api := ReadAPI{
			Config: Config{ScaleSets: []ScaleSet{{Name: "test"}}},
			Snapshot: func() health.HealthResponse {
				return health.HealthResponse{Status: "ok", ScaleSets: []health.ScaleSetStatus{{Name: "test", Ready: true}}}
			},
			RequestDrain: func() { fmt.Println("drained"); drained <- struct{}{} },
		}
		stop, err := StartHTTPS(cfg, api, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		fmt.Println("started")
		if os.Getenv("RUNSCALER_TEST_SECOND_BOOT") == "1" {
			_, _ = io.Copy(io.Discard, os.Stdin)
		} else {
			<-drained
		}
		return
	}

	cfg := testHTTPSConfig(t)
	cfg.Supervised = true
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	cfg.Port = ln.Addr().(*net.TCPAddr).Port
	checkClose(t, ln)
	s, err := OpenStore(t.Context(), cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, s)
	issue := func(name string) string {
		key, err := s.Issue(t.Context(), name, time.Now().Add(time.Hour), Grants{Actions: []string{"restart"}, Groups: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	owner, other := issue("owner"), issue("other")
	checkClose(t, s)
	cert, err := os.ReadFile(cfg.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(cert)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 3 * time.Second}
	id := uuid.NewString()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token string, want int) (string, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, "https://"+addr+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Idempotency-Key", id)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("unexpected response %d %v", res.StatusCode, err)
		}
		return res.Header.Get("Location"), string(data)
	}
	drains := 0
	for boot := 0; boot < 2; boot++ {
		child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSupervisedHTTPSRestart$")
		child.Env = append(os.Environ(), "RUNSCALER_TEST_RESTART_CHILD="+string(raw), fmt.Sprintf("RUNSCALER_TEST_SECOND_BOOT=%d", boot))
		input, err := child.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		output, err := child.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(output)
		if !scanner.Scan() || scanner.Text() != "started" {
			t.Fatalf("child startup: %s", scanner.Text())
		}
		if boot == 0 {
			// Discard the acceptance response and retry the original key on reconnect.
			request("POST", "/api/v2/actions/restart", owner, 202)
		} else {
			location, _ := request("POST", "/api/v2/actions/restart", owner, 202)
			duplicate, _ := request("POST", "/api/v2/actions/restart", owner, 202)
			if location == "" || location != duplicate {
				t.Fatal("operation changed")
			}
			request("GET", location, other, 404)
			_, body := request("GET", location, owner, 200)
			if !strings.Contains(body, "succeeded") {
				t.Fatal(body)
			}
		}
		input.Close()
		for scanner.Scan() {
			if scanner.Text() == "drained" {
				drains++
			}
		}
		if err := child.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	if drains != 1 {
		t.Fatalf("got %d drains", drains)
	}
}
