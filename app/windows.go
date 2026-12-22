//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const classes = `Software\Classes\lancamp`

// register пишет схему lancamp:// в HKCU: только для текущего пользователя, без админа.
func register(self string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, classes, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("", "URL:LANCamp"); err != nil {
		return err
	}
	if err := k.SetStringValue("URL Protocol", ""); err != nil {
		return err
	}
	c, _, err := registry.CreateKey(registry.CURRENT_USER, classes+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer c.Close()
	return c.SetStringValue("", `"`+self+`" "%1"`)
}

// unregister удаляет ключи снизу вверх: Windows не удаляет ключ с подключами.
func unregister() error {
	for _, p := range []string{`\shell\open\command`, `\shell\open`, `\shell`, ``} {
		if err := registry.DeleteKey(registry.CURRENT_USER, classes+p); err != nil && err != registry.ErrNotExist {
			return err
		}
	}
	return nil
}

func msg(text string, flags uint32) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("LANCamp")
	windows.MessageBox(0, t, c, flags)
}

func info(text string) { msg(text, 0x40) } // MB_ICONINFORMATION

func fail(text string) {
	msg(text, 0x10) // MB_ICONERROR
	os.Exit(1)
}

// launcherPath - Freesm лежит рядом с lancamp.exe.
func launcherPath(dir string) (string, error) {
	return filepath.Join(dir, "freesmlauncher.exe"), nil
}

func openBrowser(link string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Start()
}
