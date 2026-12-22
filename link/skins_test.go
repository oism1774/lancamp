package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSkins(t *testing.T) {
	var mu sync.Mutex
	png, model, calls, mode, draslStatus := "\x89PNG\r\n\x1a\nA", "slim", 0, "ok", 200
	var ext *httptest.Server
	skinURL := func() string { return ext.URL + "/skin.png" }
	ext = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/hasJoined"), strings.Contains(r.URL.Path, "/profile/"):
			if draslStatus != 200 {
				w.WriteHeader(draslStatus)
				return
			}
			v, _ := json.Marshal(map[string]any{"textures": map[string]any{"SKIN": map[string]any{"url": skinURL(), "metadata": map[string]any{"model": model}}}})
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"id": "abc", "name": r.URL.Query().Get("username"), "extra": 1,
				"properties": []any{map[string]any{"name": "other", "value": "x"}, map[string]any{"name": "textures", "value": base64.StdEncoding.EncodeToString(v), "signature": "ELY"}}})
		case r.URL.Path == "/skin.png":
			io.WriteString(w, png)
		case r.URL.Path == "/v2/generate":
			calls++
			f, _, err := r.FormFile("file")
			if err != nil || r.Header.Get("Authorization") != "Bearer KEY" {
				w.WriteHeader(400)
				return
			}
			b, _ := io.ReadAll(f)
			switch mode {
			case "bad":
				w.WriteHeader(400)
				io.WriteString(w, `{"success":false,"errors":[{"code":"invalid_image","message":"no"}]}`)
				return
			case "slow":
				mu.Unlock()
				time.Sleep(300 * time.Millisecond)
				mu.Lock()
			}
			json.NewEncoder(w).Encode(map[string]any{"success": true, "skin": map[string]any{"texture": map[string]any{"data": map[string]any{
				"value": "SIGNED" + string(b[8:]) + r.FormValue("variant"), "signature": "MOJANG"}}}})
		}
	}))
	defer ext.Close()

	dir := t.TempDir()
	mk := func() *skins {
		k := newSkins(ext.URL, "KEY", dir, []string{"127.0.0.1"})
		k.api, k.wait = ext.URL, 2*time.Second
		return k
	}
	k := mk()
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		k.hasJoined(w, httptest.NewRequest("GET", path+"?username=alex&serverId=1", nil))
		return w.Code, w.Body.String()
	}
	const p = "/authlib-injector/sessionserver/session/minecraft/hasJoined"

	c, b := get(p)
	if c != 200 || !strings.Contains(b, "SIGNEDAslim") || !strings.Contains(b, "MOJANG") || strings.Contains(b, "ELY") || !strings.Contains(b, `"other"`) || !strings.Contains(b, `"extra":1`) || !strings.Contains(b, "alex") {
		t.Fatal("signed profile", c, b)
	}
	k = mk() // перезапуск: подпись берётся с диска
	if _, b := get("/session/session/minecraft/hasJoined"); !strings.Contains(b, "MOJANG") || calls != 1 {
		t.Error("cache", calls, b)
	}
	png += "B" // новая картинка по тому же адресу
	if _, b := get(p); !strings.Contains(b, "SIGNEDABslim") || calls != 2 {
		t.Error("changed skin", calls, b)
	}
	if c, _ := get("/authlib-injector/authserver/authenticate"); c != 404 {
		t.Error("only hasJoined is served", c)
	}

	// Ошибка MineSkin и медленный ответ вход не ломают.
	png, mode = png+"C", "bad"
	for i := 0; i < 2; i++ {
		if c, b := get(p); c != 200 || !strings.Contains(b, "ELY") || calls != 3 {
			t.Error("mineskin error", c, calls, b)
		}
	}
	png, mode, k.wait = png+"D", "slow", 20*time.Millisecond
	if _, b := get(p); !strings.Contains(b, "ELY") {
		t.Error("must not wait", b)
	}
	time.Sleep(600 * time.Millisecond)
	if _, b := get(p); !strings.Contains(b, "MOJANG") || calls != 4 {
		t.Error("ready next time", calls, b)
	}
	mu.Lock()
	png, mode = png+"E", "ok"
	mu.Unlock()
	k.warm("abc")
	time.Sleep(200 * time.Millisecond)
	if _, b := get(p); !strings.Contains(b, "MOJANG") || calls != 5 {
		t.Error("warm", calls)
	}

	k.hosts = []string{"ely.by"}
	if _, b := get(p); !strings.Contains(b, "ELY") {
		t.Error("foreign image host", b)
	}
	draslStatus = 403
	if c, _ := get(p); c != 403 {
		t.Error("refused login must stay refused", c)
	}
	if st, err := os.Stat(k.file); err != nil || st.Mode().Perm() != 0o600 {
		t.Error("cache file", err)
	}
}
