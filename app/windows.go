//go:build windows

package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	kitName = "LANCamp.zip"
	appName = "LANCamp-Setup.exe" // он же и установленная программа

	classKey     = `Software\Classes\lancamp`
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\LANCamp`
)

func dataDir() string {
	local := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		fail("Can't find the AppData folder.")
	}
	return filepath.Join(local, "LANCamp")
}

func exePath(dir string) string { return filepath.Join(dir, "LANCamp.exe") }

// installedSelf - путь к программе, если запущена установленная копия.
func installedSelf(dir string) string {
	self, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Clean(self), exePath(dir)) {
		return ""
	}
	return self
}

// installSelf копирует программу в AppData, регистрирует lancamp://, ставит
// ярлык в Start и запись в Installed apps. Всё в HKCU, без админа.
func installSelf(dir string) error {
	exe := exePath(dir)
	if installedSelf(dir) == "" {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		if err := copyFile(self, exe+".new"); err != nil {
			return err
		}
		os.Remove(exe + ".old")
		if err := os.Rename(exe, exe+".old"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Rename(exe+".new", exe); err != nil {
			return err
		}
	}
	for _, v := range []struct{ key, name, value string }{
		{classKey, "", "URL:LANCamp"},
		{classKey, "URL Protocol", ""},
		{classKey + `\DefaultIcon`, "", `"` + exe + `",0`},
		{classKey + `\shell\open\command`, "", `"` + exe + `" "%1"`},
		{uninstallKey, "DisplayName", "LANCamp"},
		{uninstallKey, "DisplayIcon", exe},
		{uninstallKey, "Publisher", "LANCamp"},
		{uninstallKey, "InstallLocation", dir},
		{uninstallKey, "UninstallString", `"` + exe + `" --uninstall`},
	} {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, v.key, registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = k.SetStringValue(v.name, v.value)
		k.Close()
		if err != nil {
			return err
		}
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE); err == nil {
		k.SetDWordValue("NoModify", 1)
		k.SetDWordValue("NoRepair", 1)
		k.Close()
	}
	return createShortcut(shortcutPath(), exe, dir)
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

func shortcutPath() string {
	return filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\LANCamp.lnk`)
}

// createShortcut создаёт .lnk через COM-объект ShellLink: другого API у Windows нет.
func createShortcut(lnk, exe, dir string) error {
	ole := windows.NewLazySystemDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2) // STA
	if int32(hr) >= 0 {
		defer ole.NewProc("CoUninitialize").Call()
	}
	clsid := windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidLink := windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidFile := windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}

	type object struct{ vtbl *[32]uintptr }
	call := func(o *object, method int, args ...uintptr) error {
		hr, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
		if int32(hr) < 0 {
			return syscall.Errno(uint32(hr))
		}
		return nil
	}
	str := func(s string) uintptr {
		p, _ := windows.UTF16PtrFromString(s)
		return uintptr(unsafe.Pointer(p))
	}

	var link, file *object
	hr, _, _ = ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&clsid)), 0, 1,
		uintptr(unsafe.Pointer(&iidLink)), uintptr(unsafe.Pointer(&link)))
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	defer call(link, 2)                              // Release
	if err := call(link, 20, str(exe)); err != nil { // SetPath
		return err
	}
	if err := call(link, 9, str(dir)); err != nil { // SetWorkingDirectory
		return err
	}
	if err := call(link, 0, uintptr(unsafe.Pointer(&iidFile)), uintptr(unsafe.Pointer(&file))); err != nil {
		return err
	}
	defer call(file, 2)
	return call(file, 6, str(lnk), 1) // IPersistFile::Save
}

