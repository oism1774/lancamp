//go:build windows

package main

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Пока идёт игра, LANCamp может спрятаться к часам, в трей. Щелчок по значку
// возвращает окно, а когда игра закрылась, оно возвращается само.

const (
	trayClass = "LANCampTray"
	trayEvent = 0x8001 // щелчки по значку
	trayBack  = 0x8002 // LANCamp запустили ещё раз: вернуть окно
	trayHide  = 0x8003
)

type notifyIcon struct {
	size            uint32
	wnd             uintptr
	id, flags, call uint32
	icon            uintptr
	tip             [128]uint16
	state, mask     uint32
	info            [256]uint16
	version         uint32
	title           [64]uint16
	infoFlags       uint32
	guid            windows.GUID
	balloon         uintptr
}

var (
	shellNotify = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	trayWnd     uintptr
	trayShown   bool
	taskbarNew  uintptr // проводник перезапустился и забыл все значки
)

func wide(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func trayIcon(action uintptr) bool {
	n := notifyIcon{wnd: trayWnd, id: 1, flags: 1 | 2 | 4, call: trayEvent} // щелчки, значок, подсказка
	n.size = uint32(unsafe.Sizeof(n))
	var self windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &self)
	n.icon, _, _ = user32.NewProc("LoadIconW").Call(uintptr(self), 1)
	tip, _ := windows.UTF16FromString("LANCamp")
	copy(n.tip[:], tip)
	r, _, _ := shellNotify.Call(action, uintptr(unsafe.Pointer(&n)))
	return r != 0
}

func windowVisible(h uintptr) bool {
	r, _, _ := user32.NewProc("IsWindowVisible").Call(h)
	return r != 0
}

func trayReturn() {
	if trayShown {
		trayIcon(2) // убрать
		trayShown = false
	}
	if !windowVisible(mainWindow) {
		showWindow.Call(mainWindow, 5) // показать, как было
	}
	if r, _, _ := user32.NewProc("IsIconic").Call(mainWindow); r != 0 {
		showWindow.Call(mainWindow, 9)
	}
	user32.NewProc("SetForegroundWindow").Call(mainWindow)
}

var trayProc = windows.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
	switch {
	case msg == trayEvent && (lp == 0x202 || lp == 0x203), msg == trayBack: // щелчок, двойной щелчок
		trayReturn()
		return 0
	case msg == trayEvent && lp == 0x205: // правая кнопка
		trayMenu(h)
		return 0
	case msg == trayHide:
		if trayShown = trayIcon(0); trayShown { // нет значка - не прячем: окно было бы не вернуть
			showWindow.Call(mainWindow, 0)
			return 1
		}
		return 0
	case msg == taskbarNew && taskbarNew != 0 && trayShown:
		trayIcon(0)
	}
	r, _, _ := user32.NewProc("DefWindowProcW").Call(h, msg, wp, lp)
	return r
})

func trayMenu(h uintptr) {
	menu, _, _ := user32.NewProc("CreatePopupMenu").Call()
	add := user32.NewProc("AppendMenuW")
	add.Call(menu, 0, 1, uintptr(unsafe.Pointer(wide(tr("Open LANCamp")))))
	add.Call(menu, 0, 2, uintptr(unsafe.Pointer(wide(tr("Quit")))))
	var at struct{ x, y int32 }
	user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&at)))
	user32.NewProc("SetForegroundWindow").Call(h) // иначе меню не закроется от щелчка мимо
	pick, _, _ := user32.NewProc("TrackPopupMenu").Call(menu, 0x100|0x20, uintptr(at.x), uintptr(at.y), 0, h, 0)
	user32.NewProc("DestroyMenu").Call(menu)
	switch pick {
	case 1:
		trayReturn()
	case 2:
		postMessage.Call(mainWindow, 0x10, 0, 0)
	}
}

// trayReady заводит невидимое окно, которому Windows сообщает о щелчках. Зовём из главного потока.
func trayReady() {
	class := struct {
		size, style         uint32
		proc                uintptr
		clsExtra, wndExtra  int32
		inst                uintptr
		icon, cursor, brush uintptr
		menu, name          *uint16
		small               uintptr
	}{proc: trayProc, name: wide(trayClass)}
	class.size = uint32(unsafe.Sizeof(class))
	user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	trayWnd, _, _ = user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class.name)), uintptr(unsafe.Pointer(class.name)), 0, 0, 0, 0, 0, 0, 0, 0, 0)
	taskbarNew, _, _ = user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
}

func trayGone() {
	if trayShown {
		trayIcon(2)
		trayShown = false
	}
}

// tuck прячет окно. false - прятать некуда, пусть будет как раньше.
func tuck() bool {
	if trayWnd == 0 {
		return false
	}
	r, _, _ := sendMessage.Call(trayWnd, trayHide, 0, 0)
	return r != 0
}

// untuck возвращает окно, если оно всё ещё спрятано.
func untuck() {
	if trayWnd != 0 && !windowVisible(mainWindow) {
		postMessage.Call(trayWnd, trayBack, 0, 0)
	}
}

// callBack просит уже запущенный LANCamp выйти из трея.
func callBack() bool {
	h, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(wide(trayClass))), 0)
	if h == 0 {
		return false
	}
	var pid uint32
	user32.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	user32.NewProc("AllowSetForegroundWindow").Call(uintptr(pid))
	r, _, _ := postMessage.Call(h, trayBack, 0, 0)
	time.Sleep(200 * time.Millisecond)
	return r != 0
}
