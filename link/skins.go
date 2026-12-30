package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Копии скинов с Ely.by.
//
// Клиент LANCamp верит подписям Mojang и Drasl. Скин, который Drasl берёт у
// Ely.by, подписан ключом Ely.by, и клиент его не показывает. Поэтому кладём
// копию картинки в сам Drasl: тогда он подписывает её своим ключом.
type skins struct {
	ely    string // API Ely.by в формате authlib-injector
	domain string // откуда разрешаем качать картинки
	file   string

	mu     sync.Mutex
	copies map[string]skinCopy // UUID игрока -> что мы ему положили
}

type skinCopy struct {
	Source string `json:"source"` // отпечаток картинки и модели на Ely.by
	Drasl  string `json:"drasl"`  // адрес нашей копии в Drasl
}

func newSkins(dir string) *skins {
	k := &skins{ely: "https://account.ely.by/api/authlib-injector", domain: "ely.by",
		file: filepath.Join(dir, "skins.json"), copies: map[string]skinCopy{}}
	if data, err := os.ReadFile(k.file); err == nil {
		if err := json.Unmarshal(data, &k.copies); err != nil {
			log.Println("skins.json is broken, starting over:", err)
			k.copies = map[string]skinCopy{}
		}
	}
	return k
}

// syncSkins раз в 5 минут обновляет копии: игрок сменил скин на Ely.by - он
// меняется и у нас.
func (s *server) syncSkins() {
	for ; ; time.Sleep(5 * time.Minute) {
		var players []struct{ UUID string }
		if _, err := s.api("GET", "/players", nil, &players); err != nil {
			log.Println("players:", err)
			continue
		}
		for _, p := range players {
			if err := s.copySkin(p.UUID); err != nil {
				log.Printf("skin of %s: %v", p.UUID, err)
			}
		}
	}
}

// copySkin копирует скин одного игрока. Скин, который он поставил в Drasl сам, не трогаем.
func (s *server) copySkin(uuid string) error {
	k := s.skins
	k.mu.Lock()
	defer k.mu.Unlock()

	var p struct {
		Name           string
		SkinURL        *string
		FallbackPlayer string
	}
	if _, err := s.api("GET", "/players/"+uuid, nil, &p); err != nil {
		return err
	}
	old, copied := k.copies[uuid]
	if p.SkinURL != nil && (!copied || *p.SkinURL != old.Drasl) {
		return nil // свой скин
	}
	if p.FallbackPlayer == "" {
		return nil // с Ely.by не связан
	}
	image, model, err := k.fromEly(p.FallbackPlayer)
	if errors.Is(err, errNoSkin) {
		if p.SkinURL == nil {
			return nil
		}
		// На Ely.by скин убрали - убираем и копию.
		if _, err := s.api("PATCH", "/players/"+uuid, map[string]any{"deleteSkin": true}, nil); err != nil {
			return err
		}
		delete(k.copies, uuid)
		return k.save()
	}
	if err != nil {
		return err
	}
	sum := sha256.Sum256(image)
	source := model + "-" + hex.EncodeToString(sum[:])
	if p.SkinURL != nil && source == old.Source {
		return nil // копия свежая
	}
	p.SkinURL = nil
	_, err = s.api("PATCH", "/players/"+uuid, map[string]any{
		"skinBase64": base64.StdEncoding.EncodeToString(image), "skinModel": model,
	}, &p)
	if err != nil {
		return err
	}
	if p.SkinURL == nil {
		return errors.New("drasl did not save the skin")
	}
	k.copies[uuid] = skinCopy{source, *p.SkinURL}
	log.Println("skin copied from Ely.by:", p.Name)
	return k.save()
}

func (k *skins) save() error {
	data, err := json.Marshal(k.copies)
	if err != nil {
		return err
	}
	if err := os.WriteFile(k.file+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(k.file+".tmp", k.file)
}

var (
	errNoSkin = errors.New("no skin on ely.by")
	idRe      = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

// fromEly находит скин игрока на Ely.by по нику или UUID.
func (k *skins) fromEly(player string) (image []byte, model string, err error) {
	id := strings.ReplaceAll(player, "-", "")
	if !idRe.MatchString(id) {
		var found struct{ ID string }
		if err := getJSON(k.ely+"/api/users/profiles/minecraft/"+url.PathEscape(player), &found); err != nil {
			return nil, "", err
		}
		id = found.ID
	}
	var profile struct {
		Properties []struct{ Name, Value string }
	}
	if err := getJSON(k.ely+"/sessionserver/session/minecraft/profile/"+url.PathEscape(id), &profile); err != nil {
		return nil, "", err
	}
	var t struct {
		Textures struct {
			Skin struct {
				URL      string
				Metadata struct{ Model string }
			}
		}
	}
	for _, p := range profile.Properties {
		if p.Name == "textures" {
			value, err := base64.StdEncoding.DecodeString(p.Value)
			if err != nil {
				return nil, "", err
			}
			if err := json.Unmarshal(value, &t); err != nil {
				// Пустой список текстур PHP отдаёт как [], а не {}.
				return nil, "", errNoSkin
			}
		}
	}
	if t.Textures.Skin.URL == "" {
		return nil, "", errNoSkin
	}
	model = "classic"
	if t.Textures.Skin.Metadata.Model == "slim" {
		model = "slim"
	}
	image, err = k.fetch(t.Textures.Skin.URL)
	return image, model, err
}

// getJSON: 204 и 404 у Ely.by значат "такого игрока нет".
func getJSON(link string, out any) error {
	resp, err := client.Get(link)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound {
		return errNoSkin
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ely.by status %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func (k *skins) allowed(u *url.URL) bool {
	h := u.Hostname()
	return (u.Scheme == "http" || u.Scheme == "https") && (h == k.domain || strings.HasSuffix(h, "."+k.domain))
}

func (k *skins) fetch(link string) ([]byte, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	if !k.allowed(u) {
		return nil, fmt.Errorf("skin host %q is not allowed", u.Hostname())
	}
	c := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || !k.allowed(r.URL) {
			return errors.New("redirect is not allowed")
		}
		return nil
	}}
	resp, err := c.Get(link)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		return nil, fmt.Errorf("skin image: status %d or not a PNG", resp.StatusCode)
	}
	return data, nil
}

// refreshSkin: приложение убрало свой скин и просит вернуть скин с Ely.by
// сразу, а не через 5 минут.
func (s *server) refreshSkin(w http.ResponseWriter, r *http.Request) {
	_, id, err := s.whoPlays(r) // только свой: каждый запрос - это походы на Ely.by
	if errors.Is(err, errNotAdmin) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err != nil {
		log.Println("skin:", err)
		http.Error(w, "try later", http.StatusBadGateway)
		return
	}
	uuid := id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
	if err := s.copySkin(uuid); err != nil {
		log.Printf("skin of %s: %v", uuid, err)
		http.Error(w, "skin", http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
