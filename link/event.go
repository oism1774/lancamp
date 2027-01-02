package main

import (
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// События: мир на вечер, сделанный по проекту с Modrinth. Пока это датапаки под нашу
// версию игры: скайблок, мини-игры, приключения. Друзьям ставить ничего не надо.
//
// Событие живёт в отдельном мире. Датапак кладём до первого запуска: пустота скайблока
// создаётся вместе с миром, в готовый её не добавить.

type event struct {
	Project string      `json:"project"`
	Slug    string      `json:"slug"`
	Title   string      `json:"title"`
	About   string      `json:"about"`
	Icon    string      `json:"icon,omitempty"`
	Number  string      `json:"number"`
	Game    string      `json:"game"`          // версия Minecraft, под которую собрано
	Own     bool        `json:"own,omitempty"` // своя карта, а не проект с Modrinth
	Files   []eventFile `json:"files"`
	Pack    *eventFile  `json:"pack,omitempty"`   // ресурс-пак: игра сама предложит его при входе
	Born    bool        `json:"born,omitempty"`   // мир уже однажды запустился
	Paused  []string    `json:"paused,omitempty"` // миры, которые выключили ради события
}

type eventFile struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA512 string `json:"sha512"`
	SHA1   string `json:"sha1"`
	Size   int64  `json:"size"`
}

type eventOut struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	About string `json:"about"`
	Icon  string `json:"icon"`
}

// shown - что о событии знает друг.
func (e *event) shown() *eventOut {
	if e == nil {
		return nil
	}
	return &eventOut{e.Slug, e.Title, e.About, e.Icon}
}

var sha1Re = regexp.MustCompile(`^[0-9a-f]{40}$`)

// zipOf - архив из версии: ресурс-пак или всё остальное.
func zipOf(v modVersion, pack bool) (eventFile, bool) {
	var f eventFile
	found := false
	for _, x := range v.Files {
		if strings.HasSuffix(x.Type, "resource-pack") != pack || !strings.HasSuffix(strings.ToLower(x.Filename), ".zip") || found && !x.Primary {
			continue
		}
		n := eventFile{x.Filename, x.URL, x.Hashes.SHA512, x.Hashes.SHA1, x.Size}
		if fileNameRe.MatchString(n.Name) && strings.HasPrefix(n.URL, pluginCDN) && sha512Re.MatchString(n.SHA512) && n.Size > 0 && n.Size <= 90<<20 && (!pack || sha1Re.MatchString(n.SHA1)) {
			f, found = n, true
		}
	}
	return f, found
}

