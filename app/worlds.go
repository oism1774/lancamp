package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// world - мир из списка. Список отдаёт lancamp-link, позже - сайт.
type world struct {
	Name   string `json:"name"`
	Server string `json:"server"`
}

var defaultWorlds = []world{{"LANCamp", defaultServer}}

func worldsCache(dir string) string { return filepath.Join(dir, "worlds.json") }

// loadWorlds спрашивает, какие миры показать игроку. Нет связи - берём прошлый список.
func loadWorlds(dir, player string) []world {
	client := &http.Client{Timeout: 5 * time.Second}
	if resp, err := client.Get(linkURL + "/worlds?" + url.Values{"player": {player}}.Encode()); err == nil {
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err == nil && resp.StatusCode == http.StatusOK {
			if list, ok := parseWorlds(data); ok {
				_ = os.WriteFile(worldsCache(dir), data, 0o644)
				return list
			}
		}
	}
	if data, err := os.ReadFile(worldsCache(dir)); err == nil {
		if list, ok := parseWorlds(data); ok {
			return list
		}
	}
	return defaultWorlds
}

func parseWorlds(data []byte) ([]world, bool) {
	var in struct{ Worlds []world }
	if json.Unmarshal(data, &in) != nil || in.Worlds == nil {
		return nil, false
	}
	list := []world{}
	for _, w := range in.Worlds {
		if w.Name != "" && serverRe.MatchString(w.Server) {
			list = append(list, w)
		}
	}
	return list, true
}
