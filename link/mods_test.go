package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

type fakeMod struct {
	kind, dep string // dep: json массива зависимостей
	version   string
	missing   bool
	loader    string
}

func modrinth(t *testing.T, all map[string]*fakeMod) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("User-Agent"), "LANCamp") {
			t.Error("no user agent")
		}
		file := func(id, v string) string {
			return fmt.Sprintf(`{"id":"%s-%s","project_id":"%s","version_number":"%s","version_type":"release","date_published":"%s","game_versions":["26.4.1"],"dependencies":[%s],"files":[{"filename":"%s-%s.jar","url":"https://cdn.modrinth.com/data/%s/%s.jar","primary":true,"size":5,"hashes":{"sha512":"%0128d"}}]}`, id, v, id, v, v, all[id].dep, id, v, id, v, 7)
		}
		p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		switch {
		case strings.HasSuffix(r.URL.Path, "fabric-loader/index.json"):
			w.Write([]byte(`{"versions":[{"version":"0.18.1","releaseTime":"2026-10-01"},{"version":"0.19.2","releaseTime":"2026-12-01"},{"version":"0.20.0-beta.1","releaseTime":"2026-12-20"}]}`))
		case p[0] == "version":
			id, v, _ := strings.Cut(p[1], "-")
			w.Write([]byte(file(id, v)))
		case p[0] == "project" && all[p[1]] == nil:
			w.WriteHeader(404)
		case p[0] == "project" && len(p) == 3:
			if !strings.Contains(r.URL.RawQuery, "26.4.1") {
				t.Error(r.URL)
			}
			if all[p[1]].missing {
				w.Write([]byte("[]"))
				return
			}
			w.Write([]byte("[" + file(p[1], "0.1") + "," + file(p[1], all[p[1]].version) + "]"))
		case p[0] == "project":
			kind := all[p[1]].kind
			if kind == "" {
				kind = "mod"
			}
			fmt.Fprintf(w, `{"id":"%s","slug":"%s","title":"%s","description":"d","gallery":[{"url":"https://evil.example/x.png","featured":true},{"url":"https://cdn.modrinth.com/a.webp"},{"url":"https://cdn.modrinth.com/b.webp","featured":true}],"project_type":"%s","loaders":["%s"]}`, p[1], p[1], strings.ToUpper(p[1]), kind, cmp.Or(all[p[1]].loader, "fabric"))
		default:
			w.WriteHeader(500)
		}
	}))
}

func TestMods(t *testing.T) {
	req := func(id, v string) string {
		if v == "" {
			return fmt.Sprintf(`{"project_id":"%s","version_id":null,"dependency_type":"required"}`, id)
		}
		return fmt.Sprintf(`{"project_id":"%s","version_id":"%s","dependency_type":"required"}`, id, v)
	}
	all := map[string]*fakeMod{
		"api": {version: "1.0"}, "sodium": {version: "0.9", dep: req("api", "")},
		"iris": {version: "1.2", dep: req("sodium", "sodium-0.8") + "," + req("api", "")}, "ferrite-core": {version: "9.0"},
		"optifine": {version: "1", dep: `{"project_id":"sodium","version_id":null,"dependency_type":"incompatible"}`},
		"old":      {missing: true}, "bliss": {kind: "shader", version: "3.0"}, "pack": {kind: "modpack", version: "1"},
	}
	srv := modrinth(t, all)
	defer srv.Close()
	m := newMods(t.TempDir(), "")
	m.api, m.meta = srv.URL, srv.URL
	m.first()
	l := m.get()
	if len(l.Mods) != 3 || l.Seed != starterVersion || l.Fabric != "0.19.2" || !l.Mods[0].On || l.Mods[2].On {
		t.Fatalf("%+v", l)
	}
	// Iris требует свою версию Sodium: в лагере остаётся одна, подходящая обоим.
	if l.Files["sodium"].Number != "0.8" || len(l.Files) != 4 {
		t.Errorf("%+v", l.Files)
	}
	for id, want := range map[string]string{"sodium": "needs another version", "optifine": "don't work together", "old": "no version for Minecraft 26.4.1", "nope": "doesn't have", "pack": "not a mod", "../x": "doesn't have"} {
		next, err := m.approve(l, id)
		if err == nil || !strings.Contains(err.Error(), want) || len(next.Mods) != 3 || next.Files["sodium"].Number != "0.8" {
			t.Errorf("%s: %v %+v", id, err, next.Mods)
		}
	}
	all["iris"].version, all["iris"].dep = "1.3", req("sodium", "sodium-0.9")
	l, err := m.approve(l, "iris") // новый Iris приносит новый Sodium
	if err != nil || l.Files["sodium"].Number != "0.9" || len(l.Mods) != 3 || l.Mods[2].About != "Shows shaders in the game." {
		t.Error(err, l)
	}
	l, err = m.approve(l, "bliss")
	if err != nil || l.Files["bliss"].Dir != "shaderpacks" || l.Mods[3].Kind != "shader" {
		t.Error(err, l)
	}
	if g := l.Mods[0].Group + l.Mods[1].Group + l.Mods[2].Group + l.Mods[3].Group; g != "speedspeedlooklook" {
		t.Error("groups", g)
	}
	l.Mods[0].Group = "" // список, сохранённый прошлой версией
	if err := m.save(l); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(newMods(strings.TrimSuffix(m.file, "/mods.json"), "").answer())
	var out struct {
		Mods []struct {
			ID    string
			Files []struct{ Name string }
		}
	}
	json.Unmarshal(b, &out)
	if !strings.Contains(string(b), `"slug":"sodium"`) || strings.Contains(string(b), `"group":""`) {
		t.Error("old list", string(b))
	}
	if len(out.Mods) != 4 || len(out.Mods[1].Files) != 1 || len(out.Mods[3].Files) != 4 { // шейдер, iris, sodium, api
		t.Error(string(b))
	}
}