func uninstall(dir string) {
	if !ask("Remove LANCamp and the game from this computer? Single-player worlds in this copy will be deleted too. Your account and the camp's worlds stay on the server.") {
		return
	}
	if launcherRunning(filepath.Join(dir, "kit")) {
		fail("Close the game and the launcher first.")
	}
	unlock, err := lockFile(filepath.Join(dir, "lock"))
	if err != nil {
		fail("Close the LANCamp window first.")
	}
	unlock()
	for _, k := range []string{classKey + `\shell\open\command`, classKey + `\shell\open`, classKey + `\shell`, classKey + `\DefaultIcon`, classKey, uninstallKey} {
		registry.DeleteKey(registry.CURRENT_USER, k)
	}
	os.Remove(shortcutPath())
	if err := os.RemoveAll(filepath.Join(dir, "kit")); err != nil {
		fail("Can't remove some files: " + err.Error())
	}
	info("LANCamp is removed.")
	// Запущенный exe сам себя удалить не может: это делает cmd через пару секунд после выхода.
	cmd := exec.Command("cmd.exe")
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true,
		CmdLine: `cmd.exe /d /c "ping -n 3 127.0.0.1 >nul & rmdir /s /q "` + dir + `""`}
	cmd.Start()
}

func restart(exe string, args []string) error { return exec.Command(exe, args...).Start() }

func launcherPath(kit string) string {
	p := filepath.Join(kit, "freesmlauncher.exe")
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
		return p
	}
	return ""
}

// launcherRunning: запущенный exe Windows не даёт открыть на запись.
func launcherRunning(kit string) bool {
	files := []string{filepath.Join(kit, "freesmlauncher.exe")}
	for _, g := range []string{`java\bin\java*.exe`, `java\*\bin\java*.exe`} {
		m, _ := filepath.Glob(filepath.Join(kit, g))
		files = append(files, m...)
	}
	for _, p := range files {
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err == nil {
			f.Close()
		} else if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_USER_MAPPED_FILE) {
			return true
		}
	}
	return false
}

func lockFile(path string) (func(), error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Режим доступа 0: пока файл открыт, второй раз его никто не откроет.
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, 0, 0)
	if err != nil {
		return nil, err
	}
	closed := false
	return func() {
		if !closed {
			closed = true
			windows.CloseHandle(h)
		}
	}, nil
}

func detach(*exec.Cmd) {} // в Windows дочерний процесс и так живёт сам

func msg(text string, flags uint32) int32 {
	text = tr(text)
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("LANCamp")
	r, _ := windows.MessageBox(0, t, c, flags|windows.MB_SETFOREGROUND)
	return r
}

func info(text string)     { msg(text, windows.MB_ICONINFORMATION) }
func ask(text string) bool { return msg(text, windows.MB_YESNO|windows.MB_ICONQUESTION) == 6 }
func fail(text string) {
	msg(text, windows.MB_ICONERROR)
	os.Exit(1)
}

func openBrowser(link string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Start()
}

func openFolder(dir string) error { return exec.Command("explorer.exe", dir).Start() }

// totalMemory - память компьютера в МБ.
func totalMemory() int {
	var m struct {
		length, load uint32
		total        uint64
		rest         [6]uint64
	}
	m.length = uint32(unsafe.Sizeof(m))
	r, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&m)))
	if r == 0 {
		return 0
	}
	return int(m.total >> 20)
}

// focusWindow показывает уже открытое окно LANCamp.
func focusWindow() bool {
	user := windows.NewLazySystemDLL("user32.dll")
	title, _ := windows.UTF16PtrFromString("LANCamp")
	h, _, _ := user.NewProc("FindWindowW").Call(0, uintptr(unsafe.Pointer(title)))
	if h == 0 {
		return false
	}
	if iconic, _, _ := user.NewProc("IsIconic").Call(h); iconic != 0 {
		user.NewProc("ShowWindow").Call(h, 9) // SW_RESTORE
	}
	r, _, _ := user.NewProc("SetForegroundWindow").Call(h)
	return r != 0
}

// downloadDirs - папка загрузок. Её могли перенести на другой диск, поэтому спрашиваем Windows.
func downloadDirs() []string {
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		return []string{dir}
	}
	return nil
}
