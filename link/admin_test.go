package main

import (
	"archive/zip"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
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
				send(map[string]string{"id": "0000000000000000000000000000000b", "name": "guest"})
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
	os.WriteFile(etc, []byte("Старый мир | node1.dev.khandev.xyz | moonlever, Anna\nSylvia | node1.dev.khandev.xyz:25566 | guest\nОбщий | node1.dev.khandev.xyz:25567\nЕщё | node1.dev.khandev.xyz:25568 | anna, Moonlever\n"), 0o600)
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
		for _, sp := range s.camp.visible(player, "") {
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
	if c, b := x.do("GET", "/spaces", "guest", ""); c != 200 || !strings.Contains(b, `"name":"Sylvia"`) || strings.Contains(b, "Старый") {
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

// Ник решает только до первого входа. Дальше пространство помнит сам аккаунт.
func TestPins(t *testing.T) {
	anna := camper{"00000000-0000-0000-0000-00000000000a", "Anna"}
	sp := space{Members: []string{"anna", "later"}}
	if !sp.sees("Anna", anna.UUID) || !sp.pin([]camper{anna}) || sp.pin([]camper{anna}) || sp.Members[0] != "Anna" {
		t.Fatal("first pin", sp)
	}
	// Анна стала Бель, а прежний ник занял чужой.
	belle, thief := camper{anna.UUID, "Belle"}, camper{"00000000-0000-0000-0000-00000000000b", "Anna"}
	if sp.sees("Anna", strings.ReplaceAll(thief.UUID, "-", "")) || !sp.sees("Belle", strings.ReplaceAll(anna.UUID, "-", "")) {
		t.Error("the nickname was stolen")
	}
	if !sp.pin([]camper{thief, belle}) || strings.Join(sp.Members, ",") != "Belle,later" || sp.sees(thief.Name, thief.UUID) || !sp.sees(belle.Name, belle.UUID) {
		t.Error("after the rename", sp)
	}
	if !sp.sees("Later", thief.UUID) || sp.sees("", "") {
		t.Error("not signed in yet", sp)
	}
	// Аккаунт удалили и завели заново.
	fresh := camper{"00000000-0000-0000-0000-00000000000c", "belle"}
	if !sp.pin([]camper{fresh}) || !sp.sees("belle", fresh.UUID) || sp.sees("Belle", anna.UUID) {
		t.Error("new account", sp)
	}
	// Вписали и новый ник тоже: человек в списке один раз.
	two := space{Members: []string{"Belle", "Anna"}, Pins: map[string]string{"anna": anna.UUID}}
	if two.pin([]camper{belle}); strings.Join(two.Members, ",") != "Belle" || !two.sees("Belle", anna.UUID) {
		t.Error("twice", two)
	}
}

func TestSkinNeedsToken(t *testing.T) {
	var locked, anna atomic.Bool
	drasl := httptest.NewServer(campDrasl(&locked, &anna))
	defer drasl.Close()
	s := &server{drasl: drasl.URL}
	x := tester{t, s.routes()}
	for _, tok := range []string{"", "bad"} {
		if c, _ := x.do("POST", "/skin?player="+bossID, tok, ""); c != 403 {
			t.Error("skin without a token", c)
		}
	}
	if c, _ := x.do("GET", "/worlds?player=orinlever", "", ""); c != 404 {
		t.Error("worlds are open to everyone", c)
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
	if len(s.camp.visible("guest", "")[0].Worlds) != 0 {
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
	inside(t, x, s, id, w, files, eventually)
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

func inside(t *testing.T, x tester, s *server, id string, w campWorld, files func(string) map[string]any, eventually func(string, func() bool)) {
	tab := func(name string) string {
		_, b := x.do("GET", "/admin/world?id="+id+"&tab="+name, "boss", "")
		return b
	}
	fs := func() map[string]any { return files(w.Panel)["files"].(map[string]any) }
	put := func(name, data string) { // как это делает программа: прямо на машину
		t.Helper()
		_, b := x.do("POST", "/admin/camp", "boss", `{"op":"upload","id":"`+id+`","text":"map"}`)
		var in struct{ URL string }
		json.Unmarshal([]byte(b), &in)
		var body strings.Builder
		m := multipart.NewWriter(&body)
		p, _ := m.CreateFormFile("files", name)
		p.Write([]byte(data))
		m.Close()
		r, err := http.Post(in.URL, m.FormDataContentType(), strings.NewReader(body.String()))
		if err != nil || r.StatusCode != 200 {
			t.Fatal(err, r)
		}
	}

	// игроки: работающий мир - командами, выключенный - через файлы
	x.op(`{"op":"player","id":"` + id + `","player":"Anna","act":"op"}`)
	x.op(`{"op":"player","id":"` + id + `","player":"zed","act":"ban","text":" грифер\n/stop "}`)
	x.op(`{"op":"player","id":"` + id + `","player":"Anna","act":"here"}`)
	if l := fs()["/logs/latest.log"].(string); !strings.Contains(l, "/op Anna") || !strings.Contains(l, "/ban zed грифер /stop\n") || !strings.Contains(l, "/tp Anna orinlever") {
		t.Error(l)
	}
	for _, bad := range []string{`"player":"@a","act":"kick"`, `"player":"Anna","act":"stop"`, `"player":"a b","act":"op"`} {
		if c, b := x.do("POST", "/admin/camp", "boss", `{"op":"player","id":"`+id+`",`+bad+`}`); c != 422 {
			t.Error("accepted", bad, b)
		}
	}

	filesTab(t, x, s, id, w, fs)

	// карта: прежняя остаётся рядом и возвращается
	s.camp.p.write(w.Panel, "/world/level.dat", "OLD")
	s.camp.p.write(w.Panel, "/world_nether/level.dat", "OLDN")
	idle := func() bool { b := tab("map"); return strings.Contains(b, `"stage":""`) }
	x.op(`{"op":"map.prepare","id":"` + id + `"}`)
	eventually("prepare", idle)
	x.op(`{"op":"map.apply","id":"` + id + `"}`)
	eventually("apply without a map", func() bool { return strings.Contains(tab("map"), "one piece") })
	var z strings.Builder
	zw := zip.NewWriter(&z)
	for _, n := range []string{"world/level.dat", "world/region/r.0.0.mca"} {
		f, _ := zw.Create(n)
		f.Write([]byte("NEW"))
	}
	zw.Close()
	put("part-1.zip", z.String())
	x.op(`{"op":"map.unpack","id":"` + id + `","text":"part-1.zip"}`)
	eventually("unpack", idle)
	x.op(`{"op":"map.apply","id":"` + id + `"}`)
	if c, _ := x.do("POST", "/admin/camp", "boss", `{"op":"world.start","id":"`+id+`"}`); c != 422 {
		t.Error("started in the middle")
	}
	eventually("apply", idle)
	f := fs()
	if f["/world/level.dat"] != "NEW" || f["/world-old/level.dat"] != "OLD" || f["/world_nether-old/level.dat"] != "OLDN" || f["/world_nether/level.dat"] != nil || f["/lancamp-map/world/level.dat"] != nil {
		t.Error(f["/world/level.dat"], f["/world-old/level.dat"], tab("map"))
	}
	if !strings.Contains(tab("map"), `"previous":true`) {
		t.Error(tab("map"))
	}
	eventually("running again", func() bool { return files(w.Panel)["state"] == "running" })
	x.op(`{"op":"map.back","id":"` + id + `"}`)
	eventually("back", idle)
	if f = fs(); f["/world/level.dat"] != "OLD" || f["/world_nether/level.dat"] != "OLDN" || f["/world-old/level.dat"] != "NEW" {
		t.Error("back", f["/world/level.dat"], tab("map"))
	}

	// плагины
	eventually("up", func() bool { return files(w.Panel)["state"] == "running" })
	ver, sum := "1", func(b string) string { h := sha512.Sum512([]byte(b)); return hex.EncodeToString(h[:]) }
	var mr *httptest.Server
	mr = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/project/AAAAAAAA":
			fmt.Fprint(w, `{"id":"AAAAAAAA","slug":"essentials","title":"Essentials"}`)
		case p == "/project/BBBBBBBB":
			fmt.Fprint(w, `{"id":"BBBBBBBB","slug":"vault","title":"Vault"}`)
		case strings.HasSuffix(p, "AAAAAAAA/version"):
			fmt.Fprintf(w, `[{"id":"a%s","version_number":"%s","version_type":"release","dependencies":[{"project_id":"BBBBBBBB","dependency_type":"required"}],"files":[{"filename":"Ess-%s.jar","url":"%s/cdn/ess","primary":true,"size":3,"hashes":{"sha512":"%s"}}]}]`, ver, ver, ver, mr.URL, sum("ess"))
		case strings.HasSuffix(p, "BBBBBBBB/version"):
			fmt.Fprintf(w, `[{"id":"b","version_number":"9","version_type":"release","files":[{"filename":"Vault.jar","url":"%s/cdn/v\u0061ult","primary":true,"size":5,"hashes":{"sha512":"%s"}}]}]`, mr.URL, sum("vault"))
		default:
			fmt.Fprint(w, p[len("/cdn/"):])
		}
	}))
	defer mr.Close()
	s.mods, pluginCDN = &mods{api: mr.URL}, mr.URL+"/cdn/"
	x.op(`{"op":"plugin.add","id":"` + id + `","text":"AAAAAAAA"}`)
	ver = "2"
	x.op(`{"op":"plugin.add","id":"` + id + `","text":"AAAAAAAA"}`)
	s.camp.p.upload(w.Panel, "/plugins", "Own.jar", []byte("mine"))
	if b := tab("plugins"); strings.Contains(b, "Ess-1.jar") || !strings.Contains(b, `"number":"2","file":"Ess-2.jar","size":3`) || !strings.Contains(b, "Vault") || !strings.Contains(b, `"title":"Own"`) {
		t.Error(b)
	}
	x.op(`{"op":"plugin.remove","id":"` + id + `","text":"Own.jar"}`)
	if b := tab("plugins"); strings.Contains(b, "Own") {
		t.Error(b)
	}

	x.op(`{"op":"world.stop","id":"` + id + `"}`)
	eventually("off", func() bool { return files(w.Panel)["state"] == "offline" })
	x.op(`{"op":"player","id":"` + id + `","player":"anna","act":"op"}`)
	x.op(`{"op":"player","id":"` + id + `","player":"zed","act":"ban","text":"грифер"}`)
	b := tab("players")
	if !strings.Contains(b, `"name":"Anna","uuid":"00000000-0000-0000-0000-00000000000c","online":false,"op":true`) || !strings.Contains(b, `"banned":true,"reason":"грифер"`) {
		t.Error(b)
	}
	x.op(`{"op":"player","id":"` + id + `","player":"Zed","act":"unban"}`)
	x.op(`{"op":"player","id":"` + id + `","player":"Anna","act":"deop"}`)
	if b := tab("players"); strings.Contains(b, `"op":true`) || strings.Contains(b, `"banned":true`) {
		t.Error(b)
	}
	if c, _ := x.do("POST", "/admin/camp", "boss", `{"op":"player","id":"`+id+`","player":"Anna","act":"kick"}`); c != 422 {
		t.Error("kick while off")
	}
	x.op(`{"op":"world.start","id":"` + id + `"}`)
	eventually("on", func() bool { return files(w.Panel)["state"] == "running" })
}

func TestFileRules(t *testing.T) {
	for p, want := range map[string]bool{"/": true, "/plugins/a.yml": true, "/мир/б.txt": true, "": false, "a": false, "/../etc": false, "/a/../b": false, "/a//b": false, "/a/": false, `/a\b`: false, "/a\nb": false} {
		if _, err := goodPath(p); (err == nil) != want {
			t.Error("path", p)
		}
	}
	for n, want := range map[string]bool{"config.yml": true, ".env": true, "": false, "..": false, "a/b": false, "a:b": false} {
		if _, err := goodFileName(n); (err == nil) != want {
			t.Error("name", n)
		}
	}
	dirs := []string{"Essentials", "bStats", "LuckPerms", "World"}
	for in, want := range map[[2]string]string{{"EssentialsX", "EssentialsX-2.21.jar"}: "Essentials", {"LuckPerms", "x.jar"}: "LuckPerms", {"WorldEdit", "worldedit-7.jar"}: "World", {"Vault", "Vault.jar"}: ""} {
		if got := settingsDir(in[0], in[1], dirs); got != want {
			t.Error(in, got)
		}
	}
}

// files на настоящей панели: список, правка, спор двух правок, папки, ссылки, правила мира.
func filesTab(t *testing.T, x tester, s *server, id string, w campWorld, fs func() map[string]any) {
	get := func(tab, p string) string {
		_, b := x.do("GET", "/admin/world?"+url.Values{"id": {id}, "tab": {tab}, "path": {p}}.Encode(), "boss", "")
		return b
	}
	op := func(m map[string]any) (int, map[string]any) {
		m["id"] = id
		in, _ := json.Marshal(m)
		c, b := x.do("POST", "/admin/camp", "boss", string(in))
		out := map[string]any{}
		json.Unmarshal([]byte(b), &out)
		return c, out
	}
	must := func(want int, m map[string]any) map[string]any {
		t.Helper()
		c, out := op(m)
		if c != want {
			t.Errorf("%v: %d %v", m, c, out)
		}
		return out
	}
	if c, _ := x.do("GET", "/admin/world?tab=files&id="+id, "anna", ""); c != 403 {
		t.Error("files for everybody", c)
	}
	s.camp.p.write(w.Panel, "/plugins/Ess/config.yml", "a: 1\nимя: Лагерь\n")
	if b := get("files", "/"); !strings.Contains(b, `"name":"plugins","dir":true`) || !strings.Contains(b, `"name":"server.jar","dir":false`) || strings.Index(b, `"plugins"`) > strings.Index(b, `"eula.txt"`) {
		t.Error(b)
	}
	if b := get("files", "/../etc"); !strings.Contains(b, "error") {
		t.Error(b)
	}
	var f struct{ Text, Mark, Error string }
	json.Unmarshal([]byte(get("file", "/plugins/Ess/config.yml")), &f)
	if f.Text != "a: 1\nимя: Лагерь\n" || f.Mark == "" {
		t.Error(f)
	}
	if b := get("file", "/server.jar"); !strings.Contains(b, "isn't text") {
		t.Error(b)
	}
	out := must(200, map[string]any{"op": "file.save", "path": "/plugins/Ess/config.yml", "text": "a: 2\n", "act": f.Mark})
	if fs()["/plugins/Ess/config.yml"] != "a: 2\n" {
		t.Error("not saved")
	}
	must(422, map[string]any{"op": "file.save", "path": "/plugins/Ess/config.yml", "text": "a: 3\n", "act": f.Mark}) // на сервере уже другое
	must(200, map[string]any{"op": "file.save", "path": "/plugins/Ess/config.yml", "text": "", "act": out["mark"]})
	must(422, map[string]any{"op": "file.save", "path": "/plugins/Ess/config.yml", "text": "new"}) // новый поверх старого
	must(200, map[string]any{"op": "file.save", "path": "/plugins/Ess/new.txt", "text": ""})
	must(200, map[string]any{"op": "file.folder", "path": "/plugins/Мои"})
	must(422, map[string]any{"op": "file.folder", "path": "/plugins/Мои"})
	must(200, map[string]any{"op": "file.rename", "path": "/plugins/Ess/new.txt", "text": "old.txt"})
	must(422, map[string]any{"op": "file.rename", "path": "/plugins/Ess/old.txt", "text": "config.yml"})
	must(422, map[string]any{"op": "file.rename", "path": "/plugins/Ess/old.txt", "text": "../../x"})
	must(200, map[string]any{"op": "file.remove", "path": "/plugins/Ess/old.txt"})
	must(422, map[string]any{"op": "file.remove", "path": "/plugins/Ess/old.txt"})
	must(422, map[string]any{"op": "file.remove", "path": "/"})
	if fs()["/plugins/Ess/old.txt"] != nil || fs()["/plugins/Ess/config.yml"] == nil {
		t.Error("removed the wrong file")
	}
	if u, _ := must(200, map[string]any{"op": "file.link", "path": "/plugins/Ess/config.yml"})["url"].(string); !strings.Contains(u, "/download/file?token=") {
		t.Error(u)
	}
	if u, _ := must(200, map[string]any{"op": "file.upload", "path": "/plugins/Мои"})["url"].(string); !strings.Contains(u, "&directory=%2Fplugins%2F") {
		t.Error(u)
	}
	// мир включён: его папку не трогаем, датапаки можно
	must(422, map[string]any{"op": "file.remove", "path": "/world"})
	s.camp.p.write(w.Panel, "/world/datapacks/a.txt", "x")
	must(200, map[string]any{"op": "file.remove", "path": "/world/datapacks/a.txt"})

	// server.properties: пиратский вход включить нельзя, правила меняются по одному
	json.Unmarshal([]byte(get("file", "/server.properties")), &f)
	must(422, map[string]any{"op": "file.save", "path": "/server.properties", "text": strings.Replace(f.Text, "online-mode=true", "online-mode=false", 1), "act": f.Mark})
	if b := get("rules", ""); !strings.Contains(b, `"difficulty":"hard"`) || strings.Contains(b, "online-mode") {
		t.Error(b)
	}
	must(200, map[string]any{"op": "world.rules", "rules": map[string]string{"difficulty": "easy"}})
	must(422, map[string]any{"op": "world.rules", "rules": map[string]string{"online-mode": "false"}})
	must(422, map[string]any{"op": "world.rules", "rules": map[string]string{"max-players": "9999"}})
	if p := fs()["/server.properties"].(string); !strings.Contains(p, "difficulty=easy") || !strings.Contains(p, "online-mode=true") {
		t.Error(p)
	}
	s.camp.p.rm(w.Panel, "/", "plugins")
}

func TestMust(t *testing.T) {
	srv := modrinth(t, map[string]*fakeMod{"patpat": {version: "1.3"}, "bliss": {kind: "shader", version: "3"}, "old": {missing: true}})
	defer srv.Close()
	dir := t.TempDir()
	s := &server{worldsFile: filepath.Join(dir, "none"), savedWorlds: savedWorldsPath(dir)}
	s.mods = newMods(dir, "")
	s.mods.api, s.mods.meta = srv.URL, srv.URL
	s.camp = newCamp(s, dir)
	w := campWorld{ID: "aa", Name: "Остров", Server: "node1.dev.khandev.xyz:25566"}
	if err := s.camp.change(func(l *[]space) error {
		*l = append(*l, space{ID: "bb", Name: "Друзья", All: true, Worlds: []campWorld{w}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	must := func() []mustOut { _, w := findWorld(s.camp.view(), "aa"); return s.mustOf(*w) }
	for _, bad := range []string{"bliss", "old", "nope"} {
		if s.camp.setMust(w, bad, "add") == nil || len(must()) != 0 {
			t.Error("accepted", bad)
		}
	}
	for range 2 {
		if err := s.camp.setMust(w, "patpat", "add"); err != nil {
			t.Fatal(err)
		}
	}
	if m := must(); len(m) != 1 || m[0].ID != "patpat" {
		t.Error(m)
	}
	if err := s.camp.needed("patpat"); err == nil || !strings.Contains(err.Error(), "Остров") {
		t.Error("can be taken back", err)
	}
	s.camp.setMust(w, "", "off")
	if len(must()) != 0 || !strings.Contains(fmt.Sprint(s.camp.mustPage(func() campWorld { _, w := findWorld(s.camp.view(), "aa"); return *w }())), "patpat") {
		t.Error("the switch")
	}
	s.camp.setMust(w, "", "on")
	if len(must()) != 1 {
		t.Error("back on")
	}
	s.camp.setMust(w, "patpat", "remove")
	if len(must()) != 0 || s.camp.needed("patpat") != nil {
		t.Error("removed")
	}
}

func TestPluginBuilds(t *testing.T) {
	builds := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/version") {
			if strings.Contains(r.URL.RawQuery, "game_versions") {
				t.Error("asked only for our version")
			}
			fmt.Fprint(w, "["+builds+"]")
			return
		}
		fmt.Fprint(w, `{"id":"AAAAAAAA","slug":"patpat","title":"PatPat"}`)
	}))
	defer srv.Close()
	old := pluginCDN
	pluginCDN = srv.URL
	defer func() { pluginCDN = old }()
	c := &camp{game: "26.4.1", s: &server{mods: &mods{api: srv.URL}}}
	b := func(id, kind, at, games string) string {
		return fmt.Sprintf(`{"id":"%s","version_type":"%s","date_published":"%s","game_versions":[%s],"files":[{"filename":"%s.jar","url":"%s/x","primary":true,"size":3,"hashes":{"sha512":"%0128d"}}]}`, id, kind, at, games, id, srv.URL, 1)
	}
	want := func(pick, id, upto string) {
		t.Helper()
		_, v, _, err := c.pluginFile("AAAAAAAA", pick, c.game)
		if err != nil || v.ID != id || newestGame(v) != upto {
			t.Error(pick, v.ID, newestGame(v), err)
		}
	}
	past := b("backport", "release", "2026-12-20", `"1.21.11"`) + "," + b("near", "release", "2026-02-01", `"1.16.5","26.2","26.10-rc-1"`) + "," + b("beta", "beta", "2026-03-01", `"26.1"`)
	builds = past
	want("", "near", "26.2")
	want("backport", "backport", "1.21.11")
	builds = past + "," + b("ours", "beta", "2026-01-01", `"26.4.1"`)
	want("", "ours", "26.4.1")
	if _, _, _, err := c.pluginFile("AAAAAAAA", "nope", c.game); err == nil {
		t.Error("a build of someone else")
	}
	builds = ""
	if _, _, _, err := c.pluginFile("AAAAAAAA", "", c.game); err == nil {
		t.Error("no builds")
	}
	if gameCmp("26.10", "26.9") <= 0 || gameCmp("26.4", "26.4.0") != 0 {
		t.Error("gameCmp")
	}
}
