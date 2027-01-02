package main

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMods(t *testing.T) {
	jars := map[string]string{"sodium.jar": "SODIUM", "api.jar": "API", "iris.jar": "IRIS", "sodium2.jar": "SODIUM 2", "bliss.zip": "BLISS"}
	broken, down := false, false
	list := modList{Game: "26.4.1", Fabric: "0.19.2"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down {
			w.WriteHeader(503)
			return
		}
		if r.URL.Path == "/mods" {
			json.NewEncoder(w).Encode(list)
			return
		}
		body := jars[filepath.Base(r.URL.Path)]
		if broken {
			body = strings.ToLower(body)
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()
	oldLink, oldCDN := linkURL, modCDN
	linkURL, modCDN = srv.URL, srv.URL+"/cdn/"
	defer func() { linkURL, modCDN = oldLink, oldCDN }()
	file := func(dir, name string) modFile {
		sum := sha512.Sum512([]byte(jars[name]))
		return modFile{dir, name, srv.URL + "/cdn/" + name, hex.EncodeToString(sum[:]), int64(len(jars[name]))}
	}
	sodium := mod{ID: "s", On: true, Files: []modFile{file("mods", "sodium.jar"), file("mods", "api.jar")}}
	iris := mod{ID: "i", Files: []modFile{file("mods", "iris.jar"), file("mods", "sodium.jar"), file("mods", "api.jar")}}
	list.Mods = []mod{sodium, iris}

	a := newApp(t.TempDir())
	os.MkdirAll(filepath.Dir(packFile(a.kit)), 0o755)
	clean := `{"components":[{"uid":"org.lwjgl3","version":"3.4","dependencyOnly":true},{"uid":"net.minecraft","version":"26.4.1","important":true}],"formatVersion":1}`
	os.WriteFile(packFile(a.kit), []byte(clean), 0o644)
	root := gameRoot(a.kit)
	os.MkdirAll(filepath.Join(root, "mods"), 0o755)
	check := func(what, files string, fabric string) {
		t.Helper()
		var got []string
		for _, d := range []string{"mods", "shaderpacks"} {
			e, _ := os.ReadDir(filepath.Join(root, d))
			for _, f := range e {
				got = append(got, f.Name())
			}
		}
		pack := read(t, packFile(a.kit))
		if strings.Join(got, " ") != files || strings.Contains(pack, fabricUID) != (fabric != "") || !strings.Contains(pack, fabric) || !strings.Contains(pack, "org.lwjgl3") {
			t.Errorf("%s: %v\n%s", what, got, pack)
		}
	}
	apply := func() error { return a.applyMods(nil, false) }
	set := func(m map[string]bool) { saveSettings(a.dir, settings{Mods: m}) }

	broken = true
	if apply() == nil {
		t.Error("wrong checksum accepted")
	}
	check("nothing half-installed", "", "")
	broken = false
	if err := apply(); err != nil {
		t.Fatal(err)
	}
	check("on for everyone", "api.jar sodium.jar", "0.19.2")
	set(map[string]bool{"i": true, "s": false})
	apply()
	check("iris brings sodium", "api.jar iris.jar sodium.jar", "0.19.2")
	set(map[string]bool{"s": false})
	apply()
	check("clean again", "", "")
	set(nil)
	apply()
	os.WriteFile(filepath.Join(root, "mods", "own.jar"), []byte("mine"), 0o644)

	// Хозяин обновил мод: у друга меняется файл, его собственный мод цел.
	list.Mods[0].Files[0] = file("mods", "sodium2.jar")
	list.Mods = append(list.Mods, mod{ID: "b", Kind: "shader", On: true, Files: []modFile{file("shaderpacks", "bliss.zip")}})
	list.Fabric = "0.20.0"
	set(map[string]bool{"b": true}) // шейдер включает только сам человек
	apply()
	if got := read(t, filepath.Join(root, "config", "iris.properties")); got != "enableShaders=true\nshaderPack=bliss.zip\n" {
		t.Error(got)
	}
	check("update", "api.jar own.jar sodium2.jar bliss.zip", "0.20.0")
	down = true
	if err := apply(); err != nil {
		t.Error("offline must work", err)
	}
	check("offline", "api.jar own.jar sodium2.jar bliss.zip", "0.20.0")
	down = false
	os.Remove(filepath.Join(root, "mods", "api.jar"))
	apply()
	check("lost file is back", "api.jar own.jar sodium2.jar bliss.zip", "0.20.0")
	list.Game = "26.5"
	apply()
	check("another game version", "own.jar", "0.20.0") // свой мод ещё лежит - Fabric остаётся

	// Fabric, который человек поставил сам, не наш.
	os.WriteFile(packFile(a.kit), []byte(strings.Replace(clean, `],"format`, `,{"uid":"`+fabricUID+`","version":"0.1.1"}],"format`, 1)), 0o644)
	os.Remove(modsState(a.dir))
	list.Game = "26.4.1"
	apply()
	check("own fabric", "api.jar own.jar sodium2.jar bliss.zip", "0.1.1")
	set(map[string]bool{"s": false, "b": false})
	os.Remove(filepath.Join(root, "mods", "own.jar"))
	apply()
	check("own fabric stays", "", "0.1.1")
	if got := read(t, filepath.Join(root, "config", "iris.properties")); !strings.Contains(got, "enableShaders=false") {
		t.Error(got)
	}

	for _, bad := range []modFile{{"mods", "../x.jar", modCDN + "x", strings.Repeat("a", 128), 1}, {"config", "x.jar", modCDN + "x", strings.Repeat("a", 128), 1}, {"mods", "x.jar", "https://evil.com/x", strings.Repeat("a", 128), 1}} {
		data, _ := json.Marshal(modList{Mods: []mod{{Files: []modFile{bad}}}})
		if _, ok := parseMods(data); ok {
			t.Error("accepted", bad)
		}
	}
}

// Страница отличает миникарту от большой карты по имени на Modrinth: оно должно до неё доходить.
func TestModsPageNames(t *testing.T) {
	old := linkURL
	linkURL = "http://127.0.0.1:1"
	defer func() { linkURL = old }()
	a := newApp(t.TempDir())
	os.WriteFile(modsCache(a.dir), []byte(`{"game":"26.4.1","mods":[{"id":"x","slug":"xaeros-world-map","title":"Xaero's World Map","name":"Big map","group":"map","simple":true,"kind":"mod","files":[]}]}`), 0o644)
	out, _ := json.Marshal(a.modsPage())
	for _, want := range []string{`"slug":"xaeros-world-map"`, `"title":"Xaero's World Map"`, `"name":"Big map"`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %s in %s", want, out)
		}
	}
	for _, slug := range []string{"xaeros-minimap", "journeymap", "voxelmap-updated", "xaeros-world-map"} {
		if _, err := uiFiles.ReadFile("ui/maps/" + slug + ".jpg"); err != nil {
			t.Error(err)
		}
	}
}

// У каждого мода из начального набора есть своё описание на обоих языках.
func TestGuide(t *testing.T) {
	data, err := uiFiles.ReadFile("ui/guide.json")
	if err != nil {
		t.Fatal(err)
	}
	var guide map[string]map[string]struct {
		What, Note string
		Does       []string
		Keys       [][2]string
	}
	if err := json.Unmarshal(data, &guide); err != nil {
		t.Fatal(err)
	}
	list, err := os.ReadFile("../link/mods.go")
	if err != nil {
		t.Skip("no service sources here")
	}
	slugs := regexp.MustCompile(`(?m)^\t\{Slug: "([^"]+)"`).FindAllStringSubmatch(string(list), -1)
	if len(slugs) < 30 {
		t.Fatal("the starter list moved", len(slugs))
	}
	for _, s := range slugs {
		ru, en := guide[s[1]]["ru"], guide[s[1]]["en"]
		if ru.What == "" || en.What == "" || len(ru.Does) == 0 || len(ru.Does) != len(en.Does) || len(ru.Keys) != len(en.Keys) || (ru.Note == "") != (en.Note == "") {
			t.Error("no description:", s[1])
		}
	}
}

// Новости идут от новой версии к старой и написаны на обоих языках.
func TestNews(t *testing.T) {
	data, err := uiFiles.ReadFile("ui/news.json")
	if err != nil {
		t.Fatal(err)
	}
	type text struct {
		Title      string
		New, Fixed []string
	}
	var news []struct {
		V, Date string
		Ru, En  text
	}
	if err := json.Unmarshal(data, &news); err != nil || len(news) == 0 {
		t.Fatal(err)
	}
	last := [3]int{1 << 30}
	for _, n := range news {
		var v [3]int
		if c, _ := fmt.Sscanf(n.V, "%d.%d.%d", &v[0], &v[1], &v[2]); c != 3 || slices.Compare(v[:], last[:]) >= 0 {
			t.Error("wrong version or order:", n.V)
		}
		last = v
		if _, err := time.Parse(time.DateOnly, n.Date); err != nil {
			t.Error(err)
		}
		if n.Ru.Title == "" || n.En.Title == "" || len(n.Ru.New)+len(n.Ru.Fixed) == 0 || len(n.Ru.New) != len(n.En.New) || len(n.Ru.Fixed) != len(n.En.Fixed) {
			t.Error("not complete:", n.V)
		}
	}
}
