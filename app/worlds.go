package main

import (
	"bytes"
	"encoding/json"
	"errors"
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

// adminWorlds читает список миров для правки, а с body - сохраняет новый.
func adminWorlds(kit string, body []byte) ([]byte, error) {
	if body == nil {
		return adminCall(kit, http.MethodGet, "/admin/worlds", nil)
	}
	return adminCall(kit, http.MethodPut, "/admin/worlds", body)
}

// adminCall - запрос от имени админа. Право проверяет сервер по токену игры:
// программа только передаёт его.
func adminCall(kit, method, path string, body []byte) ([]byte, error) {
	_, token := playerToken(kit)
	if token == "" {
		return nil, errors.New("Sign in first.")
	}
	req, err := http.NewRequest(method, linkURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, errors.New("Can't reach the camp. Check your internet and try again.")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case err != nil:
		return nil, errors.New("Can't reach the camp. Check your internet and try again.")
	case resp.StatusCode == http.StatusOK && json.Valid(data), resp.StatusCode == http.StatusNoContent:
		return data, nil
	case resp.StatusCode == http.StatusForbidden:
		return nil, errors.New("Only the camp's admin can do this.")
	case resp.StatusCode == http.StatusUnprocessableEntity:
		var e struct{ Error string }
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return nil, errors.New(e.Error)
		}
	}
	return nil, errors.New("The camp couldn't save this. Try again later.")
}
