//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckPlace(t *testing.T) {
	root := t.TempDir()
	local := filepath.Join(root, "local")
	t.Setenv("LOCALAPPDATA", local)
	os.MkdirAll(local, 0o755)
	if currentInstall() != "" {
		t.Skip("LANCamp is installed on this computer")
	}
	games := filepath.Join(root, "Games")
	plant(t, games, map[string]string{"other.txt": "x"})
	plant(t, filepath.Join(root, "full", "LANCamp"), map[string]string{"photo.jpg": "x"})
	plant(t, root, map[string]string{"file": "x"})

	for in, want := range map[string]struct{ dir, err string }{
		"":                 {filepath.Join(local, "LANCamp"), ""},
		games:              {filepath.Join(games, "LANCamp"), ""},
		`"` + games + `\"`: {filepath.Join(games, "LANCamp"), ""},
		strings.ReplaceAll(games, `\`, "/") + "/lancamp/": {filepath.Join(games, "lancamp"), ""},
		filepath.Join(root, "full"):                       {"", "other files"},
		filepath.Join(root, "file"):                       {"", "file with this name"},
		`Games`:                                           {"", "on a disk"},
		`\\nas\share`:                                     {"", "on a disk"},
		`Q:\Games`:                                        {"", "no disk Q:"},
		filepath.Join(root, "Игры"):                       {"", "English letters"},
		filepath.Join(root, "wow!"):                       {"", "characters"},
		filepath.Join(root, strings.Repeat("a", 130)):     {"", "too long"},
	} {
		p := checkPlace(in)
		if (p.Error == "") != (want.err == "") || !strings.Contains(p.Error, want.err) || want.dir != "" && p.Dir != want.dir {
			t.Errorf("%q: %+v, want %+v", in, p, want)
		}
	}
	if left, _ := os.ReadDir(games); len(left) != 1 {
		t.Error("the check left something behind", left)
	}

	// Уже стоит в AppData: другая папка - переезд, та же - обновление.
	plant(t, filepath.Join(local, "LANCamp"), map[string]string{"state.json": "{}"})
	if p := checkPlace(games); !p.Move || p.Error != "" {
		t.Errorf("must move: %+v", p)
	}
	if p := checkPlace(""); p.Move || p.Error != "" || p.Old == "" {
		t.Errorf("must update in place: %+v", p)
	}
	if p := checkPlace(filepath.Join(local, "LANCamp", "kit")); p.Error == "" {
		t.Errorf("must refuse a folder inside itself: %+v", p)
	}
	if p := checkPlace(os.Getenv("SystemRoot")); p.Error != "" {
		t.Log("Windows folder refused, as it should be without administrator rights:", p.Error)
	}
}
