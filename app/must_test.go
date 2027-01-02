package main

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMust(t *testing.T) {
	const here, there = "node1.dev.khandev.xyz:25566", "node1.dev.khandev.xyz:25567"
	down := false
	var srv *httptest.Server
	file := func(name string) modFile {
		sum := sha512.Sum512([]byte(name))
		return modFile{"mods", name, srv.URL + "/cdn/" + name, hex.EncodeToString(sum[:]), int64(len(name))}
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case down:
			w.WriteHeader(503)
		case r.URL.Path == "/spaces":
			w.Write([]byte(`{"spaces":[{"id":"a","name":"A","worlds":[{"name":"1","server":"` + here + `","must":[{"id":"p","title":"PatPat"}]},{"name":"2","server":"` + there + `","must":[]}]}]}`))
		case r.URL.Path == "/mods":
			json.NewEncoder(w).Encode(modList{Game: "26.4.1", Fabric: "0.19.2", Mods: []mod{
				{ID: "p", Files: []modFile{file("patpat.jar"), file("api.jar")}}, {ID: "z", Files: []modFile{file("zoom.jar"), file("api.jar")}}}})
		default:
			w.Write([]byte(filepath.Base(r.URL.Path)))
		}
	}))
	defer srv.Close()
	oldLink, oldCDN := linkURL, modCDN
	linkURL, modCDN = srv.URL, srv.URL+"/cdn/"
	defer func() { linkURL, modCDN = oldLink, oldCDN }()

	a := newApp(t.TempDir())
	os.MkdirAll(filepath.Dir(packFile(a.kit)), 0o755)
	os.WriteFile(packFile(a.kit), []byte(`{"components":[{"uid":"net.minecraft","version":"26.4.1","important":true}],"formatVersion":1}`), 0o644)
	if err := saveAccount(a.kit, camper("1", "khan")); err != nil {
		t.Fatal(err)
	}
	root := gameRoot(a.kit)
	enter := func(server string, bare bool, want string) {
		t.Helper()
		if err := a.applyMods(a.mustFor(server), bare); err != nil {
			t.Fatal(err)
		}
		got := []string{}
		files, _ := os.ReadDir(filepath.Join(root, "mods"))
		for _, f := range files {
			got = append(got, f.Name())
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s bare=%v: %v, want %s", server, bare, got, want)
		}
	}
	saveSettings(a.dir, settings{Mods: map[string]bool{"p": false, "z": true}}) // выключил сам - не считается
	enter(there, false, "api.jar zoom.jar")
	enter(here, false, "api.jar patpat.jar zoom.jar")
	os.Remove(filepath.Join(root, "mods", "patpat.jar")) // удалил руками - вернётся
	enter(here, false, "api.jar patpat.jar zoom.jar")
	enter(here, true, "api.jar zoom.jar")
	down = true
	enter(there, false, "api.jar zoom.jar")
	down = false
	enter(here, false, "api.jar patpat.jar zoom.jar")
	enter(there, false, "api.jar zoom.jar")

	// Дошла ли игра до мира.
	logs := filepath.Join(root, "logs", "latest.log")
	os.MkdirAll(filepath.Dir(logs), 0o755)
	a.target.server = here
	start := func(must bool, ago time.Duration) {
		data, _ := json.Marshal(launched{here, time.Now().Add(-ago), must, false})
		os.WriteFile(launchedFile(a.dir), data, 0o644)
	}
	state := func(what, want string) {
		t.Helper()
		if got := a.trouble(); got != want {
			t.Errorf("%s: %q", what, got)
		}
	}
	state("never played", "")
	a.noteLaunch(true, false)
	state("just started", "")
	start(true, time.Minute)
	state("closed at once", here)
	os.WriteFile(logs, []byte("[Render thread/INFO]: Connecting to node1.dev.khandev.xyz, 25566\n"), 0o644)
	state("joined", "")
	os.WriteFile(logs, []byte("Incompatible mods found!\n"), 0o644)
	state("fabric refused", here)
	start(false, time.Minute)
	state("without the mods", "")
	start(true, time.Minute)
	os.WriteFile(logs, []byte("Connecting to a.b, 1\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "crash-reports"), 0o755)
	os.WriteFile(filepath.Join(root, "crash-reports", "crash-1.txt"), []byte("x"), 0o644)
	state("crashed inside", here)
	data, _ := json.Marshal(launched{here, time.Now().Add(-time.Minute), false, true})
	os.WriteFile(launchedFile(a.dir), data, 0o644)
	state("our menu crashed", here)
	os.Remove(filepath.Join(root, "crash-reports", "crash-1.txt"))
	os.WriteFile(logs, []byte("closed\n"), 0o644)
	state("just closed", "")
}
