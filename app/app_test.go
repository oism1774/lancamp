package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, s := range []string{"lancamp://join?server=node1.dev.khandev.xyz&instance=LANCamp", "lancamp://join/?server=node1.dev.khandev.xyz:25565"} {
		if _, err := parse(s); err != nil {
			t.Error(s, err)
		}
	}
	for _, s := range []string{"lancamp://join?server=evil.com", "lancamp://join?server=a.khandev.xyz.evil.com", "lancamp://join?server=a.khandev.xyz&instance=a%20--offline", "lancamp://play?server=a.khandev.xyz", "lancamp://join?server=a.khandev.xyz%0A--x"} {
		if _, err := parse(s); err == nil {
			t.Error("accepted", s)
		}
	}
}

func targz(files map[string]string) []byte {
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	w := tar.NewWriter(g)
	for n, c := range files {
		h := &tar.Header{Name: n, Mode: 0o755, Size: int64(len(c)), Typeflag: tar.TypeReg}
		if l, ok := strings.CutPrefix(c, "->"); ok {
			h.Typeflag, h.Linkname, h.Size, c = tar.TypeSymlink, l, 0, ""
		}
		w.WriteHeader(h)
		w.Write([]byte(c))
	}
	w.Close()
	g.Close()
	return b.Bytes()
}

// kitArchive - набор в том виде, в каком его ждёт эта система: tar.gz или zip.
func kitArchive(files map[string]string) []byte {
	if runtime.GOOS != "windows" {
		return targz(files)
	}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, c := range files {
		if !strings.HasPrefix(c, "->") { // ссылок в наборе для Windows нет
			f, _ := w.Create(n)
			f.Write([]byte(c))
		}
	}
	w.Close()
	return b.Bytes()
}

// s3 - подменный S3: отдаёт data, умеет Range, If-Match и обрыв на середине.
type s3 struct {
	data []byte
	cut  int
	down bool
	gets int
}

