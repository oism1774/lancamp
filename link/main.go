// lancamp-link создаёт аккаунт LANCamp (Drasl) тому, кто вошёл через Ely.by.
//
// Вход идёт в браузере по OAuth2, пароль Ely.by видит только сам Ely.by:
//  1. программа открывает в браузере GET /login, мы отправляем на Ely.by;
//  2. Ely.by возвращает браузер на GET /callback с кодом. Меняем код на токен
//     (здесь нужен секрет приложения) и узнаём ник и UUID;
//  3. создаём аккаунт в Drasl и возвращаем браузер в программу, на 127.0.0.1,
//     с одноразовым кодом. Сам токен для игры в адресную строку не попадает;
//  4. программа меняет одноразовый код на токен: POST /redeem. Для этого нужен
//     verifier, который знает только она, поэтому украденный код бесполезен.
package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type server struct {
	drasl  string // https://mcauth.dev.khandev.xyz
	token  string // API-токен админа Drasl
	secret []byte // из него и UUID получаются пароли аккаунтов
	public string // адрес этого сервиса снаружи
	invite bool   // пускать новых только по приглашению

	ely                  string
	elyClient, elySecret string // приложение на account.ely.by

	mods        *mods
	skins       *skins
	worldsFile  string // список, написанный руками
	savedWorlds string // список, сохранённый из программы
	camp        *camp

	mu      sync.Mutex
	items   map[string]item  // приглашения и одноразовые коды
	known   map[string]known // кто с каким токеном пришёл
	linking sync.Mutex       // два входа сразу не создадут аккаунт дважды
}

// item живёт 10 минут и используется один раз.
type item struct {
	kind      string // invite или code
	expires   time.Time
	port      int // куда вернуть браузер: 127.0.0.1:port/path
	path      string
	challenge string // sha256 от verifier программы
	name      string // kind=invite: кто ждёт приглашения
	uuid      string
	session   []byte // kind=code: ответ Drasl с токеном
}

var version = "dev" // ставит сборка

var client = &http.Client{Timeout: 15 * time.Second}

func main() {
	s := &server{
		drasl:     strings.TrimRight(os.Getenv("DRASL_URL"), "/"),
		token:     os.Getenv("DRASL_TOKEN"),
		secret:    []byte(os.Getenv("LINK_SECRET")),
		public:    strings.TrimRight(os.Getenv("PUBLIC_URL"), "/"),
		invite:    os.Getenv("REQUIRE_INVITE") == "yes",
		ely:       "https://account.ely.by",
		elyClient: os.Getenv("ELY_CLIENT_ID"),
		elySecret: os.Getenv("ELY_CLIENT_SECRET"),
		items:     map[string]item{},
	}
	if s.drasl == "" || s.token == "" || len(s.secret) < 32 {
		log.Fatal("Set DRASL_URL, DRASL_TOKEN and LINK_SECRET (32 characters or more).")
	}
	if s.elyClient == "" || s.elySecret == "" {
		log.Fatal("Set ELY_CLIENT_ID and ELY_CLIENT_SECRET.")
	}
	if s.public == "" {
		s.public = s.drasl + "/lancamp/ely"
	}
	// Проверяем токен сразу: ошибка видна при запуске, а не у первого игрока.
	if code, err := s.api("GET", "/users", nil, nil); err != nil {
		log.Fatalf("Drasl does not accept the token (%d): %v", code, err)
	}
	dir := os.Getenv("STATE_DIRECTORY") // папку даёт systemd
	if dir == "" {
		dir = "."
	}
	s.skins = newSkins(dir)
	s.worldsFile, s.savedWorlds = worldsFile, savedWorldsPath(dir)
	s.mods = newMods(dir, os.Getenv("GAME_VERSION"))
	s.camp = newCamp(s, dir)
	s.camp.start()
	go s.mods.first()
	go s.syncSkins()
	listen := os.Getenv("LISTEN")
	if listen == "" {
		listen = "127.0.0.1:25590"
	}
	log.Printf("ready on %s, redirect URI: %s/callback, invites required: %v", listen, s.public, s.invite)
	srv := &http.Server{Addr: listen, Handler: s.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
	log.Fatal(srv.ListenAndServe())
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", s.login)
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, version) }) // по нему выкатка видит, что служба обновилась
	mux.HandleFunc("GET /spaces", s.getSpaces)
	mux.HandleFunc("GET /admin/camp", s.admin(s.getCamp))
	mux.HandleFunc("POST /admin/camp", s.admin(s.postCamp))
	mux.HandleFunc("GET /admin/world", s.admin(s.getWorld))
	mux.HandleFunc("PUT /admin/worlds", s.admin(s.oldAdmin))
	mux.HandleFunc("GET /mods", s.getMods)
	mux.HandleFunc("GET /admin/mods", s.admin(s.searchMods))
	mux.HandleFunc("POST /admin/mods", s.admin(s.changeMods))
	mux.HandleFunc("POST /skin", s.refreshSkin)
	mux.HandleFunc("GET /callback", s.callback)
	mux.HandleFunc("POST /invite", s.useInvite)
	mux.HandleFunc("POST /redeem", s.redeem)
	return mux
}

