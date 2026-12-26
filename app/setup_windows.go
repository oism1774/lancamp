//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	appTitle   = "LANCamp"
	setupTitle = "LANCamp Setup"
)

func defaultDir() string {
	local := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		fail("Can't find the AppData folder.")
	}
	return filepath.Join(local, "LANCamp")
}

func sameDir(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

// homeDir - папка, если запущена установленная программа, а не установщик.
// Узнаём по имени файла и по тому, что лежит рядом: так LANCamp переживёт и
// перенос папки руками.
func homeDir() string {
	self, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Base(self), "LANCamp.exe") {
		return ""
	}
	if dir := filepath.Dir(self); isOurs(dir) || sameDir(dir, defaultDir()) {
		return dir
	}
	return ""
}

func setupMode() bool { return homeDir() == "" }

// currentInstall - где LANCamp стоит сейчас.
func currentInstall() string {
	if k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE); err == nil {
		dir, _, err := k.GetStringValue("InstallLocation")
		k.Close()
		if err == nil && filepath.IsAbs(dir) && isOurs(dir) {
			return filepath.Clean(dir)
		}
	}
	if dir := defaultDir(); isOurs(dir) {
		return dir
	}
	return ""
}

func dataDir() string {
	if dir := homeDir(); dir != "" {
		return dir
	}
	if dir := currentInstall(); dir != "" {
		return dir
	}
	return defaultDir()
}

var (
	driveRe = regexp.MustCompile(`^[A-Za-z]:\\`)
	plainRe = regexp.MustCompile(`^[ -~]*$`)
)

const gigabyte = 1 << 30

