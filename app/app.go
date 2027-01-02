package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Когда собрана программа (unix-время), задаётся при сборке через -ldflags.
var built = "0"

var version = "dev" // ставит сборка

//go:embed page.html
var pageHTML string

//go:embed ui
var uiFiles embed.FS

// view - всё, что страница знает о происходящем. Она спрашивает его по /state.
type view struct {
	Screen   string  `json:"screen"` // loading, welcome, progress, signin, browser, ready, playing, error
	Title    string  `json:"title"`
	Text     string  `json:"text"`
	Name     string  `json:"name"`
	Done     int64   `json:"done"`
	Total    int64   `json:"total"`
	Spaces   []space `json:"spaces"`
	Notice   string  `json:"notice"`
	NoticeID int     `json:"noticeId"` // одинаковое сообщение можно показать дважды
	Bytes    bool    `json:"bytes"`    // Done и Total - байты, показывать как МБ
	Fresh    *fresh  `json:"fresh,omitempty"`
}

// fresh - обновление, которое вышло, пока LANCamp открыт.
type fresh struct {
	Version string `json:"version"` // пусто - обновились только файлы игры
	Package bool   `json:"package"` // ставит не сама программа, а система: нужен новый пакет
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

	setup bool   // это окно установщика
	lang  string // язык, который выбрали в нём
	old   error  // почему не вышло обновить саму программу

	fresh *fresh

	warn string // что сказать, когда вернёмся на главный экран

	ely     *elyLogin            // вход через Ely.by, который идёт в браузере
	catalog map[string]time.Time // что лежало в загрузках, когда открыли каталог скинов
	hadMaps map[string]time.Time // то же для карт с CurseForge
	found   *foundMap            // карта, из которой собираются делать событие
	sent    sending              // файл, который сейчас уходит на сервер
	port    int                  // порт нашей страницы на 127.0.0.1

	quit   chan struct{}
	once   sync.Once
	unlock func()
}

// Страница сервера в Pelican.
var panelRe = regexp.MustCompile(`^https://[a-z0-9.-]+\.khandev\.xyz(/server/[a-z0-9]+)?$`)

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
		return a.play(false)
	default:
		v := view{Screen: "ready", Name: name, Spaces: loadSpaces(a.dir, a.kit)}
		if a.warn != "" {
			v.Notice, v.NoticeID, a.warn = a.warn, int(time.Now().UnixMilli()), ""
		}
		a.show(v)
	}
	return nil
}

func (a *app) play(bare bool) error {
	must := map[string]bool{}
	if game := a.gameFor(a.target.server); game != "" {
		a.target.instance = instanceFor(game)
		if err := a.readyGame(game); errors.Is(err, errNewGame) {
			a.warn, a.autoplay = err.Error(), false
			return a.next()
		} else if err != nil {
			return err
		}
	} else if must = a.mustFor(a.target.server); false {
	} else if err := a.applyMods(must, bare); errors.Is(err, errCloseGame) {
		a.warn, a.autoplay = err.Error(), false
		return a.next()
	} else if err != nil {
		a.warn = "The new mods didn't download, so the game starts without the changes."
	}
	if err := a.launch(); err != nil {
		return err
	}
	a.noteLaunch(len(must) > 0 && !bare)
	s := loadSettings(a.dir)
	leave := a.autoplay || s.CloseOnPlay
	a.autoplay = false
	s.LastWorld = a.target.server
	_ = saveSettings(a.dir, s)
	a.show(view{Screen: "playing"})
	time.AfterFunc(afterPlay, func() {
		if leave {
			if !tuck() {
				a.close()
				return
			}
			go a.comeBack()
		}
		a.run(a.next)
	})
	return nil
}

var afterPlay = 8 * time.Second

// comeBack ждёт, пока игра закроется, и возвращает спрятанное окно.
func (a *app) comeBack() {
	started, quiet := time.Now(), 0
	for quiet < 2 { // между лаунчером и игрой бывает пауза
		select {
		case <-a.quit:
			return
		case <-time.After(lookEvery):
		}
		if launcherRunning(a.kit) || time.Since(started) < settle {
			quiet = 0
		} else {
			quiet++
		}
	}
	untuck()
}

var lookEvery = 3 * time.Second