// put запоминает item под случайным ключом, take отдаёт его и забывает.
func (s *server) put(it item) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.items {
		if now.After(v.expires) {
			delete(s.items, k)
		}
	}
	if len(s.items) >= 5000 {
		return "", false
	}
	it.expires = now.Add(10 * time.Minute)
	key := randomHex(24)
	s.items[key] = it
	return key, true
}

func (s *server) take(key, kind string) (item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[key]
	if !ok || it.kind != kind {
		return item{}, false
	}
	delete(s.items, key)
	return it, time.Now().Before(it.expires)
}

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
	uuidRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
	hashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	codeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	port, err := strconv.Atoi(q.Get("port"))
	if err != nil || port < 1024 || port > 65535 || !uuidRe.MatchString(q.Get("path")) || !hashRe.MatchString(q.Get("challenge")) {
		page(w, http.StatusBadRequest, "This link is broken", "Go back to LANCamp and press Sign in with Ely.by again.", "")
		return
	}
	http.Redirect(w, r, s.ely+"/oauth2/v1?"+url.Values{
		"client_id": {s.elyClient}, "redirect_uri": {s.public + "/callback"}, "response_type": {"code"},
		"scope": {"account_info"}, "state": {s.seal(item{port: port, path: q.Get("path"), challenge: q.Get("challenge")}, time.Now().Add(loginTime))}, "prompt": {"select_account"},
	}.Encode(), http.StatusFound)
}

const loginTime = time.Hour // новичок ещё регистрируется и ждёт письмо от Ely.by

// seal прячет начатый вход в сам параметр state и подписывает его. У себя не храним
// ничего: иначе любой мог бы забить память начатыми входами, и друзья бы не вошли.
func (s *server) seal(it item, until time.Time) string {
	path, _ := hex.DecodeString(it.path)
	challenge, _ := hex.DecodeString(it.challenge)
	b := binary.BigEndian.AppendUint64(nil, uint64(until.Unix()))
	b = binary.BigEndian.AppendUint16(b, uint16(it.port))
	b = append(append(b, path...), challenge...)
	return base64.RawURLEncoding.EncodeToString(append(b, s.sign(b)...))
}

const sealed = 8 + 2 + 16 + 32

func (s *server) unseal(state string) (item, bool) {
	b, err := base64.RawURLEncoding.DecodeString(state)
	if err != nil || len(b) != sealed+sha256.Size || !hmac.Equal(b[sealed:], s.sign(b[:sealed])) {
		return item{}, false
	}
	return item{
		port: int(binary.BigEndian.Uint16(b[8:])), path: hex.EncodeToString(b[10:26]), challenge: hex.EncodeToString(b[26:sealed]),
	}, time.Now().Unix() < int64(binary.BigEndian.Uint64(b))
}

func (s *server) sign(b []byte) []byte {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte("login state\n")) // паролям из того же секрета не пересечься
	m.Write(b)
	return m.Sum(nil)
}

func (s *server) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	it, ok := s.unseal(q.Get("state"))
	if !ok {
		page(w, http.StatusForbidden, "This sign-in took too long", "Go back to LANCamp and press Sign in with Ely.by again.", "")
		return
	}
	if q.Get("code") == "" {
		s.back(w, r, it, "error", "You cancelled the Ely.by sign-in.")
		return
	}
	var err error
	if it.name, it.uuid, err = s.whoIs(q.Get("code")); err != nil {
		s.fail(w, r, it, err)
		return
	}
	s.finish(w, r, it, "")
}

