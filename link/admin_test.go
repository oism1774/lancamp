package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const bossID = "6aae9e9b000000000000000000000001"

// campDrasl: boss - админ, guest - обычный игрок, Anna появляется, когда anna станет true.
func campDrasl(locked, anna *atomic.Bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		send := func(v any) { json.NewEncoder(w).Encode(v) }
		switch p := r.URL.Path; {
		case strings.HasSuffix(p, "/minecraft/profile"):
			switch r.Header.Get("Authorization") {
			case "Bearer boss", "Bearer boss2":
				send(map[string]string{"id": bossID, "name": "orinlever"})
			case "Bearer guest":
				send(map[string]string{"id": strings.Replace(bossID, "1", "2", 1), "name": "guest"})
			default:
				w.WriteHeader(401)
			}
		case p == "/drasl/api/v3/players":
			list := []map[string]string{{"name": "zed", "uuid": "00000000-0000-0000-0000-00000000000a"}, {"name": "guest", "uuid": "00000000-0000-0000-0000-00000000000b"}}
			if anna.Load() {
				list = append(list, map[string]string{"name": "Anna", "uuid": "00000000-0000-0000-0000-00000000000c"})
			}
			send(list)
		case strings.HasSuffix(p, "000000000001"):
			send(map[string]string{"userUuid": "boss"})
		case strings.HasPrefix(p, "/drasl/api/v3/players/"):
			send(map[string]string{"userUuid": "guest"})
		case strings.HasSuffix(p, "/users/boss"):
			send(map[string]bool{"isAdmin": true, "isLocked": locked.Load()})
		default:
			send(map[string]bool{"isAdmin": false})
		}
	}
}

type tester struct {
	t *testing.T
	h http.Handler
}

func (x tester) do(method, path, token, body string) (int, string) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	x.h.ServeHTTP(w, r)
	b, _ := io.ReadAll(w.Body)
	return w.Code, string(b)
}

func (x tester) op(body string) string {
	x.t.Helper()
	c, b := x.do("POST", "/admin/camp", "boss", body)
	if c != 200 {
		x.t.Fatalf("%s: %d %s", body, c, b)
	}
	var out struct{ ID string }
	json.Unmarshal([]byte(b), &out)
	return out.ID
}

func TestSpaces(t *testing.T) {
	var locked, anna atomic.Bool
	drasl := httptest.NewServer(campDrasl(&locked, &anna))
	defer drasl.Close()
	dir := t.TempDir()
	etc := filepath.Join(dir, "etc.txt")
	os.WriteFile(etc, []byte("Старый мир | node1.dev.khandev.xyz | moonlever, Anna\nSilvia | node1.dev.khandev.xyz:25566 | guest\nОбщий | node1.dev.khandev.xyz:25567\nЕщё | node1.dev.khandev.xyz:25568 | anna, Moonlever\n"), 0o600)
	s := &server{drasl: drasl.URL, worldsFile: etc, savedWorlds: savedWorldsPath(dir)}
	s.camp = newCamp(s, dir)
	x := tester{t, s.routes()}

	for _, tok := range []string{"", "bad", "guest"} {
		for _, p := range []string{"GET /admin/camp", "POST /admin/camp", "GET /admin/world", "PUT /admin/worlds"} {
			m, path, _ := strings.Cut(p, " ")
			if c, _ := x.do(m, path, tok, `{"op":"space.add","name":"x"}`); c != 403 {
				t.Errorf("%s with %q: %d", p, tok, c)
			}
		}
	}
	locked.Store(true)
	if c, _ := x.do("POST", "/admin/camp", "boss", `{"op":"space.add","name":"x"}`); c != 403 {
		t.Error("locked admin", c)
	}
	locked.Store(false)

	// Старый список стал пространствами: одинаковые люди - одно пространство.
	names := func(player string) string {
		out := []string{}
		for _, sp := range s.camp.visible(player) {
			w := []string{}
			for _, cw := range sp.Worlds {
				w = append(w, cw.Name)
			}
			out = append(out, sp.Name+"="+strings.Join(w, ","))
		}
		return strings.Join(out, " ")
	}
	if got := names("anna"); got != "Старый мир=Старый мир,Ещё LANCamp=Общий" {
		t.Error(got)
	}
	if got := names("stranger"); got != "LANCamp=Общий" {
		t.Error(got)
	}
	if c, b := x.do("GET", "/spaces", "guest", ""); c != 200 || !strings.Contains(b, `"name":"Silvia"`) || strings.Contains(b, "Старый") {
		t.Error(c, b)
	}
	for _, tok := range []string{"", "bad"} {
		if c, _ := x.do("GET", "/spaces", tok, ""); c != 403 {
			t.Error("spaces without a token", c)
		}
	}

	id := x.op(`{"op":"space.add","name":" Работа "}`)
	x.op(`{"op":"space.set","space":"` + id + `","members":["Anna","anna","zed"],"color":3}`)
	w := x.op(`{"op":"world.add","space":"` + id + `","name":"Дальний","server":"node2.dev.khandev.xyz"}`)
	if got := names("zed"); got != "LANCamp=Общий Работа=Дальний" {
		t.Error(got)
	}
	for _, bad := range []string{`{"op":"space.add","name":" "}`, `{"op":"space.add","name":"a\nb"}`, `{"op":"space.set","space":"` + id + `","members":["a, b"]}`, `{"op":"space.set","space":"nope","name":"x"}`,
		`{"op":"world.add","space":"` + id + `","name":"x","server":"evil.com"}`, `{"op":"world.add","space":"` + id + `","name":"x","server":"node2.dev.khandev.xyz"}`, `{"op":"space.remove","space":"` + id + `"}`,
		`{"op":"world.start","id":"` + w + `"}`, `{"op":"world.create","space":"` + id + `","name":"x","memory":3072}`, `{"op":"world.set","id":"` + w + `","guard":true}`, `{"op":"what"}`, `{"op":"what","id":"` + w + `"}`} {
		if c, b := x.do("POST", "/admin/camp", "boss", bad); c != 422 {
			t.Error("accepted", bad, c, b)
		}
	}
	// Список пережил перезапуск, старый файл больше не читается.
	os.Remove(etc)
	s.camp = newCamp(s, dir)
	if got := names("zed"); got != "LANCamp=Общий Работа=Дальний" {
		t.Error("after restart", got)
	}
	other := findSpace(s.camp.view(), shortID("space *")).ID
	x.op(`{"op":"world.set","id":"` + w + `","space":"` + other + `","name":"Рядом"}`)
	x.op(`{"op":"space.remove","space":"` + id + `"}`)
	if got := names("zed"); got != "LANCamp=Общий,Рядом" {
		t.Error("moved", got)
	}
	x.op(`{"op":"world.unlist","id":"` + w + `"}`)
	if _, b := x.do("GET", "/admin/camp", "boss", ""); strings.Contains(b, "Рядом") || !strings.Contains(b, "no key to Pelican") {
		t.Error(b)
	}
}