func (s *s3) etag() string { m := md5.Sum(s.data); return `"` + hex.EncodeToString(m[:]) + `"` }
func (s *s3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.down {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("ETag", s.etag())
	if r.Method == "GET" {
		s.gets++
		if s.cut > 0 {
			w.Header().Set("Content-Length", "99999")
			w.Write(s.data[:s.cut])
			s.cut = 0
			return
		}
	}
	http.ServeContent(w, r, "", time.Now(), bytes.NewReader(s.data))
}

func read(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func TestInstallAndUpdate(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	retryPause = time.Millisecond
	store := &s3{}
	srv := httptest.NewServer(store)
	defer srv.Close()
	filesURL = srv.URL
	a := newApp(filepath.Join(t.TempDir(), "lancamp"))
	os.MkdirAll(a.dir, 0o755)
	sync := func() {
		t.Helper()
		r, err := head(kitName, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.installKit(r, "x"); err != nil {
			t.Fatal(err)
		}
	}
	exe, old := "FreesmLauncher", "lancamp"
	if runtime.GOOS == "windows" {
		exe, old = "freesmlauncher.exe", "lancamp.exe"
	}
	k := func(p string) string { return filepath.Join(a.kit, p) }

	store.data = kitArchive(map[string]string{"LANCamp/" + exe: "v1", "LANCamp/a.cfg": "a1", "LANCamp/keep.cfg": "k1", "LANCamp/mods/old.jar": "m",
		"LANCamp/accounts.json": "STOLEN", "LANCamp/" + old: "oldapp", "LANCamp/bin/l": "->../a.cfg"})
	store.cut = 50 // первая попытка оборвётся
	sync()
	if store.gets != 2 {
		t.Error("expected a resumed download, gets =", store.gets)
	}
	if !a.installed() || runtime.GOOS != "windows" && read(t, k("bin/l")) != "a1" {
		t.Fatal("not installed")
	}
	if read(t, k("accounts.json")) != "" || read(t, k(old)) != "" {
		t.Error("accounts.json or the old app came from the archive")
	}

	os.WriteFile(k("accounts.json"), []byte("MINE"), 0o600)
	os.WriteFile(k("keep.cfg"), []byte("edited"), 0o600)
	os.WriteFile(k("a.cfg"), []byte("edited"), 0o600)
	os.MkdirAll(k("saves"), 0o755)
	os.WriteFile(k("saves/w"), []byte("world"), 0o600)
	store.data = kitArchive(map[string]string{"LANCamp/" + exe: "v2", "LANCamp/a.cfg": "a2", "LANCamp/keep.cfg": "k1", "LANCamp/mods/new.jar": "m2"})
	sync()
	for p, want := range map[string]string{exe: "v2", "a.cfg": "a2", "keep.cfg": "edited", "mods/new.jar": "m2", "mods/old.jar": "", "accounts.json": "MINE", "saves/w": "world"} {
		if got := read(t, k(p)); got != want {
			t.Errorf("%s = %q, want %q", p, got, want)
		}
	}

	// Вышло новое, пока LANCamp открыт: говорим, но сами ничего не трогаем.
	a.lookForUpdate()
	if a.fresh != nil {
		t.Errorf("nothing new, but %+v", a.fresh)
	}
	now := store.data
	store.data = append(slices.Clone(now), 0)
	a.lookForUpdate()
	if a.fresh == nil || read(t, k(exe)) != "v2" {
		t.Errorf("missed the update: %+v", a.fresh)
	}
	store.down = true
	a.lookForUpdate()
	if a.fresh == nil {
		t.Error("forgot the update when the internet went away")
	}
	store.down, store.data = false, now
	a.lookForUpdate()
	if a.fresh != nil {
		t.Error("still offers what is already here")
	}

	// Битый архив и пропавший S3 не ломают установленное.
	good := loadState(a.dir).KitETag
	store.data = store.data[:len(store.data)-20]
	r, _ := head(kitName, time.Second)
	if a.installKit(r, "x") == nil {
		t.Error("broken archive accepted")
	}
	if loadState(a.dir).KitETag != good || read(t, k(exe)) != "v2" {
		t.Error("broken archive damaged the install")
	}
	store.down = true
	if a.readyToPlay() {
		t.Error("ready without a sign-in")
	}
	os.WriteFile(k("accounts.json"), []byte(`{"accounts":[{"auth-url":"`+authURL+`","ygg":{"token":"T"},"profile":{"name":"khan"}}]}`), 0o600)
	if !a.readyToPlay() {
		t.Error("must play when S3 is down")
	}
	if left, _ := os.ReadDir(a.dir); len(left) != 2 { // kit и state.json
		t.Error("leftovers", left)
	}
}

func TestUnsafeArchives(t *testing.T) {
	for _, files := range []map[string]string{{"../x": "1"}, {"/etc/x": "1"}, {"a/l": "->../../x"}, {"l": "->/etc/passwd"}} {
		p := filepath.Join(t.TempDir(), "a.tar.gz")
		os.WriteFile(p, targz(files), 0o600)
		dst := t.TempDir()
		if _, err := unpack(p, dst, func(_, _ int64) {}); err == nil {
			t.Error("accepted", files)
		}
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, _ := z.Create(`..\x`)
	f.Write([]byte("1"))
	z.Close()
	p := filepath.Join(t.TempDir(), "a.zip")
	os.WriteFile(p, b.Bytes(), 0o600)
	if _, err := unpack(p, t.TempDir(), func(_, _ int64) {}); err == nil {
		t.Error("accepted zip slip")
	}
}

func TestETag(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 12<<16) // 12 МБ
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, data, 0o600)
	one := md5.Sum(data)
	a, b := md5.Sum(data[:8<<20]), md5.Sum(data[8<<20:])
	two := md5.Sum(append(a[:], b[:]...))
	if !etagMatches(p, `"`+hex.EncodeToString(one[:])+`"`) || !etagMatches(p, `"`+hex.EncodeToString(two[:])+`-2"`) {
		t.Error("etag not recognised")
	}
	if etagMatches(p, `"`+hex.EncodeToString(two[:])+`"`) {
		t.Error("wrong etag accepted")
	}
}

func TestPage(t *testing.T) {
	drasl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		if r.URL.Path != "/authserver/authenticate" || b["password"] != "good" {
			w.WriteHeader(403)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"accessToken": "TOK", "clientToken": b["clientToken"], "selectedProfile": map[string]any{"id": "abc", "name": "khan"}})
	}))
	defer drasl.Close()
	authURL = drasl.URL

	a := newApp(t.TempDir())
	os.MkdirAll(a.kit, 0o755)
	os.WriteFile(filepath.Join(a.kit, "accounts.json"), []byte(`{"formatVersion":3,"accounts":[{"type":"Elyby","active":true},{"type":"Custom","auth-url":"`+authURL+`","ygg":{"token":""}}]}`), 0o600)
	srv := httptest.NewUnstartedServer(nil)
	addr := srv.Listener.Addr().String()
	srv.Config.Handler = a.handler(addr, "/secret")
	srv.Start()
	defer srv.Close()

	do := func(path, origin, host, body string) (int, string) {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		if host != "" {
			req.Host = host
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var b bytes.Buffer
		b.ReadFrom(resp.Body)
		return resp.StatusCode, b.String()
	}
	setLang("en")
	defer setLang("")
	good, bad := `{"username":"khan","password":"good"}`, `{"username":"khan","password":"bad"}`
	for _, c := range [][3]string{{"/other/signin", srv.URL, ""}, {"/secret/signin", "https://evil.com", ""}, {"/secret/signin", srv.URL, "evil.com"}} {
		if code, _ := do(c[0], c[1], c[2], good); code != 404 {
			t.Error("accepted", c)
		}
	}
	if _, b := do("/secret/signin", srv.URL, "", bad); !strings.Contains(b, "Wrong nickname or password") || player(a.kit) != "" {
		t.Error("wrong password:", b)
	}
	if _, b := do("/secret/signin", srv.URL, "", good); b != "{}\n" || player(a.kit) != "khan" {
		t.Error("sign in:", b)
	}
	acc := readAccounts(a.kit)
	if len(acc) != 2 || acc[0]["type"] != "Elyby" || acc[0]["active"] != nil || acc[1]["active"] != true {
		t.Error("accounts", acc)
	}
	if signOut(a.kit); player(a.kit) != "" || len(readAccounts(a.kit)) != 1 {
		t.Error("sign out")
	}
}

