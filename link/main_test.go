package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const uuid = "ffc8fdc9-5824-509e-8a57-c99b940fb996"

// fake - Ely.by и Drasl в одном лице, правила взяты из их исходников.
type fake struct {
	joined  map[string]string // serverId -> ник
	users   map[string]map[string]any
	created int
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	send := func(code int, v any) { w.WriteHeader(code); json.NewEncoder(w).Encode(v) }
	var b map[string]any
	json.NewDecoder(r.Body).Decode(&b)
	p := r.URL.Path
	if strings.HasPrefix(p, "/drasl/api/v3") && r.Header.Get("Authorization") != "Bearer ADMIN" {
		send(401, map[string]any{"message": "Unknown API token"})
		return
	}
	switch {
	case strings.HasSuffix(p, "/hasJoined"):
		id := r.URL.Query().Get("serverId")
		if f.joined[id] == "" || f.joined[id] != r.URL.Query().Get("username") {
			send(403, map[string]any{"error": "ForbiddenOperationException"})
			return
		}
		delete(f.joined, id)
		send(200, map[string]any{"id": strings.ReplaceAll(uuid, "-", ""), "name": r.URL.Query().Get("username")})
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
	f := &fake{joined: map[string]string{}, users: map[string]map[string]any{}}
	ext := httptest.NewServer(f)
	defer ext.Close()
	s := &server{drasl: ext.URL, ely: ext.URL, token: "ADMIN", invite: true, secret: []byte(strings.Repeat("s", 32)), issued: map[string]time.Time{}}
	srv := httptest.NewServer(s.routes())
	defer srv.Close()

	post := func(path string, v any) (int, string) {
		data, _ := json.Marshal(v)
		resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	start := func() string {
		_, b := post("/start", nil)
		var o struct{ ServerID string }
		json.Unmarshal([]byte(b), &o)
		return o.ServerID
	}
	try := func(name, invite string) (int, string) {
		id := start()
		f.joined[id] = name
		return post("/finish", map[string]any{"username": name, "serverId": id, "invite": invite})
	}

	// Без подтверждения от Ely.by, с чужим или повторным serverId хода нет.
	id := start()
	if c, b := post("/finish", map[string]any{"username": "alex", "serverId": id, "invite": "GOOD"}); c != 403 || !strings.Contains(b, "didn't confirm") {
		t.Error("unconfirmed", c, b)
	}
	f.joined[id] = "alex"
	if c, _ := post("/finish", map[string]any{"username": "alex", "serverId": id, "invite": "GOOD"}); c != 403 {
		t.Error("serverId reused", c)
	}
	f.joined["mine"] = "alex"
	if c, _ := post("/finish", map[string]any{"username": "alex", "serverId": "mine", "invite": "GOOD"}); c != 403 {
		t.Error("foreign serverId", c)
	}

	if c, b := try("alex", ""); c != 403 || !strings.Contains(b, `"needInvite":true`) {
		t.Error("no invite", c, b)
	}
	if c, b := try("alex", "BAD"); c != 403 || !strings.Contains(b, `"needInvite":true`) {
		t.Error("bad invite", c, b)
	}
	if c, b := try("busy", "GOOD"); c != 403 || !strings.Contains(b, "already taken") {
		t.Error("busy name", c, b)
	}
	if f.created != 0 {
		t.Fatal("created too early")
	}
	if c, b := try("alex", "https://mcauth.dev.khandev.xyz/web/registration?invite=GOOD"); c != 200 || !strings.Contains(b, "DRASL") {
		t.Fatal("create", c, b)
	}
	u := f.users[uuid]
	if u == nil || u["fallbackPlayer"] != uuid || u["username"] == "alex" || u["isAdmin"] != nil {
		t.Error("user", u)
	}
	if c, _ := try("alex", ""); c != 200 || f.created != 1 { // второй раз инвайт не нужен
		t.Error("second sign-in", c, f.created)
	}
	s.secret = []byte(strings.Repeat("n", 32))
	if c, _ := try("alex", ""); c != 200 {
		t.Error("after a new secret", c)
	}
	u["locked"] = true
	if c, _ := try("alex", ""); c != 403 {
		t.Error("locked", c)
	}
	u["locked"], u["username"] = false, "someone"
	if c, _ := try("alex", ""); c != 403 {
		t.Error("foreign camp account", c)
	}
	delete(f.users, uuid)
	s.invite = false
	if c, _ := try("alex", ""); c != 200 || f.created != 2 {
		t.Error("invites off", c, f.created)
	}
	s.token = "WRONG"
	if c, b := try("alex", ""); c != 502 || strings.Contains(b, "token") {
		t.Error("bad token", c, b)
	}
}
