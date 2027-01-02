package main

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Мир по умолчанию, если список миров ещё ни разу не пришёл.
const (
	defaultServer   = "node1.dev.khandev.xyz"
	defaultInstance = "LANCamp"
)

var (
	serverRe   = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.khandev\.xyz(:[0-9]{1,5})?$`)
	instanceRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,31}$`)
)

// target - во что играть.
type target struct{ server, instance string }

func main() {
	arg := ""
	if len(os.Args) > 1 {
		arg = os.Args[1]
	}
	if arg == "" && setupMode() {
		setLang(loadSettings(dataDir()).Lang)
		runSetup()
		return
	}
	a := newApp(dataDir())
	setLang(loadSettings(a.dir).Lang)

	switch {
	case arg == "":
		// обычный запуск: окно
	case arg == "--uninstall":
		uninstall(a.dir)
		return
	case strings.HasPrefix(arg, "lancamp:"):
		t, err := parse(arg)
		if err != nil {
			fail("This LANCamp link doesn't work: " + err.Error())
		}
		a.target, a.autoplay = t, true
		// Всё готово - запускаем игру сразу, окно не нужно.
		if a.readyToPlay() {
			must := map[string]bool{}
			if game := a.gameFor(t.server); game != "" {
				a.target.instance = instanceFor(game)
				if err := a.readyGame(game); err != nil {
					fail(err.Error())
				}
			} else {
				must = a.mustFor(t.server)
				if err := a.applyMods(must, false); errors.Is(err, errCloseGame) { // другое не вышло - играем с теми, что есть
					fail(err.Error())
				}
			}
			if err := a.launch(); err != nil {
				fail(err.Error())
			}
			a.noteLaunch(len(must) > 0)
			return
		}
	default:
		fail("LANCamp doesn't know this command: " + arg)
	}

	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		fail("Can't create the LANCamp folder: " + err.Error())
	}
	unlock, err := lockFile(filepath.Join(a.dir, "lock"))
	if err != nil {
		if arg == "" && (callBack() || focusWindow(appTitle)) {
			return // окно уже открыто - показали его
		}
		fail("LANCamp is already open. Finish in that window first.")
	}
	defer unlock()
	a.unlock = unlock

	if err := a.serve(); err != nil {
		fail("Can't open the LANCamp window: " + err.Error())
	}
}

// openLauncher открывает сам лаунчер: моды и тонкие настройки живут там.
func (a *app) openLauncher() error {
	exe := launcherPath(a.kit)
	if exe == "" {
		return errors.New("The launcher is missing. Repair the game files in Settings.")
	}
	cmd := exec.Command(exe)
	cmd.Dir = a.kit
	detach(cmd)
	return cmd.Start()
}

// gameFolder - папка игры: сохранения, моды, скриншоты.
func (a *app) gameFolder() string {
	if root := gameRoot(a.kit); dirExists(root) {
		return root
	}
	return filepath.Join(a.kit, "instances", defaultInstance)
}

// parse разбирает lancamp://join?server=...&instance=... и проверяет значения:
// ссылку может подсунуть любой сайт.
func parse(raw string) (target, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return target{}, errors.New("it is broken")
	}
	if u.Scheme != "lancamp" || u.Host != "join" {
		return target{}, errors.New("unknown action")
	}
	q := u.Query()
	t := target{q.Get("server"), q.Get("instance")}
	if t.instance == "" {
		t.instance = defaultInstance
	}
	if !serverRe.MatchString(t.server) {
		return target{}, errors.New("the server is not part of LANCamp")
	}
	if !instanceRe.MatchString(t.instance) {
		return target{}, errors.New("invalid instance name")
	}
	return t, nil
}

func (a *app) launch() error {
	if a.target.instance == defaultInstance && !launcherRunning(a.kit) { // запущенный лаунчер держит настройки у себя и перезапишет файл
		s := loadSettings(a.dir)
		_ = applySettings(a.kit, s)
		_, card := videoCard()
		_ = firstOptions(gameRoot(a.kit), s.Lang, card)
		_ = shareScreen(a.dir, gameRoot(a.kit))
		_ = freeSounds(gameRoot(a.kit))
	}
	exe := launcherPath(a.kit)
	if exe == "" {
		return errors.New("The launcher is missing. Open LANCamp and install it again.")
	}
	cmd := exec.Command(exe, "--launch", a.target.instance, "--server", a.target.server)
	cmd.Dir = a.kit
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return errors.New("Can't start the launcher: " + err.Error())
	}
	return nil
}

func dirExists(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }
