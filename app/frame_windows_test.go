//go:build windows

package main

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestOwnFrame(t *testing.T) {
	class, _ := windows.UTF16PtrFromString("STATIC")
	h, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0xCF0000, 50, 50, 900, 600, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal(err)
	}
	showWindow.Call(h, 5)
	before := titleHeight(h)
	if before < 10 {
		t.Fatal("test window has no title bar", before)
	}
	if !ownFrame(h) || titleHeight(h) > 2 {
		t.Fatal("title bar is still there", titleHeight(h))
	}
	var c winRect
	user32.NewProc("GetClientRect").Call(h, uintptr(unsafe.Pointer(&c)))
	t.Logf("title %d -> %d, inside %dx%d", before, titleHeight(h), c.right, c.bottom)
	if c.bottom <= 560 || c.right < 860 || c.right >= 900 {
		t.Error("inside size", c)
	}
	if !frameAction(h, "max") || titleHeight(h) > 2 || titleHeight(h) < -2 {
		t.Error("maximized", titleHeight(h))
	}
	if frameAction(h, "max") || titleHeight(h) > 2 {
		t.Error("restored", titleHeight(h))
	}
	paintFrame(h)
}
