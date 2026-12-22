package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCopySkin(t *testing.T) {
	png, model, patches, down := "\x89PNG\r\n\x1a\nA", "slim", 0, false
	player := map[string]any{"name": "alex", "fallbackPlayer": uuid, "skinUrl": nil}
	var ext *httptest.Server
	ext = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/drasl/api/v3/players/"):
			if r.Method == "PATCH" {
				patches++
				var b map[string]any
				json.NewDecoder(r.Body).Decode(&b)
				if b["deleteSkin"] == true {
					player["skinUrl"] = nil
				} else {
					img, _ := base64.StdEncoding.DecodeString(b["skinBase64"].(string))
					player["skinUrl"] = fmt.Sprintf("https://camp/skin/%x", img)
					player["skinModel"] = b["skinModel"]
				}
			}
			json.NewEncoder(w).Encode(player)
		case down:
			w.WriteHeader(500)
		case p == "/ely/api/users/profiles/minecraft/AlexEly":
			json.NewEncoder(w).Encode(map[string]string{"id": strings.ReplaceAll(uuid, "-", "")})
		case p == "/ely/sessionserver/session/minecraft/profile/"+strings.ReplaceAll(uuid, "-", ""):
			v := `{"textures":[]}`
			if png != "" {
				v = `{"textures":{"SKIN":{"url":"` + ext.URL + `/s.png","metadata":{"model":"` + model + `"}}}}`
			}
			json.NewEncoder(w).Encode(map[string]any{"properties": []any{map[string]string{"name": "ely", "value": "but why are you asking?"},
				map[string]string{"name": "textures", "value": base64.StdEncoding.EncodeToString([]byte(v))}}})
		case strings.HasPrefix(p, "/ely/"):
			w.WriteHeader(204)
		case p == "/s.png":
			io.WriteString(w, png)
		}
	}))
	defer ext.Close()
	dir := t.TempDir()
	mk := func() *server {
		s := &server{drasl: ext.URL, skins: newSkins(dir)}
		s.skins.ely, s.skins.domain = ext.URL+"/ely", "127.0.0.1"
		return s
	}
	s := mk()
	sync := func(want int, wantSkin string, what string) {
		t.Helper()
		err := s.copySkin(uuid)
		got := ""
		if u, ok := player["skinUrl"].(string); ok {
			got = u
		}
		if err != nil || patches != want || !strings.HasSuffix(got, wantSkin) || (wantSkin == "") != (got == "") {
			t.Errorf("%s: err=%v patches=%d skin=%q", what, err, patches, got)
		}
	}

	sync(1, "41", "first copy")
	if player["skinModel"] != "slim" {
		t.Error("model", player)
	}
	s = mk() // перезапуск сервиса
	sync(1, "41", "nothing changed")
	png += "B"
	sync(2, "4142", "changed on ely.by")
	model = "classic"
	sync(3, "4142", "changed model")

	down = true
	if s.copySkin(uuid) == nil || player["skinUrl"] == nil {
		t.Error("ely.by is down: keep the copy")
	}
	down = false
	png, player["fallbackPlayer"] = "", "AlexEly" // связан по нику, скин на Ely.by убрали
	sync(4, "", "removed on ely.by")
	png = "\x89PNG\r\n\x1a\nC"
	sync(5, "43", "by nickname")

	player["skinUrl"] = "https://camp/skin/own" // игрок поставил свой
	png += "D"
	sync(5, "own", "own skin stays")

	player["skinUrl"], player["fallbackPlayer"] = nil, "11111111-1111-1111-1111-111111111111"
	sync(5, "", "not an ely.by player")

	player["fallbackPlayer"] = uuid
	s.skins.domain = "ely.by"
	if s.copySkin(uuid) == nil || patches != 5 {
		t.Error("foreign image host")
	}
}
