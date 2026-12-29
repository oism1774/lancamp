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

// Пространства: у каждого свои люди и свои миры. Человек видит только те, куда
// его вписал хозяин лагеря. Список отдаёт lancamp-link.
type space struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Color   int      `json:"color"`
	All     bool     `json:"all"`
	Members []string `json:"members"`
	Worlds  []world  `json:"worlds"`
}

type world struct {
	Name   string    `json:"name"`
	Server string    `json:"server"`
	Must   []mustMod `json:"must,omitempty"`
}

// Самый первый запуск без связи с лагерем.
var defaultSpaces = []space{{ID: "camp", Name: "LANCamp", All: true, Members: []string{}, Worlds: []world{{Name: "LANCamp", Server: defaultServer}}}}

func spacesCache(dir string) string { return filepath.Join(dir, "spaces.json") }

type cachedSpaces struct {
	Player string  `json:"player"`
	Spaces []space `json:"spaces"`
}

// loadSpaces спрашивает пространства игрока. Нет связи - берём прошлый список.
func loadSpaces(dir, kit string) []space {
	name := player(kit)
	if list, ok := askSpaces(kit, name); ok {
		if data, err := json.Marshal(cachedSpaces{name, list}); err == nil {
			_ = os.WriteFile(spacesCache(dir), data, 0o644)
		}
		return list
	}
	var old cachedSpaces
	if data, err := os.ReadFile(spacesCache(dir)); err == nil && json.Unmarshal(data, &old) == nil && old.Player == name && old.Spaces != nil {
		return old.Spaces
	}
	return defaultSpaces
}

func askSpaces(kit, name string) ([]space, bool) {
	client := &http.Client{Timeout: 5 * time.Second}
	get := func(path, token string) ([]byte, int) {
		req, err := http.NewRequest(http.MethodGet, linkURL+path, nil)
		if err != nil {
			return nil, 0
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return nil, 0
		}
		return data, resp.StatusCode
	}
	if _, token := playerToken(kit); token != "" {
		data, code := get("/spaces", token)
		if code == http.StatusOK {
			return parseSpaces(data)
		}
		if code == 0 || code >= 500 {
			return nil, false
		}
	}
	// Служба на сервере старая или токен устарел: просто список миров, без пространств.
	data, code := get("/worlds?"+url.Values{"player": {name}}.Encode(), "")
	var in struct{ Worlds []world }
	if code != http.StatusOK || json.Unmarshal(data, &in) != nil || in.Worlds == nil {
		return nil, false
	}
	return clean([]space{{ID: "camp", Name: "LANCamp", All: true, Worlds: in.Worlds}}), true
}

func parseSpaces(data []byte) ([]space, bool) {
	var in struct{ Spaces []space }
	if json.Unmarshal(data, &in) != nil || in.Spaces == nil {
		return nil, false
	}
	return clean(in.Spaces), true
}

func clean(in []space) []space {
	out := []space{}
	for _, s := range in {
		if s.ID == "" || s.Name == "" {
			continue
		}
		worlds := []world{}
		for _, w := range s.Worlds {
			if w.Name != "" && serverRe.MatchString(w.Server) {
				worlds = append(worlds, w)
			}
		}
		if s.Worlds = worlds; s.Members == nil {
			s.Members = []string{}
		}
		out = append(out, s)
	}
	return out
}

type spaceStatus struct {
	space
	Worlds []worldStatus `json:"worlds"`
}

func pingSpaces(list []space) []spaceStatus {
	flat := []world{}
	for _, s := range list {
		flat = append(flat, s.Worlds...)
	}
	up, out := pingAll(flat), []spaceStatus{}
	for _, s := range list {
		n := len(s.Worlds)
		out = append(out, spaceStatus{s, up[:n:n]})
		up = up[n:]
	}
	return out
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
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case err != nil:
		return nil, errors.New("Can't reach the camp. Check your internet and try again.")
	case resp.StatusCode == http.StatusOK && json.Valid(data), resp.StatusCode == http.StatusNoContent:
		return data, nil
	case resp.StatusCode == http.StatusForbidden:
		return nil, errNotAdmin
	case resp.StatusCode == http.StatusNotFound:
		return nil, errors.New("The camp's server part is too old for this. Update lancamp-link.")
	case resp.StatusCode == http.StatusUnprocessableEntity:
		var e struct{ Error string }
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return nil, errors.New(e.Error)
		}
	}
	return nil, errors.New("The camp couldn't save this. Try again later.")
}

var errNotAdmin = errors.New("Only the camp's admin can do this.")
