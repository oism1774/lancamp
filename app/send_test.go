package main

import (
	"archive/zip"
	"bytes"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func makeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "m.zip")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for n, b := range files {
		w, _ := z.Create(n)
		w.Write([]byte(b))
	}
	z.Close()
	f.Close()
	return name
}

func TestSplitMap(t *testing.T) {
	old := partSize
	partSize = 3000
	defer func() { partSize = old }()
	noise := make([]byte, 2000)
	rand.Read(noise)
	content := func(parts []string) (string, int) {
		out := []string{}
		for _, p := range parts {
			z, err := zip.OpenReader(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range z.File {
				r, _ := f.Open()
				b, err := io.ReadAll(r) // здесь же сверяется контрольная сумма
				if err != nil {
					t.Fatal(f.Name, err)
				}
				if strings.HasSuffix(f.Name, ".mca") && !bytes.Equal(b, noise) {
					t.Error("damaged", f.Name)
				}
				out = append(out, f.Name)
			}
			z.Close()
		}
		sort.Strings(out)
		return strings.Join(out, " "), len(parts)
	}
	n := string(noise)
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"root":    {map[string]string{"level.dat": "x", "region/r.0.0.mca": n, "region/r.0.1.mca": n, "session.lock": "s", "datapacks/a/level.dat": "x"}, "world/datapacks/a/level.dat world/level.dat world/region/r.0.0.mca world/region/r.0.1.mca"},
		"folder":  {map[string]string{"Моя карта/": "", "Моя карта/level.dat": "x", "Моя карта/DIM-1/region/r.mca": n, "readme.txt": "x", "__MACOSX/Моя карта/level.dat": "x"}, "world/DIM-1/region/r.mca world/level.dat"},
		"server":  {map[string]string{"srv/lobby/level.dat": "x", "srv/world/level.dat": "x", "srv/world/region/a.mca": n, "srv/world_nether/level.dat": "x", "srv/world_nether/DIM-1/region/a.mca": n, "srv/plugins/x.jar": "x"}, "world/level.dat world/region/a.mca world_nether/DIM-1/region/a.mca world_nether/level.dat"},
		"windows": {map[string]string{`M\level.dat`: "x", `M\region\a.mca`: n}, "world/level.dat world/region/a.mca"},
	} {
		parts, err := splitMap(makeZip(t, c.files), t.TempDir())
		if err != nil {
			t.Error(name, err)
			continue
		}
		got, count := content(parts)
		if got != c.want {
			t.Errorf("%s: %s", name, got)
		}
		if name == "root" && count != 2 {
			t.Error("parts", count)
		}
	}
	for want, files := range map[string]map[string]string{
		"no level.dat": {"a/b.txt": "x"},
		"Bedrock":      {"level.dat": "x", "db/0001.ldb": "x"},
		"several maps": {"a/level.dat": "x", "b/level.dat": "x", "a/region/a.mca": n},
	} {
		if _, err := splitMap(makeZip(t, files), t.TempDir()); err == nil || !strings.Contains(err.Error(), want) {
			t.Error(want, err)
		}
	}
	bad := filepath.Join(t.TempDir(), "x.zip")
	os.WriteFile(bad, []byte("Rar!"), 0o644)
	if _, err := splitMap(bad, t.TempDir()); err == nil {
		t.Error("rar")
	}
	parts, err := splitMap(makeZip(t, map[string]string{"../../evil.mca": n, "level.dat": "x", "region/a.mca": n}), t.TempDir())
	if got, _ := content(parts); err != nil || strings.Contains(got, "evil") {
		t.Error(got, err)
	}
}