// update - кнопка в настройках: проверить программу и набор, repair - скачать набор заново.
func (a *app) update(repair bool) error {
	notice := "Everything is up to date."
	if launcherRunning(a.kit) {
		notice = "Close the game and the launcher first, then try again."
	} else if repair {
		r, err := head(kitName, 10*time.Second)
		if err != nil {
			return err
		}
		if err := a.installKit(r, "Repairing the game files"); err != nil {
			return err
		}
		notice = "The game files are fresh again."
	} else {
		if _, err := head(kitName, 10*time.Second); err != nil {
			notice = "Can't check for updates right now. Try again later."
		} else if err := a.start(); err != nil {
			return err
		} else if a.old != nil {
			notice = "The update didn't download. Try again later."
		} else if v := newerPackage(); v != "" {
			notice = fmt.Sprintf("LANCamp %s is out. Download the fresh package from the site and install it.", v)
		}
	}
	a.mu.Lock()
	ready := a.v.Screen == "ready"
	a.mu.Unlock()
	if !ready {
		select {
		case <-a.quit: // программа обновилась и перезапускается
			return nil
		default:
		}
		if err := a.next(); err != nil {
			return err
		}
	}
	a.lookForUpdate()
	a.mu.Lock()
	a.v.Notice, a.v.NoticeID = notice, int(time.Now().UnixMilli())
	a.mu.Unlock()
	return nil
}

// spacesNow - пространства с состоянием серверов. Заодно подхватывает новые.
func (a *app) spacesNow() []spaceStatus {
	list := loadSpaces(a.dir, a.kit)
	a.mu.Lock()
	if a.v.Screen == "ready" {
		a.v.Spaces = list
	}
	a.mu.Unlock()
	out, bad := pingSpaces(list), a.trouble()
	for _, s := range out {
		for i := range s.Worlds {
			s.Worlds[i].Trouble = bad != "" && s.Worlds[i].Server == bad
		}
	}
	return out
}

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

// newerSelf - лежит ли на сервере программа новее этой.
func (a *app) newerSelf(self string) (remoteFile, bool, error) {
	r, err := head(appName, 5*time.Second)
	if err != nil {
		return r, false, err
	}
	buildTime, _ := strconv.ParseInt(built, 10, 64)
	return r, loadState(a.dir).AppETag != r.etag && r.modified.Unix() > buildTime && !etagMatches(self, r.etag), nil
}

// LANCamp может часами ждать у часов, пока идёт игра, а обновляется он при запуске.
// Поэтому раз в час только смотрим, не вышло ли новое. Ставит человек, кнопкой.
var (
	firstLook = 20 * time.Second
	nextLook  = time.Hour
)

func (a *app) watchUpdates() {
	for wait := firstLook; ; wait = nextLook {
		select {
		case <-a.quit:
			return
		case <-time.After(wait):
		}
		if a.installed() {
			a.lookForUpdate()
		}
	}
}

func (a *app) lookForUpdate() {
	var found *fresh
	if self := installedSelf(a.dir); self != "" && appName != "" {
		r, newer, err := a.newerSelf(self)
		if err != nil {
			return // нет связи: что знали, то и знаем
		}
		if newer {
			found = &fresh{Version: r.version}
		}
	} else if v := newerPackage(); v != "" {
		found = &fresh{Version: v, Package: true}
	}
	if found == nil {
		r, err := head(kitName, 10*time.Second)
		if err != nil {
			return
		}
		if r.etag != loadState(a.dir).KitETag {
			found = &fresh{}
		}
	}
	a.mu.Lock()
	a.fresh = found
	a.mu.Unlock()
}

// updateSelf обновляет саму программу. Работает там, где она лежит в папке
// пользователя (Windows). На Linux программой управляет пакет.
func (a *app) updateSelf() bool {
	a.old = nil
	self := installedSelf(a.dir)
	if self == "" || appName == "" {
		return false
	}
	os.Remove(self + ".old") // остался от прошлого обновления
	r, newer, err := a.newerSelf(self)
	if err != nil {
		a.old = err
		return false
	}
	if !newer {
		return false
	}
	s := loadState(a.dir)
	next := self + ".new"
	defer os.Remove(next)
	err = download(appName, next, r, func(done, total int64) {
		a.show(view{Screen: "progress", Title: "Updating LANCamp", Text: "Downloading", Done: done, Total: total, Bytes: true})
	})
	if err == nil && !etagMatches(next, r.etag) {
		err = errOffline
	}
	if a.old = err; err != nil {
		return false // не вышло - работаем на старой версии
	}
	// Запущенный exe нельзя перезаписать, но можно переименовать.
	if a.old = os.Rename(self, self+".old"); a.old != nil {
		return false
	}
	if a.old = os.Rename(next, self); a.old != nil {
		os.Rename(self+".old", self)
		return false
	}
	s.AppETag = r.etag
	saveState(a.dir, s)
	a.unlock() // новая копия возьмёт блокировку сама
	args := os.Args[1:]
	if !a.autoplay {
		args = nil // пришли по ссылке, но уже поиграли: второй раз игру не запускаем
	}
	return restart(self, args) == nil
}

