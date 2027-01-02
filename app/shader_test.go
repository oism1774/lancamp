package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShaderChoice(t *testing.T) {
	list := modList{Mods: []mod{{ID: "s", On: true}, {ID: "strong", Kind: "shader", Level: 3}, {ID: "soft", Kind: "shader", Level: 1}, {ID: "quick", Kind: "shader", Level: 1}, {ID: "warm", Kind: "shader", Level: 2}, {ID: "odd", Kind: "shader"}}}
	yes, no := true, false
	for i, c := range []struct {
		s    settings
		card int
		id   string
		on   bool
	}{
		{settings{}, 1, "soft", false},
		{settings{Shaders: &yes}, 2, "warm", true},
		{settings{Shaders: &yes, Level: 3}, 1, "strong", true},
		{settings{Shaders: &yes, Shader: "quick"}, 3, "quick", true},
		{settings{Shaders: &yes, Shader: "gone", Level: 1}, 3, "soft", true}, // хозяин убрал шейдер
		{settings{Mods: map[string]bool{"odd": true}}, 1, "odd", true},       // включён в прошлой версии
		{settings{Shaders: &no, Mods: map[string]bool{"odd": true}}, 1, "soft", false},
	} {
		if id, on := c.s.shader(list, c.card); id != c.id || on != c.on {
			t.Errorf("%d: %s %v", i, id, on)
		}
	}
	list.Mods = list.Mods[:2]
	if id, _ := (settings{}).shader(list, 1); id != "strong" {
		t.Error("nothing else is left, but got", id)
	}
	if id, on := (settings{Shaders: &yes}).shader(modList{}, 1); id != "" || on {
		t.Error("no shaders at all", id, on)
	}
}

func TestCardLevel(t *testing.T) {
	for _, c := range []struct {
		name  string
		mb    int
		level int
	}{{"Intel(R) UHD Graphics 620", 1024, 1}, {"Intel(R) Arc(TM) B580", 12288, 3}, {"NVIDIA GeForce GTX 1660 Ti", 6144, 2}, {"NVIDIA GeForce RTX 4070", 12282, 3}, {"AMD Radeon(TM) Graphics", 512, 1}, {"NVIDIA GeForce RTX 3050", 0, 2}, {"", 0, 1}} {
		if got := cardLevel(c.name, c.mb); got != c.level {
			t.Error(c.name, got)
		}
	}
}

func TestShaderFiles(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "config", "iris.properties")
	if err := turnShader(root, "Сон v1.zip"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, file); got != "enableShaders=true\nshaderPack=\\u0421\\u043e\\u043d v1.zip\n" {
		t.Errorf("%q", got)
	}
	os.WriteFile(file, []byte("#Iris\r\nmaxShadowRenderDistance=32\r\nshaderPack=old.zip\r\nenableShaders=false\r\n"), 0o644)
	turnShader(root, "Mellow.zip")
	if got := read(t, file); got != "#Iris\nmaxShadowRenderDistance=32\nenableShaders=true\nshaderPack=Mellow.zip\n" {
		t.Errorf("%q", got)
	}
	turnShader(root, "")
	if got := read(t, file); got != "#Iris\nmaxShadowRenderDistance=32\nshaderPack=Mellow.zip\nenableShaders=false\n" {
		t.Errorf("%q", got)
	}

	if err := firstOptions(root, "", 1); err != nil {
		t.Fatal(err)
	}
	options := filepath.Join(root, "options.txt")
	if got := read(t, options); !strings.Contains(got, "lang:ru_ru\nrenderDistance:8\n") {
		t.Error(got)
	}
	os.WriteFile(options, []byte("mine"), 0o644)
	firstOptions(root, "", 3)
	if read(t, options) != "mine" {
		t.Error("the person's own settings are gone")
	}
}

func TestShareScreen(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	file := filepath.Join(root, "options.txt")
	old := "fullscreen:true\nexclusiveFullscreen:true\nfov:0.5\n"
	os.WriteFile(file, []byte("exclusiveFullscreen:false\n"), 0o644)
	shareScreen(dir, root) // первый запуск: Sodium ещё поменяет по-своему
	os.MkdirAll(filepath.Join(root, "config"), 0o755)
	os.WriteFile(filepath.Join(root, "config", "sodium-fingerprint.json"), nil, 0o644)
	os.WriteFile(file, []byte(old), 0o644)
	if err := shareScreen(dir, root); err != nil || read(t, file) != "fullscreen:true\nexclusiveFullscreen:false\nfov:0.5\n" {
		t.Error(err, read(t, file))
	}
	os.WriteFile(file, []byte(old), 0o644) // человек вернул сам
	if shareScreen(dir, root); read(t, file) != old {
		t.Error("changed it again")
	}
}

func TestFreeSounds(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "config", "sound_physics_remastered", "sound_rates.properties")
	freeSounds(root)
	if _, err := os.Stat(file); err == nil {
		t.Error("no such mod, but the file is there")
	}
	os.MkdirAll(filepath.Join(root, "mods"), 0o755)
	os.WriteFile(filepath.Join(root, "mods", "sound-physics-remastered-fabric-26.4.1-1.5.1.jar"), nil, 0o644)
	if err := freeSounds(root); err != nil || !strings.Contains(read(t, file), `minecraft\:item.elytra.flying=0`+"\n") {
		t.Error(err)
	}
	os.WriteFile(file, []byte(`minecraft\:item.elytra.flying=-1`+"\r\n"+`minecraft\:entity.minecart.inside=5`+"\n"+`minecraft\:item.axe.strip=-1`+"\n"), 0o644)
	freeSounds(root)
	if got := read(t, file); !strings.Contains(got, "flying=0\r\n") || !strings.Contains(got, "inside=5\n") || !strings.Contains(got, "strip=-1\n") {
		t.Error(got)
	}
}
