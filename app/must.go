package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Обязательные моды мира. Список ведёт хозяин лагеря, выключить их человек не
// может. Запасной выход: если игра с ними не дошла до мира или упала, программа
// предлагает один раз зайти без них.

type mustMod struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

var errCloseGame = errors.New("This world has its own mods. Close the game and the launcher, then press Play again.")

// mustFor - что нужно миру. Нет связи - берём из прошлого списка.
func (a *app) mustFor(server string) map[string]bool {
	out := map[string]bool{}
	for _, s := range loadSpaces(a.dir, a.kit) {
		for _, w := range s.Worlds {
			if w.Server == server {
				for _, m := range w.Must {
					out[m.ID] = true
				}
			}
		}
	}
	return out
}

// launched - последний запуск. По нему видно, дошла ли игра до мира.
type launched struct {
	Server string    `json:"server"`
	At     time.Time `json:"at"`
	Must   bool      `json:"must"` // мир требовал моды, и мы запустили с ними
	Menu   bool      `json:"menu"` // в игре стояло наше меню
}

func launchedFile(dir string) string { return filepath.Join(dir, "launched.json") }

func (a *app) noteLaunch(must, menu bool) {
	if data, err := json.Marshal(launched{a.target.server, time.Now(), must, menu}); err == nil {
		_ = os.WriteFile(launchedFile(a.dir), data, 0o644)
	}
}

var (
	joinedRe  = regexp.MustCompile(`Connecting to [^\s,]+, [0-9]+`)
	refusedRe = regexp.MustCompile(`Incompatible mods found!|Could not execute entrypoint stage`)
	settle    = 25 * time.Second // столько лаунчеру хватает, чтобы появиться в списке процессов
)

// trouble - адрес мира, до которого игра с его модами в прошлый раз не дошла. Пусто - всё хорошо.
func (a *app) trouble() string {
	var l launched
	data, err := os.ReadFile(launchedFile(a.dir))
	if err != nil || json.Unmarshal(data, &l) != nil || !l.Must && !l.Menu {
		return ""
	}
	root := gameRoot(a.kit)
	reports, _ := filepath.Glob(filepath.Join(root, "crash-reports", "*.txt"))
	for _, r := range reports {
		if info, err := os.Stat(r); err == nil && info.ModTime().After(l.At) {
			return l.Server
		}
	}
	joined := false
	log := filepath.Join(root, "logs", "latest.log")
	if info, err := os.Stat(log); err == nil && info.ModTime().After(l.At) {
		if f, err := os.Open(log); err == nil {
			text, _ := io.ReadAll(io.LimitReader(f, 4<<20))
			f.Close()
			// Fabric показывает своё окно с ошибкой и отчёта о падении не пишет.
			if refusedRe.Match(text) {
				return l.Server
			}
			joined = joinedRe.Match(text)
		}
	}
	if !l.Must { // без модов мира верим только явной поломке: человек мог просто передумать
		return ""
	}
	if joined || time.Since(l.At) < settle || launcherRunning(a.kit) {
		return ""
	}
	return l.Server
}