// serve поднимает страницу на 127.0.0.1 и показывает её в окне.
func (a *app) serve() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // порт 0 - любой свободный
	if err != nil {
		return err
	}
	addr := ln.Addr().String()
	a.port = ln.Addr().(*net.TCPAddr).Port
	path := "/" + randomHex(16) // секретный адрес: другие сайты и программы его не знают
	srv := &http.Server{Handler: a.handler(addr, path), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()

	title := appTitle
	if a.setup {
		title = setupTitle
	} else {
		cleanSends(a.dir)
		a.run(a.start)
		go a.watchUpdates()
	}
	window := a.dir // у установщика a.dir меняется, а окно остаётся на месте
	link := "http://" + addr + path + "/"
	if shown := openWindow(link, window, title, a.quit); shown {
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
		if r.Host == addr && !ok {
			a.elyReturn(w, r)
			return
		}
		if r.Host != addr || (origin != "" && origin != "http://"+addr) {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox") // картинки и данные - не страницы

		if r.Method == http.MethodGet && action == "" {
			nonce := randomHex(16)
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'; connect-src 'self'; img-src 'self' blob:; font-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'")
			fmt.Fprint(w, strings.NewReplacer("NONCE", nonce, "UILANG", langName(), "RUSSIAN", ruJSON).Replace(pageHTML))
			return
		}
		if r.Method == http.MethodGet && action == "state" {
			a.mu.Lock()
			a.lastPoll = time.Now()
			v := a.v
			v.Fresh = a.fresh
			a.mu.Unlock()
			v.Title, v.Text, v.Notice = tr(v.Title), tr(v.Text), tr(v.Notice)
			writeJSON(w, v)
			return
		}
		if r.Method == http.MethodGet && a.get(w, r, action) {
			return
		}
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if a.setup {
			a.setupPost(w, r, action)
			return
		}
		switch action {
		case "install":
			a.run(a.install)
		case "retry":
			a.run(a.start)
		case "site": // новый пакет для Linux
			answer(w, openBrowser("https://lancamp.khandev.xyz"))
			return
		case "update":
			a.run(func() error { return a.update(false) })
		case "repair":
			a.run(func() error { return a.update(true) })
		case "settings":
			s := loadSettings(a.dir)
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&s) != nil || s.Memory < 0 || s.Memory > maxMemory() || (s.Size != 0 && (s.Size < 70 || s.Size > 150)) || s.Level < 0 || s.Level > 3 || len(s.Shader) > 64 || len(s.Seen) > 20 || s.Camera < -3 || s.Camera > 5 || (s.Lang != "" && s.Lang != "ru" && s.Lang != "en") {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			setLang(s.Lang)
			answer(w, saveSettings(a.dir, s))
			return
		case "skin":
			var in struct {
				Image []byte // base64
				Slim  bool
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in) != nil {
				answer(w, errors.New("This picture is too big for a skin."))
				return
			}
			answer(w, uploadSkin(a.kit, in.Image, in.Slim))
			return
		case "resetskin":
			answer(w, resetSkin(a.kit))
			return
		case "adminmods":
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
			if err == nil {
				_, err = adminCall(a.kit, http.MethodPost, "/admin/mods", data)
			}
			answer(w, err)
			return
		case "camp": // правка лагеря: ответ страница разбирает сама
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
			if err == nil {
				data, err = adminCall(a.kit, http.MethodPost, "/admin/camp", data)
			}
			if err != nil {
				answer(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write(data)
			return
		case "send": // своя карта или плагин
			answer(w, a.receive(w, r))
			return
		case "takefile": // файл с сервера в загрузки
			var in struct{ ID, Path string }
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			name, err := a.takeFile(in.ID, in.Path)
			if err != nil {
				answer(w, err)
				return
			}
			writeJSON(w, map[string]string{"name": name})
			return
		case "pack":
			var in struct {
				ID     string
				Remove bool
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			if in.Remove {
				answer(w, a.removePack(in.ID))
			} else {
				answer(w, a.addPack(in.ID))
			}
			return
		case "modpage":
			var in struct{ Kind, Slug string }
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			link, err := modrinthPage(in.Kind, in.Slug)
			if err == nil {
				err = openBrowser(link)
			}
			answer(w, err)
			return
		case "panel":
			var in struct{ URL string }
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || !panelRe.MatchString(in.URL) {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			answer(w, openBrowser(in.URL))
			return
		case "code":
			answer(w, openBrowser(ownSource))
			return
		case "source":
			answer(w, openBrowser(launcherSource))
			return
		case "folder":
			answer(w, openFolder(a.gameFolder()))
			return
		case "launcher":
			answer(w, a.openLauncher())
			return
		case "findmap": // страница карты или поиск на CurseForge
			var in struct{ Slug, Text string }
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || len(in.Text) > 200 {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			answer(w, a.openCurse(in.Slug, in.Text))
			return
		case "takemap":
			m, err := a.takeMap(w, r)
			if err != nil {
				answer(w, err)
				return
			}
			writeJSON(w, m)
			return
		case "ownevent":
			var in newEvent
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			answer(w, a.startOwn(in))
			return
		case "elyskins":
			seen := pictures(downloadDirs())
			a.mu.Lock()
			a.catalog = seen
			a.mu.Unlock()
			answer(w, openBrowser("https://ely.by/skins"))
			return
		case "uninstall":
			self, err := os.Executable()
			if err == nil {
				cmd := exec.Command(self, "--uninstall")
				detach(cmd)
				err = cmd.Start()
			}
			answer(w, err)
			if err == nil {
				time.AfterFunc(300*time.Millisecond, a.close)
			}
			return
		case "play":
			var in struct {
				Server string
				Bare   bool // без обязательных модов этого мира, один раз
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || !serverRe.MatchString(in.Server) {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			a.run(func() error {
				a.target = target{in.Server, defaultInstance}
				return a.play(in.Bare && a.trouble() == in.Server)
			})
		case "signout":
			a.run(func() error {
				if err := signOut(a.kit); err != nil {
					return err
				}
				return a.next()
			})
		case "signin":
			var in struct{ Username, Password string }
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			s, err := authenticate(strings.TrimSpace(in.Username), in.Password)
			if err == nil {
				err = saveAccount(a.kit, s)
			}
			if err != nil {
				writeJSON(w, map[string]string{"error": tr(err.Error())})
				return
			}
			a.run(a.next)
		case "ely":
			a.run(a.startEly)
		case "cancel":
			a.mu.Lock()
			a.ely = nil
			a.mu.Unlock()
			a.run(a.next)
		case "close":
			a.close()
		default:
			http.NotFound(w, r)
			return
		}
		writeJSON(w, map[string]string{})
	})
}

// get - то, что страница читает: картинки, шрифты, миры, скин, настройки.
func (a *app) get(w http.ResponseWriter, r *http.Request, action string) bool {
	switch action {
	case "spaces":
		writeJSON(w, a.spacesNow())
	case "mods":
		writeJSON(w, a.modsPage())
	case "browse": // каталог Modrinth
		out, err := a.browse(r.URL.Query())
		if err != nil {
			answer(w, err)
			break
		}
		writeJSON(w, out)
	case "companions":
		out, err := a.companions(r.URL.Query().Get("ids"))
		if err != nil {
			answer(w, err)
			break
		}
		writeJSON(w, out)
	case "builds":
		out, err := a.builds(r.URL.Query().Get("id"))
		if err != nil {
			answer(w, err)
			break
		}
		writeJSON(w, out)
	case "running": // моды и шейдеры игра читает только при запуске
		writeJSON(w, map[string]bool{"running": launcherRunning(a.kit)})
	case "project":
		out, err := project(r.URL.Query().Get("kind"), r.URL.Query().Get("slug"))
		if err != nil {
			answer(w, err)
			break
		}
		writeJSON(w, out)
	case "icon":
		icon(w, r.URL.Query().Get("u"))
	case "sending":
		writeJSON(w, a.sendState())
	case "packs":
		writeJSON(w, loadPacks(a.dir))
	case "camp", "campworld": // управление лагерем, если этот человек - админ
		path := "/admin/camp"
		if action == "campworld" {
			path = "/admin/world?" + url.Values{"id": {r.URL.Query().Get("id")}, "tab": {r.URL.Query().Get("tab")}, "path": {r.URL.Query().Get("path")}}.Encode()
		} else if r.URL.Query().Has("fresh") {
			path += "?fresh"
		}
		data, err := adminCall(a.kit, http.MethodGet, path, nil)
		if errors.Is(err, errNotAdmin) {
			writeJSON(w, map[string]any{"admin": false})
			break
		}
		if err != nil {
			answer(w, err)
			break
		}
		writeJSON(w, translated(data))
	case "newmap": // карта, которую человек только что скачал
		m, ok := a.freshMap(downloadDirs())
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			break
		}
		writeJSON(w, m)
	case "downloaded": // скин, который человек только что скачал в каталоге
		a.mu.Lock()
		seen := a.catalog
		a.mu.Unlock()
		if data := freshSkin(downloadDirs(), seen); data != nil && seen != nil {
			w.Header().Set("Content-Type", "image/png")
			w.Write(data)
			break
		}
		w.WriteHeader(http.StatusNoContent)
	case "settings":
		writeJSON(w, struct {
			settings
			MaxMemory int    `json:"maxMemory"`
			Version   string `json:"version"`
		}{loadSettings(a.dir), maxMemory(), version})
	case "skin":
		image, model, err := currentSkin(a.kit)
		writeSkin(w, image, model, err)
	case "skinof": // скин другого игрока по нику
		nick := r.URL.Query().Get("name")
		if !nickRe.MatchString(nick) {
			w.WriteHeader(http.StatusNoContent)
			break
		}
		image, model, err := skinOf(nick)
		writeSkin(w, image, model, err)
	case "elyskin": // сменился ли скин на Ely.by, пока человек выбирает его в каталоге
		ref, err := elySkin(a.kit)
		if err != nil && !errors.Is(err, errNoPlayer) {
			http.Error(w, "ely.by", http.StatusBadGateway)
			break
		}
		writeJSON(w, map[string]any{"key": ref.URL + " " + ref.Model, "found": err == nil})
	case "nick": // свободен ли ник на Ely.by
		state := "bad"
		if nick := r.URL.Query().Get("name"); nickRe.MatchString(nick) {
			switch _, err := playerID(elyURL+"/api", nick); {
			case err == nil:
				state = "taken"
			case errors.Is(err, errNoPlayer):
				state = "free"
				// Свободен на Ely.by, но такой ник уже может носить аккаунт лагеря.
				if _, err := playerID(authURL+"/api", nick); err == nil {
					state = "camp"
				}
			default:
				state = "unknown" // Ely.by не ответил: проверит сам при регистрации
			}
		}
		writeJSON(w, map[string]string{"state": state})
	default:
		name, ok := strings.CutPrefix(action, "ui/")
		if !ok {
			return false
		}
		data, err := uiFiles.ReadFile("ui/" + name)
		if err != nil {
			return false
		}
		w.Header().Set("Content-Type", map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".json": "application/json", ".svg": "image/svg+xml", ".woff2": "font/woff2", ".txt": "text/plain; charset=utf-8"}[filepath.Ext(name)])
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.Write(data)
	}
	return true
}

// translated переводит сообщения сервера внутри ответа: что не так с панелью и с миром.
func translated(data []byte) any {
	var v any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return map[string]any{}
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			for k, x := range v {
				if s, ok := x.(string); ok && (k == "error" || k == "panel") {
					v[k] = tr(s)
				} else if k != "console" {
					walk(x)
				}
			}
		}
	}
	walk(v)
	return v
}

func writeSkin(w http.ResponseWriter, image []byte, model string, err error) {
	switch {
	case errors.Is(err, errNoPlayer) || (err == nil && image == nil):
		w.WriteHeader(http.StatusNoContent)
	case err != nil:
		http.Error(w, "skin", http.StatusBadGateway)
	default:
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Model", model)
		w.Write(image)
	}
}

// answer: пустой объект или текст ошибки для страницы.
func answer(w http.ResponseWriter, err error) {
	if err != nil {
		writeJSON(w, map[string]string{"error": tr(err.Error())})
		return
	}
	writeJSON(w, map[string]string{})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
