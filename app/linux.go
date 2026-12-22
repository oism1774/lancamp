//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Файл-описание приложения для рабочего стола (стандарт freedesktop).
// MimeType x-scheme-handler/lancamp говорит: этот exe открывает ссылки lancamp://
const desktopFile = `[Desktop Entry]
Type=Application
Name=LANCamp
Exec=%s %%u
MimeType=x-scheme-handler/lancamp;
NoDisplay=true
Terminal=false
`

var plainPathRe = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

// execArg готовит путь для строки Exec. Простой путь пишем без кавычек:
// xdg-open 1.1.3 (Debian 12, Ubuntu 24.04) путь в кавычках не находит.
func execArg(path string) string {
	if plainPathRe.MatchString(path) {
		return path
	}
	esc := strings.NewReplacer(`\\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`)
	return `"` + esc.Replace(path) + `"`
}

func appsDir() (string, error) {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "applications"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "applications"), nil
}

// register кладёт lancamp.desktop в ~/.local/share/applications и делает его
// обработчиком схемы lancamp:// для текущего пользователя (без root).
func register(self string) error {
	dir, err := appsDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "lancamp.desktop"), []byte(fmt.Sprintf(desktopFile, execArg(self))), 0o644); err != nil {
		return err
	}
	if err := exec.Command("xdg-mime", "default", "lancamp.desktop", "x-scheme-handler/lancamp").Run(); err != nil {
		return fmt.Errorf("xdg-mime: %w", err)
	}
	_ = exec.Command("update-desktop-database", dir).Run() // не везде установлен, это не страшно
	return nil
}

func unregister() error {
	dir, err := appsDir()
	if err != nil {
		return err
	}
	err = os.Remove(filepath.Join(dir, "lancamp.desktop"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = exec.Command("update-desktop-database", dir).Run()
	return nil
}

// launcherPath ищет Freesm рядом с lancamp: скрипт запуска portable-сборки,
// сам бинарник в bin/ или AppImage.
func launcherPath(dir string) (string, error) {
	for _, p := range []string{
		filepath.Join(dir, "FreesmLauncher"),
		filepath.Join(dir, "freesmlauncher"),
		filepath.Join(dir, "bin", "freesmlauncher"),
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*.AppImage")); len(m) > 0 {
		return m[0], nil
	}
	return "", errors.New("the launcher is not in the same folder as lancamp")
}

// Сообщения: zenity (окно), иначе notify-send (уведомление), иначе в stderr.
func msg(text string, isErr bool) {
	kind := "--info"
	if isErr {
		kind = "--error"
	}
	if exec.Command("zenity", kind, "--title=LANCamp", "--text="+text).Run() == nil {
		return
	}
	if exec.Command("notify-send", "LANCamp", text).Run() == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "LANCamp:", text)
}

func info(text string) { msg(text, false) }

func fail(text string) {
	msg(text, true)
	os.Exit(1)
}

func openBrowser(link string) error {
	return exec.Command("xdg-open", link).Start()
}
