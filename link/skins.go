package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Скины, которые видят все.
//
// Клиент верит подписям Mojang и ещё только одного сервера аккаунтов, своего.
// Поэтому игроки Ely.by не видят скины Drasl, и наоборот. Когда игрок заходит в
// мир, сервер Minecraft спрашивает у нас его профиль (hasJoined). Мы берём ответ
// Drasl и заменяем в нём скин на такой же, но с подписью Mojang: её ставит
// MineSkin. Каждая картинка подписывается один раз, результат лежит на диске.
type skins struct {
	drasl string // Drasl напрямую, мимо nginx
	api   string // MineSkin
	key   string
	file  string
	hosts []string // откуда разрешаем качать картинки
	wait  time.Duration

	mu     sync.Mutex
	signed map[string]property      // отпечаток картинки -> подписанный скин
	failed map[string]time.Time     // когда можно пробовать снова
	active map[string]chan struct{} // что подписывается прямо сейчас
	queue  sync.Mutex               // к MineSkin ходим по одному
}

type property struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Signature string `json:"signature,omitempty"`
}

func newSkins(drasl, key, dir string, hosts []string) *skins {
	k := &skins{
		drasl: strings.TrimRight(drasl, "/"), api: "https://api.mineskin.org", key: key, hosts: hosts,
		file:   filepath.Join(dir, "skins.json"),
		wait:   2 * time.Second, // сервер Minecraft ждёт ответа всего 5 секунд
		signed: map[string]property{}, failed: map[string]time.Time{}, active: map[string]chan struct{}{},
	}
	if data, err := os.ReadFile(k.file); err == nil {
		if err := json.Unmarshal(data, &k.signed); err != nil {
			log.Println("skins.json is broken, starting over:", err)
			k.signed = map[string]property{}
		}
	}
	return k
}

var hasJoinedRe = regexp.MustCompile(`^(/authlib-injector/sessionserver|/session|/sessionserver)?/session/minecraft/hasJoined$`)

// hasJoined передаёт запрос в Drasl и подменяет скин в успешном ответе. Любая
// беда со скином вход не ломает: тогда уходит ответ Drasl как есть.
func (k *skins) hasJoined(w http.ResponseWriter, r *http.Request) {
	if !hasJoinedRe.MatchString(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	resp, err := client.Get(k.drasl + r.URL.Path + "?" + r.URL.RawQuery)
	if err != nil {
		log.Println("drasl hasJoined:", err)
		http.Error(w, "auth server is not available", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		http.Error(w, "auth server is not available", http.StatusServiceUnavailable)
		return
	}
	if resp.StatusCode == http.StatusOK {
		body = k.rewrite(body, k.wait)
	}
	if t := resp.Header.Get("Content-Type"); t != "" {
		w.Header().Set("Content-Type", t)
	}
	w.WriteHeader(resp.StatusCode)
	if resp.StatusCode != http.StatusNoContent {
		w.Write(body)
	}
}

// warm подписывает скин заранее, сразу после входа в программе: к моменту
// нажатия Play он уже готов.
func (k *skins) warm(uuid string) {
	resp, err := client.Get(k.drasl + "/authlib-injector/sessionserver/session/minecraft/profile/" + strings.ReplaceAll(uuid, "-", "") + "?unsigned=false")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)); err == nil && resp.StatusCode == http.StatusOK {
		k.rewrite(body, 0)
	}
}

// rewrite меняет в профиле свойство textures, остальное не трогает.
func (k *skins) rewrite(body []byte, wait time.Duration) []byte {
	var profile map[string]json.RawMessage
	var props []json.RawMessage
	if json.Unmarshal(body, &profile) != nil || json.Unmarshal(profile["properties"], &props) != nil {
		return body
	}
	for i, raw := range props {
		var p property
		if json.Unmarshal(raw, &p) != nil || p.Name != "textures" {
			continue
		}
		signed, ok := k.sign(p, wait)
		if !ok {
			return body
		}
		props[i], _ = json.Marshal(signed)
		profile["properties"], _ = json.Marshal(props)
		out, err := json.Marshal(profile)
		if err != nil {
			return body
		}
		return out
	}
	return body
}