func (s *server) useInvite(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	it, ok := s.take(r.PostFormValue("id"), "invite")
	if !ok {
		page(w, http.StatusForbidden, "This sign-in took too long", "Go back to LANCamp and press Sign in with Ely.by again.", "")
		return
	}
	s.finish(w, r, it, strings.TrimSpace(r.PostFormValue("invite")))
}

// finish создаёт или находит аккаунт и возвращает браузер в программу.
func (s *server) finish(w http.ResponseWriter, r *http.Request, it item, invite string) {
	session, err := s.link(it.name, it.uuid, invite)
	var ue userError
	if errors.As(err, &ue) && ue.needInvite {
		it.kind = "invite"
		if id, ok := s.put(it); ok {
			page(w, http.StatusOK, "You're almost in", ue.text, id)
			return
		}
	}
	if err != nil {
		s.fail(w, r, it, err)
		return
	}
	if s.skins != nil {
		// Ждём копию: к моменту Play скин уже на месте. Ошибка входу не мешает.
		if err := s.copySkin(it.uuid); err != nil {
			log.Printf("skin of %s: %v", it.name, err)
		}
	}
	it.kind, it.session = "code", session
	code, ok := s.put(it)
	if !ok {
		s.back(w, r, it, "error", "Too many sign-ins right now. Try again in a few minutes.")
		return
	}
	s.back(w, r, it, "code", code)
}

func (s *server) fail(w http.ResponseWriter, r *http.Request, it item, err error) {
	text := "The camp can't sign you in right now. Try again later."
	var ue userError
	if errors.As(err, &ue) {
		text = ue.text
	} else {
		log.Println("error:", err)
	}
	s.back(w, r, it, "error", text)
}

func (s *server) back(w http.ResponseWriter, r *http.Request, it item, key, value string) {
	http.Redirect(w, r, fmt.Sprintf("http://127.0.0.1:%d/%s?%s", it.port, it.path, url.Values{key: {value}}.Encode()), http.StatusSeeOther)
}