// checkPlace проверяет папку для установки. Ничего в ней не оставляет.
func checkPlace(raw string) place {
	p := place{Old: currentInstall(), Need: 2 * gigabyte}
	dir := strings.TrimSpace(strings.Trim(strings.TrimSpace(raw), `"`))
	if dir == "" {
		if dir = p.Old; dir == "" {
			dir = defaultDir()
		}
	}
	dir = strings.ReplaceAll(dir, "/", `\`)
	if len(dir) == 2 && dir[1] == ':' {
		dir += `\`
	}
	bad := func(text string) place { p.Error = text; return p }
	if p.Dir = dir; !driveRe.MatchString(dir) {
		return bad(`Choose a folder on a disk of this computer, for example D:\Games.`)
	}
	if dir = filepath.Clean(dir); !strings.EqualFold(filepath.Base(dir), "LANCamp") {
		dir = filepath.Join(dir, "LANCamp") // своя папка: удаляя LANCamp, не заденем чужого
	}
	p.Dir = dir
	known := sameDir(dir, defaultDir()) || p.Old != "" && sameDir(dir, p.Old)
	switch {
	case strings.ContainsAny(dir[2:], `:*?"<>|!%`):
		return bad(`This folder name won't do: it has one of these characters: : * ? " < > | ! %`)
	case !known && !plainRe.MatchString(dir):
		return bad("Choose a path with English letters only: Java doesn't understand the others everywhere.")
	case len(dir) > 120:
		return bad("This path is too long. Choose a folder closer to the root of the disk.")
	}

	near := dir // ближайшая папка, которая уже есть
	for !dirExists(near) {
		if _, err := os.Lstat(near); err == nil {
			return bad("There is a file with this name. Choose another folder.")
		}
		up := filepath.Dir(near)
		if up == near {
			return bad(fmt.Sprintf("There is no disk %s on this computer.", dir[:2]))
		}
		near = up
	}
	if probe, err := os.MkdirTemp(near, "lancamp-"); err != nil {
		return bad("Windows doesn't let programs write here without administrator rights. Choose another folder.")
	} else {
		os.Remove(probe)
	}
	if near == dir && !isOurs(dir) && !sameDir(dir, defaultDir()) {
		if list, err := os.ReadDir(dir); err != nil || len(list) > 0 {
			return bad("This folder already has other files. Choose another one.")
		}
	}

	p.Move = p.Old != "" && !sameDir(p.Old, dir) && !isOurs(dir)
	if p.Move {
		a, b := strings.ToLower(p.Old)+`\`, strings.ToLower(dir)+`\`
		if strings.HasPrefix(a, b) || strings.HasPrefix(b, a) {
			return bad("Choose a folder outside the one where LANCamp is now.")
		}
	}
	if p.Move || p.Old != "" && sameDir(p.Old, dir) {
		p.Need = gigabyte / 2
	}
	if p.Move && !strings.EqualFold(p.Old[:2], dir[:2]) {
		p.Need += treeSize(p.Old)
	}
	if name, err := windows.UTF16PtrFromString(near); err == nil {
		var free uint64
		if windows.GetDiskFreeSpaceEx(name, &free, nil, nil) == nil {
			if p.Free = int64(free); p.Free < p.Need {
				return bad("Not enough space on this disk. Choose another one or free some space.")
			}
		}
	}
	return p
}

// runSetup - окно установщика.
func runSetup() {
	temp := filepath.Join(os.TempDir(), "LANCamp-Setup")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		fail("Can't create the LANCamp folder: " + err.Error())
	}
	unlock, err := lockFile(filepath.Join(temp, "lock"))
	if err != nil {
		if focusWindow(setupTitle) {
			return
		}
		fail("LANCamp is already open. Finish in that window first.")
	}
	os.RemoveAll(filepath.Join(temp, "webview")) // от прошлого раза
	defer unlock()
	a := newApp(temp)
	a.setup, a.v = true, view{Screen: "setup"}
	if err := a.serve(); err != nil {
		fail("Can't open the LANCamp window: " + err.Error())
	}
}

func startInstalled(dir string) error {
	user32.NewProc("AllowSetForegroundWindow").Call(^uintptr(0)) // пусть новое окно встанет поверх
	cmd := exec.Command(exePath(dir))
	cmd.Dir = dir
	return cmd.Start()
}

var mainWindow uintptr // над ним откроется выбор папки

// chooseFolder - обычное окно Windows «Выбор папки». Пусто - человек передумал.
func chooseFolder(from string) (string, error) {
	type answer struct {
		dir string
		err error
	}
	done := make(chan answer)
	go func() { // этому окну нужен свой поток
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		dir, err := folderDialog(from, tr("Where to put LANCamp?"))
		done <- answer{dir, err}
	}()
	got := <-done
	return got.dir, got.err
}

func folderDialog(from, title string) (string, error) {
	type object struct{ vtbl *[32]uintptr }
	call := func(o *object, method int, args ...uintptr) error {
		hr, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
		if int32(hr) < 0 {
			return syscall.Errno(uint32(hr))
		}
		return nil
	}
	ole := windows.NewLazySystemDLL("ole32.dll")
	if hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2); int32(hr) >= 0 { // STA
		defer ole.NewProc("CoUninitialize").Call()
	}
	clsid := windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iid := windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidItem := windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}

	var dialog *object
	hr, _, _ := ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dialog)))
	if int32(hr) < 0 {
		return "", syscall.Errno(uint32(hr))
	}
	defer call(dialog, 2)                                        // Release
	if err := call(dialog, 9, 0x20|0x40|0x800|0x8); err != nil { // SetOptions: папки, только с диска, существующие
		return "", err
	}
	text, _ := windows.UTF16PtrFromString(title)
	call(dialog, 17, uintptr(unsafe.Pointer(text))) // SetTitle
	for !dirExists(from) && filepath.Dir(from) != from {
		from = filepath.Dir(from)
	}
	if start, err := windows.UTF16PtrFromString(from); err == nil {
		var item *object
		hr, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName").Call(uintptr(unsafe.Pointer(start)), 0, uintptr(unsafe.Pointer(&iidItem)), uintptr(unsafe.Pointer(&item)))
		if int32(hr) >= 0 && item != nil {
			call(dialog, 12, uintptr(unsafe.Pointer(item))) // SetFolder
			call(item, 2)
		}
	}
	if err := call(dialog, 3, mainWindow); err != nil { // Show
		if errors.Is(err, syscall.Errno(0x800704C7)) { // Cancel
			return "", nil
		}
		return "", err
	}
	var item *object
	if err := call(dialog, 20, uintptr(unsafe.Pointer(&item))); err != nil { // GetResult
		return "", err
	}
	defer call(item, 2)
	var name *uint16
	if err := call(item, 5, 0x80058000, uintptr(unsafe.Pointer(&name))); err != nil { // GetDisplayName: путь на диске
		return "", err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))
	return windows.UTF16PtrToString(name), nil
}
