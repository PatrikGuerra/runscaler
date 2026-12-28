package management

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHTTPSLifecycle(t *testing.T) {
	cfg := testHTTPSConfig(t)
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reserved.Close() }()
	cfg.Port = reserved.Addr().(*net.TCPAddr).Port
	disabled := cfg
	disabled.Enabled = false
	stop, err := StartHTTPS(disabled, ReadAPI{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if closeBusy, err := StartHTTPS(cfg, ReadAPI{}, slog.Default()); err == nil {
		closeBusy()
		t.Fatal("accepted occupied port")
	}
	addr := reserved.Addr().String()
	if err := reserved.Close(); err != nil {
		t.Fatal(err)
	}
	bad := cfg
	bad.Key = cfg.Certificate
	if closeBad, err := StartHTTPS(bad, ReadAPI{}, slog.Default()); err == nil {
		closeBad()
		t.Fatal("accepted invalid key")
	}
	stop, err = StartHTTPS(cfg, ReadAPI{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	cert, err := os.ReadFile(cfg.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(cert) {
		t.Fatal("invalid test certificate")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	large, err := client.Post("https://"+addr+"/api/v2/status", "application/json", strings.NewReader(strings.Repeat("x", int(cfg.BodyBytes)+1)))
	if err != nil {
		t.Fatal(err)
	}
	large.Body.Close()
	if large.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: %d", large.StatusCode)
	}
	for _, path := range []string{"/healthz", "/readyz", "/api/v1/status", "/api/v2/status"} {
		res, err := client.Get("https://" + addr + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized || res.TLS == nil {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
	}
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, conn)
	if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(conn, "GET / HTTP/1.0\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	var reply [12]byte
	n, _ := conn.Read(reply[:])
	if n > 0 && string(reply[:n]) != "HTTP/1.0 400" {
		t.Fatalf("plaintext reply %q", reply[:n])
	}
	stop()
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		checkClose(t, conn)
		t.Fatal("port still open")
	}
}

func TestPrivateSocket(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "api.sock")
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if ln, err := listenPrivate(path); err == nil {
		_ = ln.Close()
		t.Fatal("accepted shared directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if ln, err := listenPrivate(path); err == nil {
		_ = ln.Close()
		t.Fatal("replaced a regular file")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("changed existing file")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(dir, "missing"), path); err != nil {
		t.Fatal(err)
	}
	if ln, err := listenPrivate(path); err == nil {
		_ = ln.Close()
		t.Fatal("replaced a symlink")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	stop, err := Start(path, http.NotFoundHandler(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("socket permissions: %v %v", info, err)
	}
	if ln, err := listenPrivate(path); err == nil {
		_ = ln.Close()
		t.Fatal("replaced a live listener")
	}
	stop()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("socket after shutdown: %v", err)
	}
}
