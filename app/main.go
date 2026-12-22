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

// Куда ведёт кнопка Play в самой программе. С сайта сервер приходит в ссылке.
const (
	defaultServer   = "node1.dev.khandev.xyz"
	defaultInstance = "LANCamp"
)

var (
	serverRe   = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.khandev\.xyz(:[0-9]{1,5})?$`)
	instanceRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
)

// target - во что играть.
type target struct{ server, instance string }

func main() {
	arg := ""
	if len(os.Args) > 1 {
		arg = os.Args[1]
	}
	a := newApp(dataDir())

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
			if err := a.launch(); err != nil {
				fail(err.Error())
			}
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
		fail("LANCamp is already open. Finish in that window first.")
	}
	defer unlock()
	a.unlock = unlock

	if err := a.serve(); err != nil {
		fail("Can't open the LANCamp window: " + err.Error())
	}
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
