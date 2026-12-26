package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
)

// Список миров для программы. Пока он лежит в текстовом файле, по строке на мир:
//
//	Название | адрес | ники через запятую
//
// Без ников мир видят все. Позже этот же ответ будет отдавать сайт. Файл решает
// только то, что видно в списке. Пускает или нет сам сервер, через whitelist.
const worldsFile = "/etc/lancamp-worlds.txt"

type world struct {
	Name   string `json:"name"`
	Server string `json:"server"`
}

var worldAddrRe = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.khandev\.xyz(:[0-9]{1,5})?$`)

func parseWorlds(text, player string) []world {
	list := []world{}
	for i, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "|")
		for j := range f {
			f[j] = strings.TrimSpace(f[j])
		}
		if len(f) < 2 || len(f) > 3 || f[0] == "" || !worldAddrRe.MatchString(f[1]) {
			log.Printf("%s: line %d is wrong, skipped: %q", worldsFile, i+1, line)
			continue
		}
		if len(f) == 3 && f[2] != "" && !listed(f[2], player) {
			continue
		}
		list = append(list, world{f[0], f[1]})
	}
	return list
}

func listed(names, player string) bool {
	for _, n := range strings.Split(names, ",") {
		if player != "" && strings.EqualFold(strings.TrimSpace(n), player) {
			return true
		}
	}
	return false
}

// worlds читает файл на каждый запрос: поправил файл - перезапуск не нужен.
func (s *server) worlds(w http.ResponseWriter, r *http.Request) {
	data, err := os.ReadFile(s.worldsFile)
	if err != nil {
		log.Println("worlds:", err)
		http.Error(w, "no worlds", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{"worlds": parseWorlds(string(data), r.URL.Query().Get("player"))})
}
