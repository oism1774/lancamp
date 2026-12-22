package main

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Корень API сервера аккаунтов (Drasl). var, а не const, чтобы подменять в тестах.
var authURL = "https://mcauth.dev.khandev.xyz/authlib-injector"

var (
	loginTimeout    = 10 * time.Minute
	errLoginTimeout = errors.New("nobody signed in")
)

//go:embed login.html
var loginHTML string
var loginPage = template.Must(template.New("login").Parse(loginHTML))

type pageData struct {
	Name  string // ник после успешного входа
	User  string // что человек уже ввёл
	Error string

	Playing bool // вход попросили по кнопке PLAY, игра откроется сразу после него
}

type session struct {
	AccessToken string `json:"accessToken"`
	ClientToken string `json:"clientToken"`
	Profile     struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"selectedProfile"`
}

// login открывает в браузере страницу входа, которую отдаёт сама программа,
// и ждёт, пока человек войдёт. Сервер слушает только 127.0.0.1.
func login(dir string, playing bool) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // порт 0 - любой свободный
	if err != nil {
		return err
	}
	addr := ln.Addr().String()
	path := "/" + randomHex(16) // секретный адрес: другие сайты и программы его не знают

	done := make(chan struct{})
	srv := &http.Server{Handler: loginHandler(dir, addr, path, playing, done), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()

	link := "http://" + addr + path
	fmt.Fprintln(os.Stderr, "Sign in here:", link)
	if err := openBrowser(link); err != nil {
		return fmt.Errorf("can't open the browser: %w", err)
	}

	select {
	case <-done:
		time.Sleep(500 * time.Millisecond) // даём браузеру дочитать последнюю страницу
		return nil
	case <-time.After(loginTimeout):
		return errLoginTimeout
	}
}

func loginHandler(dir, addr, path string, playing bool, done chan<- struct{}) http.Handler {
	var mu sync.Mutex
	var once sync.Once
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Чужой Host или Origin - запрос не с нашей страницы.
		origin := r.Header.Get("Origin")
		if r.Host != addr || r.URL.Path != path || (origin != "" && origin != "http://"+addr) {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("Cache-Control", "no-store")

		if r.Method != http.MethodPost {
			loginPage.Execute(w, pageData{})
			return
		}

		mu.Lock() // двойной клик по кнопке не должен создать два входа сразу
		defer mu.Unlock()
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		user, pass := r.PostFormValue("username"), r.PostFormValue("password")

		s, err := authenticate(user, pass)
		if err == nil {
			err = saveAccount(dir, s)
		}
		if err != nil {
			loginPage.Execute(w, pageData{User: user, Error: err.Error()})
			return
		}
		loginPage.Execute(w, pageData{Name: s.Profile.Name, Playing: playing})
		once.Do(func() { close(done) })
	})
}

// authenticate меняет логин и пароль на токен по протоколу Yggdrasil.
func authenticate(user, pass string) (*session, error) {
	if user == "" || pass == "" {
		return nil, errors.New("Enter your nickname and password.")
	}
	body, err := json.Marshal(map[string]any{
		"username":    user,
		"password":    pass,
		"clientToken": randomHex(16),
		"requestUser": true,
		"agent":       map[string]any{"name": "Minecraft", "version": 1},
	})
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Post(authURL+"/authserver/authenticate", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("Can't reach the camp. Check your internet and try again.")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, errors.New("Can't reach the camp. Check your internet and try again.")
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, errors.New("Wrong nickname or password.")
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, errors.New("Too many tries. Wait a minute and try again.")
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("The camp answered with an error (%d). Try again later.", resp.StatusCode)
	}
	var s session
	if err := json.Unmarshal(data, &s); err != nil || s.AccessToken == "" || s.ClientToken == "" {
		return nil, errors.New("The camp sent an answer we can't read. Try again later.")
	}
	if s.Profile.ID == "" || s.Profile.Name == "" {
		return nil, errors.New("This account has no player yet.")
	}
	return &s, nil
}

// saveAccount записывает вход в accounts.json лаунчера. Аккаунты других
// серверов остаются, прежний аккаунт LANCamp заменяется.
func saveAccount(dir string, s *session) error {
	accounts := []any{}
	for _, a := range readAccounts(dir) {
		if a["auth-url"] == authURL {
			continue
		}
		delete(a, "active")
		accounts = append(accounts, a)
	}
	accounts = append(accounts, map[string]any{
		"active":           true,
		"type":             "Custom",
		"auth-url":         authURL,
		"login-url":        "/authserver/authenticate",
		"refresh-url":      "/authserver/refresh",
		"custom-client-id": s.ClientToken,
		"profile":          map[string]any{"id": s.Profile.ID, "name": s.Profile.Name, "capes": []any{}},
		"ygg":              map[string]any{"iat": time.Now().Unix(), "token": s.AccessToken},
	})
	data, err := json.MarshalIndent(map[string]any{"formatVersion": 3, "accounts": accounts}, "", "    ")
	if err != nil {
		return err
	}
	// Сначала временный файл, потом замена: сбой посередине не испортит старый вход.
	file := filepath.Join(dir, "accounts.json")
	if err := os.WriteFile(file+".tmp", data, 0o600); err != nil {
		return errors.New("Can't save the sign-in. Move the LANCamp folder somewhere you can write to.")
	}
	return os.Rename(file+".tmp", file)
}

func readAccounts(dir string) []map[string]any {
	data, err := os.ReadFile(filepath.Join(dir, "accounts.json"))
	if err != nil {
		return nil
	}
	var f struct {
		Accounts []map[string]any `json:"accounts"`
	}
	if json.Unmarshal(data, &f) != nil {
		return nil
	}
	return f.Accounts
}

func signedIn(dir string) bool {
	for _, a := range readAccounts(dir) {
		ygg, _ := a["ygg"].(map[string]any)
		token, _ := ygg["token"].(string)
		if a["auth-url"] == authURL && token != "" {
			return true
		}
	}
	return false
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
