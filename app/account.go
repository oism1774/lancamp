package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Корень API сервера аккаунтов (Drasl). var, а не const, чтобы подменять в тестах.
var authURL = "https://mcauth.dev.khandev.xyz/authlib-injector"

func ours(a map[string]any) bool { return a["auth-url"] == authURL }

type session struct {
	AccessToken string `json:"accessToken"`
	ClientToken string `json:"clientToken"`
	Profile     struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"selectedProfile"`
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
		return nil, fmt.Errorf("Sign-in is not working right now (error %d). Try again later.", resp.StatusCode)
	}
	var s session
	if err := json.Unmarshal(data, &s); err != nil || s.AccessToken == "" || s.ClientToken == "" {
		return nil, errors.New("Can't read the camp's answer. Try again later.")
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
		if ours(a) {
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
	return writeAccounts(dir, accounts)
}

func writeAccounts(dir string, accounts []any) error {
	data, err := json.MarshalIndent(map[string]any{"formatVersion": 3, "accounts": accounts}, "", "    ")
	if err != nil {
		return err
	}
	// Сначала временный файл, потом замена: сбой посередине не испортит старый вход.
	file := filepath.Join(dir, "accounts.json")
	if err := os.WriteFile(file+".tmp", data, 0o600); err != nil {
		return errors.New("Can't save the sign-in on this computer.")
	}
	return os.Rename(file+".tmp", file)
}

// signOut убирает аккаунт LANCamp с этого компьютера.
func signOut(dir string) error {
	accounts := []any{}
	for _, a := range readAccounts(dir) {
		if !ours(a) {
			accounts = append(accounts, a)
		}
	}
	return writeAccounts(dir, accounts)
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

// playerToken возвращает UUID и токен вошедшего игрока.
func playerToken(dir string) (id, token string) {
	for _, a := range readAccounts(dir) {
		ygg, _ := a["ygg"].(map[string]any)
		token, _ := ygg["token"].(string)
		profile, _ := a["profile"].(map[string]any)
		id, _ := profile["id"].(string)
		if ours(a) && token != "" && id != "" {
			return id, token
		}
	}
	return "", ""
}

// player возвращает ник вошедшего игрока или пустую строку.
func player(dir string) string {
	for _, a := range readAccounts(dir) {
		ygg, _ := a["ygg"].(map[string]any)
		token, _ := ygg["token"].(string)
		if ours(a) && token != "" {
			profile, _ := a["profile"].(map[string]any)
			name, _ := profile["name"].(string)
			return name
		}
	}
	return ""
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
