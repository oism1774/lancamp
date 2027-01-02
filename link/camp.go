package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Лагерь: пространства, в каждом свои люди и свои миры.
//
// Пространство видят только его люди. Новый мир программа просит у нас, а мы
// делаем в Pelican всё, что раньше делалось руками: порт, сервер, адрес нашего
// входа, память, настройки, whitelist, ночной бэкап и первый запуск.

type space struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Color   int         `json:"color"`
	All     bool        `json:"all"` // открыто всем, у кого есть аккаунт лагеря
	Members []string    `json:"members"`
	Worlds  []campWorld `json:"worlds"`

	// Чей ник: ник в нижнем регистре - UUID. Без этого, если друг сменит ник, под
	// прежним мог бы войти кто угодно.
	Pins map[string]string `json:"pins,omitempty"`
}

type campWorld struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Server string `json:"server"`          // адрес для игры
	Panel  string `json:"panel,omitempty"` // uuid сервера в Pelican
	Guard  bool   `json:"guard"`           // whitelist ведём мы

	Stage      string `json:"stage,omitempty"` // мир ещё создаётся: port, install, settings, start, wait
	Error      string `json:"error,omitempty"`
	Memory     int    `json:"memory,omitempty"` // МБ, при создании
	Mode       string `json:"mode,omitempty"`
	Difficulty string `json:"difficulty,omitempty"`
	Alloc      int    `json:"alloc,omitempty"`
	Event      *event `json:"event,omitempty"` // мир сделан под событие
	Game       string `json:"game,omitempty"`  // своя версия Minecraft, пусто - как во всём лагере

	Plugins []plugin          `json:"plugins,omitempty"` // что поставили из каталога
	Must    []string          `json:"must,omitempty"`    // моды, которые программа ставит всем в этом мире
	MustOff bool              `json:"mustOff,omitempty"` // рубильник: пока никому не ставить
	Listed  map[string]string `json:"listed,omitempty"`  // кого вписали в whitelist мы: uuid - ник
}

type want struct {
	state string
	since time.Time
}

type camp struct {
	s    *server
	file string
	p    *pelican // nil - ключа панели нет

	game     string
	ports    [2]int
	capacity int // память машины для игр, если в Pelican не указана
	probe    bool
	zone     string
	step     time.Duration

	mu     sync.Mutex
	spaces []space
	own    bool // список уже наш, а не из старого файла
	jobs   map[string]bool
	want   map[string]want
	kick   chan struct{}
	work_  map[string]job // что сейчас делаем с картой мира
}

const (
	maxSpaces = 30
	maxWorlds = 30
)

var (
	sizes        = map[int]bool{2048: true, 3072: true, 4096: true, 5120: true, 6144: true}
	modes        = map[string]bool{"survival": true, "creative": true, "adventure": true, "hardcore": true}
	difficulties = map[string]bool{"peaceful": true, "easy": true, "normal": true, "hard": true}
)

func newCamp(s *server, dir string) *camp {
	c := &camp{s: s, file: filepath.Join(dir, "camp.json"), game: os.Getenv("GAME_VERSION"), ports: [2]int{25565, 25575},
		capacity: 7168, probe: os.Getenv("PORT_CHECK") != "no", zone: os.Getenv("TIME_ZONE"), step: 3 * time.Second,
		jobs: map[string]bool{}, want: map[string]want{}, kick: make(chan struct{}, 1), work_: map[string]job{}}
	if c.game == "" {
		c.game = "26.4.1"
	}
	if c.zone == "" {
		c.zone = "Asia/Baku"
	}
	if from, to, ok := strings.Cut(os.Getenv("WORLD_PORTS"), "-"); ok {
		a, err1 := strconv.Atoi(strings.TrimSpace(from))
		b, err2 := strconv.Atoi(strings.TrimSpace(to))
		if err1 == nil && err2 == nil && a > 1023 && b >= a && b < 65536 && b-a < 100 {
			c.ports = [2]int{a, b}
		} else {
			log.Println("WORLD_PORTS is wrong, using 25565-25575")
		}
	}
	if n, err := strconv.Atoi(os.Getenv("NODE_MEMORY")); err == nil && n > 1024 {
		c.capacity = n
	}
	if url, key := strings.TrimRight(os.Getenv("PELICAN_URL"), "/"), os.Getenv("PELICAN_KEY"); url != "" && key != "" {
		c.p = &pelican{url: url, key: key}
	}
	if data, err := os.ReadFile(c.file); err == nil {
		var in struct{ Spaces []space }
		if err := json.Unmarshal(data, &in); err != nil {
			log.Fatalf("%s is broken: %v", c.file, err) // молча начать с пустого списка хуже
		}
		c.spaces, c.own = in.Spaces, true
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}
	return c
}

