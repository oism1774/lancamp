package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Пока открыт каталог Ely.by, ждём, что человек скачает там скин: картинка
// 64x64, которой в папке загрузок раньше не было. Время файла не подходит:
// некоторые браузеры ставят его по серверу.
func pictures(dirs []string) map[string]time.Time {
	seen := map[string]time.Time{}
	for _, dir := range dirs {
		list, _ := os.ReadDir(dir)
		for _, e := range list {
			if info, err := e.Info(); err == nil && strings.EqualFold(filepath.Ext(e.Name()), ".png") {
				seen[filepath.Join(dir, e.Name())] = info.ModTime()
			}
		}
	}
	return seen
}

func freshSkin(dirs []string, seen map[string]time.Time) []byte {
	var best []byte
	var at time.Time
	for _, dir := range dirs {
		list, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range list {
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(e.Name()), ".png") || info.Size() > 1<<20 {
				continue
			}
			if was, ok := seen[filepath.Join(dir, e.Name())]; ok && was.Equal(info.ModTime()) || best != nil && !info.ModTime().After(at) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			c, err := png.DecodeConfig(bytes.NewReader(data))
			if err != nil || c.Width != 64 || (c.Height != 64 && c.Height != 32) {
				continue
			}
			best, at = data, info.ModTime()
		}
	}
	return best
}