func TestEly(t *testing.T) {
	setLang("en")
	defer setLang("")
	challenge := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		json.NewDecoder(r.Body).Decode(&b)
		sum := sha256.Sum256([]byte(b["verifier"]))
		if r.URL.Path != "/redeem" || b["code"] != "CODE" || hex.EncodeToString(sum[:]) != challenge {
			w.WriteHeader(403)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"accessToken": "DRASL", "clientToken": "C", "selectedProfile": map[string]any{"id": "def", "name": "alex"}})
	}))
	defer srv.Close()
	linkURL = srv.URL
	a := newApp(t.TempDir())
	os.MkdirAll(a.kit, 0o755)
	h := a.handler("127.0.0.1:5000", "/secret")
	get := func(target, host string) (int, string) {
		r := httptest.NewRequest("GET", target, nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	begin := func() string {
		a.ely = &elyLogin{path: randomHex(16), verifier: randomHex(32)}
		sum := sha256.Sum256([]byte(a.ely.verifier))
		challenge = hex.EncodeToString(sum[:])
		return "/" + a.ely.path
	}

	if c, _ := get("/x?code=CODE", "127.0.0.1:5000"); c != 404 { // вход не начинали
		t.Error("no login in progress", c)
	}
	p := begin()
	if c, _ := get(p+"?code=CODE", "evil.com"); c != 404 {
		t.Error("foreign host", c)
	}
	if _, b := get(p+"?error=%3Cb%3Ebad", "127.0.0.1:5000"); strings.Contains(b, "<b>bad") || a.v.Screen != "signin" || a.v.Text != "<b>bad" {
		t.Error("error page", b, a.v)
	}
	if c, _ := get(p+"?code=CODE", "127.0.0.1:5000"); c != 404 || player(a.kit) != "" {
		t.Error("address reused", c)
	}
	if _, b := get(begin()+"?code=WRONG", "127.0.0.1:5000"); player(a.kit) != "" || !strings.Contains(b, "didn&#39;t work") {
		t.Error("wrong code", b)
	}
	if _, b := get(begin()+"?code=CODE", "127.0.0.1:5000"); player(a.kit) != "alex" || !strings.Contains(b, "in, alex") {
		t.Error("sign in", b)
	}
}

// Картинки и данные браузер не должен открыть как страницу с нашими правами.
func TestHeaders(t *testing.T) {
	a := newApp(t.TempDir())
	h := a.handler("127.0.0.1:1", "/secret")
	get := func(path, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1:1"+path, nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if c := get("/secret/ui/logo.svg", "").Header().Get("Content-Security-Policy"); !strings.Contains(c, "sandbox") {
		t.Error("picture", c)
	}
	if c := get("/secret/", "").Header().Get("Content-Security-Policy"); strings.Contains(c, "sandbox") || !strings.Contains(c, "nonce-") {
		t.Error("page", c)
	}
	if w := get("/secret/state", "https://evil.com"); w.Code != 404 {
		t.Error("foreign origin", w.Code)
	}
}

func camper(id, name string) *session {
	s := &session{AccessToken: "TOKEN", ClientToken: "C"}
	s.Profile.ID, s.Profile.Name = id, name
	return s
}

func TestSpaces(t *testing.T) {
	status, spaces := 502, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/spaces" || r.Header.Get("Authorization") != "Bearer TOKEN" {
			t.Error("request", r.URL, r.Header.Get("Authorization"))
		}
		w.WriteHeader(status)
		w.Write([]byte(spaces))
	}))
	defer srv.Close()
	linkURL = srv.URL
	dir, kit := t.TempDir(), t.TempDir()
	if err := saveAccount(kit, camper("1", "khan")); err != nil {
		t.Fatal(err)
	}
	names := func() string {
		out := ""
		for _, s := range loadSpaces(dir, kit) {
			out += s.Name + ":"
			for _, w := range s.Worlds {
				out += w.Name + ","
			}
		}
		return out
	}
	if got := names(); got != "LANCamp:LANCamp," {
		t.Error("default", got)
	}
	status = 200
	spaces = `{"spaces":[{"id":"a","name":"Друзья","color":2,"members":["khan"],"worlds":[{"name":"Sylvia","server":"node1.dev.khandev.xyz:25566"},{"name":"Evil","server":"evil.com"}]},{"id":"b","name":"Работа","worlds":[]}]}`
	if got := names(); got != "Друзья:Sylvia,Работа:" {
		t.Error("spaces", got)
	}
	for _, status = range []int{502, 403} { // службы нет или вход устарел
		if got := names(); got != "Друзья:Sylvia,Работа:" {
			t.Error("cache", status, got)
		}
	}
	if err := saveAccount(kit, camper("2", "other")); err != nil {
		t.Fatal(err)
	}
	if got := names(); strings.Contains(got, "Друзья") {
		t.Error("another player sees the cached spaces", got)
	}
}

