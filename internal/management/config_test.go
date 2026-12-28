package management

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testHTTPSConfig(t *testing.T) HTTPSConfig {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, kind string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	return HTTPSConfig{Enabled: true, Address: "127.0.0.1", Port: 8443,
		Certificate: write("server.crt", "CERTIFICATE", der), Key: write("server.key", "PRIVATE KEY", secret),
		Database: filepath.Join(dir, "management.db"), BodyBytes: 4096, Concurrency: 2, RequestsPerMinute: 60}
}

func TestLoadHTTPSConfig(t *testing.T) {
	if cfg, err := LoadHTTPSConfig(""); err != nil || cfg.Enabled {
		t.Fatalf("default: %+v %v", cfg, err)
	}
	c := testHTTPSConfig(t)
	path := filepath.Join(t.TempDir(), "management.toml")
	if _, err := LoadHTTPSConfig(path); err == nil {
		t.Fatal("missing explicit path accepted")
	}
	load := func(body string) (HTTPSConfig, error) {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return LoadHTTPSConfig(path)
	}
	if cfg, err := load("enabled=false"); err != nil || cfg.Enabled {
		t.Fatalf("disabled: %+v %v", cfg, err)
	}
	body := fmt.Sprintf("enabled=true\nport=8443\ncertificate=%q\nkey=%q\ndatabase=%q\n", c.Certificate, c.Key, c.Database)
	if _, err := load(body); err == nil {
		t.Fatal("missing bind address accepted")
	}
	body += "address='127.0.0.1'\n"
	if cfg, err := load(body); err != nil || !cfg.Enabled || cfg.Address != "127.0.0.1" || cfg.Concurrency < 1 {
		t.Fatalf("enabled: %+v %v", cfg, err)
	}
	for _, invalid := range []string{"bad =", body + "unknown=1", body + "address=''", strings.Replace(body, "8443", "0", 1), strings.Replace(body, "8443", "65536", 1), strings.Replace(body, c.Key, c.Certificate, 1), strings.Replace(body, c.Database, "relative", 1), body + "body_bytes=0", body + "concurrency=-1", body + "requests_per_minute=0"} {
		if cfg, err := load(invalid); err == nil || cfg.Enabled {
			t.Errorf("accepted %q", invalid)
		}
	}
	if err := os.WriteFile(c.Database, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(c.Database, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(body); err == nil {
		t.Fatal("shared database accepted")
	}
}
