package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Управление списком миров из программы. Кто здесь хозяин, решает Drasl: тот,
// у кого в Drasl стоит галочка админа. Своих паролей и списков админов нет.

const nobody = "-" // в файле: мир не виден никому, пока хозяин не выберет ники

type adminWorld struct {
	Name    string   `json:"name"`
	Server  string   `json:"server"`
	All     bool     `json:"all"`
	Players []string `json:"players"`
}

var (
	errNotAdmin = errors.New("not an admin")
	nickRe      = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
)

// checkAdmin узнаёт по токену игры, кто пришёл, и спрашивает у Drasl, админ ли он.
func (s *server) checkAdmin(r *http.Request) (string, error) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") || len(auth) > 8192 {
		return "", errNotAdmin
	}
	req, err := http.NewRequest("GET", s.drasl+"/authlib-injector/minecraftservices/minecraft/profile", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", auth)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", errNotAdmin
	}
	var me struct{ ID, Name string }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&me) != nil {
		return "", fmt.Errorf("drasl profile: status %d", resp.StatusCode)
	}
	id := strings.ReplaceAll(me.ID, "-", "")
	if !idRe.MatchString(id) {
		return "", errNotAdmin
	}
	var player struct{ UserUUID string }
	if _, err := s.api("GET", "/players/"+id[:8]+"-"+id[8:12]+"-"+id[12:16]+"-"+id[16:20]+"-"+id[20:], nil, &player); err != nil {
		return "", err
	}
	if player.UserUUID == "" {
		return "", errNotAdmin
	}
	var user struct{ IsAdmin, IsLocked bool }
	if _, err := s.api("GET", "/users/"+player.UserUUID, nil, &user); err != nil {
		return "", err
	}
	if !user.IsAdmin || user.IsLocked {
		return "", errNotAdmin
	}
	return me.Name, nil
}

func (s *server) admin(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		name, err := s.checkAdmin(r)
		if errors.Is(err, errNotAdmin) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err != nil {
			log.Println("admin check:", err)
			http.Error(w, "try later", http.StatusBadGateway)
			return
		}
		next(w, r, name)
	}
}

// getWorlds отдаёт все миры и всех игроков лагеря, чтобы ники можно было выбирать.
func (s *server) getWorlds(w http.ResponseWriter, _ *http.Request, _ string) {
	data, err := s.readWorlds()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Println("worlds:", err)
		http.Error(w, "worlds", http.StatusInternalServerError)
		return
	}
	var players []struct{ Name string }
	if _, err := s.api("GET", "/players", nil, &players); err != nil {
		log.Println("players:", err)
	}
	campers := []string{}
	for _, p := range players {
		campers = append(campers, p.Name)
	}
	sort.Slice(campers, func(i, j int) bool { return strings.ToLower(campers[i]) < strings.ToLower(campers[j]) })
	list := []adminWorld{}
	for _, l := range worldLines(string(data)) {
		a := adminWorld{Name: l.Name, Server: l.Server, All: l.players == "", Players: []string{}}
		for _, n := range strings.Split(l.players, ",") {
			if n = strings.TrimSpace(n); nickRe.MatchString(n) {
				a.Players = append(a.Players, n)
			}
		}
		list = append(list, a)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"worlds": list, "campers": campers})
}

// putWorlds заменяет список целиком. Ошибки - текстом для человека, программа их переводит.
func (s *server) putWorlds(w http.ResponseWriter, r *http.Request, who string) {
	var in struct{ Worlds []adminWorld }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in) != nil || in.Worlds == nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	text, err := formatWorlds(in.Worlds)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	s.worldsMu.Lock()
	defer s.worldsMu.Unlock()
	tmp := s.savedWorlds + ".tmp"
	err = os.WriteFile(tmp, []byte(text), 0o644)
	if err == nil {
		err = os.Rename(tmp, s.savedWorlds)
	}
	if err != nil {
		log.Println("save worlds:", err)
		http.Error(w, "worlds", http.StatusInternalServerError)
		return
	}
	log.Printf("%s changed the worlds: %d in the list", who, len(in.Worlds))
	w.WriteHeader(http.StatusNoContent)
}

func formatWorlds(list []adminWorld) (string, error) {
	if len(list) > 50 {
		return "", errors.New("Too many worlds.")
	}
	var b strings.Builder
	b.WriteString("# Этот файл пишет программа LANCamp. Название | адрес | ники через запятую\n")
	seen := map[string]bool{}
	for _, w := range list {
		name, addr := strings.TrimSpace(w.Name), strings.ToLower(strings.TrimSpace(w.Server))
		if name == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsAny(name, "|\r\n") || strings.HasPrefix(name, "#") {
			return "", errors.New("Every world needs a name: up to 40 characters, without | and #.")
		}
		if !worldAddrRe.MatchString(addr) {
			return "", errors.New("The address of " + name + " doesn't look right. Example: node1.dev.khandev.xyz:25566")
		}
		if seen[addr] {
			return "", errors.New("Two worlds have the address " + addr + ".")
		}
		seen[addr] = true
		who := ""
		if !w.All {
			var names []string
			for _, n := range w.Players {
				if n = strings.TrimSpace(n); !nickRe.MatchString(n) {
					return "", errors.New("Minecraft can't use the nickname " + n + ".")
				}
				names = append(names, n)
			}
			if who = strings.Join(names, ", "); who == "" {
				who = nobody
			}
		}
		fmt.Fprintf(&b, "%s | %s | %s\n", name, addr, who)
	}
	return b.String(), nil
}

// readWorlds: список, сохранённый из программы. Пока его нет - файл из /etc.
func (s *server) readWorlds() ([]byte, error) {
	if s.savedWorlds != "" {
		if data, err := os.ReadFile(s.savedWorlds); !errors.Is(err, os.ErrNotExist) {
			return data, err
		}
	}
	return os.ReadFile(s.worldsFile)
}

func savedWorldsPath(dir string) string { return filepath.Join(dir, "worlds.txt") }
