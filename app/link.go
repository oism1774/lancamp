package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Сервис lancamp-link: вход через Ely.by и аккаунт LANCamp для него.
var linkURL = "https://mcauth.dev.khandev.xyz/lancamp/ely"

// elyLogin - вход, который сейчас идёт в браузере.
type elyLogin struct {
	path     string // сюда, на 127.0.0.1, браузер вернётся после входа
	verifier string // секрет программы: без него код из адресной строки бесполезен
}

// startEly открывает вход Ely.by в обычном браузере человека.
func (a *app) startEly() error {
	a.mu.Lock()
	l := a.ely
	if l == nil { // страницу открыли ещё раз - прежняя вкладка тоже должна работать
		l = &elyLogin{path: randomHex(16), verifier: randomHex(32)}
		a.ely = l
	}
	port := a.port
	a.mu.Unlock()
	sum := sha256.Sum256([]byte(l.verifier))
	link := linkURL + "/login?" + url.Values{
		"port": {fmt.Sprint(port)}, "path": {l.path}, "challenge": {hex.EncodeToString(sum[:])},
	}.Encode()
	if err := openBrowser(link); err != nil {
		return errors.New("Can't open the browser: " + err.Error())
	}
	a.show(view{Screen: "browser"})
	return nil
}

// elyReturn: браузер вернулся с одноразовым кодом или с ошибкой.
func (a *app) elyReturn(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	l := a.ely
	mine := l != nil && r.Method == http.MethodGet && r.URL.Path == "/"+l.path
	if mine {
		a.ely = nil // второй раз этот адрес не сработает
	}
	a.mu.Unlock()
	if !mine {
		http.NotFound(w, r)
		return
	}
	name, text := "", r.URL.Query().Get("error")
	if code := r.URL.Query().Get("code"); code != "" {
		s, err := redeem(code, l.verifier)
		if err == nil {
			err = saveAccount(a.kit, s)
		}
		if err != nil {
			text = err.Error()
		} else {
			name, text = s.Profile.Name, ""
		}
	} else if text == "" {
		text = "Ely.by sign-in didn't finish. Try again."
	}

	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	if name != "" {
		returnPage.Execute(w, map[string]string{"Lang": langName(), "Title": tr("You're in, " + name), "Text": tr("Go back to the LANCamp window. You can close this tab.")})
		a.run(a.next)
		focusWindow(appTitle)
		return
	}
	returnPage.Execute(w, map[string]string{"Lang": langName(), "Title": tr("Sign-in didn't work"), "Text": tr(text) + " " + tr("You can close this tab.")})
	a.show(view{Screen: "signin", Text: text})
}

func redeem(code, verifier string) (*session, error) {
	fail := errors.New("The camp can't sign you in right now. Try again later.")
	body, err := json.Marshal(map[string]string{"code": code, "verifier": verifier})
	if err != nil {
		return nil, fail
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Post(linkURL+"/redeem", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fail
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var s session
	if err != nil || resp.StatusCode != http.StatusOK || json.Unmarshal(data, &s) != nil ||
		s.AccessToken == "" || s.ClientToken == "" || s.Profile.ID == "" || s.Profile.Name == "" {
		return nil, fail
	}
	return &s, nil
}

var returnPage = template.Must(template.New("").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>LANCamp</title>
<style>body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;box-sizing:border-box;background:#0b0c22;color:#f2e9dc;font:18px/1.5 ui-monospace,Consolas,monospace}
main{width:100%;max-width:420px;padding:28px;background:#1d1520;border:12px solid #7a5236}h1{margin:0 0 8px;font-size:26px;line-height:1.25;overflow-wrap:anywhere}p{margin:0;color:#cfc4e8}</style></head>
<body><main><h1>{{.Title}}</h1><p>{{.Text}}</p></main></body></html>`))
