package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Управление списком миров из программы. Кто здесь хозяин, решает Drasl: тот,
// у кого в Drasl стоит галочка админа. Своих паролей и списков админов нет.

const nobody = "-" // в файле: мир не виден никому, пока хозяин не выберет ники

var (
	errNotAdmin = errors.New("not an admin")
	nickRe      = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
)

// known - кто пришёл с этим токеном. Помним полминуты: программа спрашивает часто.
type known struct {
	name, id string
	admin    int // 0 - не спрашивали, 1 - да, -1 - нет
	at       time.Time
}

func (s *server) recall(auth string) (string, known) {
	sum := sha256.Sum256([]byte(auth))
	key := string(sum[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	if k := s.known[key]; time.Since(k.at) < 30*time.Second {
		return key, k
	}
	return key, known{}
}

func (s *server) remember(key string, k known) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.known == nil || len(s.known) > 2000 {
		s.known = map[string]known{}
	}
	s.known[key] = k
}

// whoPlays узнаёт по токену игры, чей он.
func (s *server) whoPlays(r *http.Request) (name, id string, err error) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") || len(auth) > 8192 {
		return "", "", errNotAdmin
	}
	key, k := s.recall(auth)
	if k.name != "" {
		return k.name, k.id, nil
	}
	req, err := http.NewRequest("GET", s.drasl+"/authlib-injector/minecraftservices/minecraft/profile", nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", auth)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", "", errNotAdmin
	}
	var me struct{ ID, Name string }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&me) != nil {
		return "", "", fmt.Errorf("drasl profile: status %d", resp.StatusCode)
	}
	id = strings.ReplaceAll(me.ID, "-", "")
	if !idRe.MatchString(id) {
		return "", "", errNotAdmin
	}
	s.remember(key, known{name: me.Name, id: id, at: time.Now()})
	return me.Name, id, nil
}

// checkAdmin спрашивает у Drasl, админ ли тот, кто пришёл.
func (s *server) checkAdmin(r *http.Request) (string, error) {
	name, id, err := s.whoPlays(r)
	if err != nil {
		return "", err
	}
	key, k := s.recall(r.Header.Get("Authorization"))
	if k.admin == 1 {
		return name, nil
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
	if k.name != "" {
		k.admin = 1
		s.remember(key, k)
	}
	return name, nil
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

// oldAdmin - программы до версии 2.6 правили список миров целиком. Теперь миры живут в пространствах.
func (s *server) oldAdmin(w http.ResponseWriter, _ *http.Request, _ string) {
	sendJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "Close and open LANCamp: worlds live in spaces now, and this version is too old."})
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
