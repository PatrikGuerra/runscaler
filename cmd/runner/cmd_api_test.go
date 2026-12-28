package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ysya/runscaler/internal/management"
)

func TestTokenCommandHTTPS(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	pair := fixture.TLS.Certificates[0]
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	fixture.Close()
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certPath := write("server.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}))
	keyPath := write("server.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("enabled=true\naddress='127.0.0.1'\nport=%d\ncertificate=%q\nkey=%q\ndatabase=%q\n", addr.(*net.TCPAddr).Port, certPath, keyPath, filepath.Join(dir, "auth.db"))
	path := write("management.toml", []byte(body))
	t.Setenv("RUNNER_MANAGEMENT_CONFIG", path)
	cfg, err := management.LoadHTTPSConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	stop, err := management.StartHTTPS(cfg, management.ReadAPI{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
	defer transport.CloseIdleConnections()
	client := http.Client{Timeout: 3 * time.Second, Transport: transport}
	check := func(token string, want int) {
		t.Helper()
		req, err := http.NewRequest("GET", "https://"+addr.String()+"/api/v2/capabilities", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if _, err := io.Copy(io.Discard, response.Body); err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != want {
			t.Fatalf("got %d, want %d", response.StatusCode, want)
		}
	}
	run := func(success bool, args ...string) string {
		t.Helper()
		command := newAPICommand()
		var out bytes.Buffer
		command.SetArgs(append([]string{"token"}, args...))
		command.SetOut(&out)
		command.SetErr(io.Discard)
		command.SilenceUsage = true
		err := command.Execute()
		if (err == nil) != success {
			t.Fatalf("%v: %v", args, err)
		}
		if !success && out.Len() != 0 {
			t.Fatal("unexpected output on error")
		}
		return strings.TrimSpace(out.String())
	}
	run(false, "create", "--name", "one", "--scopes", "unknown")
	run(false, "create", "--name", "one", "--scopes", "status:read", "--ttl", "-1h")
	a := run(true, "create", "--name", "one", "--scopes", "status:read", "--groups", "alpha")
	b := run(true, "create", "--name", "two", "--scopes", "config:read", "--fields", "min_runners", "--groups", "beta")
	check(a, 200)
	check(b, 200)
	run(false, "rotate", "one", "--ttl", "0s")
	check(a, 200)
	rotated := run(true, "rotate", "one")
	check(a, 401)
	check(rotated, 200)
	run(true, "revoke", "two")
	check(b, 401)
	check(rotated, 200)
	run(false, "rotate", "two")
	listed := run(true, "list")
	for _, secret := range []string{a, b, rotated} {
		if secret == "" || strings.Contains(listed, secret) {
			t.Fatal("secret in list or empty")
		}
	}
	if !strings.Contains(listed, `"revoked":true`) || !strings.Contains(listed, `"revoked":false`) {
		t.Fatal("missing states")
	}
}
