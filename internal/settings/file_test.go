package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestSharedFileUpdate(t *testing.T) {
	const source = "name='alpha'\nmin-runners='auto'\nmax-runners=1\n[unrelated]\nkeep=true\n"
	path := filepath.Join(t.TempDir(), "config.toml")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write(source)
	edit := func(tree map[string]any) error { tree["max-runners"] = int64(2); return nil }
	file := File{Path: path, Validate: func(context.Context, string) error {
		write("# manual edit\n" + source)
		return nil
	}}
	if err := file.Update(t.Context(), edit); !errors.Is(err, ErrChanged) || read(path) != "# manual edit\n"+source {
		t.Fatal("overwrote manual change", err)
	}
	file.Validate = func(context.Context, string) error { return nil }
	if err := os.Mkdir(path+".bak", 0700); err != nil {
		t.Fatal(err)
	}
	if err := file.Update(t.Context(), edit); err == nil || read(path) != "# manual edit\n"+source {
		t.Fatal("ignored backup error")
	}
	if err := os.Remove(path + ".bak"); err != nil {
		t.Fatal(err)
	}
	write(source)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			err := file.Update(t.Context(), func(tree map[string]any) error {
				if tree["max-runners"] != int64(1) {
					return ErrChanged
				}
				return edit(tree)
			})
			if err != nil && !errors.Is(err, ErrChanged) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	tree, _, err := file.Read()
	if err != nil || tree["min-runners"] != "auto" || tree["max-runners"] != int64(2) || tree["unrelated"].(map[string]any)["keep"] != true || read(path+".bak") != source {
		t.Fatal("unexpected update", err)
	}
	write("[[scaleset]]\nname='alpha'\n")
	if err := file.Update(t.Context(), edit); !errors.Is(err, ErrMultiple) {
		t.Fatal("multi-group write", err)
	}
}