// start продолжает недоделанные миры и держит whitelist в порядке.
func (c *camp) start() {
	if c.p == nil {
		log.Println("camp: no PELICAN_URL and PELICAN_KEY, worlds can't be created from LANCamp")
		return
	}
	for _, sp := range c.view() {
		for _, w := range sp.Worlds {
			if w.Stage != "" && w.Error == "" {
				c.build(w.ID)
			}
		}
	}
	go func() {
		for {
			c.guardAll()
			select {
			case <-c.kick:
				time.Sleep(time.Second)
			case <-time.After(time.Minute):
			}
		}
	}()
}

func (c *camp) nudge() {
	if c == nil {
		return
	}
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

func shortID(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:4]) }

// old превращает прежний список миров в пространства: одинаковые люди - одно пространство.
func (c *camp) old() []space {
	data, err := c.s.readWorlds()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Println("worlds:", err)
		}
		return nil
	}
	list, at := []space{}, map[string]int{}
	for _, l := range worldLines(string(data)) {
		names := []string{}
		for _, n := range strings.Split(l.players, ",") {
			if n = strings.TrimSpace(n); nickRe.MatchString(n) {
				names = append(names, n)
			}
		}
		key := append([]string{}, names...)
		for i := range key {
			key[i] = strings.ToLower(key[i])
		}
		sort.Strings(key)
		who := strings.Join(key, ",")
		if l.players == "" {
			who = "*"
		}
		i, ok := at[who]
		if !ok {
			i = len(list)
			at[who] = i
			name := l.Name
			if who == "*" {
				name = "LANCamp"
			}
			list = append(list, space{ID: shortID("space " + who), Name: name, Color: i % 8, All: who == "*", Members: names})
		}
		list[i].Worlds = append(list[i].Worlds, campWorld{ID: shortID(l.Server), Name: l.Name, Server: l.Server})
	}
	return list
}

func clone(list []space) []space {
	data, _ := json.Marshal(list)
	out := []space{}
	_ = json.Unmarshal(data, &out)
	return out
}

func (c *camp) view() []space {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.locked()
}

func (c *camp) locked() []space {
	if !c.own {
		return c.old()
	}
	return clone(c.spaces)
}

