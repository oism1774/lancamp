package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// levelDat собирает level.dat: сначала списки и массивы, чтобы проверить, что читаем мимо них.
func levelDat(version string, mode int32) string {
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.BigEndian, v) }
	name := func(kind byte, n string) { w(kind); w(uint16(len(n))); b.WriteString(n) }
	name(10, "")
	name(10, "Data")
	name(11, "ints")
	w(int32(2))
	w(int32(5))
	w(int32(6))
	name(9, "empty")
	w(byte(0))
	w(int32(0))
	name(9, "list")
	w(byte(10))
	w(int32(2))
	name(3, "x")
	w(int32(1))
	w(byte(0))
	w(byte(0))
	name(6, "double")
	w(float64(1))
	if version != "" {
		name(10, "Version")
		name(8, "Name")
		w(uint16(len(version)))
		b.WriteString(version)
		name(3, "Id")
		w(int32(1976))
		w(byte(0))
	}
	name(3, "GameType")
	w(mode)
	name(1, "Difficulty")
	w(byte(3))
	w(byte(0))
	w(byte(0))
	var z bytes.Buffer
	g := gzip.NewWriter(&z)
	g.Write(b.Bytes())
	g.Close()
	return z.String()
}

func TestMapVersion(t *testing.T) {
	a := &app{dir: t.TempDir()}
	good := makeZip(t, map[string]string{"Div/level.dat": levelDat("1.14.4", 2), "Div/region/r.0.0.mca": "x", "readme.txt": "hi"})
	info, err := mapAbout(good)
	if err != nil || info != (mapInfo{"1.14.4", "adventure", "hard"}) {
		t.Fatal(info, err)
	}
	inner, _ := os.ReadFile(good)
	m, err := a.openMap(makeZip(t, map[string]string{"Resource pack.zip": "no", "MAP/Diversity.zip": string(inner)}), "DIVERSITY 3 PACKAGE v1.6.6.zip")
	if err != nil || m.Game != "1.14.4" || m.Name != "DIVERSITY 3" || m.Old || m.dir == "" {
		t.Error("a map inside an archive", m, err)
	}
	m, err = a.openMap(makeZip(t, map[string]string{"level.dat": levelDat("", 0), "region/r.0.0.mca": "x"}), "old_map (1).zip")
	if err != nil || m.Game != "1.8.8" || !m.Old || m.Name != "old" {
		t.Error("an old map", m, err)
	}
	before, _ := filepath.Glob(filepath.Join(a.dir, "send-*"))
	if _, err := a.openMap(makeZip(t, map[string]string{"a.zip": "x", "b.txt": "y"}), "x.zip"); err == nil {
		t.Error("not a map")
	}
	if after, _ := filepath.Glob(filepath.Join(a.dir, "send-*")); len(after) != len(before) {
		t.Error("the temporary folder stayed")
	}
	for i := range 60 { // обрезанный файл не роняет программу
		data := levelDat("1.14.4", 2)
		nbt([]byte(data)[:min(len(data), i)])
	}
	if nbt([]byte{10, 0, 0, 9, 0, 1, 'a', 3, 127, 255, 255, 255}); len(nbt([]byte{10, 0, 0, 11, 0, 1, 'a', 255, 255, 255, 255})) != 0 {
		t.Error("broken numbers")
	}

	// Скачали новый архив: прежние и недокачанные не берём.
	down := t.TempDir()
	os.WriteFile(filepath.Join(down, "was.zip"), inner, 0o644)
	a.hadMaps = archives([]string{down})
	os.WriteFile(filepath.Join(down, "Diversity.zip"), inner[:len(inner)/2], 0o644)
	if _, ok := a.freshMap([]string{down}); ok {
		t.Error("half of a file")
	}
	os.WriteFile(filepath.Join(down, "Diversity.zip"), inner, 0o644)
	if m, ok := a.freshMap([]string{down}); !ok || m.Name != "Diversity" || a.found == nil {
		t.Error("didn't see the new map", m)
	}
}

func TestReadyGame(t *testing.T) {
	dir := t.TempDir()
	a := &app{dir: dir, kit: filepath.Join(dir, "kit")}
	saveSettings(dir, settings{Memory: 5120, Maximized: true})
	for range 2 { // второй раз файлы уже есть
		if err := a.readyGame("1.14.4"); err != nil {
			t.Fatal(err)
		}
	}
	inst := filepath.Join(a.kit, "instances", "LANCamp-1-14-4")
	read := func(f string) string { b, _ := os.ReadFile(filepath.Join(inst, f)); return string(b) }
	var pack struct {
		Components []struct{ UID, Version string }
	}
	if json.Unmarshal([]byte(read("mmc-pack.json")), &pack); len(pack.Components) != 1 || pack.Components[0].Version != "1.14.4" {
		t.Error(read("mmc-pack.json"))
	}
	if c := read("instance.cfg"); !strings.Contains(c, "MaxMemAlloc=5120") || strings.Count(c, "OverrideMemory=true") != 1 || !strings.Contains(c, "InstanceType=OneSix") {
		t.Error(c)
	}
	if !strings.Contains(read("minecraft/options.txt"), "lang:ru_ru") || !strings.Contains(oldOptions("1.8.8", ""), "lang:ru_RU") || !strings.Contains(oldOptions("26.1.2", "en"), "lang:en_us") {
		t.Error("language")
	}
	if a.readyGame("../x") == nil || !instanceRe.MatchString(instanceFor("1.14.4")) || instanceFor("") != defaultInstance {
		t.Error("names")
	}
}

// Для проверки на настоящем лаунчере: REAL_KIT - папка набора, REAL_GAME - версия.
func TestRealGame(t *testing.T) {
	kit := os.Getenv("REAL_KIT")
	if kit == "" {
		t.Skip("REAL_KIT is not set")
	}
	if err := (&app{dir: t.TempDir(), kit: kit}).readyGame(os.Getenv("REAL_GAME")); err != nil {
		t.Fatal(err)
	}
}
