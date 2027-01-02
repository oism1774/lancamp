//go:build windows

package main

import (
	"path/filepath"
	"runtime"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func init() { runtime.LockOSThread() } // окно и его события живут в главном потоке

// openWindow показывает страницу в окне с движком WebView2 (Edge). В Windows 11
// он есть всегда, в Windows 10 - почти всегда. false - движка нет.
func openWindow(link, dir, title string, quit <-chan struct{}) bool {
	if !hasWebView2() {
		return false
	}
	scale := func(n uint) uint { return n }
	if p := windows.NewLazySystemDLL("user32.dll").NewProc("GetDpiForSystem"); p.Find() == nil {
		dpi, _, _ := p.Call()
		scale = func(n uint) uint { return n * uint(dpi) / 96 }
	}
	// Окно не больше экрана: на ноутбуках с масштабом 150% места мало.
	width, height := scale(1280), scale(840)
	if title == setupTitle {
		width, height = scale(960), scale(620)
	}
	metrics := windows.NewLazySystemDLL("user32.dll").NewProc("GetSystemMetrics")
	if cx, _, _ := metrics.Call(16); cx > 0 { // SM_CXFULLSCREEN
		width = min(width, uint(cx))
	}
	if cy, _, _ := metrics.Call(17); cy > 0 { // SM_CYFULLSCREEN
		height = min(height, uint(cy))
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  filepath.Join(dir, "webview"),
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title: title, Width: width, Height: height, IconId: 1, Center: true,
		},
	})
	if w == nil {
		return false
	}
	w.SetSize(int(min(scale(820), width)), int(min(scale(560), height)), webview2.HintMin)
	h := uintptr(w.Window())
	mainWindow = h
	paintFrame(h)
	if title == appTitle {
		trayReady()
		defer trayGone()
	}
	// Страница зовёт lcWindow("frame"), когда загрузилась и готова рисовать заголовок.
	w.Bind("lcWindow", func(action string) bool {
		if action == "frame" {
			return ownFrame(h)
		}
		return frameAction(h, action)
	})
	w.Navigate(link)
	go func() {
		<-quit
		w.Dispatch(w.Terminate)
	}()
	w.Run()
	return true
}

func hasWebView2() bool {
	const id = `Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	for _, k := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\` + id},
		{registry.LOCAL_MACHINE, `SOFTWARE\` + id},
		{registry.CURRENT_USER, `Software\` + id},
	} {
		if key, err := registry.OpenKey(k.root, k.path, registry.QUERY_VALUE); err == nil {
			v, _, err := key.GetStringValue("pv")
			key.Close()
			if err == nil && v != "" && v != "0.0.0.0" {
				return true
			}
		}
	}
	return false
}
