package main

import (
	"testing"
	"time"
)

// Игра закрылась - спрятанное окно возвращается само.
func TestComeBack(t *testing.T) {
	a := newApp(t.TempDir())
	back := make(chan bool, 1)
	oldUntuck, oldEvery, oldSettle := untuck, lookEvery, settle
	untuck, lookEvery, settle = func() { back <- true }, 5*time.Millisecond, 20*time.Millisecond
	defer func() { untuck, lookEvery, settle = oldUntuck, oldEvery, oldSettle }()
	go a.comeBack()
	select {
	case <-back:
	case <-time.After(5 * time.Second):
		t.Error("the window never came back")
	}
}