func (s *server) redeem(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code, Verifier string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	it, ok := s.take(in.Code, "code")
	sum := sha256.Sum256([]byte(in.Verifier))
	if !ok || !hmac.Equal([]byte(hex.EncodeToString(sum[:])), []byte(it.challenge)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(it.session)
}

// page - страница в браузере, когда вернуть его в программу нельзя или рано.
func page(w http.ResponseWriter, code int, title, text, inviteID string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' http://127.0.0.1:*; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	pageTmpl.Execute(w, map[string]string{"Title": pageRu[title], "Text": pageRu[text], "TitleEn": title, "TextEn": text, "Invite": inviteID})
}

// Страницы в браузере: сверху по-русски, ниже то же по-английски.
var pageRu = map[string]string{
	"This link is broken": "Эта ссылка испорчена",
	"Go back to LANCamp and press Sign in with Ely.by again.": "Вернись в LANCamp и начни вход через Ely.by ещё раз.",
	"Too many sign-ins right now":                             "Сейчас слишком много входов",
	"Try again in a few minutes.":                             "Попробуй через несколько минут.",
	"This sign-in took too long":                              "Вход занял слишком много времени",
	"You're almost in":                                        "Почти готово",
	"The camp is invite-only. Enter the invite code you got.": "В лагерь пускают по приглашению. Введи код, который тебе дали.",
	"This invite doesn't work or was already used.":           "Это приглашение не работает или уже использовано.",
}

var pageTmpl = template.Must(template.New("").Parse(`<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>LANCamp</title>
<style>*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:#10151f;color:#f1ede4;font:16px/1.5 "Segoe UI",system-ui,sans-serif}
main{width:100%;max-width:340px}h1{margin:0 0 8px;font-size:26px;line-height:1.25}p{margin:0 0 24px;color:#b3bac8}label{display:block;margin:0 0 6px;font-weight:600}
input,button{width:100%;height:48px;border-radius:8px;font:inherit}input{margin:0 0 18px;padding:0 14px;border:1px solid #56627a;background:#1a2130;color:inherit}
button{border:0;background:#f2a649;color:#1b1206;font-weight:700;cursor:pointer}:focus-visible{outline:3px solid #ffd79a;outline-offset:2px}</style></head>
<body><main><h1>{{.Title}}</h1><p>{{.Text}}</p><p lang="en"><b>{{.TitleEn}}.</b> {{.TextEn}}</p>{{if .Invite}}<form method="post" action="invite"><input type="hidden" name="id" value="{{.Invite}}">
<label for="i">Код приглашения / Invite code</label><input id="i" name="invite" autocomplete="off" required autofocus><button>Войти в лагерь / Join</button></form>{{end}}</main></body></html>`))

// userError - ошибка, текст которой можно показать игроку.
type userError struct {
	text       string
	needInvite bool
}

func (e userError) Error() string { return e.text }

// link: найти игрока в Drasl или создать его и войти.
// Возвращает ответ Drasl с токеном для игры.
func (s *server) link(name, uuid, invite string) ([]byte, error) {
	s.linking.Lock()
	defer s.linking.Unlock()

	// Имя пользователя в виде почты: игроки такие имена не носят, поэтому оно ни с
	// кем не совпадёт. Ник сюда ставить нельзя: Drasl делает админом каждого, чьё
	// имя пользователя есть в DefaultAdmins, а ник на Ely.by можно взять любой.
	account := "ely-" + strings.ReplaceAll(uuid, "-", "") + "@ely.invalid"
	password := s.password(uuid)

	var player struct{ Name, UserUUID string }
	code, err := s.api("GET", "/players/"+uuid, nil, &player)
	if code == http.StatusNotFound {
		if !nameRe.MatchString(name) {
			return nil, userError{text: "Minecraft can't use the nickname " + name + ". Change it on account.ely.by to 3-16 English letters, digits or _, then sign in again."}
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
		s.camp.nudge() // новый человек может быть уже вписан в пространство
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
		return s.draslLogin(name, password)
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
	session, err := s.draslLogin(player.Name, password)
	if errors.Is(err, errPassword) { // LINK_SECRET поменяли: ставим новый пароль
		if _, err := s.api("PATCH", "/users/"+player.UserUUID, map[string]any{"password": password}, nil); err != nil {
			return nil, err
		}
		session, err = s.draslLogin(player.Name, password)
	}
	return session, err
}

// whoIs меняет код от Ely.by на токен и спрашивает, чей он. Токен больше не нужен
// и нигде не сохраняется.
func (s *server) whoIs(code string) (name, uuid string, err error) {
	resp, err := client.PostForm(s.ely+"/api/oauth2/v1/token", url.Values{
		"client_id": {s.elyClient}, "client_secret": {s.elySecret}, "redirect_uri": {s.public + "/callback"},
		"grant_type": {"authorization_code"}, "code": {code},
	})
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	var t struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if json.Unmarshal(data, &t) != nil || resp.StatusCode != http.StatusOK || t.AccessToken == "" {
		return "", "", fmt.Errorf("ely.by token: status %d, error %q", resp.StatusCode, t.Error)
	}
	req, err := http.NewRequest("GET", s.ely+"/api/account/v1/info", nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+t.AccessToken)
	info, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer info.Body.Close()
	var p struct{ UUID, Username string }
	data, _ = io.ReadAll(io.LimitReader(info.Body, 1<<20))
	id := ""
	if json.Unmarshal(data, &p) == nil {
		id = strings.ToLower(strings.ReplaceAll(p.UUID, "-", ""))
	}
	if info.StatusCode != http.StatusOK || !uuidRe.MatchString(id) || p.Username == "" {
		return "", "", fmt.Errorf("ely.by account info: status %d", info.StatusCode)
	}
	return p.Username, id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:], nil
}

// password: хранить пароли не нужно, каждый раз получается тот же самый.
func (s *server) password(uuid string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(uuid))
	return hex.EncodeToString(m.Sum(nil))
}

var errPassword = errors.New("drasl: wrong password")

func (s *server) draslLogin(name, password string) ([]byte, error) {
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

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b) // в Go 1.24 ошибку не возвращает
	return hex.EncodeToString(b)
}
