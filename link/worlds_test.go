package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestWorlds(t *testing.T) {
	f := filepath.Join(t.TempDir(), "w.txt")
	os.WriteFile(f, []byte("# comment\r\nСтарый мир | node1.dev.khandev.xyz | orinlever, Alex\r\n\nNew | node1.dev.khandev.xyz:25566\nEvil | evil.com\nbroken\n"), 0o600)
	s := &server{worldsFile: f}
	s.camp = newCamp(s, t.TempDir())
	get := func(player string) (int, string) {
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, httptest.NewRequest("GET", "/worlds?player="+player, nil))
		return w.Code, w.Body.String()
	}
	newWorld := `{"name":"New","server":"node1.dev.khandev.xyz:25566"}`
	if _, b := get("alex"); b != `{"worlds":[{"name":"Старый мир","server":"node1.dev.khandev.xyz"},`+newWorld+"]}\n" {
		t.Error(b)
	}
	for _, p := range []string{"stranger", ""} {
		if _, b := get(p); b != `{"worlds":[`+newWorld+"]}\n" {
			t.Error(p, b)
		}
	}
	s.worldsFile += "x"
	if c, _ := get(""); c != 503 {
		t.Error("missing file", c)
	}
}
