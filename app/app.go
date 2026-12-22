package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Когда собрана программа (unix-время), задаётся при сборке через -ldflags.
var built = "0"

//go:embed page.html
var pageHTML string

// view - всё, что страница знает о происходящем. Она спрашивает его по /state.
type view struct {
	Screen string `json:"screen"` // loading, welcome, progress, signin, ready, playing, error
	Title  string `json:"title"`
	Text   string `json:"text"`
	Name   string `json:"name"`
	Done   int64  `json:"done"`
	Total  int64  `json:"total"`
	Bytes  bool   `json:"bytes"` // Done и Total - байты, показывать как МБ
}

type app struct {
	dir string // папка программы: state.json, lock, kit
	kit string // папка лаунчера

	target   target
	autoplay bool // пришли по ссылке: после входа игра стартует сама

	mu       sync.Mutex
	v        view
	busy     bool
	lastPoll time.Time

	pending *session // вошёл через Ely.by, ждём код приглашения

	quit   chan struct{}
	once   sync.Once
	unlock func()
}

func newApp(dir string) *app {
	return &app{
		dir: dir, kit: filepath.Join(dir, "kit"),
		target: target{defaultServer, defaultInstance},
		v:      view{Screen: "loading"}, lastPoll: time.Now(), quit: make(chan struct{}),
	}
}

func (a *app) show(v view) { a.mu.Lock(); a.v = v; a.mu.Unlock() }
func (a *app) close()      { a.once.Do(func() { close(a.quit) }) }

func (a *app) installed() bool {
	return loadState(a.dir).KitETag != "" && launcherPath(a.kit) != ""
}

// readyToPlay: по ссылке можно запускать игру без окна.
func (a *app) readyToPlay() bool {
	if !a.installed() || player(a.kit) == "" {
		return false
	}
	if launcherRunning(a.kit) {
		return true // обновлять поверх запущенного нельзя, просто играем
	}
	r, err := head(kitName, 4*time.Second)
	if err != nil {
		return true // S3 недоступен - играем на том, что есть
	}
	return r.etag == loadState(a.dir).KitETag
}

// run не даёт двум действиям идти одновременно (двойной клик по кнопке).
func (a *app) run(f func() error) {
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return
	}
	a.busy = true
	a.mu.Unlock()
	go func() {
		err := f()
		a.mu.Lock()
		a.busy = false
		if err != nil {
			a.v = view{Screen: "error", Text: err.Error()}
		}
		a.mu.Unlock()
	}()
}

// start решает, какой экран показать первым.
func (a *app) start() error {
	a.show(view{Screen: "loading"})
	if restarted := a.updateSelf(); restarted {
		a.close()
		return nil
	}
	installed := a.installed()
	r, err := head(kitName, 10*time.Second)
	if !installed {
		if err != nil {
			return err
		}
		a.show(view{Screen: "welcome", Total: r.size})
		return nil
	}
	if err := installSelf(a.dir); err != nil { // перенесли, скачали заново - ссылки снова ведут сюда
		return errors.New("Can't set up LANCamp on this computer: " + err.Error())
	}
	if err == nil && r.etag != loadState(a.dir).KitETag && !launcherRunning(a.kit) {
		if err := a.installKit(r, "Updating LANCamp"); err != nil {
			return err
		}
	}
	return a.next()
}

func (a *app) install() error {
	a.show(view{Screen: "loading"})
	r, err := head(kitName, 10*time.Second)
	if err != nil {
		return err
	}
	if err := installSelf(a.dir); err != nil {
		return errors.New("Can't set up LANCamp on this computer: " + err.Error())
	}
	if err := a.installKit(r, "Installing LANCamp"); err != nil {
		return err
	}
	return a.next()
}

// next - набор на месте: вход, игра или кнопка Play.
func (a *app) next() error {
	name := player(a.kit)
	switch {
	case name == "":
		a.show(view{Screen: "signin"})
	case a.autoplay:
		return a.play()
	default:
		a.show(view{Screen: "ready", Name: name})
	}
	return nil
}

func (a *app) play() error {
	if err := a.launch(); err != nil {
		return err
	}
	a.autoplay = false
	a.show(view{Screen: "playing"})
	time.AfterFunc(closeAfterPlay, a.close)
	return nil
}

var closeAfterPlay = 6 * time.Second

// installKit: скачать, распаковать рядом, перенести на место, записать версию.
// Версия пишется последней: если всё оборвётся на середине, следующий запуск начнёт заново.
func (a *app) installKit(r remoteFile, title string) error {
	archive := filepath.Join(a.dir, "download-"+kitName)
	staging := filepath.Join(a.dir, "kit.new")
	defer os.Remove(archive)
	defer os.RemoveAll(staging)
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}

	err := download(kitName, archive, r, func(done, total int64) {
		a.show(view{Screen: "progress", Title: title, Text: "Downloading", Done: done, Total: total, Bytes: true})
	})
	if err != nil {
		return err
	}
	files, err := unpack(archive, staging, func(done, total int64) {
		a.show(view{Screen: "progress", Title: title, Text: "Unpacking", Done: done, Total: total})
	})
	if err != nil {
		return fmt.Errorf("Can't unpack LANCamp: %w. Check the free space on your disk and try again.", err)
	}
	root, files, err := kitRoot(staging, files)
	if err != nil {
		return fmt.Errorf("Can't unpack LANCamp: %w.", err)
	}
	s := loadState(a.dir)
	if err := applyKit(root, a.kit, s.Files, files); err != nil {
		return fmt.Errorf("Can't install LANCamp: %w. Close the game and the launcher, then try again.", err)
	}
	s.KitETag, s.Files = r.etag, files
	return saveState(a.dir, s)
}

