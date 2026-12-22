package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/md5"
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
	k := func(p string) string { return filepath.Join(a.kit, p) }

	store.data = targz(map[string]string{"LANCamp/FreesmLauncher": "v1", "LANCamp/a.cfg": "a1", "LANCamp/keep.cfg": "k1", "LANCamp/mods/old.jar": "m",
		"LANCamp/accounts.json": "STOLEN", "LANCamp/lancamp": "oldapp", "LANCamp/bin/l": "->../a.cfg"})
	store.cut = 50 // первая попытка оборвётся
	sync()
	if store.gets != 2 {
		t.Error("expected a resumed download, gets =", store.gets)
	}
	if !a.installed() || read(t, k("bin/l")) != "a1" {
		t.Fatal("not installed")
	}
	if read(t, k("accounts.json")) != "" || read(t, k("lancamp")) != "" {
		t.Error("accounts.json or the old app came from the archive")
	}

	os.WriteFile(k("accounts.json"), []byte("MINE"), 0o600)
	os.WriteFile(k("keep.cfg"), []byte("edited"), 0o600)
	os.WriteFile(k("a.cfg"), []byte("edited"), 0o600)
	os.MkdirAll(k("saves"), 0o755)
	os.WriteFile(k("saves/w"), []byte("world"), 0o600)
	store.data = targz(map[string]string{"LANCamp/FreesmLauncher": "v2", "LANCamp/a.cfg": "a2", "LANCamp/keep.cfg": "k1", "LANCamp/mods/new.jar": "m2"})
	sync()
	for p, want := range map[string]string{"FreesmLauncher": "v2", "a.cfg": "a2", "keep.cfg": "edited", "mods/new.jar": "m2", "mods/old.jar": "", "accounts.json": "MINE", "saves/w": "world"} {
		if got := read(t, k(p)); got != want {
			t.Errorf("%s = %q, want %q", p, got, want)
		}
	}

	// Битый архив и пропавший S3 не ломают установленное.
	good := loadState(a.dir).KitETag
	store.data = store.data[:len(store.data)-20]
	r, _ := head(kitName, time.Second)
	if a.installKit(r, "x") == nil {
		t.Error("broken archive accepted")
	}
	if loadState(a.dir).KitETag != good || read(t, k("FreesmLauncher")) != "v2" {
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

	ely := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		switch b["password"] {
		case "good":
			w.WriteHeader(401)
			w.Write([]byte(`{"error":"ForbiddenOperationException","errorMessage":"Account protected with two factor auth."}`))
		case "good:123456":
			json.NewEncoder(w).Encode(map[string]any{"accessToken": "ELYTOK", "clientToken": b["clientToken"], "selectedProfile": map[string]any{"id": "def", "name": "alex"}})
		default:
			w.WriteHeader(401)
			w.Write([]byte(`{"errorMessage":"Invalid credentials. Invalid email or password."}`))
		}
	}))
	defer ely.Close()
	elyURL = ely.URL
	linkURL = ely.URL + "/off" // сервиса нет: сохраняется сам вход Ely.by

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
	if _, b := do("/secret/signin", srv.URL, "", `{"username":"r","password":"good","ely":true}`); !strings.Contains(b, `"needCode":true`) || player(a.kit) != "khan" {
		t.Error("ely 2fa:", b)
	}
	if _, b := do("/secret/signin", srv.URL, "", `{"username":"r","password":"good","code":"000000","ely":true}`); !strings.Contains(b, "Wrong nickname or password") {
		t.Error("ely wrong code:", b)
	}
	if _, b := do("/secret/signin", srv.URL, "", `{"username":"r","password":"good","code":"123456","ely":true}`); b != "{}\n" || player(a.kit) != "alex" {
		t.Error("ely sign in:", b)
	}
	if acc = readAccounts(a.kit); len(acc) != 2 || acc[1]["auth-url"] != elyURL || acc[1]["active"] != true {
		t.Error("ely replaces the camp account", acc)
	}
	if signOut(a.kit); player(a.kit) != "" || len(readAccounts(a.kit)) != 1 {
		t.Error("sign out")
	}
}

func TestLinkEly(t *testing.T) {
	joined := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		json.NewDecoder(r.Body).Decode(&b)
		out := map[string]any{}
		switch r.URL.Path {
		case "/start":
			out["serverId"] = "S"
		case "/sessionserver/session/minecraft/join":
			joined = b["serverId"] + b["accessToken"]
			w.WriteHeader(204)
			return
		case "/finish":
			if b["accessToken"] != "" || joined != "SELYTOK" || b["invite"] != "CODE" {
				w.WriteHeader(403)
				out = map[string]any{"error": "Invite-only.", "needInvite": true}
				break
			}
			out = map[string]any{"accessToken": "DRASL", "clientToken": "C", "selectedProfile": map[string]any{"id": "def", "name": "alex"}}
		}
		json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	elyURL, linkURL, authURL = srv.URL, srv.URL, "http://drasl"
	a := newApp(t.TempDir())
	os.MkdirAll(a.kit, 0o755)
	ely := &session{root: elyURL, AccessToken: "ELYTOK"}
	ely.Profile.ID, ely.Profile.Name = "def", "alex"

	w := httptest.NewRecorder()
	a.finishSignIn(w, ely, nil, "")
	if !strings.Contains(w.Body.String(), `"needInvite":true`) || a.pending == nil || player(a.kit) != "" {
		t.Fatal("invite step", w.Body)
	}
	w = httptest.NewRecorder()
	a.finishSignIn(w, a.pending, nil, " CODE ")
	acc := readAccounts(a.kit)
	if a.pending != nil || len(acc) != 1 || acc[0]["auth-url"] != "http://drasl" || player(a.kit) != "alex" {
		t.Fatal("linked account", w.Body, acc)
	}
}
