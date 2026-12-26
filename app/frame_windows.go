//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Своя рамка окна. Окно остаётся обычным окном Windows: тянется за края,
// прилипает к сторонам экрана, отбрасывает тень. Мы только забираем у Windows
// место, где она рисует заголовок, и рисуем там свой - на странице.
//
// Заголовок убираем не при создании окна, а когда страница сама попросит. Не
// загрузилась или что-то не так - остаётся рамка Windows с её кнопками.

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	dwmapi  = windows.NewLazySystemDLL("dwmapi.dll")
	oldProc uintptr // прежний обработчик сообщений окна

	callWindowProc   = user32.NewProc("CallWindowProcW")
	setWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	setWindowPos     = user32.NewProc("SetWindowPos")
	sendMessage      = user32.NewProc("SendMessageW")
	postMessage      = user32.NewProc("PostMessageW")
	showWindow       = user32.NewProc("ShowWindow")
	isZoomed         = user32.NewProc("IsZoomed")
	systemMetrics    = user32.NewProc("GetSystemMetrics")
)

type winRect struct{ left, top, right, bottom int32 }

func metric(n uintptr) int32 { r, _, _ := systemMetrics.Call(n); return int32(r) }

func zoomed(h uintptr) bool { r, _, _ := isZoomed.Call(h); return r != 0 }

var frameProc = windows.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
	const ncCalcSize = 0x83
	if msg != ncCalcSize || wp == 0 {
		r, _, _ := callWindowProc.Call(oldProc, h, msg, wp, lp)
		return r
	}
	// Windows считает, сколько места внутри рамки. Бока и низ оставляем ей:
	// это невидимые полосы, за которые окно тянут. Верх забираем себе.
	r := (*winRect)(unsafe.Pointer(lp)) //nolint:govet // адрес дала сама Windows
	top := r.top
	callWindowProc.Call(oldProc, h, msg, wp, lp)
	r.top = top
	if zoomed(h) {
		r.top += metric(33) + metric(92) // развёрнутое окно выходит за экран на толщину рамки
	}
	return 0
})

func refreshFrame(h uintptr) {
	const noSize, noMove, noZOrder, noActivate, frameChanged = 1, 2, 4, 16, 32
	setWindowPos.Call(h, 0, 0, 0, 0, 0, noSize|noMove|noZOrder|noActivate|frameChanged)
	sendMessage.Call(h, 5, 0, 0) // WM_SIZE: движок страницы занимает новое место
}

// ownFrame убирает заголовок Windows. false - не вышло, всё вернули как было.
func ownFrame(h uintptr) bool {
	if oldProc != 0 {
		return true // страница перезагрузилась
	}
	const wndProc = ^uintptr(3) // GWLP_WNDPROC = -4
	prev, _, _ := user32.NewProc("GetWindowLongPtrW").Call(h, wndProc)
	if prev == 0 {
		return false
	}
	oldProc = prev
	if r, _, _ := setWindowLongPtr.Call(h, wndProc, frameProc); r == 0 {
		oldProc = 0
		return false
	}
	refreshFrame(h)
	if titleHeight(h) <= 2 {
		return true
	}
	setWindowLongPtr.Call(h, wndProc, prev)
	oldProc = 0
	refreshFrame(h)
	return false
}

// titleHeight - сколько места сверху занимает рамка Windows.
func titleHeight(h uintptr) int32 {
	var outer winRect
	var inner struct{ x, y int32 }
	user32.NewProc("GetWindowRect").Call(h, uintptr(unsafe.Pointer(&outer)))
	user32.NewProc("ClientToScreen").Call(h, uintptr(unsafe.Pointer(&inner)))
	d := inner.y - outer.top
	if zoomed(h) {
		d -= metric(33) + metric(92)
	}
	return d
}

// frameAction - кнопки и перетаскивание с нашей полосы заголовка.
// Ответ: развёрнуто ли окно.
func frameAction(h uintptr, action string) bool {
	const ncLButtonDown, minimize, maximize, restore = 0xA1, 6, 3, 9
	switch action {
	case "drag", "top":
		hit := uintptr(2) // заголовок
		if action == "top" {
			hit = 12 // верхний край
		}
		// Дальше Windows двигает окно сама, как за обычный заголовок.
		user32.NewProc("ReleaseCapture").Call()
		postMessage.Call(h, ncLButtonDown, hit, 0)
	case "min":
		showWindow.Call(h, minimize)
	case "max":
		if zoomed(h) {
			showWindow.Call(h, restore)
		} else {
			showWindow.Call(h, maximize)
		}
	case "close":
		postMessage.Call(h, 0x10, 0, 0) // WM_CLOSE
	}
	return zoomed(h)
}

// paintFrame красит то, что рисует Windows: кромку окна, а если останется её
// заголовок - то и его. Старые Windows этого не умеют и просто откажутся.
func paintFrame(h uintptr) {
	set := dwmapi.NewProc("DwmSetWindowAttribute")
	if set.Find() != nil {
		return
	}
	for attr, value := range map[uintptr]uint32{20: 1, 34: 0x50292e, 35: 0x260f0e, 36: 0xdce9f2} { // тёмная тема, кромка, заголовок, текст; цвета BGR
		set.Call(h, attr, uintptr(unsafe.Pointer(&value)), 4)
	}
}
