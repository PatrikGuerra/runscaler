package management

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// Start owns the listener until the manager exits. A separate mux keeps
// administrative routes off the public health listener.
func Start(path string, handler http.Handler, logger *slog.Logger) (func(), error) {
	listener, err := listenPrivate(path)
	if err != nil {
		return nil, err
	}
	return serve(listener, handler, logger, false), nil
}

func StartHTTPS(cfg HTTPSConfig, api ReadAPI, logger *slog.Logger) (func(), error) {
	if !cfg.Enabled {
		return func() {}, nil
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	pair, err := tls.LoadX509KeyPair(cfg.Certificate, cfg.Key)
	if err != nil {
		return nil, errors.New("invalid management TLS certificate or key")
	}
	store, err := OpenStore(context.Background(), cfg.Database)
	if err != nil {
		return nil, errors.New("cannot open private management database")
	}
	closeStore := func() {
		if err := store.Close(); err != nil {
			logger.Warn("Management database close failed")
		}
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(cfg.Address, strconv.Itoa(cfg.Port)))
	if err != nil {
		closeStore()
		return nil, err
	}
	api.operations, err = store.startOperations(cfg.Supervised, api, logger)
	if err != nil {
		if closeErr := listener.Close(); closeErr != nil {
			logger.Warn("Management listener close failed")
		}
		closeStore()
		return nil, errors.New("cannot reconcile management operations")
	}
	settings := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	handler := limitRequests(cfg, store.protect(cfg, logger, api.handler(store.managerID)))
	stop := serve(tls.NewListener(listener, settings), handler, logger, true)
	return func() {
		stop()
		closeStore()
	}, nil
}

type serverErrors struct{ logger *slog.Logger }

func (s serverErrors) Write(p []byte) (int, error) {
	s.logger.Warn("Management HTTP connection failed")
	return len(p), nil
}

func serve(listener net.Listener, handler http.Handler, logger *slog.Logger, graceful bool) func() {
	server := &http.Server{
		ErrorLog:          log.New(serverErrors{logger}, "", 0),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("Management API listener stopped unexpectedly")
		}
	}()
	return func() {
		if graceful {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := server.Shutdown(ctx); err != nil {
				logger.Warn("Management HTTPS shutdown deadline exceeded")
				_ = server.Close()
			}
		} else {
			_ = server.Close()
		}
		<-done
	}
}

func listenPrivate(path string) (net.Listener, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("RUNNER_API_SOCKET requires a clean absolute path")
	}
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	stat, ok := dir.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || !dir.IsDir() || dir.Mode().Perm() != 0700 {
		return nil, errors.New("management socket requires a private directory owned by the runner (0700)")
	}
	// Only reclaim a stale socket in the dedicated directory. Preserve
	// regular files, symlinks, active listeners and ambiguous dial errors.
	info, err := os.Lstat(path)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("refusing to replace %s", path)
		}
		conn, dialErr := net.DialTimeout("unix", path, time.Second)
		if dialErr == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("management socket already in use: %s", path)
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			return nil, dialErr
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	return listener, nil
}
