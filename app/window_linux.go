//go:build linux

package main

import (
	"os"
	"runtime"

	"github.com/ebitengine/purego"
)

func init() { runtime.LockOSThread() } // GTK работает только в главном потоке

// openWindow показывает страницу в окне GTK с движком WebKit. Библиотеки
// подгружаем во время работы, поэтому программа собирается без cgo.
// false - библиотек или экрана нет.
func openWindow(link, _ string, quit <-chan struct{}) bool {
	// Ускоренный вывод WebKit на части видеокарт и в WSL даёт пустое окно.
	os.Setenv("WEBKIT_DISABLE_DMABUF_RENDERER", "1")
	defer os.Unsetenv("WEBKIT_DISABLE_DMABUF_RENDERER")

	var lib uintptr
	for _, name := range []string{"libwebkit2gtk-4.1.so.0", "libwebkit2gtk-4.0.so.37"} {
		if h, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			lib = h
			break
		}
	}
	if lib == 0 {
		return false
	}

	var (
		setPrgname   func(string)
		initCheck    func(uintptr, uintptr) bool
		windowNew    func(int32) uintptr
		setTitle     func(uintptr, string)
		setSize      func(uintptr, int32, int32)
		setResizable func(uintptr, bool)
		setSizeReq   func(uintptr, int32, int32)
		setPosition  func(uintptr, int32)
		setIcon      func(uintptr, string)
		add          func(uintptr, uintptr)
		showAll      func(uintptr)
		mainLoop     func()
		mainQuit     func()
		connect      func(uintptr, string, uintptr, uintptr, uintptr, int32) uint64
		idleAdd      func(uintptr, uintptr) uint32
		webViewNew   func() uintptr
		loadURI      func(uintptr, string)
	)
	for name, f := range map[string]any{
		"g_set_prgname": &setPrgname, "gtk_init_check": &initCheck, "gtk_window_new": &windowNew,
		"gtk_window_set_title": &setTitle, "gtk_window_set_default_size": &setSize,
		"gtk_window_set_resizable": &setResizable, "gtk_widget_set_size_request": &setSizeReq,
		"gtk_window_set_position": &setPosition, "gtk_window_set_icon_name": &setIcon,
		"gtk_container_add": &add, "gtk_widget_show_all": &showAll, "gtk_main": &mainLoop,
		"gtk_main_quit": &mainQuit, "g_signal_connect_data": &connect, "g_idle_add": &idleAdd,
		"webkit_web_view_new": &webViewNew, "webkit_web_view_load_uri": &loadURI,
	} {
		purego.RegisterLibFunc(f, lib, name)
	}

	setPrgname("lancamp") // по этому имени рабочий стол находит значок
	if !initCheck(0, 0) {
		return false
	}
	w := windowNew(0)
	setTitle(w, "LANCamp")
	setIcon(w, "lancamp")
	setSize(w, 420, 580)
	setPosition(w, 1) // по центру
	view := webViewNew()
	setSizeReq(view, 420, 580)
	add(w, view)
	setResizable(w, false)
	connect(w, "destroy", purego.NewCallback(func(uintptr, uintptr) uintptr { mainQuit(); return 0 }), 0, 0, 0)
	loadURI(view, link)
	showAll(w)

	stop := purego.NewCallback(func(uintptr) uintptr { mainQuit(); return 0 })
	go func() {
		<-quit
		idleAdd(stop, 0) // закрываем из главного потока
	}()
	mainLoop()
	return true
}