// Лагерь с прошлой версии: новое добавилось, настроенное хозяином не сбилось, второй раз ничего не навязываем.
func TestStarter(t *testing.T) {
	all := map[string]*fakeMod{"sodium": {version: "1"}, "iris": {version: "1"}, "jade": {version: "1"}, "zoomify": {missing: true}, "forgelib": {loader: "neoforge", missing: true}, "appleskin": {version: "1", dep: `{"project_id":"forgelib","version_id":null,"dependency_type":"required"}`},
		"mellow": {kind: "shader", version: "1"}, "bsl-shaders": {kind: "shader", version: "1"}, "solas-shader": {kind: "shader", version: "1"}}
	srv := modrinth(t, all)
	defer srv.Close()
	m := newMods(t.TempDir(), "")
	m.api, m.meta = srv.URL, srv.URL
	l, err := m.approve(modList{}, "jade")
	if err != nil {
		t.Fatal(err)
	}
	l.Mods[0].About, l.Mods[0].On = "Моё", true
	m.save(l)
	m.first()
	l = m.get()
	got := map[string]approvedMod{}
	for _, a := range l.Mods {
		got[a.Slug] = a
	}
	if j := got["jade"]; j.About != "Моё" || !j.On || !j.Simple || j.Name == "" || j.Group != "handy" {
		t.Errorf("%+v", j)
	}
	if len(l.Mods) != 7 || got["sodium"].Simple || !got["sodium"].On || got["mellow"].Level != 1 || got["solas-shader"].Level != 3 || got["mellow"].Pic != "https://cdn.modrinth.com/b.webp" {
		t.Errorf("%+v", l.Mods)
	}
	s := &server{mods: m}
	do := func(body string) {
		t.Helper()
		w := httptest.NewRecorder()
		s.changeMods(w, httptest.NewRequest("POST", "/", strings.NewReader(body)), "admin")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	do(`{"op":"set","id":"solas-shader","level":1,"first":true,"name":"  Сказка\n ","simple":true}`)
	do(`{"op":"set","id":"mellow","level":7}`)
	do(`{"op":"remove","id":"jade"}`)
	l = m.get()
	if a := l.Mods[0]; a.Slug != "solas-shader" || a.Level != 1 || a.Name != "Сказка" || a.Simple || len(l.Mods) != 6 || l.Seed != starterVersion {
		t.Errorf("%+v", l)
	}
	m.first()
	if len(m.get().Mods) != 6 {
		t.Error("the removed mod came back")
	}
}

// Настоящий начальный набор с Modrinth, для проверки в настоящей игре (test/game).
func TestRealMods(t *testing.T) {
	out := os.Getenv("REAL_MODS")
	if out == "" {
		t.Skip("REAL_MODS is not set")
	}
	m := newMods(t.TempDir(), "")
	m.first()
	got := map[string]bool{}
	for _, a := range m.get().Mods {
		got[a.Slug] = true
	}
	for _, a := range starter {
		if !got[a.Slug] {
			t.Log("LEFT OUT", a.Slug)
		}
	}
	data, err := json.MarshalIndent(m.answer(), "", " ")
	if err == nil {
		err = os.WriteFile(out, data, 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
}
