package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdmin(t *testing.T) {
	const id = "6aae9e9b000000000000000000000001"
	locked := false
	drasl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		send := func(v any) { json.NewEncoder(w).Encode(v) }
		switch p := r.URL.Path; {
		case strings.HasSuffix(p, "/minecraft/profile"):
			switch r.Header.Get("Authorization") {
			case "Bearer boss":
				send(map[string]string{"id": id, "name": "orinlever"})
			case "Bearer guest":
				send(map[string]string{"id": strings.Replace(id, "1", "2", 1), "name": "guest"})
			default:
				w.WriteHeader(401)
			}
		case p == "/drasl/api/v3/players":
			send([]map[string]string{{"name": "zed"}, {"name": "Anna"}})
		case strings.HasSuffix(p, "000000000001"):
			send(map[string]string{"userUuid": "boss"})
		case strings.HasPrefix(p, "/drasl/api/v3/players/"):
			send(map[string]string{"userUuid": "guest"})
		case strings.HasSuffix(p, "/users/boss"):
			send(map[string]bool{"isAdmin": true, "isLocked": locked})
		default:
			send(map[string]bool{"isAdmin": false})
		}
	}))
	defer drasl.Close()
	dir := t.TempDir()
	etc := filepath.Join(dir, "etc.txt")
	os.WriteFile(etc, []byte("Старый мир | node1.dev.khandev.xyz | moonlever, Anna\n"), 0o600)
	s := &server{drasl: drasl.URL, worldsFile: etc, savedWorlds: savedWorldsPath(dir)}
	h := s.routes()
	do := func(method, path, token, body string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		b, _ := io.ReadAll(w.Body)
		return w.Code, string(b)
	}
	body := `{"worlds":[{"name":"Новый","server":"node1.dev.khandev.xyz:25566","all":true},{"name":"Мой","server":"node1.dev.khandev.xyz","players":["moonlever"]},{"name":"Тайный","server":"node1.dev.khandev.xyz:25567","players":[]}]}`
	for _, tok := range []string{"", "bad", "guest"} {
		for _, m := range []string{"GET", "PUT"} {
			if c, _ := do(m, "/admin/worlds", tok, body); c != 403 {
				t.Errorf("%s with %q: %d", m, tok, c)
			}
		}
	}
	locked = true
	if c, _ := do("PUT", "/admin/worlds", "boss", body); c != 403 {
		t.Error("locked admin", c)
	}
	locked = false
	if _, b := do("GET", "/admin/worlds", "boss", ""); !strings.Contains(b, `"players":["moonlever","Anna"]`) || !strings.Contains(b, `"campers":["Anna","zed"]`) {
		t.Error(b)
	}
	for _, bad := range []string{`{}`, `{"worlds":[{"name":"a|b","server":"x.khandev.xyz"}]}`, `{"worlds":[{"name":"a","server":"evil.com"}]}`, `{"worlds":[{"name":"a","server":"x.khandev.xyz","players":["a, b\n# "]}]}`,
		`{"worlds":[{"name":"a\nb","server":"x.khandev.xyz"}]}`, `{"worlds":[{"name":"a","server":"x.khandev.xyz"},{"name":"b","server":"X.khandev.xyz"}]}`} {
		if c, b := do("PUT", "/admin/worlds", "boss", bad); c != 400 && c != 422 {
			t.Error("accepted", bad, c, b)
		}
	}
	if c, b := do("PUT", "/admin/worlds", "boss", body); c != 204 {
		t.Fatal(c, b)
	}
	for player, want := range map[string]string{"moonlever": "Новый,Мой", "zed": "Новый", "-": "Новый"} {
		var out struct{ Worlds []world }
		_, b := do("GET", "/worlds?player="+player, "", "")
		json.Unmarshal([]byte(b), &out)
		var names []string
		for _, w := range out.Worlds {
			names = append(names, w.Name)
		}
		if got := strings.Join(names, ","); got != want {
			t.Errorf("%s sees %q", player, got)
		}
	}
	if _, b := do("GET", "/admin/worlds", "boss", ""); !strings.Contains(b, `"name":"Тайный","server":"node1.dev.khandev.xyz:25567","all":false,"players":[]`) {
		t.Error("nobody", b)
	}
}
