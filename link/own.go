package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"slices"
	"strconv"
	"strings"
)

// Событие из своей карты: Diversity, паркур, мини-игры. Карта рассчитана на свою версию
// Minecraft, поэтому и сервер у неё своей версии. Версию узнаёт программа из самой карты.

const (
	keepDir     = "lancamp-keep" // архивы карты, чтобы начать событие заново
	injectorJar = "authlib-injector.jar"
	injectorSum = "9c7f4343e6c82034958ffb48c14a2cb0c85928be7283103ce17da00c6d5a7b10"
)

// var - чтобы подменять в тестах.
var (
	injectorURL = "https://github.com/yushijinhun/authlib-injector/releases/download/v1.2.8/authlib-injector-1.2.8.jar"
	paperURL    = "https://fill.papermc.io/v3/projects/paper"
)

func own(w campWorld) bool { return w.Event != nil && w.Event.Own }

// javaFor - какая Java нужна версии игры.
func javaFor(game string) int {
	switch {
	case gameCmp(game, "26") >= 0:
		return 25
	case gameCmp(game, "1.20.5") >= 0:
		return 21
	case gameCmp(game, "1.17") >= 0:
		return 17
	}
	return 8
}

const oldestGame = "1.8.8" // старше не проверяли

// paperGame - версия, под которую есть сервер Paper: та же или ближайшая новее неё.
// Мир новой версии старый сервер не откроет, поэтому назад не идём.
func (m *mods) paperGame(game string) (string, error) {
	if !gameRe.MatchString(game) {
		return "", userError{text: "LANCamp didn't understand the Minecraft version of this map. Pick it by hand."}
	}
	if gameCmp(game, oldestGame) < 0 {
		game = oldestGame
	}
	var in struct {
		Versions map[string][]string `json:"versions"`
	}
	if err := m.fetch(paperURL, &in); err != nil {
		log.Println("paper versions:", err)
		return "", userError{text: "Can't reach the Paper site to pick a server. Try again later."}
	}
	all := []string{}
	for _, l := range in.Versions {
		for _, v := range l {
			if gameRe.MatchString(v) && gameCmp(v, game) >= 0 {
				all = append(all, v)
			}
		}
	}
	if len(all) == 0 {
		return "", userError{text: "This map is made for Minecraft " + game + ", and there is no Paper server for it yet."}
	}
	slices.SortFunc(all, gameCmp)
	return all[0], nil
}

// createOwn заводит мир и останавливается перед первым запуском: карту везёт программа.
func (c *camp) createOwn(in campOp) (map[string]any, error) {
	if c.s.mods == nil {
		return nil, errPath
	}
	name, err := goodName(in.Name)
	if err != nil {
		return nil, err
	}
	game, err := c.s.mods.paperGame(in.Game)
	if err != nil {
		return nil, err
	}
	if in.Memory == 0 {
		in.Memory = 3072
	}
	e := &event{Title: name, Game: game, Own: true, Files: []eventFile{}}
	if in.Game = game; game == c.game {
		in.Game = ""
	}
	out, err := c.create(in, e)
	if err == nil {
		out["game"] = game
	}
	return out, err
}

// putInjector кладёт на сервер программу, которая направляет вход на наш сервер вместо
// Mojang. Своей версии лагеря она не нужна.
func (c *camp) putInjector(w *campWorld) error {
	if w.Game == "" {
		return nil
	}
	resp, err := longClient.Get(injectorURL)
	if err != nil {
		return errInjector
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if sum := sha256.Sum256(data); err != nil || hex.EncodeToString(sum[:]) != injectorSum {
		return errInjector
	}
	return c.p.upload(w.Panel, "/", injectorJar, data)
}

var errInjector = userError{text: "GitHub didn't give the sign-in helper for this version. Try again later."}

// putOwn распаковывает сохранённую карту: событие начинают заново.
func (c *camp) putOwn(w *campWorld) error {
	files, err := c.p.ls(w.Panel, "/"+keepDir)
	if err != nil {
		return err
	}
	parts := []string{}
	for _, f := range files {
		if partRe.MatchString(f.Name) {
			parts = append(parts, f.Name)
		}
	}
	if len(parts) == 0 {
		return userError{text: "The map isn't on the server anymore. Upload it again in the Map tab."}
	}
	num := func(s string) int {
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(s, "part-"), ".zip"))
		return n
	}
	slices.SortFunc(parts, func(a, b string) int { return num(a) - num(b) })
	if err := c.p.rm(w.Panel, "/", mapDir); err != nil {
		return err
	}
	if err := c.p.mkdir(w.Panel, mapDir); err != nil {
		return err
	}
	for _, p := range parts {
		there, here := mapDir+"/"+p, keepDir+"/"+p
		if err := c.p.mv(w.Panel, [2]string{here, there}); err != nil {
			return err
		}
		err := c.p.do("POST", c.p.client(w.Panel)+"/files/decompress", map[string]any{"root": "/" + mapDir, "file": p}, nil)
		if e := c.p.mv(w.Panel, [2]string{there, here}); err != nil || e != nil { // архив возвращаем в любом случае
			return errors.Join(err, e)
		}
	}
	return c.placeMap(*w)
}

func (p *pelican) mkdir(uuid, name string) error {
	return p.do("POST", p.client(uuid)+"/files/create-folder", map[string]any{"root": "/", "name": name}, nil)
}
