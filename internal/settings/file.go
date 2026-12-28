package settings

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// The manager owns a single configuration file. Serialize all edits, including
// validation in the child process, across the inbox and HTTPS handlers.
var writers sync.Mutex
var ErrInvalid = errors.New("candidate validation failed")
var ErrChanged = errors.New("source configuration changed")
var ErrMultiple = errors.New("config uses [[scaleset]] entries; the panel edits only single scale set configs")

type File struct {
	Path     string
	Validate func(context.Context, string) error
}

func (f File) Read() (map[string]any, []byte, error) {
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, nil, fmt.Errorf("read config: %w", err)
	}
	var tree map[string]any
	if err := toml.Unmarshal(raw, &tree); err != nil {
		return nil, nil, fmt.Errorf("parse config: %w", err)
	}
	if _, multi := tree["scaleset"]; multi {
		return nil, nil, ErrMultiple
	}
	return tree, raw, nil
}

func (f File) Update(ctx context.Context, edit func(map[string]any) error) error {
	writers.Lock()
	defer writers.Unlock()
	tree, original, err := f.Read()
	if err != nil {
		return err
	}
	if err := edit(tree); err != nil {
		return err
	}
	out, err := toml.Marshal(tree)
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	// Viper requires the original extension to determine the format.
	ext := filepath.Ext(f.Path)
	candidate, err := os.CreateTemp(filepath.Dir(f.Path), ".candidate-*"+ext)
	if err != nil {
		return err
	}
	path := candidate.Name()
	defer os.Remove(path)
	if _, err := candidate.Write(out); err != nil {
		candidate.Close()
		return err
	}
	if err := candidate.Close(); err != nil {
		return err
	}
	validate := f.Validate
	if validate == nil {
		validate = ValidateWithSelf
	}
	if err := validate(ctx, path); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := os.ReadFile(f.Path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, original) {
		return ErrChanged
	}
	if err := WriteAtomic(f.Path+".bak", original, 0600); err != nil {
		return fmt.Errorf("backup config: %w", err)
	}
	current, err = os.ReadFile(f.Path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, original) {
		return ErrChanged
	}
	return os.Rename(path, f.Path)
}

func ValidateWithSelf(ctx context.Context, configPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "validate", "--config", configPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("runner validate failed: %s", tail(out, 2000))
	}
	return nil
}

func tail(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	if len(s) > n {
		s = "…" + s[len(s)-n:]
	}
	return s
}

// WriteAtomic writes through a temp file in the same directory and renames it,
// so a reader never sees a half-written file.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