// recipe собирает событие: сам датапак, датапаки, без которых он не работает, и ресурс-пак.
func (m *mods) recipe(id string) (*event, error) {
	e := &event{Game: m.game, Files: []eventFile{}}
	seen := map[string]bool{}
	var add func(id string) error
	add = func(id string) error {
		if !projectRe.MatchString(id) {
			return userError{text: "Modrinth doesn't have this mod."}
		}
		if len(seen) > 15 {
			return userError{text: "Something went wrong. Try again."}
		}
		var p modProject
		if err := m.fetch(m.api+"/project/"+url.PathEscape(id), &p); err != nil {
			return err
		}
		if seen[p.ID] {
			return nil
		}
		seen[p.ID] = true
		first, loader := e.Project == "", "datapack"
		if p.Type == "resourcepack" && !first {
			loader = "minecraft"
		}
		var all []modVersion
		q := url.Values{"loaders": {`["` + loader + `"]`}, "game_versions": {`["` + m.game + `"]`}}
		if err := m.fetch(m.api+"/project/"+url.PathEscape(p.ID)+"/version?"+q.Encode(), &all); err != nil {
			return err
		}
		sort.SliceStable(all, func(i, j int) bool {
			if a, b := all[i].VersionType == "release", all[j].VersionType == "release"; a != b {
				return a
			}
			return all[i].Published > all[j].Published
		})
		if len(all) == 0 {
			return userError{text: p.Title + " has no version for Minecraft " + m.game + " yet."}
		}
		v := all[0]
		f, ok := zipOf(v, false)
		if !ok {
			return userError{text: p.Title + " has a file LANCamp can't use."}
		}
		if loader == "minecraft" {
			if !sha1Re.MatchString(f.SHA1) {
				return userError{text: p.Title + " has a file LANCamp can't use."}
			}
			e.Pack = &f
			return nil
		}
		if first {
			e.Project, e.Slug, e.Title, e.About, e.Number = p.ID, p.Slug, p.Title, short(p.Description, 300), v.VersionNumber
			if strings.HasPrefix(p.Icon, "https://cdn.modrinth.com/") {
				e.Icon = p.Icon
			}
		}
		if rp, ok := zipOf(v, true); ok && e.Pack == nil {
			e.Pack = &rp
		}
		e.Files = append(e.Files, f)
		for _, d := range v.Dependencies {
			if d.Type == "required" && d.ProjectID != "" {
				if err := add(d.ProjectID); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return e, add(id)
}

func (c *camp) createEvent(in campOp) (map[string]any, error) {
	if in.Text == "" {
		return c.createOwn(in)
	}
	if c.s.mods == nil {
		return nil, errPath
	}
	e, err := c.s.mods.recipe(in.Text)
	if err != nil {
		if _, ok := err.(userError); ok {
			return nil, err
		}
		log.Println("event:", err)
		return nil, userError{text: "Modrinth isn't answering. Try again later."}
	}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		name := short(e.Title, 40)
		in.Name = &name
	}
	if in.Memory == 0 {
		in.Memory = 3072
	}
	return c.create(in, e)
}

// putPacks кладёт датапаки в папку мира, которого ещё нет.
func (c *camp) putPacks(w *campWorld) error {
	level, err := c.level(w.Panel)
	if err != nil {
		return err
	}
	dir := "/" + level + "/datapacks"
	have, err := c.p.ls(w.Panel, "/"+level)
	if err != nil {
		return err
	}
	if !names(have)["datapacks"] {
		if err := c.p.do("POST", c.p.client(w.Panel)+"/files/create-folder", map[string]any{"root": "/" + level, "name": "datapacks"}, nil); err != nil {
			return err
		}
	}
	for _, f := range w.Event.Files {
		resp, err := longClient.Get(f.URL)
		if err != nil {
			return userError{text: "Modrinth isn't answering. Try again later."}
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, f.Size+1))
		resp.Body.Close()
		if sum := sha512.Sum512(data); err != nil || hex.EncodeToString(sum[:]) != f.SHA512 {
			return userError{text: "Modrinth isn't answering. Try again later."}
		}
		if err := c.p.upload(w.Panel, dir, f.Name, data); err != nil {
			return err
		}
	}
	return nil
}

// wipe стирает карту события, чтобы начать его заново.
func (c *camp) wipe(w *campWorld) error {
	level, err := c.level(w.Panel)
	if err != nil {
		return err
	}
	if err := c.halt(w.Panel); err != nil {
		return err
	}
	list, err := c.p.ls(w.Panel, "/")
	if err != nil {
		return err
	}
	now, gone := names(list), []string{}
	for _, d := range dims {
		if now[level+d] {
			gone = append(gone, level+d)
		}
	}
	return c.p.rm(w.Panel, "/", gone...)
}

var goodbye = 20 * time.Second // сколько ждём после предупреждения игрокам

// makeRoom: если памяти на событие не хватает, выключает другие миры лагеря. Сначала
// пустые, потом большие, и не больше, чем нужно. Игроков предупреждаем.
func (c *camp) makeRoom(w *campWorld) error {
	full := c.room(w.Panel)
	if _, ok := full.(userError); !ok {
		return full // хватает или панель не отвечает
	}
	servers, err := c.p.servers(true)
	if err != nil {
		return err
	}
	nodes, err := c.p.nodes()
	if err != nil {
		return err
	}
	at := slices.IndexFunc(servers, func(s pServer) bool { return s.UUID == w.Panel })
	if at < 0 {
		return full
	}
	me, total := servers[at], c.capacity
	for _, n := range nodes {
		if n.ID == me.Node {
			total = c.total(n)
		}
	}
	ours := map[string]campWorld{}
	for _, sp := range c.view() {
		for _, x := range sp.Worlds {
			if x.Panel != "" {
				ours[x.Panel] = x
			}
		}
	}
	type on struct {
		campWorld
		memory, players int
	}
	can, need := []on{}, me.Limits.Memory-total
	for _, s := range servers {
		if s.UUID == me.UUID || s.Node != me.Node {
			continue
		}
		if st := c.stateOf(s.UUID).State; st != "running" && st != "starting" {
			continue
		}
		memory := s.Limits.Memory
		if memory == 0 { // без предела: рядом с таким места нет никогда
			memory = total
		}
		need += memory
		if x, ok := ours[s.UUID]; ok && x.Stage == "" {
			p, _ := ping(x.Server)
			can = append(can, on{x, memory, p.players})
		}
	}
	sort.SliceStable(can, func(i, j int) bool {
		if a, b := can[i].players == 0, can[j].players == 0; a != b {
			return a
		}
		return can[i].memory > can[j].memory
	})
	off := []on{}
	for _, x := range can {
		if need <= 0 {
			break
		}
		off, need = append(off, x), need-x.memory
	}
	if need > 0 {
		return full
	}
	people := false
	for _, x := range off {
		if x.players > 0 {
			people = true
			_ = logPanel("warn players", c.p.command(x.Panel, fmt.Sprintf("say Этот мир выключится через %d секунд: начинается событие %s. Потом он вернётся.", int(goodbye.Seconds()), w.Name)))
		}
	}
	if people {
		time.Sleep(goodbye)
	}
	for _, x := range off {
		if err := c.halt(x.Panel); err != nil {
			return err
		}
		log.Printf("world %s is off for the event %s", x.Name, w.Name)
		if !slices.Contains(w.Event.Paused, x.ID) {
			w.Event.Paused = append(w.Event.Paused, x.ID)
		}
	}
	return c.room(w.Panel)
}

// giveBack включает миры, которые выключали ради события.
func (c *camp) giveBack(ids []string) {
	for _, id := range ids {
		_, w := findWorld(c.view(), id)
		if w == nil || w.Panel == "" || w.Stage != "" || c.work(id).Stage != "" {
			continue
		}
		if st := c.stateOf(w.Panel).State; st == "running" || st == "starting" {
			continue
		}
		if err := c.wake(*w); err != nil {
			log.Printf("world %s didn't come back after the event: %v", w.Name, err)
		}
	}
}

// failed: событие не запустилось. Остальным мирам ждать нечего, возвращаем их.
func (c *camp) failed(w *campWorld) {
	if w.Event == nil || len(w.Event.Paused) == 0 {
		return
	}
	if err := c.halt(w.Panel); err != nil {
		log.Println("event:", err)
		return
	}
	c.giveBack(w.Event.Paused)
	w.Event.Paused = nil
}

// eventOver: событие выключают - ждём, пока оно погаснет, и возвращаем остальные миры.
func (c *camp) eventOver(w campWorld) {
	if w.Event == nil || len(w.Event.Paused) == 0 {
		return
	}
	go func() {
		if err := c.halt(w.Panel); err != nil {
			log.Println("event:", err)
			return
		}
		if err := c.change(func(l *[]space) error {
			_, now := findWorld(*l, w.ID)
			if now == nil || now.Event == nil {
				return errNoWorld
			}
			now.Event.Paused = nil
			return nil
		}); err != nil {
			return
		}
		c.giveBack(w.Event.Paused)
	}()
}

// again запускает шаги события с нужного места: "start" - включить, "fresh" - начать заново.
func (c *camp) again(id, stage string) error {
	err := c.change(func(l *[]space) error {
		_, w := findWorld(*l, id)
		if w == nil || w.Event == nil {
			return errNoWorld
		}
		if w.Stage != "" {
			return userError{text: "Wait until the world is ready."}
		}
		w.Stage, w.Error = stage, ""
		return nil
	})
	if err == nil {
		c.build(id)
	}
	return err
}

// version - на какой версии игры живёт мир.
func (w campWorld) version(camp string) string {
	if w.Game != "" {
		return w.Game
	}
	return camp
}