func TestSetProps(t *testing.T) {
	got := setProps("#Minecraft\r\nmotd=old\r\nmax-players=20\n", map[string]string{"motd": `Мир \1`, "white-list": "true"})
	if want := "#Minecraft\nmotd=\\u041c\\u0438\\u0440 \\\\1\nmax-players=20\nwhite-list=true\n"; got != want {
		t.Errorf("%q", got)
	}
}

// Настоящая панель Pelican и поддельная машина: PELICAN_TEST_URL, PELICAN_TEST_KEY, WINGS_DEBUG.
func TestCreateWorld(t *testing.T) {
	if os.Getenv("PELICAN_TEST_URL") == "" {
		t.Skip("no test panel")
	}
	t.Setenv("PELICAN_URL", os.Getenv("PELICAN_TEST_URL"))
	t.Setenv("PELICAN_KEY", os.Getenv("PELICAN_TEST_KEY"))
	t.Setenv("NODE_MEMORY", "7168")
	var locked, anna atomic.Bool
	drasl := httptest.NewServer(campDrasl(&locked, &anna))
	defer drasl.Close()
	dir := t.TempDir()
	s := &server{drasl: drasl.URL, worldsFile: filepath.Join(dir, "none"), savedWorlds: savedWorldsPath(dir)}
	s.camp = newCamp(s, dir)
	s.camp.step = 300 * time.Millisecond
	s.camp.start()
	x := tester{t, s.routes()}
	files := func(uuid string) map[string]any {
		r, err := http.Get(os.Getenv("WINGS_DEBUG"))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		all := map[string]map[string]any{}
		json.NewDecoder(r.Body).Decode(&all)
		return all[uuid]
	}
	ready := func(id string) campWorld {
		for range 400 {
			if _, w := findWorld(s.camp.view(), id); w == nil || w.Error != "" || w.Stage == "" {
				return *w
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("too long")
		return campWorld{}
	}
	eventually := func(what string, f func() bool) {
		t.Helper()
		for range 300 {
			if f() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("never happened: " + what)
	}

	sp := x.op(`{"op":"space.add","name":"Друзья"}`)
	x.op(`{"op":"space.set","space":"` + sp + `","members":["guest","Anna"]}`)
	id := x.op(`{"op":"world.create","space":"` + sp + `","name":"Сильвия","memory":3072,"mode":"hardcore","difficulty":"hard"}`)
	if len(s.camp.visible("guest")[0].Worlds) != 0 {
		t.Error("an unfinished world is visible")
	}
	w := ready(id)
	if w.Error != "" {
		t.Fatal(w.Error)
	}
	defer func() {
		x.op(`{"op":"world.delete","id":"` + id + `","text":"сильвия"}`)
		if _, b := x.do("GET", "/admin/camp?fresh", "boss", ""); strings.Contains(b, "Сильвия") {
			t.Error("still there", b)
		}
	}()
	if list, err := s.camp.p.allocations(1); err != nil {
		t.Error(err)
	} else {
		for _, a := range list {
			if a.Assigned && strings.HasSuffix(w.Server, fmt.Sprint(":", a.Port)) && a.Alias != "node1.dev.khandev.xyz" {
				t.Errorf("no alias: %+v", a)
			}
		}
	}
	f := files(w.Panel)
	fs := f["files"].(map[string]any)
	props, list := fs["/server.properties"].(string), fs["/whitelist.json"].(string)
	for _, want := range []string{"online-mode=true", "white-list=true", "enforce-secure-profile=false", "hardcore=true", "gamemode=survival", "difficulty=hard", "server-port=" + w.Server[len(w.Server)-5:]} {
		if !strings.Contains(props, want) {
			t.Error("no", want, "in", props)
		}
	}
	if !strings.Contains(list, `"guest"`) || strings.Contains(list, "Anna") || strings.Contains(list, "zed") {
		t.Error(list)
	}
	if f["mem"].(float64) != 3072 || !strings.Contains(fmt.Sprint(f["invocation"]), "-Dminecraft.api.session.host="+drasl.URL+"/session") || !strings.Contains(fmt.Sprint(f["container"]), "java_25") {
		t.Error(f["mem"], f["invocation"], f["container"])
	}
	env := fmt.Sprint(f["env"])
	if !strings.Contains(env, "MINECRAFT_VERSION:26.4.1") || !strings.Contains(env, "USER_AGENT:LANCamp") {
		t.Error(env)
	}

	// Anna вошла в LANCamp - попала в whitelist сама. guest убрали - ушёл. Вписанный руками остался.
	s.camp.p.write(w.Panel, "/whitelist.json", strings.Replace(list, "[", `[{"uuid":"99999999-0000-0000-0000-000000000000","name":"byhand"},`, 1))
	anna.Store(true)
	x.op(`{"op":"space.set","space":"` + sp + `","members":["Anna"]}`)
	eventually("whitelist", func() bool {
		fs := files(w.Panel)["files"].(map[string]any)
		l := fs["/whitelist.json"].(string)
		return strings.Contains(l, "Anna") && strings.Contains(l, "byhand") && !strings.Contains(l, "guest") && strings.Contains(fs["/logs/latest.log"].(string), "/whitelist reload")
	})

	x.op(`{"op":"world.command","id":"` + id + `","text":"/say hi"}`)
	x.op(`{"op":"world.backup","id":"` + id + `"}`)
	eventually("backup", func() bool {
		_, b := x.do("GET", "/admin/world?id="+id, "boss", "")
		return strings.Contains(b, `"ready":true`) && strings.Contains(b, "say hi")
	})
	x.op(`{"op":"world.backup","id":"` + id + `"}`)
	time.Sleep(3 * time.Second)
	if c, b := x.do("POST", "/admin/camp", "boss", `{"op":"world.backup","id":"`+id+`"}`); c != 422 || !strings.Contains(b, "limit") {
		t.Error("third backup", c, b)
	}
	backupPause = 0
	for range keepBackups { // место кончилось - уходит самая старая копия
		x.op(`{"op":"world.backup","id":"` + id + `"}`)
		eventually("another backup", func() bool {
			_, b := x.do("GET", "/admin/world?id="+id, "boss", "")
			return !strings.Contains(b, `"ready":false`)
		})
	}
	if _, b := x.do("GET", "/admin/world?id="+id, "boss", ""); strings.Count(b, `"ready":true`) != keepBackups {
		t.Error(b)
	}
	var sch pPage[struct{ Name string }]
	s.camp.p.do("GET", s.camp.p.client(w.Panel)+"/schedules", nil, &sch)
	if len(sch.Data) != 1 {
		t.Error("nightly", sch)
	}
	x.op(`{"op":"world.size","id":"` + id + `","memory":4096}`)
	if m := files(w.Panel)["mem"].(float64); m != 4096 {
		t.Error("size", m)
	}
	// Второй мир: порт другой, памяти на оба не хватает.
	s.camp.capacity = 6000
	id2 := x.op(`{"op":"world.create","space":"` + sp + `","name":"Второй","memory":4096}`)
	w2 := ready(id2)
	if !strings.Contains(w2.Error, "Not enough memory") || w2.Server == w.Server || w2.Stage != "start" {
		t.Errorf("%+v", w2)
	}
	s.camp.capacity = 9000
	x.op(`{"op":"world.retry","id":"` + id2 + `"}`)
	if w2 = ready(id2); w2.Error != "" {
		t.Error(w2.Error)
	}
	x.op(`{"op":"world.stop","id":"` + id2 + `"}`)
	_, b := x.do("GET", "/admin/camp", "boss", "")
	if !strings.Contains(b, `"state":"stopping"`) {
		t.Error(b)
	}
	if c, _ := x.do("POST", "/admin/camp", "boss", `{"op":"world.delete","id":"`+id2+`","text":"нет"}`); c != 422 {
		t.Error("deleted without the name", c)
	}
	x.op(`{"op":"world.delete","id":"` + id2 + `","text":"Второй"}`)
	t.Log(b)
}
