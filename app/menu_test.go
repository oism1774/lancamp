package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMenu(t *testing.T) {
	root := t.TempDir()
	other := filepath.Join(root, "mods", "mine.jar")
	os.MkdirAll(filepath.Dir(other), 0o755)
	os.WriteFile(other, []byte("mine"), 0o644)
	for _, jar := range []string{"one", "two"} {
		if err := putMenu(root, []byte(jar), true); err != nil || read(t, filepath.Join(root, "mods", menuJar)) != jar || !menuThere(root) {
			t.Error(jar, err)
		}
	}
	for range 2 {
		if err := putMenu(root, nil, false); err != nil || menuThere(root) || read(t, other) != "mine" {
			t.Error("off", err)
		}
	}
	for game, fits := range map[string]bool{"26.4": true, "26.4.1": true, "26.5": false, "26.40": false, "": false} {
		if menuFits(game) != fits {
			t.Error(game)
		}
	}
	a := newApp(t.TempDir())
	a.target.server = defaultServer
	if err := a.tellMenu(); err != nil || read(t, filepath.Join(gameRoot(a.kit), "config", "lancamp.json")) != `{"server":"`+defaultServer+`","world":"LANCamp"}` {
		t.Error(err, read(t, filepath.Join(gameRoot(a.kit), "config", "lancamp.json")))
	}
}
