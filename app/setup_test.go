package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func plant(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMoveTree(t *testing.T) {
	defer func() { rename = os.Rename }()
	for _, way := range []string{"rename", "copy"} {
		root := t.TempDir()
		from, to := filepath.Join(root, "old", "LANCamp"), filepath.Join(root, "new", "LANCamp")
		plant(t, from, map[string]string{"state.json": "{}", "kit/instances/LANCamp/saves/w/level.dat": "world", "kit/accounts.json": "me",
			"webview/junk": "x", "lock": "", "download-LANCamp.zip": "half", "kit/lock": "keep",
			"kit/freesmlauncher.cfg": "Java=" + from + "/kit/java\n", "kit/instances/LANCamp/instance.cfg": "a=" + strings.ReplaceAll(from, `\`, `\\`) + "\n"})
		plant(t, to, map[string]string{"webview/old": "x"}) // след прошлой установки не мешает
		rename = os.Rename
		if way == "copy" {
			rename = func(string, string) error { return errors.New("another disk") }
		}
		copied, err := moveTree(from, to, func(int64, int64) {})
		if err != nil || copied != (way == "copy") {
			t.Fatal(way, copied, err)
		}
		fixPaths(from, to)
		for name, want := range map[string]string{"state.json": "{}", "kit/instances/LANCamp/saves/w/level.dat": "world", "kit/accounts.json": "me", "kit/lock": "keep",
			"kit/freesmlauncher.cfg": "Java=" + to + "/kit/java\n", "kit/instances/LANCamp/instance.cfg": "a=" + strings.ReplaceAll(to, `\`, `\\`) + "\n"} {
			if got := read(t, filepath.Join(to, name)); got != want {
				t.Errorf("%s: %s = %q, want %q", way, name, got, want)
			}
		}
		if way == "copy" {
			if fileExists(filepath.Join(to, "download-LANCamp.zip")) || dirExists(filepath.Join(to, "webview")) {
				t.Error("moved the junk")
			}
			if read(t, filepath.Join(from, "kit", "accounts.json")) != "me" {
				t.Error("the old folder must stay until the end")
			}
		}
	}

	// Чужие файлы на новом месте: ничего не трогаем.
	root := t.TempDir()
	from, to := filepath.Join(root, "a"), filepath.Join(root, "b")
	plant(t, from, map[string]string{"state.json": "{}"})
	plant(t, to, map[string]string{"photo.jpg": "mine"})
	if _, err := moveTree(from, to, func(int64, int64) {}); err == nil || read(t, filepath.Join(to, "photo.jpg")) != "mine" || !isOurs(from) {
		t.Error("touched foreign files", err)
	}
}
