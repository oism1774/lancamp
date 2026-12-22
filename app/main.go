package main

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
)

var (
	serverRe   = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.khandev\.xyz(:[0-9]{1,5})?$`)
	instanceRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
)

func main() {
	self, err := os.Executable()
	if err != nil {
		fail("Can't find the path to lancamp: " + err.Error())
	}
	dir := filepath.Dir(self)

	arg := "--register" // двойной клик без аргументов
	if len(os.Args) > 1 {
		arg = os.Args[1]
	}

	switch arg {
	case "--register":
		// Регистрируем lancamp://, при первом запуске сразу просим войти.
		if err := register(self); err != nil {
			fail("Can't register lancamp:// links: " + err.Error())
		}
		if signedIn(dir) {
			info("LANCamp is ready. Go back to the site and press PLAY.")
			return
		}
		mustLogin(dir, false)
	case "--login":
		mustLogin(dir, false)
	case "--unregister":
		if err := unregister(); err != nil {
			fail("Can't remove lancamp:// links: " + err.Error())
		}
		info("lancamp:// links are turned off.")
	default:
		// Аргумент - ссылка от браузера.
		server, instance, err := parse(arg)
		if err != nil {
			fail("This LANCamp link doesn't work: " + err.Error())
		}
		if !signedIn(dir) {
			mustLogin(dir, true)
		}
		play(dir, server, instance)
	}
}

func mustLogin(dir string, playing bool) {
	err := login(dir, playing)
	if errors.Is(err, errLoginTimeout) {
		os.Exit(1) // вкладку закрыли и не вошли, лишнее окно не показываем
	}
	if err != nil {
		fail("Can't sign in: " + err.Error())
	}
}

func play(dir, server, instance string) {
	launcher, err := launcherPath(dir)
	if err != nil {
		fail(err.Error())
	}
	cmd := exec.Command(launcher, "--launch", instance, "--server", server)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		fail("Can't start the launcher: " + err.Error())
	}
}

// parse разбирает lancamp://join?server=...&instance=... и проверяет значения.
func parse(raw string) (server, instance string, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", err
	}
	if u.Scheme != "lancamp" || u.Host != "join" {
		return "", "", errors.New("unknown action")
	}
	q := u.Query()
	server = q.Get("server")
	instance = q.Get("instance")
	if instance == "" {
		instance = "LANCamp"
	}
	if !serverRe.MatchString(server) {
		return "", "", errors.New("the server is not part of LANCamp")
	}
	if !instanceRe.MatchString(instance) {
		return "", "", errors.New("invalid instance name")
	}
	return server, instance, nil
}