// change правит список под замком и сохраняет. Ошибка - ничего не поменялось.
func (c *camp) change(f func(list *[]space) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := c.locked()
	if err := f(&list); err != nil {
		return err
	}
	data, err := json.MarshalIndent(map[string]any{"spaces": list}, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(c.file+".tmp", data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(c.file+".tmp", c.file); err != nil {
		return err
	}
	c.spaces, c.own = list, true
	return nil
}

func findSpace(list []space, id string) *space {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func findWorld(list []space, id string) (*space, *campWorld) {
	for i := range list {
		for j := range list[i].Worlds {
			if list[i].Worlds[j].ID == id {
				return &list[i], &list[i].Worlds[j]
			}
		}
	}
	return nil, nil
}

// sees: видит ли игрок пространство. Ник решает только до первого входа, дальше - UUID.
func (sp space) sees(player, uuid string) bool {
	if sp.All {
		return true
	}
	for _, m := range sp.Members {
		if pin := sp.Pins[strings.ToLower(m)]; pin != "" {
			if sameID(pin, uuid) {
				return true
			}
		} else if player != "" && strings.EqualFold(m, player) {
			return true
		}
	}
	return false
}

func sameID(a, b string) bool {
	return strings.EqualFold(strings.ReplaceAll(a, "-", ""), strings.ReplaceAll(b, "-", ""))
}

// pin закрепляет ники за аккаунтами. Сменил человек ник - меняем его и в списке.
// Удалили аккаунт - ник снова ничей. true - что-то поменялось.
func (sp *space) pin(players []camper) bool {
	byName, byID := map[string]camper{}, map[string]camper{}
	for _, p := range players {
		byName[strings.ToLower(p.Name)], byID[p.UUID] = p, p
	}
	members, pins, taken := []string{}, map[string]string{}, map[string]bool{}
	for _, m := range sp.Members { // сначала закреплённые: ник их нынешнего владельца важнее
		if _, ok := byID[sp.Pins[strings.ToLower(m)]]; ok {
			taken[sp.Pins[strings.ToLower(m)]] = true
		}
	}
	for _, m := range sp.Members {
		key := strings.ToLower(m)
		p, ok := byID[sp.Pins[key]]
		if ok {
			if !nickRe.MatchString(p.Name) {
				p.Name = m
			}
		} else if p, ok = byName[key]; ok && taken[p.UUID] {
			continue // этот человек уже в списке под прежним ником
		} else if !ok {
			p.Name = m // ещё не заходил
		}
		if key = strings.ToLower(p.Name); slices.ContainsFunc(members, func(x string) bool { return strings.EqualFold(x, key) }) {
			continue
		}
		members = append(members, p.Name)
		if p.UUID != "" {
			pins[key] = p.UUID
		}
	}
	same := slices.Equal(members, sp.Members) && maps.Equal(pins, sp.Pins)
	sp.Members, sp.Pins = members, pins
	return !same
}

// pinAll обходит все пространства. Пишем на диск, только если есть что.
func (c *camp) pinAll(players []camper) {
	if len(players) == 0 {
		return
	}
	pin := func(l []space) bool {
		changed := false
		for i := range l {
			changed = l[i].pin(players) || changed
		}
		return changed
	}
	c.mu.Lock()
	own := c.own
	c.mu.Unlock()
	if !own || !pin(c.view()) {
		return
	}
	if err := c.change(func(l *[]space) error { pin(*l); return nil }); err != nil {
		log.Println("camp:", err)
	}
}

// visible - пространства игрока. Мир, который ещё создаётся, друзьям не показываем.
func (c *camp) visible(player, uuid string) []space {
	out := []space{}
	for _, sp := range c.view() {
		if !sp.sees(player, uuid) {
			continue
		}
		ready := []campWorld{}
		for _, w := range sp.Worlds {
			if w.Event != nil && w.Event.Born || w.Stage == "" && (w.Event == nil || !w.Event.Own) { // карту события ещё везут - рано
				ready = append(ready, w)
			}
		}
		sp.Worlds = ready
		out = append(out, sp)
	}
	return out
}

// getSpaces: свои пространства игрок видит по токену игры, а не просто по нику.
func (s *server) getSpaces(w http.ResponseWriter, r *http.Request) {
	name, id, err := s.whoPlays(r)
	if errors.Is(err, errNotAdmin) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err != nil {
		log.Println("spaces:", err)
		http.Error(w, "try later", http.StatusBadGateway)
		return
	}
	type spaceWorld struct {
		world
		Must  []mustOut `json:"must"`
		Event *eventOut `json:"event,omitempty"`
		Game  string    `json:"game,omitempty"`
	}
	type out struct {
		ID      string       `json:"id"`
		Name    string       `json:"name"`
		Color   int          `json:"color"`
		All     bool         `json:"all"`
		Members []string     `json:"members"`
		Worlds  []spaceWorld `json:"worlds"`
	}
	list := []out{}
	for _, sp := range s.camp.visible(name, id) {
		o := out{sp.ID, sp.Name, sp.Color, sp.All, sp.Members, []spaceWorld{}}
		if o.Members == nil {
			o.Members = []string{}
		}
		for _, w := range sp.Worlds {
			o.Worlds = append(o.Worlds, spaceWorld{world{w.Name, w.Server}, s.mustOf(w), w.Event.shown(), w.Game})
		}
		list = append(list, o)
	}
	sendJSON(w, http.StatusOK, map[string]any{"spaces": list})
}

/* ---- что видит хозяин ---- */

type liveWorld struct {
	campWorld
	Linked  bool     `json:"linked"`
	State   string   `json:"state"`
	Limit   int      `json:"limit"` // МБ, 0 - без предела
	Used    int64    `json:"used"`
	CPU     float64  `json:"cpu"`
	Uptime  int64    `json:"uptime"`
	Online  bool     `json:"online"`
	Players int      `json:"players"`
	Max     int      `json:"max"`
	Names   []string `json:"names"`
}

func (c *camp) stateOf(uuid string) stat {
	st := c.p.stat(uuid)
	c.mu.Lock()
	defer c.mu.Unlock()
	w, ok := c.want[uuid]
	if !ok {
		return st
	}
	// Панель помнит прошлое состояние до 20 секунд. Пока новое не пришло, показываем, к чему идём.
	past := time.Since(w.since)
	if (w.state == "stopping" && st.State == "offline") || (w.state == "starting" && st.State == "running" && past > 25*time.Second) || (w.state == "starting" && st.State == "offline" && past > 35*time.Second) || past > 4*time.Minute {
		delete(c.want, uuid)
		return st
	}
	st.State = w.state
	return st
}

// waited - давно ли попросили включить. Сразу после restart ещё отвечает старый запуск.
func (c *camp) waited(uuid string) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Since(c.want[uuid].since)
}

func (c *camp) expect(uuid, state string) {
	c.mu.Lock()
	c.want[uuid] = want{state, time.Now()}
	c.mu.Unlock()
}

// match находит в Pelican серверы миров, которые заводили руками: по адресу и порту.
func (c *camp) match(list []space, servers []pServer, nodes []pNode) map[string]string {
	host := map[int]string{}
	for _, n := range nodes {
		host[n.ID] = strings.ToLower(n.FQDN)
	}
	at, taken := map[string]string{}, map[string]bool{}
	for _, sp := range list {
		for _, w := range sp.Worlds {
			taken[w.Panel] = true
		}
	}
	for _, s := range servers {
		if p := s.port(); p != 0 && !taken[s.UUID] {
			at[host[s.Node]+":"+strconv.Itoa(p)] = s.UUID
		}
	}
	found := map[string]string{}
	for _, sp := range list {
		for _, w := range sp.Worlds {
			addr := w.Server
			if !strings.Contains(addr, ":") {
				addr += ":25565"
			}
			if id := at[addr]; w.Panel == "" && w.Stage == "" && id != "" {
				found[w.ID] = id
			}
		}
	}
	return found
}

func (s *server) getCamp(w http.ResponseWriter, r *http.Request, _ string) {
	c := s.camp
	list := c.view()
	players, err := s.campers()
	if err != nil {
		log.Println("players:", err)
	}
	campers := []string{}
	for _, p := range players {
		campers = append(campers, p.Name)
	}
	sort.Slice(campers, func(i, j int) bool { return strings.ToLower(campers[i]) < strings.ToLower(campers[j]) })
	out := map[string]any{"campers": campers, "panel": "", "loose": []any{}, "url": ""}

	var servers []pServer
	byID := map[string]pServer{}
	panelOK := false
	if c.p == nil {
		out["panel"] = "LANCamp has no key to Pelican yet, so it can't create or switch worlds."
	} else {
		out["url"] = c.p.url
		var nodes []pNode
		if servers, err = c.p.servers(r.URL.Query().Has("fresh")); err == nil {
			nodes, err = c.p.nodes()
		}
		if err != nil {
			out["panel"] = panelSays(err)
		} else {
			panelOK = true
			if found := c.match(list, servers, nodes); len(found) > 0 {
				if err := c.change(func(l *[]space) error {
					for id, panel := range found {
						if _, w := findWorld(*l, id); w != nil && w.Panel == "" {
							w.Panel = panel
						}
					}
					return nil
				}); err != nil {
					log.Println("camp:", err)
				}
				list = c.view()
			}
			for _, s := range servers {
				byID[s.UUID] = s
			}
			if len(nodes) > 0 {
				out["machine"] = c.machine(nodes, servers)
			}
		}
	}

	// Состояния спрашиваем разом, а не по очереди.
	type spaceOut struct {
		space
		Worlds []liveWorld `json:"worlds"`
	}
	spaces, listed := []spaceOut{}, map[string]bool{}
	var wg sync.WaitGroup
	for _, sp := range list {
		if sp.Members == nil {
			sp.Members = []string{}
		}
		sp.Pins = nil
		o := spaceOut{space: sp, Worlds: make([]liveWorld, len(sp.Worlds))}
		for i, cw := range sp.Worlds {
			listed[cw.Panel] = true
			l := &o.Worlds[i]
			srv, linked := byID[cw.Panel]
			*l = liveWorld{campWorld: cw, Linked: linked, Limit: srv.Limits.Memory, State: "unknown", Names: []string{}}
			l.Listed, l.Plugins = nil, nil
			if cw.Panel != "" && !linked && panelOK && cw.Stage == "" {
				l.State = "gone"
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				if linked {
					st := c.stateOf(cw.Panel)
					l.State, l.Used, l.CPU, l.Uptime = st.State, st.Memory, st.CPU, st.Uptime
				}
				if cw.Stage == "" && (l.State == "running" || l.State == "unknown" || l.State == "stopping" || (l.State == "starting" && c.waited(cw.Panel) > 8*time.Second)) {
					if p, err := ping(cw.Server); err == nil {
						if l.State != "stopping" {
							l.State = "running"
						} // игра уже отвечает, а панель узнает об этом позже
						l.Online, l.Players, l.Max, l.Names = true, p.players, p.max, p.names
					}
				}
			}()
		}
		spaces = append(spaces, o)
	}
	loose := []map[string]any{}
	for _, s := range servers {
		if !listed[s.UUID] && !strings.HasPrefix(s.ExternalID, "lancamp-") {
			loose = append(loose, map[string]any{"id": s.UUID, "name": s.Name, "port": s.port()})
		}
	}
	wg.Wait()
	out["spaces"], out["loose"] = spaces, loose
	sendJSON(w, http.StatusOK, out)
}

// panelSays - что сказать хозяину, если панель не пустила.
func panelSays(err error) string {
	log.Println("panel:", err)
	var e panelError
	if errors.As(err, &e) {
		switch e.code {
		case http.StatusUnauthorized, http.StatusForbidden:
			return "Pelican doesn't accept the key. Make a new one in Pelican: Profile, API Keys."
		case http.StatusTooManyRequests:
			return "Pelican asks to slow down. Try again in a minute."
		}
		return "Pelican says: " + e.text
	}
	return "Pelican isn't answering. Try again later."
}

func (c *camp) total(n pNode) int {
	if n.Memory > 0 {
		return n.Memory
	}
	return c.capacity
}

func (c *camp) machine(nodes []pNode, servers []pServer) map[string]any {
	total, busy, given := 0, 0, 0
	names := []string{}
	for _, n := range nodes {
		total += c.total(n)
		names = append(names, n.Name)
	}
	loose := false
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, s := range servers {
		given += s.Limits.Memory
		wg.Add(1)
		go func() {
			defer wg.Done()
			if st := c.stateOf(s.UUID).State; st == "running" || st == "starting" {
				mu.Lock()
				busy += s.Limits.Memory
				loose = loose || s.Limits.Memory == 0
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return map[string]any{"name": strings.Join(names, ", "), "total": total, "busy": busy, "given": given, "unlimited": loose}
}

// room: хватит ли машине памяти, если включить этот сервер. Иначе Linux убьёт чей-то мир на ходу.
func (c *camp) room(uuid string) error {
	servers, err := c.p.servers(true)
	if err != nil {
		return err
	}
	nodes, err := c.p.nodes()
	if err != nil {
		return err
	}
	var me pServer
	for _, s := range servers {
		if s.UUID == uuid {
			me = s
		}
	}
	if me.UUID == "" {
		return userError{text: "Pelican doesn't have this server anymore."}
	}
	total := c.capacity
	for _, n := range nodes {
		if n.ID == me.Node {
			total = c.total(n)
		}
	}
	called := map[string]string{} // хозяин знает мир по названию в лагере, а не в Pelican
	for _, sp := range c.view() {
		for _, w := range sp.Worlds {
			called[w.Panel] = w.Name
		}
	}
	busy, names := 0, []string{}
	for _, s := range servers {
		if s.UUID == uuid || s.Node != me.Node {
			continue
		}
		if st := c.stateOf(s.UUID).State; st != "running" && st != "starting" {
			continue
		}
		if n := called[s.UUID]; n != "" {
			s.Name = n
		}
		if s.Limits.Memory == 0 {
			return userError{text: s.Name + " has no memory limit and can take the whole machine. Stop it or set its size first."}
		}
		busy += s.Limits.Memory
		names = append(names, s.Name)
	}
	if len(names) > 0 && me.Limits.Memory == 0 {
		return userError{text: "This world has no memory limit and can push out the others. Set its size first."}
	}
	if len(names) > 0 && busy+me.Limits.Memory > total {
		return userError{text: "Not enough memory on the machine. These worlds are on now: " + strings.Join(names, ", ") + ". Stop one of them first."}
	}
	return nil
}

/* ---- правки хозяина ---- */

type campOp struct {
	Op         string            `json:"op"`
	ID         string            `json:"id"`    // мир
	Space      string            `json:"space"` // пространство
	Name       *string           `json:"name"`
	Color      *int              `json:"color"`
	All        *bool             `json:"all"`
	Members    *[]string         `json:"members"`
	Guard      *bool             `json:"guard"`
	Memory     int               `json:"memory"`
	Mode       string            `json:"mode"`
	Difficulty string            `json:"difficulty"`
	Server     string            `json:"server"`
	Panel      string            `json:"panel"`
	Text       string            `json:"text"`
	Player     string            `json:"player"`
	Act        string            `json:"act"`
	Game       string            `json:"game"` // версия Minecraft для своей карты
	Path       string            `json:"path"` // файл или папка на сервере
	Rules      map[string]string `json:"rules"`

	who string
}

func goodName(p *string) (string, error) {
	n := ""
	if p != nil {
		n = strings.TrimSpace(*p)
	}
	if n == "" || utf8.RuneCountInString(n) > 40 || strings.ContainsFunc(n, func(r rune) bool { return r < ' ' || r == 127 }) {
		return "", userError{text: "Write a name, up to 40 characters."}
	}
	return n, nil
}

func goodMembers(in []string) ([]string, error) {
	out, seen := []string{}, map[string]bool{}
	for _, n := range in {
		if n = strings.TrimSpace(n); !nickRe.MatchString(n) {
			return nil, userError{text: "Minecraft can't use the nickname " + n + "."}
		}
		if !seen[strings.ToLower(n)] {
			seen[strings.ToLower(n)] = true
			out = append(out, n)
		}
	}
	if len(out) > 200 {
		return nil, userError{text: "Too many people."}
	}
	return out, nil
}

var (
	errNoSpace = userError{text: "This space is gone. Open the list again."}
	errNoWorld = userError{text: "This world is gone. Open the list again."}
	errNoPanel = userError{text: "This world isn't in Pelican, so LANCamp can't control it."}
)

func (s *server) postCamp(w http.ResponseWriter, r *http.Request, who string) {
	var in campOp
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	in.who = who
	out, err := s.camp.apply(in)
	var ue userError
	switch {
	case err == nil:
		log.Printf("%s: %q %q %q %q", who, in.Op, in.Space, in.ID, in.Path)
		sendJSON(w, http.StatusOK, out)
	case errors.As(err, &ue):
		sendJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": ue.text})
	default:
		sendJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": panelSays(err)})
	}
}

func (c *camp) apply(in campOp) (map[string]any, error) {
	ok := map[string]any{}
	defer c.nudge()
	switch in.Op {
	case "space.add":
		name, err := goodName(in.Name)
		if err != nil {
			return nil, err
		}
		id := randomHex(4)
		return map[string]any{"id": id}, c.change(func(l *[]space) error {
			if len(*l) >= maxSpaces {
				return userError{text: "Too many spaces."}
			}
			*l = append(*l, space{ID: id, Name: name, Color: len(*l) % 8, Members: []string{}})
			return nil
		})
	case "space.set":
		return ok, c.change(func(l *[]space) error {
			sp := findSpace(*l, in.Space)
			if sp == nil {
				return errNoSpace
			}
			if in.Name != nil {
				name, err := goodName(in.Name)
				if err != nil {
					return err
				}
				sp.Name = name
			}
			if in.Color != nil && *in.Color >= 0 && *in.Color < 8 {
				sp.Color = *in.Color
			}
			if in.All != nil {
				sp.All = *in.All
			}
			if in.Members != nil {
				m, err := goodMembers(*in.Members)
				if err != nil {
					return err
				}
				sp.Members = m
				maps.DeleteFunc(sp.Pins, func(nick, _ string) bool { // убрали и вписали снова - узнаём заново
					return !slices.ContainsFunc(m, func(x string) bool { return strings.EqualFold(x, nick) })
				})
			}
			return nil
		})
	case "space.remove":
		return ok, c.change(func(l *[]space) error {
			for i, sp := range *l {
				if sp.ID == in.Space {
					if len(sp.Worlds) > 0 {
						return userError{text: "There are worlds in this space. Move or remove them first."}
					}
					*l = append((*l)[:i], (*l)[i+1:]...)
					return nil
				}
			}
			return errNoSpace
		})
	case "world.create":
		return c.create(in, nil)
	case "event.create":
		return c.createEvent(in)
	case "world.add": // мир, который уже где-то работает
		return c.add(in)
	case "world.set":
		return ok, c.change(func(l *[]space) error {
			sp, w := findWorld(*l, in.ID)
			if w == nil {
				return errNoWorld
			}
			if in.Name != nil {
				name, err := goodName(in.Name)
				if err != nil {
					return err
				}
				w.Name = name
			}
			if in.Guard != nil {
				if *in.Guard && w.Panel == "" {
					return errNoPanel
				}
				w.Guard, w.Listed = *in.Guard, nil
			}
			if in.Space != "" && in.Space != sp.ID {
				to := findSpace(*l, in.Space)
				if to == nil {
					return errNoSpace
				}
				moved := *w
				drop(sp, in.ID)
				to.Worlds = append(to.Worlds, moved)
			}
			return nil
		})
	case "world.unlist":
		return ok, c.change(func(l *[]space) error {
			sp, w := findWorld(*l, in.ID)
			if w == nil {
				return errNoWorld
			}
			if w.Stage != "" && w.Error == "" {
				return userError{text: "Wait until the world is ready."}
			}
			drop(sp, in.ID)
			return nil
		})
	case "world.retry":
		err := c.change(func(l *[]space) error {
			_, w := findWorld(*l, in.ID)
			if w == nil || w.Stage == "" {
				return errNoWorld
			}
			w.Error = ""
			return nil
		})
		if err == nil {
			c.build(in.ID)
		}
		return ok, err
	}

	// Дальше всё про сервер в Pelican.
	_, w := findWorld(c.view(), in.ID)
	if w == nil {
		return nil, errNoWorld
	}
	if in.Op == "world.delete" {
		return ok, c.remove(*w, in.Text)
	}
	if c.p == nil || w.Panel == "" {
		return nil, errNoPanel
	}
	switch in.Op {
	case "world.start", "world.restart", "world.stop":
		if c.work(w.ID).Stage != "" {
			return nil, userError{text: "The map is being changed already. Wait a bit."}
		}
	}
	switch in.Op {
	case "world.start", "world.restart":
		if err := c.room(w.Panel); err != nil {
			if _, full := err.(userError); full && w.Event != nil {
				return ok, c.again(w.ID, "start") // место освободим сами
			}
			return nil, err
		}
		if err := c.p.power(w.Panel, strings.TrimPrefix(in.Op, "world.")); err != nil {
			return nil, err
		}
		c.expect(w.Panel, "starting")
		return ok, nil
	case "world.stop":
		if err := c.p.power(w.Panel, "stop"); err != nil {
			return nil, err
		}
		c.expect(w.Panel, "stopping")
		c.eventOver(*w)
		return ok, nil
	case "event.fresh":
		return ok, c.again(w.ID, "fresh")
	case "world.command":
		line := strings.TrimPrefix(strings.TrimSpace(in.Text), "/")
		if line == "" || len(line) > 500 || strings.ContainsAny(line, "\r\n") {
			return nil, userError{text: "Write a command."}
		}
		return ok, c.say(*w, line)
	case "world.backup":
		return ok, c.backup(w.Panel)
	case "world.size":
		return ok, c.resize(w.Panel, in.Memory)
	}
	return c.inside(in, *w)
}

func drop(sp *space, id string) {
	kept := []campWorld{}
	for _, w := range sp.Worlds {
		if w.ID != id {
			kept = append(kept, w)
		}
	}
	sp.Worlds = kept
}

func countWorlds(l []space) (n int) {
	for _, sp := range l {
		n += len(sp.Worlds)
	}
	return
}

func (c *camp) add(in campOp) (map[string]any, error) {
	w := campWorld{ID: randomHex(4)}
	if in.Panel != "" { // сервер из Pelican, которого нет ни в одном пространстве
		if c.p == nil {
			return nil, errNoPanel
		}
		servers, err := c.p.servers(true)
		if err != nil {
			return nil, err
		}
		nodes, err := c.p.nodes()
		if err != nil {
			return nil, err
		}
		for _, s := range servers {
			if s.UUID != in.Panel {
				continue
			}
			for _, n := range nodes {
				if n.ID == s.Node {
					w.Panel, w.Name, w.Server = s.UUID, s.Name, strings.ToLower(n.FQDN)+":"+strconv.Itoa(s.port())
				}
			}
		}
		if w.Panel == "" {
			return nil, userError{text: "Pelican doesn't have this server anymore."}
		}
	} else {
		name, err := goodName(in.Name)
		if err != nil {
			return nil, err
		}
		w.Name, w.Server = name, strings.ToLower(strings.TrimSpace(in.Server))
	}
	if !worldAddrRe.MatchString(w.Server) {
		return nil, userError{text: "The address of " + w.Name + " doesn't look right. Example: node1.dev.khandev.xyz:25566"}
	}
	return map[string]any{"id": w.ID}, c.change(func(l *[]space) error {
		sp := findSpace(*l, in.Space)
		if sp == nil {
			return errNoSpace
		}
		for _, o := range *l {
			for _, x := range o.Worlds {
				if x.Server == w.Server {
					return userError{text: "Two worlds have the address " + w.Server + "."}
				}
			}
		}
		if countWorlds(*l) >= maxWorlds {
			return userError{text: "Too many worlds."}
		}
		sp.Worlds = append(sp.Worlds, w)
		return nil
	})
}

// resize меняет предел памяти. Работать начнёт после перезапуска мира.
func (c *camp) resize(uuid string, memory int) error {
	if !sizes[memory] {
		return userError{text: "Pick a size from the list."}
	}
	servers, err := c.p.servers(true)
	if err != nil {
		return err
	}
	for _, s := range servers {
		if s.UUID == uuid {
			return c.limits(s, memory, s.Features.Backups)
		}
	}
	return userError{text: "Pelican doesn't have this server anymore."}
}

const keepBackups = 5

var backupPause = 10 * time.Minute

// limits меняет пределы сервера, остальное оставляет как было.
func (c *camp) limits(s pServer, memory, backups int) error {
	defer c.p.forget()
	return c.p.do("PATCH", fmt.Sprintf("/api/application/servers/%d/build", s.ID), map[string]any{
		"allocation":     s.Allocation,
		"limits":         map[string]any{"memory": memory, "swap": s.Limits.Swap, "disk": s.Limits.Disk, "io": s.Limits.IO, "cpu": s.Limits.CPU, "threads": s.Limits.Threads},
		"feature_limits": map[string]any{"databases": s.Features.Databases, "allocations": s.Features.Allocations, "backups": backups},
	}, nil)
}

// backup делает копию сейчас. Мир, который заводили руками, заодно получает место
// под копии и ночное расписание. Если место кончилось, уходит самая старая копия.
func (c *camp) backup(uuid string) error {
	servers, err := c.p.servers(true)
	if err != nil {
		return err
	}
	var me pServer
	for _, s := range servers {
		if s.UUID == uuid {
			me = s
		}
	}
	if me.UUID == "" {
		return userError{text: "Pelican doesn't have this server anymore."}
	}
	if me.Features.Backups == 0 {
		if err := c.limits(me, me.Limits.Memory, keepBackups); err != nil {
			return err
		}
		me.Features.Backups = keepBackups
		_ = logPanel("nightly backup", c.p.nightly(uuid, c.zone))
	}
	list, err := c.p.backups(uuid)
	if err != nil {
		return err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created.Before(list[j].Created) })
	good, recent := []pBackup{}, 0
	for _, b := range list {
		if time.Since(b.Created) < backupPause {
			recent++
		}
		if b.Completed == nil {
			return userError{text: "A backup is being made already."}
		}
		if b.OK {
			good = append(good, b)
		}
	}
	if recent >= 2 { // больше не разрешит сам Pelican, а старую копию мы бы уже убрали
		return userError{text: "Two backups in 10 minutes is the limit. Try again a bit later."}
	}
	if len(good) >= me.Features.Backups {
		for _, b := range good {
			if !b.Locked {
				if err := c.p.do("DELETE", c.p.client(uuid)+"/backups/"+b.UUID, nil, nil); err != nil {
					return err
				}
				break
			}
		}
	}
	return c.p.do("POST", c.p.client(uuid)+"/backups", map[string]any{"name": "LANCamp " + time.Now().Format("2006-01-02 15:04")}, nil)
}

// remove стирает мир насовсем вместе с бэкапами. Просим написать название: отменить это нельзя.
func (c *camp) remove(w campWorld, typed string) error {
	if !strings.EqualFold(strings.TrimSpace(typed), w.Name) {
		return userError{text: "Type the name of the world exactly to delete it."}
	}
	if w.Stage != "" && w.Error == "" {
		return userError{text: "Wait until the world is ready."}
	}
	if c.p != nil {
		servers, err := c.p.servers(true)
		if err != nil {
			return err
		}
		for _, s := range servers {
			if s.UUID == w.Panel || s.ExternalID == "lancamp-"+w.ID {
				if err := c.p.do("DELETE", fmt.Sprintf("/api/application/servers/%d", s.ID), nil, nil); err != nil && !missing(err) {
					return err
				}
			}
		}
		c.p.forget()
	} else if w.Panel != "" {
		return errNoPanel
	}
	err := c.change(func(l *[]space) error {
		if sp, _ := findWorld(*l, w.ID); sp != nil {
			drop(sp, w.ID)
		}
		return nil
	})
	if err == nil && c.p != nil && w.Event != nil {
		go c.giveBack(w.Event.Paused)
	}
	return err
}

// getWorld - одна страница мира: консоль и бэкапы.
func (s *server) getWorld(w http.ResponseWriter, r *http.Request, _ string) {
	c := s.camp
	sp, cw := findWorld(c.view(), r.URL.Query().Get("id"))
	out := map[string]any{"console": []string{}, "backups": []any{}, "last": nil}
	if cw == nil || cw.Panel == "" || c.p == nil {
		sendJSON(w, http.StatusOK, out)
		return
	}
	if tab := r.URL.Query().Get("tab"); tab != "" {
		in, err := c.getInside(*sp, *cw, tab, r.URL.Query().Get("path"))
		if err != nil {
			var ue userError
			if errors.As(err, &ue) {
				in = map[string]any{"error": ue.text}
			} else {
				in = map[string]any{"error": panelSays(err)}
			}
		}
		sendJSON(w, http.StatusOK, in)
		return
	}
	if text, err := c.p.read(cw.Panel, "/logs/latest.log"); err == nil {
		lines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r", ""), "\n"), "\n")
		if len(lines) > 80 {
			lines = lines[len(lines)-80:]
		}
		for i := range lines {
			if utf8.RuneCountInString(lines[i]) > 400 {
				lines[i] = string([]rune(lines[i])[:400])
			}
		}
		out["console"] = lines
	} else if !missing(err) {
		log.Println("console:", err)
	}
	if list, err := c.p.backups(cw.Panel); err == nil {
		sort.Slice(list, func(i, j int) bool { return list[i].Created.After(list[j].Created) })
		good := []map[string]any{}
		for _, b := range list {
			if b.OK || b.Completed == nil {
				good = append(good, map[string]any{"at": b.Created.UnixMilli(), "bytes": b.Bytes, "ready": b.Completed != nil})
			}
		}
		out["backups"] = good
	} else {
		log.Println("backups:", err)
	}
	sendJSON(w, http.StatusOK, out)
}

/* ---- статус сервера Minecraft ---- */

type mcStatus struct {
	players, max int
	names        []string
}

func ping(addr string) (mcStatus, error) {
	st := mcStatus{names: []string{}}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = addr, "25565"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return st, err
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 3*time.Second)
	if err != nil {
		return st, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	pack := func(b []byte) []byte { return append(binary.AppendUvarint(nil, uint64(len(b))), b...) }
	hello := append([]byte{0, 0, byte(len(host))}, host...)
	hello = append(binary.BigEndian.AppendUint16(hello, uint16(n)), 1)
	if _, err := c.Write(append(pack(hello), pack([]byte{0})...)); err != nil {
		return st, err
	}
	r := bufio.NewReader(c)
	size, err := binary.ReadUvarint(r)
	if err != nil || size > 1<<20 {
		return st, errors.New("bad status packet")
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return st, err
	}
	b := bytes.NewReader(body)
	id, err1 := binary.ReadUvarint(b)
	length, err2 := binary.ReadUvarint(b)
	if err1 != nil || err2 != nil || id != 0 || length > uint64(b.Len()) {
		return st, errors.New("bad status packet")
	}
	var in struct {
		Players struct {
			Online, Max int
			Sample      []struct{ Name string }
		}
	}
	if err := json.Unmarshal(body[len(body)-b.Len():][:length], &in); err != nil {
		return st, err
	}
	st.players, st.max = in.Players.Online, in.Players.Max
	for _, p := range in.Players.Sample {
		if len(st.names) < 12 && nickRe.MatchString(p.Name) {
			st.names = append(st.names, p.Name)
		}
	}
	return st, nil
}
