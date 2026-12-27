package management

import (
	"crypto/tls"
	"errors"
	"net/netip"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

type HTTPSConfig struct {
	Supervised        bool   `toml:"supervised"`
	Enabled           bool   `toml:"enabled"`
	Address           string `toml:"address"`
	Port              int    `toml:"port"`
	Certificate       string `toml:"certificate"`
	Key               string `toml:"key"`
	Database          string `toml:"database"`
	BodyBytes         int64  `toml:"body_bytes"`
	Concurrency       int    `toml:"concurrency"`
	RequestsPerMinute int    `toml:"requests_per_minute"`
}

func LoadHTTPSConfig(path string) (HTTPSConfig, error) {
	if path == "" {
		return HTTPSConfig{}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return HTTPSConfig{}, err
	}
	defer f.Close()
	cfg := HTTPSConfig{BodyBytes: 65536, Concurrency: 8, RequestsPerMinute: 300}
	if err := toml.NewDecoder(f).DisallowUnknownFields().Decode(&cfg); err != nil {
		return HTTPSConfig{}, errors.New("invalid management TOML")
	}
	if !cfg.Enabled {
		return HTTPSConfig{}, nil
	}
	if err := cfg.validate(); err != nil {
		return HTTPSConfig{}, err
	}
	if _, err := tls.LoadX509KeyPair(cfg.Certificate, cfg.Key); err != nil {
		return HTTPSConfig{}, errors.New("invalid management TLS certificate or key")
	}
	return cfg, nil
}

func (cfg HTTPSConfig) validate() error {
	if _, err := netip.ParseAddr(cfg.Address); err != nil || cfg.Port < 1 || cfg.Port > 65535 {
		return errors.New("management requires an IP address and port 1–65535")
	}
	if cfg.BodyBytes < 1 || cfg.BodyBytes > 1<<20 || cfg.Concurrency < 1 || cfg.Concurrency > 128 ||
		cfg.RequestsPerMinute < 1 || cfg.RequestsPerMinute > 60000 {
		return errors.New("invalid management request limits")
	}
	for _, path := range []string{cfg.Certificate, cfg.Key, cfg.Database} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return errors.New("management requires clean absolute TLS and database paths")
		}
	}
	return validateDatabase(cfg.Database)
}

func validateDatabase(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("management database requires a clean absolute path")
	}
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0077 != 0 {
		return errors.New("management database requires a private directory")
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("management database requires a private regular file")
	}
	return nil
}
