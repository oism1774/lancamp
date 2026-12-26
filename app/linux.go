//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const (
	kitName = "LANCamp.tar.gz"
	appName = "" // программу обновляет пакет .deb
)

func dataHome() string {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fail("Can't find your home folder: " + err.Error())
	}
	return filepath.Join(home, ".local", "share")
}

func dataDir() string { return filepath.Join(dataHome(), "lancamp") }

// installSelf: саму программу, ярлык и ссылки lancamp:// ставит .deb. Здесь
// только убираем запись прежней версии: она лежит в домашней папке и перекрывает новую.
func installSelf(string) error {
	old := filepath.Join(dataHome(), "applications", "lancamp.desktop")
	data, err := os.ReadFile(old)
	if err == nil && strings.Contains(string(data), "x-scheme-handler/lancamp") {
		if err := os.Remove(old); err != nil {
			return err
		}
		_ = exec.Command("update-desktop-database", filepath.Dir(old)).Run()
	}
	if err := exec.Command("xdg-mime", "default", "lancamp.desktop", "x-scheme-handler/lancamp").Run(); err != nil {
		return fmt.Errorf("xdg-mime: %w", err)
	}
	return nil
}

func installedSelf(string) string { return "" }

func restart(string, []string) error { return errors.New("not used on Linux") }

func uninstall(dir string) {
	if !ask("Remove the game and its settings from this computer? Your account and the camp's worlds stay on the server.") {
		return
	}
	if launcherRunning(filepath.Join(dir, "kit")) {
		fail("Close the game and the launcher first.")
	}
	if err := os.RemoveAll(dir); err != nil {
		fail("Can't remove LANCamp: " + err.Error())
	}
	info("The game is removed. To remove the app itself, uninstall the lancamp package.")
}

func launcherPath(kit string) string {
	for _, p := range []string{"FreesmLauncher", "freesmlauncher", "bin/freesmlauncher"} {
		p = filepath.Join(kit, p)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// launcherRunning ищет процессы, которые запущены из папки набора или работают в ней.
func launcherRunning(kit string) bool {
	if real, err := filepath.EvalSymlinks(kit); err == nil {
		kit = real
	}
	links, _ := filepath.Glob("/proc/[0-9]*/exe")
	cwds, _ := filepath.Glob("/proc/[0-9]*/cwd")
	for _, l := range append(links, cwds...) {
		if p, err := os.Readlink(l); err == nil && (p == kit || strings.HasPrefix(p, kit+"/")) {
			return true
		}
	}
	return false
}

func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// detach: игра живёт в своём сеансе и не закрывается вместе с нами.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func msg(kind, text string) bool {
	text = tr(text)
	return exec.Command("zenity", kind, "--title=LANCamp", "--no-markup", "--width=360", "--text="+text).Run() == nil
}

func info(text string) {
	fmt.Fprintln(os.Stderr, "LANCamp:", text)
	msg("--info", text)
}

func fail(text string) {
	fmt.Fprintln(os.Stderr, "LANCamp:", text)
	if !msg("--error", text) {
		_ = exec.Command("notify-send", "LANCamp", tr(text)).Run()
	}
	os.Exit(1)
}

func ask(text string) bool { return msg("--question", text) }

func openBrowser(link string) error { return exec.Command("xdg-open", link).Start() }

func openFolder(dir string) error { return exec.Command("xdg-open", dir).Start() }

// totalMemory - память компьютера в МБ.
func totalMemory() int {
	var i syscall.Sysinfo_t
	if syscall.Sysinfo(&i) != nil {
		return 0
	}
	return int(uint64(i.Totalram) * uint64(i.Unit) >> 20)
}

func focusWindow(string) bool { return false } // в Wayland чужое окно вперёд не вывести

// downloadDirs - куда браузер складывает загрузки.
func downloadDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dirs := []string{filepath.Join(home, "Downloads"), filepath.Join(home, "Загрузки")}
	if out, err := exec.Command("xdg-user-dir", "DOWNLOAD").Output(); err == nil {
		if d := strings.TrimSpace(string(out)); d != "" && d != home && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}
