// lancamp-link создаёт аккаунт LANCamp (Drasl) тому, кто вошёл через Ely.by.
//
// Пароль и токен Ely.by сюда не приходят. Владельца аккаунта проверяем так же,
// как это делает сервер Minecraft:
//  1. программа просит одноразовый serverId (POST /start);
//  2. программа сама говорит Ely.by "я захожу на serverId" (join);
//  3. мы спрашиваем у Ely.by "кто зашёл на serverId?" (hasJoined) и получаем
//     ник и UUID от самого Ely.by, а не со слов программы (POST /finish).
package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

type server struct {
	drasl  string // https://mcauth.dev.khandev.xyz
	token  string // API-токен админа Drasl
	secret []byte // из него и UUID получаются пароли аккаунтов
	ely    string
	invite bool // пускать новых только по приглашению

	mu     sync.Mutex
	issued map[string]time.Time // выданные serverId и срок их жизни
	create sync.Mutex           // два входа сразу не создадут аккаунт дважды
}

var client = &http.Client{Timeout: 15 * time.Second}

func main() {
	s := &server{
		drasl:  strings.TrimRight(os.Getenv("DRASL_URL"), "/"),
		token:  os.Getenv("DRASL_TOKEN"),
		secret: []byte(os.Getenv("LINK_SECRET")),
		ely:    "https://account.ely.by/api/authlib-injector",
		invite: os.Getenv("REQUIRE_INVITE") == "yes",
		issued: map[string]time.Time{},
	}
	if s.drasl == "" || s.token == "" || len(s.secret) < 32 {
		log.Fatal("Set DRASL_URL, DRASL_TOKEN and LINK_SECRET (32 characters or more).")
	}
	// Проверяем токен сразу: ошибка видна при запуске, а не у первого игрока.
	if code, err := s.api("GET", "/users", nil, nil); err != nil {
		log.Fatalf("Drasl does not accept the token (%d): %v", code, err)
	}
	listen := os.Getenv("LISTEN")
	if listen == "" {
		listen = "127.0.0.1:25590"
	}
	log.Printf("ready on %s, invites required: %v", listen, s.invite)
	srv := &http.Server{Addr: listen, Handler: s.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /start", s.start)
	mux.HandleFunc("POST /finish", s.finish)
	return mux
}

func (s *server) start(w http.ResponseWriter, r *http.Request) {
	id := randomHex(20)
	s.mu.Lock()
	now := time.Now()
	for k, exp := range s.issued {
		if now.After(exp) {
			delete(s.issued, k)
		}
	}
	full := len(s.issued) >= 1000
	if !full {
		s.issued[id] = now.Add(2 * time.Minute)
	}
	s.mu.Unlock()
	if full {
		reply(w, http.StatusTooManyRequests, map[string]any{"error": "Too many sign-ins right now. Try again in a couple of minutes."})
		return
	}
	reply(w, http.StatusOK, map[string]any{"serverId": id})
}

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
	uuidRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
	codeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// userError - ошибка, текст которой можно показать игроку.
type userError struct {
	text       string
	needInvite bool
}

func (e userError) Error() string { return e.text }

func (s *server) finish(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, ServerID, Invite string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": "Bad request."})
		return
	}
	s.mu.Lock()
	exp, ok := s.issued[in.ServerID]
	delete(s.issued, in.ServerID) // одноразовый
	s.mu.Unlock()
	if !ok || time.Now().After(exp) {
		reply(w, http.StatusForbidden, map[string]any{"error": "This sign-in took too long. Try again."})
		return
	}

	session, err := s.link(in.Username, in.ServerID, strings.TrimSpace(in.Invite))
	var ue userError
	if errors.As(err, &ue) {
		reply(w, http.StatusForbidden, map[string]any{"error": ue.text, "needInvite": ue.needInvite})
		return
	}
	if err != nil {
		log.Println("error:", err)
		reply(w, http.StatusBadGateway, map[string]any{"error": "The camp can't sign you in right now. Try again later."})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(session)
}

// link: проверить игрока у Ely.by, найти или создать его в Drasl и войти.
// Возвращает ответ Drasl с токеном для игры.
func (s *server) link(username, serverID, invite string) ([]byte, error) {
	name, uuid, err := s.whoJoined(username, serverID)
	if err != nil {
		return nil, err
	}

	s.create.Lock()
	defer s.create.Unlock()

	// Имя пользователя в виде почты: игроки такие имена не носят, поэтому оно ни с
	// кем не совпадёт. Ник сюда ставить нельзя: Drasl делает админом каждого, чьё
	// имя пользователя есть в DefaultAdmins, а ник на Ely.by можно взять любой.
	account := "ely-" + strings.ReplaceAll(uuid, "-", "") + "@ely.invalid"
	password := s.password(uuid)

	var player struct{ Name, UserUUID string }
	code, err := s.api("GET", "/players/"+uuid, nil, &player)
	if code == http.StatusNotFound {
		if !nameRe.MatchString(name) {
			return nil, userError{text: "Your Ely.by nickname doesn't work in Minecraft. Use 1-16 letters, digits or _."}
		}
		if s.invite && invite == "" {
			return nil, userError{"The camp is invite-only. Enter the invite code you got.", true}
		}
		user := map[string]any{
			"username":       account,
			"password":       password,
			"playerName":     name,
			"chosenUuid":     uuid, // тот же UUID - те же вещи и прогресс
			"fallbackPlayer": uuid, // скин берётся с Ely.by
		}
		if s.invite {
			user["inviteCode"] = inviteCode(invite)
		}
		code, err = s.api("POST", "/users", user, nil)
		var ae apiError
		if code == http.StatusBadRequest && errors.As(err, &ae) {
			switch {
			case strings.HasPrefix(ae.text, "Invite"):
				return nil, userError{"This invite doesn't work or was already used.", true}
			case strings.Contains(ae.text, "taken"), strings.Contains(ae.text, "in use"):
				return nil, userError{text: "The nickname " + name + " is already taken in the camp. Ask the camp admin."}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("create %s: %w", name, err)
		}
		log.Printf("created %s %s", name, uuid)
		return s.login(name, password)
	}
	if err != nil {
		return nil, err
	}

	// Игрок есть. Входим только в аккаунт, который создали сами.
	var user struct {
		Username string
		IsLocked bool
	}
	if _, err := s.api("GET", "/users/"+player.UserUUID, nil, &user); err != nil {
		return nil, err
	}
	if user.Username != account {
		return nil, userError{text: "This Ely.by player already belongs to a camp account. Sign in with that account."}
	}
	if user.IsLocked {
		return nil, userError{text: "This account is blocked in the camp."}
	}
	session, err := s.login(player.Name, password)
	if errors.Is(err, errPassword) { // LINK_SECRET поменяли: ставим новый пароль
		if _, err := s.api("PATCH", "/users/"+player.UserUUID, map[string]any{"password": password}, nil); err != nil {
			return nil, err
		}
		session, err = s.login(player.Name, password)
	}
	return session, err
}

// whoJoined спрашивает у Ely.by, кто зашёл на наш serverId.
func (s *server) whoJoined(username, serverID string) (name, uuid string, err error) {
	q := url.Values{"username": {username}, "serverId": {serverID}}
	resp, err := client.Get(s.ely + "/sessionserver/session/minecraft/hasJoined?" + q.Encode())
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	var p struct{ ID, Name string }
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 500 {
		return "", "", fmt.Errorf("ely.by status %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(data, &p) != nil {
		return "", "", userError{text: "Ely.by didn't confirm your account. Try again."}
	}
	id := strings.ToLower(strings.ReplaceAll(p.ID, "-", ""))
	if !uuidRe.MatchString(id) || p.Name == "" {
		return "", "", errors.New("ely.by sent a bad profile")
	}
	return p.Name, id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:], nil
}

// password: хранить пароли не нужно, каждый раз получается тот же самый.
func (s *server) password(uuid string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(uuid))
	return hex.EncodeToString(m.Sum(nil))
}

var errPassword = errors.New("drasl: wrong password")

func (s *server) login(name, password string) ([]byte, error) {
	body, _ := json.Marshal(map[string]any{
		"username": name, "password": password, "clientToken": randomHex(16), "requestUser": true,
		"agent": map[string]any{"name": "Minecraft", "version": 1},
	})
	resp, err := client.Post(s.drasl+"/authlib-injector/authserver/authenticate", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case err != nil:
		return nil, err
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, errPassword
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("drasl authenticate: status %d", resp.StatusCode)
	}
	return data, nil
}

type apiError struct{ text string }

func (e apiError) Error() string { return "drasl: " + e.text }

// api вызывает API Drasl от имени админа.
func (s *server) api(method, path string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, s.drasl+"/drasl/api/v3"+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Accept-Language", "en") // тексты ошибок сравниваем по-английски
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode >= 300 {
		var e struct{ Message string }
		if json.Unmarshal(data, &e) != nil || e.Message == "" {
			// Не Drasl ответил (например, nginx): это не "игрок не найден".
			return 0, fmt.Errorf("drasl status %d without a message", resp.StatusCode)
		}
		return resp.StatusCode, apiError{e.Message}
	}
	if out != nil {
		return resp.StatusCode, json.Unmarshal(data, out)
	}
	return resp.StatusCode, nil
}

// inviteCode принимает и код, и целую ссылку-приглашение из Drasl.
func inviteCode(s string) string {
	if u, err := url.Parse(s); err == nil && u.Query().Get("invite") != "" {
		s = u.Query().Get("invite")
	}
	if !codeRe.MatchString(s) {
		return "-"
	}
	return s
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b) // в Go 1.24 ошибку не возвращает
	return hex.EncodeToString(b)
}
