package main

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Поддельная панель: ровно то, что нужно событию после установки сервера.
type panelFake struct {
	mu    sync.Mutex
	state map[string]string
	mem   map[string]int
	files map[string]string // путь - содержимое, папка кончается на /
	said  []string
	srv   *httptest.Server
}

func newPanelFake(t *testing.T) *panelFake {
	f := &panelFake{state: map[string]string{}, mem: map[string]int{}, files: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		send := func(v any) { json.NewEncoder(w).Encode(v) }
		p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		switch {
		case r.URL.Path == "/api/application/nodes":
			send(map[string]any{"data": []any{map[string]any{"attributes": map[string]any{"id": 1, "name": "node1", "memory": 7168}}}})
		case r.URL.Path == "/api/application/servers":
			out := []any{}
			for id, m := range f.mem {
				out = append(out, map[string]any{"attributes": map[string]any{"uuid": id, "name": id, "node": 1, "limits": map[string]any{"memory": m}}})
			}
			send(map[string]any{"data": out})
		case r.URL.Path == "/up":
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			file, head, err := r.FormFile("files")
			if err != nil {
				t.Error(err)
				return
			}
			data, _ := io.ReadAll(file)
			f.files[path.Join(r.URL.Query().Get("directory"), head.Filename)] = string(data)
		case len(p) < 5 || p[0] != "api" || p[1] != "client":
			w.WriteHeader(404)
		case p[4] == "resources":
			send(map[string]any{"attributes": map[string]any{"current_state": f.state[p[3]]}})
		case p[4] == "power":
			var in struct{ Signal string }
			json.Unmarshal(body, &in)
			f.state[p[3]] = map[string]string{"stop": "offline", "start": "running"}[in.Signal]
		case p[4] == "command":
			f.said = append(f.said, p[3]+" "+string(body))
		case p[5] == "upload":
			send(map[string]any{"attributes": map[string]string{"url": f.srv.URL + "/up?token=x"}})
		case p[5] == "create-folder":
			var in struct{ Root, Name string }
			json.Unmarshal(body, &in)
			f.files[path.Join(in.Root, in.Name)+"/"] = ""
		case p[5] == "delete":
			var in struct {
				Root  string
				Files []string
			}
			json.Unmarshal(body, &in)
			for k := range f.files {
				for _, n := range in.Files {
					if strings.HasPrefix(k, path.Join(in.Root, n)+"/") {
						delete(f.files, k)
					}
				}
			}
		case p[5] == "rename":
			var in struct{ Files []struct{ From, To string } }
			json.Unmarshal(body, &in)
			for _, m := range in.Files {
				for k, v := range f.files {
					if k == "/"+m.From || strings.HasPrefix(k, "/"+m.From+"/") {
						delete(f.files, k)
						f.files["/"+m.To+strings.TrimPrefix(k, "/"+m.From)] = v
					}
				}
			}
		case p[5] == "decompress": // «архив» в тесте - это просто путь=содержимое
			var in struct{ Root, File string }
			json.Unmarshal(body, &in)
			name, text, ok := strings.Cut(f.files[in.Root+"/"+in.File], "=")
			if !ok {
				t.Error("nothing to unpack", in)
			}
			f.files[in.Root+"/"+name] = text
		case p[5] == "list":
			dir, seen, out := strings.TrimSuffix(r.URL.Query().Get("directory"), "/")+"/", map[string]bool{}, []any{}
			for k := range f.files {
				if rest, ok := strings.CutPrefix(k, dir); ok && rest != "" {
					name, _, deep := strings.Cut(rest, "/")
					if !seen[name] {
						out = append(out, map[string]any{"attributes": map[string]any{"name": name, "is_file": !deep}})
					}
					seen[name] = true
				}
			}
			if len(out) == 0 && dir != "/" {
				w.WriteHeader(500)
				return
			}
			send(map[string]any{"data": out})
		case p[5] == "contents":
			io.WriteString(w, f.files[r.URL.Query().Get("file")])
		default:
			t.Error("panel: ", r.URL)
		}
	}))
	return f
}

