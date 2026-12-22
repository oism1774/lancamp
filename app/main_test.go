package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, s := range []string{"lancamp://join?server=node1.dev.khandev.xyz&instance=LANCamp", "lancamp://join/?server=node1.dev.khandev.xyz:25565"} {
		if _, _, err := parse(s); err != nil {
			t.Error(s, err)
		}
	}
	for _, s := range []string{"lancamp://join?server=evil.com", "lancamp://join?server=a.khandev.xyz.evil.com", "lancamp://join?server=a.khandev.xyz&instance=a%20--offline", "lancamp://play?server=a.khandev.xyz", "lancamp://join?server=a.khandev.xyz%0A--x", "--offline"} {
		if _, _, err := parse(s); err == nil {
			t.Error("accepted", s)
		}
	}
}

func TestLogin(t *testing.T) {
	drasl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		if r.URL.Path != "/authserver/authenticate" || b["password"] != "good" {
			w.WriteHeader(403)
			w.Write([]byte(`{"error":"ForbiddenOperationException"}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"accessToken": "TOK", "clientToken": b["clientToken"], "selectedProfile": map[string]any{"id": "abc", "name": "khan"}})
	}))
	defer drasl.Close()
	authURL = drasl.URL

	dir := t.TempDir()
	file := filepath.Join(dir, "accounts.json")
	os.WriteFile(file, []byte(`{"formatVersion":3,"accounts":[{"type":"Elyby","active":true,"profile":{"name":"other"}},{"type":"Custom","auth-url":"`+authURL+`","ygg":{"token":""}}]}`), 0o600)
	if signedIn(dir) {
		t.Fatal("empty token counted as signed in")
	}

	done := make(chan struct{})
	srv := httptest.NewUnstartedServer(nil)
	addr := srv.Listener.Addr().String()
	srv.Config.Handler = loginHandler(dir, addr, "/secret", false, done)
	srv.Start()
	defer srv.Close()

	do := func(path, origin, host, pass string) (int, string) {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(url.Values{"username": {`<b>khan`}, "password": {pass}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if host != "" {
			req.Host = host
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		buf := new(strings.Builder)
		b := make([]byte, 65536)
		for {
			n, err := resp.Body.Read(b)
			buf.Write(b[:n])
			if err != nil {
				break
			}
		}
		return resp.StatusCode, buf.String()
	}
	if c, _ := do("/other", "", "", "good"); c != 404 {
		t.Error("wrong path", c)
	}
	if c, _ := do("/secret", "https://evil.com", "", "good"); c != 404 {
		t.Error("foreign origin", c)
	}
	if c, _ := do("/secret", "", "evil.com", "good"); c != 404 {
		t.Error("foreign host", c)
	}
	if _, b := do("/secret", srv.URL, "", "bad"); !strings.Contains(b, "Wrong nickname or password") || strings.Contains(b, "<b>khan") {
		t.Error("bad password page", b)
	}
	if signedIn(dir) {
		t.Fatal("signed in after a wrong password")
	}
	for i := 0; i < 2; i++ {
		if _, b := do("/secret", srv.URL, "", "good"); !strings.Contains(b, "You&#39;re in, khan") && !strings.Contains(b, "You're in, khan") {
			t.Error("success page", b)
		}
	}
	<-done
	if !signedIn(dir) {
		t.Fatal("not signed in")
	}
	acc := readAccounts(dir)
	if len(acc) != 2 || acc[0]["type"] != "Elyby" || acc[0]["active"] != nil || acc[1]["active"] != true {
		t.Error("accounts", acc)
	}
}