// sign находит подпись Mojang для скина или заказывает её и ждёт не дольше wait.
func (k *skins) sign(p property, wait time.Duration) (property, bool) {
	var t struct {
		Textures struct {
			Skin struct {
				URL      string
				Metadata struct{ Model string }
			}
		}
	}
	value, err := base64.StdEncoding.DecodeString(p.Value)
	if err != nil || json.Unmarshal(value, &t) != nil || t.Textures.Skin.URL == "" {
		return p, false // скина нет
	}
	u, err := url.Parse(t.Textures.Skin.URL)
	if err != nil || strings.HasSuffix(u.Hostname(), ".minecraft.net") {
		return p, false // это уже скин Mojang
	}
	png, err := k.fetch(u)
	if err != nil {
		log.Println("skin image:", err)
		return p, false
	}
	variant := "classic"
	if t.Textures.Skin.Metadata.Model == "slim" {
		variant = "slim"
	}
	// Ключ - сама картинка, а не адрес: у Ely.by адрес может остаться прежним.
	sum := sha256.Sum256(png)
	key := variant + "-" + hex.EncodeToString(sum[:])

	k.mu.Lock()
	if s, ok := k.signed[key]; ok {
		k.mu.Unlock()
		return s, true
	}
	done, running := k.active[key]
	if !running {
		if time.Now().Before(k.failed[key]) {
			k.mu.Unlock()
			return p, false
		}
		done = make(chan struct{})
		k.active[key] = done
		go k.generate(key, variant, png, done)
	}
	k.mu.Unlock()

	select {
	case <-done:
	case <-time.After(wait): // подпись доделается без нас и будет готова к следующему входу
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	s, ok := k.signed[key]
	return s, ok
}

func (k *skins) allowed(u *url.URL) bool {
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	for _, h := range k.hosts {
		if u.Hostname() == h || strings.HasSuffix(u.Hostname(), "."+h) {
			return true
		}
	}
	return false
}

func (k *skins) fetch(u *url.URL) ([]byte, error) {
	if !k.allowed(u) {
		return nil, fmt.Errorf("host %q is not allowed", u.Hostname())
	}
	c := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || !k.allowed(r.URL) {
			return errors.New("redirect is not allowed")
		}
		return nil
	}}
	resp, err := c.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		return nil, fmt.Errorf("%s: status %d, not a PNG", u, resp.StatusCode)
	}
	return data, nil
}

func (k *skins) generate(key, variant string, png []byte, done chan struct{}) {
	var p property
	var err error
	k.queue.Lock()
	defer k.queue.Unlock()
	for try := 0; try < 3; try++ {
		var again time.Duration
		if p, again, err = k.mineskin(variant, png); err == nil || again == 0 {
			break
		}
		time.Sleep(again)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.active, key)
	defer close(done)
	if err != nil {
		log.Println("mineskin:", err)
		k.failed[key] = time.Now().Add(5 * time.Minute)
		return
	}
	k.signed[key] = p
	log.Println("skin signed:", key[:20])
	data, err := json.Marshal(k.signed)
	if err == nil {
		if err = os.WriteFile(k.file+".tmp", data, 0o600); err == nil {
			err = os.Rename(k.file+".tmp", k.file)
		}
	}
	if err != nil {
		log.Println("save skins:", err)
	}
}

// mineskin просит подпись Mojang. again > 0 - можно повторить через это время.
func (k *skins) mineskin(variant string, png []byte) (p property, again time.Duration, err error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	form.WriteField("variant", variant)
	form.WriteField("visibility", "unlisted")
	f, _ := form.CreateFormFile("file", "skin.png")
	f.Write(png)
	form.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", k.api+"/v2/generate", &body)
	if err != nil {
		return p, 0, err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("User-Agent", "LANCamp/1.0")
	if k.key != "" {
		req.Header.Set("Authorization", "Bearer "+k.key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return p, 5 * time.Second, err
	}
	defer resp.Body.Close()
	var out struct {
		Skin struct {
			Texture struct {
				Data struct{ Value, Signature string }
			}
		}
		Errors    []struct{ Code, Message string }
		RateLimit struct{ Next struct{ Relative int64 } } // мс
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	jsonErr := json.Unmarshal(data, &out)
	d := out.Skin.Texture.Data
	if resp.StatusCode == http.StatusOK && jsonErr == nil && d.Value != "" && d.Signature != "" {
		return property{"textures", d.Value, d.Signature}, 0, nil
	}
	err = fmt.Errorf("status %d", resp.StatusCode)
	for _, e := range out.Errors {
		err = fmt.Errorf("%w, %s: %s", err, e.Code, e.Message)
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		again = min(max(time.Duration(out.RateLimit.Next.Relative)*time.Millisecond, 3*time.Second), 30*time.Second)
	}
	return p, again, err
}
