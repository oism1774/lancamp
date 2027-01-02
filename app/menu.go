package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Меню лагеря внутри Minecraft - наш собственный мод (app/client). Сборка кладёт
// его в программу, поэтому он всегда той же версии. В копии без сборки его нет,
// и игра открывается с обычным меню.
//
//go:embed all:client/out
var clientFiles embed.FS

const (
	menuJar  = "lancamp-client.jar"
	menuGame = "26.4" // под какую игру написано меню, сверяй с FITS в client/build.py
)

func menuData() []byte {
	data, _ := clientFiles.ReadFile("client/out/" + menuJar)
	return data
}

func menuFits(game string) bool { return game == menuGame || strings.HasPrefix(game, menuGame+".") }

// putMenu кладёт мод в папку игры или убирает его. Чужие файлы не трогает.
func putMenu(root string, jar []byte, on bool) error {
	file := filepath.Join(root, "mods", menuJar)
	if !on {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if old, err := os.ReadFile(file); err == nil && bytes.Equal(old, jar) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", jar, 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

func menuThere(root string) bool {
	_, err := os.Stat(filepath.Join(root, "mods", menuJar))
	return err == nil
}

// tellMenu записывает, куда вести кнопку «Вернуться».
func (a *app) tellMenu() error {
	world := ""
	for _, s := range loadSpaces(a.dir, a.kit) {
		for _, w := range s.Worlds {
			if w.Server == a.target.server {
				world = w.Name
			}
		}
	}
	data, err := json.Marshal(map[string]string{"server": a.target.server, "world": world})
	if err != nil {
		return err
	}
	dir := filepath.Join(gameRoot(a.kit), "config")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "lancamp.json"), data, 0o644)
}