func TestSettings(t *testing.T) {
	kit := t.TempDir()
	file := filepath.Join(kit, "instances", defaultInstance, "instance.cfg")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("[General]\r\nname=LANCamp\r\nMaxMemAlloc=4096\r\nOverrideMemory=false\r\nLaunchMaximized=false\r\n\r\n[UI]\r\nMaxMemAlloc=1\r\n"), 0o644)
	if err := applySettings(kit, settings{Memory: 6144}); err != nil {
		t.Fatal(err)
	}
	want := "[General]\r\nname=LANCamp\r\nMaxMemAlloc=6144\r\nOverrideMemory=true\r\nLaunchMaximized=false\r\nOverrideWindow=false\n\r\n[UI]\r\nMaxMemAlloc=1\r\n"
	if got := read(t, file); got != want {
		t.Errorf("%q", got)
	}
	applySettings(kit, settings{}) // Auto: память снова решает лаунчер
	if got := read(t, file); !strings.Contains(got, "OverrideMemory=false") || strings.Contains(got, "MaxMemAlloc=4096") {
		t.Errorf("%q", got)
	}
	jar := filepath.Join(gameRoot(kit), "mods", "DistantHorizons-3.1-fabric.jar")
	os.MkdirAll(filepath.Dir(jar), 0o755)
	os.WriteFile(jar, nil, 0o644)
	applySettings(kit, settings{})
	applySettings(kit, settings{}) // второй раз ничего не добавляет
	if got := read(t, file); strings.Count(got, "JvmArgs=-XX:+UseZGC") != 1 || !strings.Contains(got, "OverrideJavaArgs=true") {
		t.Errorf("%q", got)
	}
	os.Remove(jar)
	applySettings(kit, settings{})
	if got := read(t, file); strings.Contains(got, "ZGC") || !strings.Contains(got, "OverrideJavaArgs=false") {
		t.Errorf("%q", got)
	}
	for _, c := range []struct {
		args    string
		on, far bool
		want    string
		wantOn  bool
	}{{"-Da=1", true, true, "-Da=1 " + calmGC, true}, {"-Da=1 " + calmGC, true, false, "-Da=1", true}, {"-XX:+UseSerialGC", true, true, "-XX:+UseSerialGC", true}, {"-Da=1", false, true, calmGC, true}, {"-Da=1", false, false, "-Da=1", false}} {
		if got, on := javaArgs(c.args, c.on, c.far); got != c.want || on != c.wantOn {
			t.Errorf("%+v: %q %v", c, got, on)
		}
	}
	if m := maxMemory(); m < 2048 || m > 16384 || m%1024 != 0 {
		t.Error("max memory", m)
	}
}