// updateSelf обновляет саму программу. Работает там, где она лежит в папке
// пользователя (Windows). На Linux программой управляет пакет .deb.
func (a *app) updateSelf() bool {
	self := installedSelf(a.dir)
	if self == "" || appName == "" {
		return false
	}
	os.Remove(self + ".old") // остался от прошлого обновления
	r, err := head(appName, 5*time.Second)
	if err != nil {
		return false
	}
	s := loadState(a.dir)
	buildTime, _ := strconv.ParseInt(built, 10, 64)
	if s.AppETag == r.etag || r.modified.Unix() <= buildTime || etagMatches(self, r.etag) {
		return false
	}
	next := self + ".new"
	defer os.Remove(next)
	err = download(appName, next, r, func(done, total int64) {
		a.show(view{Screen: "progress", Title: "Updating LANCamp", Text: "Downloading", Done: done, Total: total, Bytes: true})
	})
	if err != nil {
		return false // не вышло - работаем на старой версии
	}
	// Запущенный exe нельзя перезаписать, но можно переименовать.
	if os.Rename(self, self+".old") != nil {
		return false
	}
	if os.Rename(next, self) != nil {
		os.Rename(self+".old", self)
		return false
	}
	s.AppETag = r.etag
	saveState(a.dir, s)
	a.unlock() // новая копия возьмёт блокировку сама
	return restart(self, os.Args[1:]) == nil
}

// serve поднимает страницу на 127.0.0.1 и показывает её в окне.
func (a *app) serve() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // порт 0 - любой свободный
	if err != nil {
		return err
	}
	addr := ln.Addr().String()
	path := "/" + randomHex(16) // секретный адрес: другие сайты и программы его не знают
	srv := &http.Server{Handler: a.handler(addr, path), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()

	a.run(a.start)
	link := "http://" + addr + path + "/"
	if shown := openWindow(link, a.dir, a.quit); shown {
		return nil // окно закрыли
	}
	// Движка для окна в системе нет - та же страница в обычном браузере.
	if err := openBrowser(link); err != nil {
		return err
	}
	for {
		select {
		case <-a.quit:
			time.Sleep(time.Second)
			return nil
		case <-time.After(5 * time.Second):
			a.mu.Lock()
			gone := !a.busy && time.Since(a.lastPoll) > 3*time.Minute // вкладку закрыли
			a.mu.Unlock()
			if gone {
				return nil
			}
		}
	}
}

func (a *app) handler(addr, path string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Чужой Host или Origin - запрос не с нашей страницы.
		origin := r.Header.Get("Origin")
		action, ok := strings.CutPrefix(r.URL.Path, path+"/")
		if r.Host != addr || !ok || (origin != "" && origin != "http://"+addr) {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")

		if r.Method == http.MethodGet && action == "" {
			nonce := randomHex(16)
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'; connect-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'")
			fmt.Fprint(w, strings.ReplaceAll(pageHTML, "NONCE", nonce))
			return
		}
		if r.Method == http.MethodGet && action == "state" {
			a.mu.Lock()
			a.lastPoll = time.Now()
			v := a.v
			a.mu.Unlock()
			writeJSON(w, v)
			return
		}
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		switch action {
		case "install":
			a.run(a.install)
		case "retry":
			a.run(a.start)
		case "play":
			a.run(a.play)
		case "signout":
			a.run(func() error {
				if err := signOut(a.kit); err != nil {
					return err
				}
				return a.next()
			})
		case "signin":
			var in struct {
				Username, Password, Code string
				Ely                      bool
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			root, pass := authURL, in.Password
			if in.Ely {
				root = elyURL
				if in.Code != "" {
					pass += ":" + strings.TrimSpace(in.Code) // так код второго фактора принимает Ely.by
				}
			}
			s, err := authenticate(root, strings.TrimSpace(in.Username), pass)
			a.finishSignIn(w, s, err, "")
			return
		case "invite":
			var in struct{ Invite string }
			a.mu.Lock()
			s := a.pending
			a.mu.Unlock()
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || s == nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			a.finishSignIn(w, s, nil, in.Invite)
			return
		case "close":
			a.close()
		default:
			http.NotFound(w, r)
			return
		}
		writeJSON(w, map[string]string{})
	})
}

// finishSignIn: вход Ely.by сначала меняем на аккаунт LANCamp, потом сохраняем.
func (a *app) finishSignIn(w http.ResponseWriter, s *session, err error, invite string) {
	var pending *session
	if err == nil && s.root == elyURL {
		ely := s
		s, err = linkEly(ely, invite)
		if errors.Is(err, errNoLink) {
			s, err = ely, nil
		}
		if errors.As(err, new(inviteError)) {
			pending = ely
		}
	}
	a.mu.Lock()
	a.pending = pending
	a.mu.Unlock()
	if err == nil {
		err = saveAccount(a.kit, s)
	}
	if err != nil {
		writeJSON(w, map[string]any{"error": err.Error(), "needCode": errors.Is(err, errNeedCode), "needInvite": pending != nil})
		return
	}
	a.run(a.next)
	writeJSON(w, map[string]string{})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