func TestEvent(t *testing.T) {
	sum := func(s string) string { h := sha512.Sum512([]byte(s)); return hex.EncodeToString(h[:]) }
	var mr *httptest.Server
	mr = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file := func(name, body, kind string) string {
			return fmt.Sprintf(`{"filename":"%s","url":"%s/cdn/%s","size":%d,"file_type":"%s","hashes":{"sha512":"%s","sha1":"%040d"}}`, name, mr.URL, body, len(body), kind, sum(body), 7)
		}
		switch p := r.URL.Path; p {
		case "/project/sky":
			io.WriteString(w, `{"id":"SKY","slug":"sky","title":"Sky","description":"Острова","project_type":"mod","icon_url":"https://cdn.modrinth.com/i.png"}`)
		case "/project/LIB":
			io.WriteString(w, `{"id":"LIB","slug":"lib","title":"Lib","project_type":"mod"}`)
		case "/project/old":
			io.WriteString(w, `{"id":"OLD","slug":"old","title":"Old","project_type":"mod"}`)
		case "/project/SKY/version", "/project/LIB/version", "/project/OLD/version":
			if r.URL.Query().Get("loaders") != `["datapack"]` || r.URL.Query().Get("game_versions") != `["26.4.1"]` {
				t.Error(r.URL)
			}
			switch p {
			case "/project/SKY/version":
				fmt.Fprintf(w, `[{"id":"b","version_number":"3-beta","version_type":"beta","date_published":"2","files":[]},{"id":"a","version_number":"2","version_type":"release","date_published":"1","dependencies":[{"project_id":"LIB","dependency_type":"required"}],"files":[%s,%s,%s]}]`,
					file("sky.jar", "jar", ""), file("sky.zip", "sky", ""), file("look.zip", "look", "required-resource-pack"))
			case "/project/LIB/version":
				fmt.Fprintf(w, `[{"id":"l","version_type":"release","dependencies":[{"project_id":"sky","dependency_type":"required"}],"files":[%s]}]`, file("lib.zip", "lib", ""))
			default:
				io.WriteString(w, `[]`)
			}
		default:
			io.WriteString(w, strings.TrimPrefix(p, "/cdn/"))
		}
	}))
	defer mr.Close()
	was := pluginCDN
	pluginCDN = mr.URL + "/cdn/"
	defer func() { pluginCDN = was }()

	m := &mods{api: mr.URL, game: "26.4.1"}
	e, err := m.recipe("sky")
	if err != nil || e.Title != "Sky" || e.Number != "2" || len(e.Files) != 2 || e.Files[0].Name != "sky.zip" || e.Files[1].Name != "lib.zip" || e.Pack == nil || e.Pack.Name != "look.zip" || e.Icon == "" {
		t.Fatal(err, e)
	}
	if _, err := m.recipe("old"); err == nil || !strings.Contains(err.Error(), "26.4.1") {
		t.Error("no build", err)
	}

	f := newPanelFake(t)
	defer f.srv.Close()
	pause, wait := panelMemory, goodbye
	panelMemory, goodbye = 0, 0
	defer func() { panelMemory, goodbye = pause, wait }()
	dir := t.TempDir()
	s := &server{savedWorlds: savedWorldsPath(dir), mods: m}
	c := newCamp(s, dir)
	s.camp, c.p, c.step = c, &pelican{url: f.srv.URL, key: "k"}, time.Millisecond
	f.mem = map[string]int{"main": 4096, "small": 2048, "sky": 3072}
	f.state = map[string]string{"main": "running", "small": "running", "sky": "offline"}
	if err := c.change(func(l *[]space) error {
		*l = []space{{ID: "s", Name: "S", All: true, Worlds: []campWorld{{ID: "m", Name: "Main", Panel: "main", Server: "127.0.0.1:1"}, {ID: "l", Name: "Small", Panel: "small", Server: "127.0.0.1:1"},
			{ID: "e", Name: "Вечер", Panel: "sky", Server: "127.0.0.1:1", Stage: "event", Event: e}}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(c.visible("x", "")[0].Worlds); n != 2 {
		t.Error("an event that was never ready is visible", n)
	}
	_, w := findWorld(c.view(), "e")
	if err := c.stage(w); err != nil || w.Stage != "start" {
		t.Fatal(err, w.Stage)
	}
	if f.files["/world/datapacks/sky.zip"] != "sky" || f.files["/world/datapacks/lib.zip"] != "lib" {
		t.Error(f.files)
	}
	// Хватает выключить один большой мир, маленький остаётся.
	if err := c.stage(w); err != nil || w.Stage != "wait" || f.state["main"] != "offline" || f.state["small"] != "running" || f.state["sky"] != "running" || !slices.Equal(w.Event.Paused, []string{"m"}) {
		t.Fatal(err, w.Stage, f.state, w.Event.Paused)
	}
	// Не запустилось: основной мир сразу возвращается, а следующая попытка снова его выключит.
	if c.failed(w); f.state["main"] != "running" || f.state["sky"] != "offline" || len(w.Event.Paused) != 0 {
		t.Error("after a failure", f.state, w.Event.Paused)
	}
	w.Stage = "start"
	if err := c.stage(w); err != nil || f.state["main"] != "offline" {
		t.Error("second try", err, f.state)
	}
	w.Stage, w.Event.Born = "", true
	c.change(func(l *[]space) error { _, now := findWorld(*l, "e"); *now = *w; return nil })
	if b, _ := json.Marshal(w.Event.shown()); strings.Contains(string(b), "cdn/") || !strings.Contains(string(b), `"title":"Sky"`) {
		t.Error(string(b))
	}
	if err := c.again("m", "fresh"); !errors.As(err, &userError{}) {
		t.Error("an ordinary world was wiped", err)
	}
	// Заново: прежняя карта стёрта, датапаки снова на месте.
	f.files["/world/level.dat"], f.files["/world_nether/x"], f.files["/plugins/a.jar"] = "x", "x", "x"
	w.Stage = "fresh"
	if err := c.stage(w); err != nil || w.Stage != "event" || f.files["/world/level.dat"] != "" || f.files["/world_nether/x"] != "" || f.files["/plugins/a.jar"] == "" || f.state["sky"] != "offline" {
		t.Fatal(err, w.Stage, f.files)
	}
	// Событие выключили: основной мир вернулся.
	f.state["sky"] = "running"
	if _, err := c.apply(campOp{Op: "world.stop", ID: "e"}); err != nil {
		t.Fatal(err)
	}
	for range 300 {
		f.mu.Lock()
		back := f.state["main"] == "running"
		f.mu.Unlock()
		if _, now := findWorld(c.view(), "e"); back && len(now.Event.Paused) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the main world didn't come back", f.state)
}

// Настоящий Modrinth: что из популярного подходит нашей версии. REAL_EVENTS - куда записать.
func TestRealEvents(t *testing.T) {
	out := os.Getenv("REAL_EVENTS")
	if out == "" {
		t.Skip("REAL_EVENTS is not set")
	}
	m := newMods(t.TempDir(), "")
	list := []*event{}
	for _, q := range [][2]string{{"skyblock", ""}, {"oneblock", ""}, {"", "minigame"}, {"", "adventure"}} {
		facets := `[["versions:` + m.game + `"],["categories:datapack"]`
		if q[1] != "" {
			facets += `,["categories:` + q[1] + `"]`
		}
		var in struct {
			Hits []struct {
				ID, Slug, Title string
				Project         string `json:"project_id"`
				Downloads       int
			}
			Total int `json:"total_hits"`
		}
		if err := m.fetch(m.api+"/search?"+url.Values{"query": {q[0]}, "index": {"downloads"}, "limit": {"20"}, "facets": {facets + "]"}}.Encode(), &in); err != nil {
			t.Fatal(err)
		}
		t.Logf("== %v: %d", q, in.Total)
		for i, h := range in.Hits {
			e, err := m.recipe(h.Project)
			if err != nil {
				t.Logf("%s (%d): %v", h.Slug, h.Downloads, err)
				continue
			}
			t.Logf("%s (%d) %s: files %d, resource pack %v", h.Slug, h.Downloads, e.Number, len(e.Files), e.Pack != nil)
			if i < 4 && !slices.ContainsFunc(list, func(x *event) bool { return x.Project == e.Project }) {
				list = append(list, e)
			}
		}
	}
	for _, slug := range []string{"manhunt_pack", "death_swap", "bingo-quest", "randomizer-complete-edition", "loot-randomizer"} { // быстрые кнопки в окне
		if e, err := m.recipe(slug); err != nil {
			t.Errorf("%s: %v", slug, err)
		} else {
			list = append(list, e)
		}
	}
	data, _ := json.MarshalIndent(list, "", " ")
	if err := os.WriteFile(out, data, 0o644); err != nil || len(list) == 0 {
		t.Fatal(err, len(list))
	}
}

// Своя карта на старой версии: сервер, вход, карта и «начать заново».
func TestOwnMap(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"versions":{"26.4":["26.4.1","26.4"],"1.14":["1.14.4","1.14.3-rc1","1.14.2"],"1.12":["1.12.2"],"1.8":["1.8.8"]}}`)
	}))
	defer web.Close()
	was := paperURL
	paperURL = web.URL
	defer func() { paperURL = was }()
	m := &mods{game: "26.4.1"}
	for in, want := range map[string]string{"1.14.4": "1.14.4", "1.14.3": "1.14.4", "1.14": "1.14.2", "1.7.10": "1.8.8", "1.13": "1.14.2", "26.4.1": "26.4.1", "27.1": "", "20w14a": "", "": ""} {
		if got, err := m.paperGame(in); got != want || (err != nil) != (want == "") {
			t.Error(in, got, err)
		}
	}
	for game, want := range map[string]int{"1.8.8": 8, "1.16.5": 8, "1.17.1": 17, "1.20.4": 17, "1.20.6": 21, "1.21.1": 21, "26.1.2": 25} {
		if javaFor(game) != want {
			t.Error(game, javaFor(game))
		}
	}
	egg := pEgg{Startup: "java -Xms128M -XX:MaxRAMPercentage=95.0 -jar {{SERVER_JARFILE}}", Images: map[string]string{"a": "ghcr.io/x/yolks:java_21", "b": "ghcr.io/x/yolks:java_25", "c": "ghcr.io/x/yolks:java_17"}}
	if egg.image("") != "ghcr.io/x/yolks:java_25" || egg.image("1.18.2") != "ghcr.io/x/yolks:java_17" || egg.image("1.14.4") != "ghcr.io/x/yolks:java_8" {
		t.Error(egg.image(""), egg.image("1.18.2"), egg.image("1.14.4"))
	}
	if line, err := egg.startup("https://in", "1.14.4"); err != nil || !strings.Contains(line, "-javaagent:authlib-injector.jar=https://in/authlib-injector -jar {{") || strings.Contains(line, "minecraft.api") {
		t.Error(line, err)
	}

	f := newPanelFake(t)
	defer f.srv.Close()
	pause := panelMemory
	panelMemory = 0
	defer func() { panelMemory = pause }()
	dir := t.TempDir()
	s := &server{savedWorlds: savedWorldsPath(dir), mods: m}
	c := newCamp(s, dir)
	s.camp, c.p, c.step = c, &pelican{url: f.srv.URL, key: "k"}, time.Millisecond
	f.mem, f.state = map[string]int{"own": 3072}, map[string]string{"own": "offline"}
	w := campWorld{ID: "e", Name: "Diversity", Panel: "own", Server: "127.0.0.1:1", Game: "1.14.4", Event: &event{Title: "Diversity", Own: true, Game: "1.14.4"}}
	c.change(func(l *[]space) error {
		*l = []space{{ID: "s", Name: "S", All: true, Worlds: []campWorld{w}}}
		return nil
	})
	if len(c.visible("x", "")[0].Worlds) != 0 {
		t.Error("friends see a world without its map")
	}
	if err := c.prepareMap(w); err != nil {
		t.Fatal(err)
	}
	f.files["/lancamp-map/part-1.zip"], f.files["/lancamp-map/part-2.zip"] = "world/level.dat=MAP", "world/DIM-1/r.mca=NETHER"
	for _, p := range []string{"part-1.zip", "part-2.zip"} {
		if err := c.unpackMap(w, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.placeMap(w); err != nil || f.files["/world/level.dat"] != "MAP" || f.files["/lancamp-keep/part-2.zip"] == "" || f.files["/lancamp-map/part-1.zip"] != "" {
		t.Fatal(err, f.files)
	}
	f.files["/world/level.dat"], f.files["/world/built"] = "PLAYED", "house"
	w.Stage = "fresh"
	for w.Stage != "start" {
		if err := c.stage(&w); err != nil {
			t.Fatal(w.Stage, err)
		}
	}
	if f.files["/world/level.dat"] != "MAP" || f.files["/world/built"] != "" || f.files["/world/DIM-1/r.mca"] != "NETHER" || f.files["/lancamp-keep/part-1.zip"] == "" {
		t.Error("not like new", f.files)
	}
}
