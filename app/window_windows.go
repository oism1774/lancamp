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
func openWindow(link, dir string, quit <-chan struct{}) bool {
	if !hasWebView2() {
		return false
	}
	scale := func(n uint) uint { return n }
	if p := windows.NewLazySystemDLL("user32.dll").NewProc("GetDpiForSystem"); p.Find() == nil {
		dpi, _, _ := p.Call()
		scale = func(n uint) uint { return n * uint(dpi) / 96 }
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  filepath.Join(dir, "webview"),
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title: "LANCamp", Width: scale(440), Height: scale(680), IconId: 1, Center: true,
		},
	})
	if w == nil {
		return false
	}
	w.SetSize(int(scale(420)), int(scale(640)), webview2.HintFixed)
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
