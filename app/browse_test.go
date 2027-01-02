package main

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrowse(t *testing.T) {
	sum := sha512.Sum512([]byte("PACK"))
	var asked url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search":
			asked = r.URL.Query()
			fmt.Fprint(w, `{"hits":[{"project_id":"AABBCCDD","slug":"faithful","title":"Faithful","description":"d","author":"a","icon_url":"x","downloads":5,"display_categories":["32x"]},{"project_id":"../x","title":"bad"}],"total_hits":41}`)
		case "/api/project/AABBCCDD":
			fmt.Fprintf(w, `{"slug":"faithful","title":"Faithful","project_type":"resourcepack","body":"# Hi","downloads":7,"gallery":[{"url":"https://evil.example/a.png"},{"url":"%[1]sa.webp","raw_url":"https://evil.example/b.png","ordering":1},{"url":"%[1]sc_350.webp","raw_url":"%[1]sc.webp","title":"C","featured":true,"ordering":9}]}`, modCDN)
		case "/api/projects":
			fmt.Fprint(w, `[{"id":"AAAAAAAA","loaders":["fabric","paper"],"client_side":"required"},{"id":"BBBBBBBB","loaders":["fabric","paper"],"client_side":"unsupported"},{"id":"CCCCCCCC","loaders":["paper"],"client_side":"optional"}]`)
		case "/api/project/AABBCCDD/version":
			fmt.Fprintf(w, `[{"version_number":"2","version_type":"beta","date_published":"2026-12-02T00:00:00Z","files":[]},{"version_number":"1","version_type":"release","date_published":"2026-12-01T00:00:00Z","files":[{"hashes":{"sha512":"%s"},"url":"http://%s/cdn/F 1.zip","filename":"F 1.zip","primary":true,"size":4}]}]`, hex.EncodeToString(sum[:]), r.Host)
		case "/mods":
			fmt.Fprint(w, `{"game":"26.4.1","fabric":"0.19.2","mods":[]}`)
		case "/cdn/F 1.zip":
			fmt.Fprint(w, "PACK")
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	oldLink, oldCDN, oldAPI := linkURL, modCDN, modrinthURL
	linkURL, modCDN, modrinthURL = srv.URL, srv.URL+"/cdn/", srv.URL+"/api"
	defer func() { linkURL, modCDN, modrinthURL = oldLink, oldCDN, oldAPI }()

	a := newApp(t.TempDir())
	if _, err := a.browse(url.Values{"kind": {"mod"}}); err == nil {
		t.Error("no game yet")
	}
	os.MkdirAll(filepath.Dir(packFile(a.kit)), 0o755)
	os.WriteFile(packFile(a.kit), []byte(`{"components":[{"uid":"net.minecraft","version":"26.4.1"}],"formatVersion":1}`), 0o644)
	out, err := a.browse(url.Values{"kind": {"mod"}, "cat": {"optimization"}, "sort": {"nonsense"}, "page": {"2"}, "q": {" zoom "}})
	if err != nil || len(out["hits"].([]hit)) != 1 || out["pages"] != 3 {
		t.Error(out, err)
	}
	var facets [][]string
	json.Unmarshal([]byte(asked.Get("facets")), &facets)
	if f := fmt.Sprint(facets); !strings.Contains(f, "[versions:26.4.1]") || !strings.Contains(f, "[categories:optimization]") || !strings.Contains(f, "[categories:fabric]") || asked.Get("offset") != "40" || asked.Get("index") != "relevance" || asked.Get("query") != "zoom" {
		t.Error(asked)
	}
	for all, seen := range map[string]bool{"0": true, "1": false} {
		a.browse(url.Values{"kind": {"plugin"}, "all": {all}})
		if f := asked.Get("facets"); strings.Contains(f, "versions:") != seen || !strings.Contains(f, "categories:paper") {
			t.Error(all, f)
		}
	}
	if a.browse(url.Values{"kind": {"mod"}, "all": {"1"}}); !strings.Contains(asked.Get("facets"), "versions:") {
		t.Error("mods must fit")
	}
	if m, err := a.companions("AAAAAAAA,BBBBBBBB,../x,CCCCCCCC"); err != nil || m["AAAAAAAA"] != "required" || m["BBBBBBBB"] != "" || m["CCCCCCCC"] != "" {
		t.Error(m, err)
	}
	if b, err := a.builds("AABBCCDD"); err != nil || len(b["builds"].([]build)) != 2 || b["builds"].([]build)[0].Number != "2" {
		t.Error(b, err)
	}
	p, err := project("resourcepack", "AABBCCDD")
	if err != nil {
		t.Fatal(err)
	}
	if pics := p["pics"].([]map[string]string); p["body"] != "# Hi" || len(pics) != 2 || pics[0]["title"] != "C" || pics[0]["big"] != modCDN+"c.webp" || pics[1]["big"] != modCDN+"a.webp" {
		t.Error(p) // главный снимок первым, чужих адресов нет
	}
	if _, err := project("modpack", "AABBCCDD"); err == nil {
		t.Error("a card for a modpack")
	}
	if _, err := project("mod", "../user"); err == nil {
		t.Error("a path instead of a name")
	}
	if _, err := a.browse(url.Values{"kind": {"modpack"}}); err == nil {
		t.Error("modpack")
	}

	// Пак скачивается перед игрой и включается в её настройках, а чужие строки целы.
	if err := a.addPack("AABBCCDD"); err != nil {
		t.Fatal(err)
	}
	if err := a.addPack("AABBCCDD"); err != nil || len(loadPacks(a.dir)) != 1 {
		t.Error("twice", err)
	}
	if a.addPack("../../x") == nil {
		t.Error("bad id")
	}
	options := filepath.Join(gameRoot(a.kit), "options.txt")
	if err := a.applyMods(nil, false); err != nil { // игру ещё не открывали
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(gameRoot(a.kit), "resourcepacks", "F 1.zip")); got != "PACK" {
		t.Error(got)
	}
	os.WriteFile(options, []byte("version:4000\r\nresourcePacks:[\"vanilla\",\"file/own.zip\"]\r\nlang:ru_ru\r\n"), 0o644)
	a.applyMods(nil, false)
	on := "version:4000\r\nresourcePacks:[\"vanilla\",\"file/own.zip\",\"file/F 1.zip\"]\r\nlang:ru_ru\r\n"
	if got := read(t, options); got != on {
		t.Errorf("%q", got)
	}
	// Человек выключил пак в самой игре - не навязываем.
	off := strings.Replace(on, `,"file/F 1.zip"`, "", 1)
	os.WriteFile(options, []byte(off), 0o644)
	a.applyMods(nil, false)
	if got := read(t, options); got != off {
		t.Errorf("turned on again: %q", got)
	}
	os.WriteFile(options, []byte(on), 0o644)
	a.removePack("AABBCCDD")
	a.applyMods(nil, false)
	if got := read(t, options); got != off {
		t.Errorf("%q", got)
	}
	if _, err := os.Stat(filepath.Join(gameRoot(a.kit), "resourcepacks", "F 1.zip")); err == nil {
		t.Error("the file stayed")
	}
}

func TestFreshSkin(t *testing.T) {
	dir := t.TempDir()
	pic := func(name string, w, h int) {
		var b bytes.Buffer
		png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, w, h)))
		os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o644)
	}
	pic("old.png", 64, 64)
	seen := pictures([]string{dir, dir + "/none"})
	pic("photo.png", 800, 600)
	os.WriteFile(filepath.Join(dir, "skin.png.crdownload"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "half.png"), []byte("\x89PNG"), 0o644)
	if freshSkin([]string{dir}, seen) != nil {
		t.Error("not a skin")
	}
	pic("new.png", 64, 32)
	os.Chtimes(filepath.Join(dir, "new.png"), time.Unix(1e9, 0), time.Unix(1e9, 0)) // браузер поставил время сервера
	if freshSkin([]string{dir}, seen) == nil {
		t.Error("missed the new skin")
	}
}
