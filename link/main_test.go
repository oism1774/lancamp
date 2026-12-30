package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const uuid = "ffc8fdc9-5824-509e-8a57-c99b940fb996"

// fake - Ely.by и Drasl в одном лице, правила взяты из их исходников.
type fake struct {
	name    string // кто вошёл на Ely.by
	users   map[string]map[string]any
	created int
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	send := func(code int, v any) { w.WriteHeader(code); json.NewEncoder(w).Encode(v) }
	var b map[string]any
	raw, _ := io.ReadAll(r.Body)
	json.Unmarshal(raw, &b)
	form, _ := url.ParseQuery(string(raw))
	p := r.URL.Path
	if strings.HasPrefix(p, "/drasl/api/v3") && r.Header.Get("Authorization") != "Bearer ADMIN" {
		send(401, map[string]any{"message": "Unknown API token"})
		return
	}
	switch {
	case p == "/api/oauth2/v1/token":
		if form.Get("client_secret") != "ELYSECRET" || form.Get("code") != "elycode" || form.Get("redirect_uri") != "https://camp/callback" {
			send(400, map[string]any{"error": "invalid_grant"})
			return
		}
		send(200, map[string]any{"access_token": "ELY", "token_type": "Bearer"})
	case p == "/api/account/v1/info":
		if r.Header.Get("Authorization") != "Bearer ELY" {
			send(401, map[string]any{})
			return
		}
		send(200, map[string]any{"id": 1, "uuid": uuid, "username": f.name})
	case strings.HasPrefix(p, "/drasl/api/v3/players/"):
		if u, ok := f.users[strings.TrimPrefix(p, "/drasl/api/v3/players/")]; ok {
			send(200, map[string]any{"name": u["playerName"], "userUuid": "U"})
			return
		}
		send(404, map[string]any{"message": "Player not found."})
	case p == "/drasl/api/v3/users" && r.Method == "POST":
		if c, ok := b["inviteCode"]; ok && c != "GOOD" {
			send(400, map[string]any{"message": "Invite not found."})
			return
		}
		if b["playerName"] == "busy" {
			send(400, map[string]any{"message": "That player name is taken."})
			return
		}
		f.created++
		f.users[b["chosenUuid"].(string)] = b
		send(200, map[string]any{})
	case p == "/drasl/api/v3/users/U" && r.Method == "PATCH":
		f.users[uuid]["password"] = b["password"]
		send(200, map[string]any{})
	case p == "/drasl/api/v3/users/U":
		send(200, map[string]any{"username": f.users[uuid]["username"], "isLocked": f.users[uuid]["locked"] == true})
	case p == "/authlib-injector/authserver/authenticate":
		for id, u := range f.users {
			if u["playerName"] == b["username"] && u["password"] == b["password"] {
				send(200, map[string]any{"accessToken": "DRASL", "clientToken": b["clientToken"], "selectedProfile": map[string]any{"id": id, "name": b["username"]}})
				return
			}
		}
		send(401, map[string]any{"error": "ForbiddenOperationException"})
	default:
		send(500, nil)
	}
}