func TestPingRejectsGarbage(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler()) // отвечает, но не по протоколу Minecraft
	defer srv.Close()
	if st, err := ping(strings.TrimPrefix(srv.URL, "http://")); err == nil || st.Online {
		t.Error("garbage accepted", st)
	}
}

func TestSkinCheck(t *testing.T) {
	if err := uploadSkin(t.TempDir(), []byte("GIF89a"), false); err == nil || !strings.Contains(err.Error(), "PNG") {
		t.Error(err)
	}
}

// Каждый текст, который видит человек, должен быть в словаре.
func TestTranslated(t *testing.T) {
	defer setLang("")
	setLang("ru")
	for in, want := range map[string]string{
		"Wrong nickname or password.":                                                       "Неверный ник или пароль.",
		"The camp's files are not available (503). Try again later.":                        "Файлы лагеря сейчас недоступны (503). Попробуй позже.",
		"This LANCamp link doesn't work: it is broken":                                      "Эта ссылка LANCamp не работает: она испорчена",
		"Can't unpack LANCamp: disk full. Check the free space on your disk and try again.": "Не получилось распаковать LANCamp: disk full. Проверь, есть ли место на диске, и попробуй ещё раз.",
		"Minecraft can't use the nickname Вася. Change it on account.ely.by to 3-16 English letters, digits or _, then sign in again.": "Minecraft не примет ник Вася. Поменяй его на account.ely.by: от 3 до 16 знаков, английские буквы, цифры и _. Потом войди ещё раз.",
		"something unknown": "something unknown",
	} {
		if got := tr(in); got != want {
			t.Errorf("%q -> %q", in, got)
		}
	}
	check := func(where, s string) {
		if _, ok := russian[s]; !ok {
			t.Errorf("%s: no translation for %q", where, s)
		}
	}
	quoted := regexp.MustCompile(`"([^"\n]*)"`)
	for _, m := range regexp.MustCompile(`[ (=>,!.]t\((?:[^()"]*(?:\([^()]*\))?[^()"]*)?"[^\n]*`).FindAllString(pageHTML, -1) {
		for _, q := range quoted.FindAllStringSubmatch(m, -1) {
			if regexp.MustCompile(`^[A-Z].*[A-Za-z]{2}`).MatchString(q[1]) && !strings.HasPrefix(q[1], "GET") && q[1] != "X-Model" && q[1] != "Enter" {
				check("page", q[1])
			}
		}
	}
	body := pageHTML[strings.Index(pageHTML, "<body>"):strings.Index(pageHTML, "<script")]
	for _, m := range regexp.MustCompile(`>([^<>]*[A-Za-z]{2}[^<>]*)<`).FindAllStringSubmatch(body, -1) {
		if s := strings.TrimSpace(strings.ReplaceAll(m[1], "&amp;", "&")); !map[string]bool{"LAN": true, "CAMP": true, "LANCAMP": true, "MINECRAFT": true, "RU": true, "EN": true}[s] {
			check("markup", s)
		}
	}
	for _, f := range []string{"app.go", "account.go", "link.go", "main.go", "kit.go", "skin.go", "worlds.go", "browse.go", "send.go", "must.go", "windows.go", "linux.go", "setup.go", "setup_windows.go"} {
		for _, q := range regexp.MustCompile(`"([A-Z][a-z'.]*,? [^"]*|LANCamp [^"]*|[A-Z][^"]* [^"]*[.:?] ?)"`).FindAllStringSubmatch(read(t, f), -1) {
			s := q[1]
			for i := 0; regexp.MustCompile(`%[dws]`).MatchString(s); i++ {
				s = strings.Replace(s, regexp.MustCompile(`%[dws]`).FindString(s), "{"+string(rune('0'+i))+"}", 1)
			}
			if strings.HasSuffix(s, ": ") || strings.HasSuffix(s, ", ") {
				s += "{0}"
			}
			if s != "URL Protocol" && s != "LANCamp Setup" && s != "Bearer {0}" && s != "Bearer " {
				check(f, s)
			}
		}
	}
}