func TestLink(t *testing.T) {
	f := &fake{users: map[string]map[string]any{}}
	ext := httptest.NewServer(f)
	defer ext.Close()
	s := &server{drasl: ext.URL, ely: ext.URL, elyClient: "camp", elySecret: "ELYSECRET", public: "https://camp",
		token: "ADMIN", secret: []byte(strings.Repeat("s", 32)), invite: true, items: map[string]item{}}
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	verifier := "verifier"
	sum := sha256.Sum256([]byte(verifier))
	local := strings.Repeat("a", 32)
	begin := "/login?port=5000&path=" + local + "&challenge=" + hex.EncodeToString(sum[:])

	get := func(path string) (int, *url.URL, string) {
		resp, err := browser.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		loc, _ := url.Parse(resp.Header.Get("Location"))
		return resp.StatusCode, loc, string(b)
	}
	state := func() string {
		c, loc, _ := get(begin)
		if c != 302 || loc.Path != "/oauth2/v1" || loc.Query().Get("redirect_uri") != "https://camp/callback" {
			t.Fatal("login", c, loc)
		}
		return loc.Query().Get("state")
	}
	// Возвращает, с чем браузер вернулся в программу, и страницу, если не вернулся.
	try := func(name string) (url.Values, string) {
		f.name = name
		_, loc, body := get("/callback?code=elycode&state=" + state())
		if loc.Host != "" && (loc.Host != "127.0.0.1:5000" || loc.Path != "/"+local) {
			t.Fatal("went to", loc)
		}
		return loc.Query(), body
	}
	redeem := func(code, verifier string) (int, string) {
		body, _ := json.Marshal(map[string]string{"code": code, "verifier": verifier})
		resp, err := http.Post(srv.URL+"/redeem", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	for _, q := range []string{"", "?port=80&path=" + local, "?port=5000&path=@evil.com&challenge=" + strings.Repeat("a", 64)} {
		if c, _, _ := get("/login" + q); c != 400 {
			t.Error("accepted", q)
		}
	}
	if c, _, _ := get("/callback?code=elycode&state=foreign"); c != 403 {
		t.Error("foreign state")
	}
	st := state()
	if _, loc, _ := get("/callback?error=access_denied&state=" + st); !strings.Contains(loc.Query().Get("error"), "cancelled") {
		t.Error("cancel", loc)
	}
	for i := range st { // ни один байт подписанного входа не подменить
		bad := []byte(st)
		if bad[i] = 'A'; st[i] == 'A' {
			bad[i] = 'Q'
		}
		if c, _, _ := get("/callback?code=elycode&state=" + string(bad)); c != 403 && i < len(st)-1 {
			t.Error("changed state", i)
		}
	}
	old := s.seal(item{port: 5000, path: local, challenge: hex.EncodeToString(sum[:])}, time.Now().Add(-time.Second))
	if c, _, _ := get("/callback?code=elycode&state=" + old); c != 403 {
		t.Error("expired state")
	}
	for range 6000 { // сколько ни начинай входов, друзьям это не мешает
		state()
	}

	// Приглашение: страница с формой, неверный код, верный код.
	idRe := regexp.MustCompile(`name="id" value="([0-9a-f]+)"`)
	_, body := try("alex")
	invite := func(code string) (*http.Response, string) {
		m := idRe.FindStringSubmatch(body)
		if m == nil {
			t.Fatal("no invite form", body)
		}
		resp, err := browser.PostForm(srv.URL+"/invite", url.Values{"id": {m[1]}, "invite": {code}})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	if _, body = invite("BAD"); !strings.Contains(body, "already used") || f.created != 0 {
		t.Fatal("bad invite", body)
	}
	resp, _ := invite("https://mcauth.dev.khandev.xyz/web/registration?invite=GOOD")
	loc, _ := url.Parse(resp.Header.Get("Location"))
	code := loc.Query().Get("code")
	if code == "" || f.created != 1 {
		t.Fatal("good invite", loc)
	}
	u := f.users[uuid]
	if u["fallbackPlayer"] != uuid || u["username"] == "alex" || u["isAdmin"] != nil {
		t.Error("user", u)
	}
	if c, b := redeem(code, verifier); c != 200 || !strings.Contains(b, "DRASL") {
		t.Error("redeem", c, b)
	}
	if c, _ := redeem(code, verifier); c != 403 {
		t.Error("code reused")
	}
	q, _ := try("alex") // второй раз приглашение не нужно
	if c, _ := redeem(q.Get("code"), "stolen"); c != 403 || f.created != 1 {
		t.Error("wrong verifier")
	}

	s.secret = []byte(strings.Repeat("n", 32))
	if q, _ := try("alex"); q.Get("code") == "" {
		t.Error("after a new secret", q)
	}
	u["locked"] = true
	if q, _ := try("alex"); !strings.Contains(q.Get("error"), "blocked") {
		t.Error("locked", q)
	}
	u["locked"], u["username"] = false, "someone"
	if q, _ := try("alex"); !strings.Contains(q.Get("error"), "already belongs") {
		t.Error("foreign camp account", q)
	}
	delete(f.users, uuid)
	s.invite = false
	if q, _ := try("busy"); !strings.Contains(q.Get("error"), "already taken") {
		t.Error("busy name", q)
	}
	if q, _ := try("alex"); q.Get("code") == "" || f.created != 2 {
		t.Error("invites off", q)
	}
	s.elySecret = "WRONG"
	if q, _ := try("alex"); !strings.Contains(q.Get("error"), "can't sign you in") {
		t.Error("bad ely secret", q)
	}
}
