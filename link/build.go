package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

// Создание мира. Каждый шаг записан, поэтому после перезапуска сервиса или
// ошибки работа продолжается с того же места, а не начинается заново.

func (c *camp) create(in campOp, e *event) (map[string]any, error) {
	if c.p == nil {
		return nil, userError{text: "LANCamp has no key to Pelican yet, so it can't create or switch worlds."}
	}
	name, err := goodName(in.Name)
	if err != nil {
		return nil, err
	}
	if in.Mode == "" {
		in.Mode = "survival"
	}
	if in.Difficulty == "" {
		in.Difficulty = "normal"
	}
	if !sizes[in.Memory] || !modes[in.Mode] || !difficulties[in.Difficulty] {
		return nil, userError{text: "Pick a size from the list."}
	}
	if e == nil || !e.Own {
		in.Game = ""
	}
	id := randomHex(4)
	err = c.change(func(l *[]space) error {
		sp := findSpace(*l, in.Space)
		if sp == nil {
			return errNoSpace
		}
		if countWorlds(*l) >= maxWorlds {
			return userError{text: "Too many worlds."}
		}
		sp.Worlds = append(sp.Worlds, campWorld{ID: id, Name: name, Guard: true, Stage: "port", Memory: in.Memory, Mode: in.Mode, Difficulty: in.Difficulty, Event: e, Game: in.Game})
		return nil
	})
	if err != nil {
		return nil, err
	}
	c.build(id)
	return map[string]any{"id": id}, nil
}

func (c *camp) build(id string) {
	c.mu.Lock()
	busy := c.jobs[id]
	c.jobs[id] = true
	c.mu.Unlock()
	if busy {
		return
	}
	go func() {
		defer func() { c.mu.Lock(); delete(c.jobs, id); c.mu.Unlock() }()
		for {
			_, w := findWorld(c.view(), id)
			if w == nil || w.Stage == "" || w.Error != "" {
				return
			}
			err := c.stage(w)
			if err != nil {
				log.Printf("world %s, step %s: %v", w.Name, w.Stage, err)
				c.failed(w)
				var ue userError
				if errors.As(err, &ue) {
					w.Error = ue.text
				} else {
					w.Error = panelSays(err)
				}
			}
			if err := c.change(func(l *[]space) error {
				_, now := findWorld(*l, id)
				if now == nil {
					return errNoWorld
				}
				now.Stage, now.Error, now.Panel, now.Server, now.Alloc, now.Listed, now.Event = w.Stage, w.Error, w.Panel, w.Server, w.Alloc, w.Listed, w.Event
				return nil
			}); err != nil {
				log.Println("camp:", err)
				return
			}
		}
	}()
}

// stage делает один шаг и записывает в w, какой следующий.
func (c *camp) stage(w *campWorld) error {
	switch w.Stage {
	case "port":
		if err := c.takePort(w); err != nil {
			return err
		}
		w.Stage = "install"
	case "install":
		if err := c.install(w); err != nil {
			return err
		}
		w.Stage = "settings"
	case "settings":
		if err := c.prepare(w); err != nil {
			return err
		}
		w.Stage = "start"
		if w.Event != nil && w.Event.Own {
			w.Stage = "" // дальше программа привезёт карту
		} else if w.Event != nil {
			w.Stage = "event"
		}
	case "fresh": // начать событие заново
		if err := c.wipe(w); err != nil {
			return err
		}
		w.Stage = "event"
	case "event":
		put := c.putPacks
		if w.Event.Own {
			put = c.putOwn
		}
		if err := put(w); err != nil {
			return err
		}
		w.Stage = "start"
	case "start":
		if w.Event != nil {
			if err := c.makeRoom(w); err != nil {
				return err
			}
		} else if err := c.room(w.Panel); err != nil {
			return err
		}
		if err := c.p.power(w.Panel, "start"); err != nil {
			return err
		}
		c.expect(w.Panel, "starting")
		w.Stage = "wait"
	case "wait":
		if err := c.waitUp(w); err != nil {
			return err
		}
		log.Printf("world %s is ready: %s", w.Name, w.Server)
		w.Stage = ""
		if w.Event != nil {
			w.Event.Born = true
		}
	default:
		return userError{text: "Something went wrong. Try again."}
	}
	return nil
}

// takePort выбирает машину и свободный порт. Порт сразу проверяем снаружи:
// "connection refused" значит, что AWS пропускает и на нём никого, а тишина -
// что порт закрыт в Security Group.
func (c *camp) takePort(w *campWorld) error {
	nodes, err := c.p.nodes()
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		return userError{text: "Pelican has no machines."}
	}
	servers, err := c.p.servers(true)
	if err != nil {
		return err
	}
	given := map[int]int{}
	for _, s := range servers {
		given[s.Node] += s.Limits.Memory
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		return c.total(nodes[i])-given[nodes[i].ID] > c.total(nodes[j])-given[nodes[j].ID]
	})
	var closed error
	for _, n := range nodes {
		list, err := c.p.allocations(n.ID)
		if err != nil {
			return err
		}
		host := strings.ToLower(n.FQDN)
		if !worldAddrRe.MatchString(host) {
			return userError{text: "The machine " + n.Name + " has an address LANCamp doesn't know: " + host}
		}
		ip, ips := "0.0.0.0", map[string]int{}
		have := map[int]pAllocation{}
		for _, a := range list {
			if have[a.Port].ID == 0 || !a.Assigned {
				have[a.Port] = a
			}
			if ips[a.IP]++; ips[a.IP] > ips[ip] {
				ip = a.IP
			}
		}
		busy := map[int]bool{}
		for _, a := range list {
			busy[a.Port] = busy[a.Port] || a.Assigned
		}
		for _, sp := range c.view() {
			for _, o := range sp.Worlds {
				h, p, _ := strings.Cut(o.Server, ":")
				if p == "" {
					p = "25565" // адрес без порта
				}
				if h == host && o.ID != w.ID {
					if n, err := strconv.Atoi(p); err == nil {
						busy[n] = true
					}
				}
			}
		}
		free := []int{}
		for p := c.ports[0]; p <= c.ports[1]; p++ {
			if !busy[p] {
				free = append(free, p)
			}
		}
		if len(free) == 0 {
			closed = userError{text: fmt.Sprintf("All ports from %d to %d are taken.", c.ports[0], c.ports[1])}
			continue
		}
		port := free[0]
		if c.probe {
			if port = openPort(host, free); port == 0 {
				closed = userError{text: fmt.Sprintf("AWS doesn't let players in on ports %d-%d. Open them once for the machine: EC2, Security Groups, Inbound rules.", free[0], free[len(free)-1])}
				continue
			}
		}
		a := have[port]
		if a.ID != 0 && a.Alias == "" { // свободный порт без имени: заводим заново, уже с адресом машины
			if err := c.p.do("DELETE", fmt.Sprintf("/api/application/nodes/%d/allocations/%d", n.ID, a.ID), nil, nil); err != nil {
				return err
			}
			ip, a = a.IP, pAllocation{}
		}
		if a.ID == 0 {
			if err := c.p.do("POST", fmt.Sprintf("/api/application/nodes/%d/allocations", n.ID), map[string]any{"ip": ip, "alias": host, "ports": []string{strconv.Itoa(port)}}, nil); err != nil {
				return err
			}
			if list, err = c.p.allocations(n.ID); err != nil {
				return err
			}
			for _, x := range list {
				if x.Port == port && !x.Assigned {
					a = x
				}
			}
			if a.ID == 0 {
				return userError{text: "Pelican didn't give a port. Try again."}
			}
		}
		w.Server, w.Alloc = host+":"+strconv.Itoa(port), a.ID
		return nil
	}
	return closed
}

func openPort(host string, ports []int) int {
	ok := make([]bool, len(ports))
	done := make(chan struct{}, len(ports))
	for i, p := range ports {
		go func() {
			defer func() { done <- struct{}{} }()
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(p)), 4*time.Second)
			if err == nil { // там уже кто-то есть, но Pelican о нём не знает
				conn.Close()
				return
			}
			ok[i] = errors.Is(err, syscall.ECONNREFUSED)
		}()
	}
	for range ports {
		<-done
	}
	for i, p := range ports {
		if ok[i] {
			return p
		}
	}
	return 0
}

func (c *camp) install(w *campWorld) error {
	mark := "lancamp-" + w.ID
	find := func() (pServer, error) {
		list, err := c.p.servers(true)
		if err != nil {
			return pServer{}, err
		}
		for _, s := range list {
			if s.ExternalID == mark {
				return s, nil
			}
		}
		return pServer{}, nil
	}
	s, err := find()
	if err != nil {
		return err
	}
	if s.UUID == "" {
		egg, err := c.p.paperEgg()
		if err != nil {
			return err
		}
		owner, err := c.p.ownerID()
		if err != nil {
			return err
		}
		line, err := egg.startup(c.s.drasl, w.Game)
		if err != nil {
			return err
		}
		err = c.p.do("POST", "/api/application/servers", map[string]any{
			"external_id": mark, "name": w.Name, "description": "Made by LANCamp", "user": owner, "egg": egg.ID,
			"docker_image": egg.image(w.Game), "startup": line, "environment": egg.environment(w.version(c.game)),
			"limits":              map[string]any{"memory": w.Memory, "swap": 0, "disk": 0, "io": 500, "cpu": 0},
			"feature_limits":      map[string]any{"databases": 0, "allocations": 0, "backups": keepBackups},
			"allocation":          map[string]any{"default": w.Alloc},
			"start_on_completion": false, // сначала настройки, потом первый запуск
		}, nil)
		if err != nil {
			var e panelError
			if errors.As(err, &e) && e.code == 422 && strings.Contains(e.text, "allocation") {
				w.Stage = "port" // порт успели занять, возьмём другой
			}
			return err
		}
		if s, err = find(); err != nil {
			return err
		}
	} else if strings.HasSuffix(s.Status, "_failed") {
		if err := c.p.do("POST", fmt.Sprintf("/api/application/servers/%d/reinstall", s.ID), nil, nil); err != nil {
			return err
		}
	}
	w.Panel = s.UUID
	for end := time.Now().Add(15 * time.Minute); time.Now().Before(end); time.Sleep(c.step) {
		if s, err = find(); err != nil {
			continue // панель могла моргнуть
		}
		switch {
		case s.UUID == "":
			return userError{text: "Pelican doesn't have this server anymore."}
		case s.Status == "":
			return nil
		case strings.HasSuffix(s.Status, "_failed"):
			return userError{text: "Pelican couldn't download the Minecraft server. Try again."}
		}
	}
	return userError{text: "Pelican is taking too long to install the server."}
}

// prepare: лицензия, настройки мира, whitelist и бэкап каждую ночь.
func (c *camp) prepare(w *campWorld) error {
	if err := c.p.write(w.Panel, "/eula.txt", "eula=true\n"); err != nil {
		return err
	}
	text, err := c.p.read(w.Panel, "/server.properties")
	if err != nil && !missing(err) {
		return err
	}
	mode, hardcore := w.Mode, "false"
	if mode == "hardcore" {
		mode, hardcore = "survival", "true"
	}
	_, port, _ := strings.Cut(w.Server, ":")
	set := map[string]string{
		"online-mode": "true", "enforce-secure-profile": "false", "white-list": "true", "enforce-whitelist": "true",
		"motd": w.Name, "gamemode": mode, "hardcore": hardcore, "difficulty": w.Difficulty, "spawn-protection": "0", "server-port": port,
	}
	if w.Event != nil && w.Event.Pack != nil {
		set["resource-pack"], set["resource-pack-sha1"], set["require-resource-pack"] = w.Event.Pack.URL, w.Event.Pack.SHA1, "true"
	}
	if w.Event != nil && w.Event.Own { // карты на прохождение держатся на командных блоках
		set["enable-command-block"], set["allow-flight"], set["allow-nether"] = "true", "true", "true"
	}
	text = setProps(text, set)
	if err := c.p.write(w.Panel, "/server.properties", text); err != nil {
		return err
	}
	if err := c.putInjector(w); err != nil {
		return err
	}
	if err := c.whitelist(w, false); err != nil {
		return err
	}
	_ = logPanel("nightly backup", c.p.nightly(w.Panel, c.zone)) // мир важнее расписания
	return nil
}

func (c *camp) waitUp(w *campWorld) error {
	begin, wasOn := time.Now(), false
	for time.Since(begin) < 10*time.Minute {
		time.Sleep(c.step)
		if _, err := ping(w.Server); err == nil {
			return nil
		}
		switch c.p.stat(w.Panel).State {
		case "running":
			if !wasOn {
				wasOn, begin = true, time.Now()
			}
			if time.Since(begin) > time.Minute {
				return userError{text: "The world is on, but players can't reach " + w.Server + ". Check that this port is open in AWS."}
			}
		case "offline":
			if time.Since(begin) > 45*time.Second {
				if w.Event != nil && !w.Event.Born {
					return userError{text: "This event doesn't start on our server. Delete it and pick another one. The console shows why."}
				}
				return userError{text: "The world stopped by itself. The console shows why."}
			}
		}
	}
	return userError{text: "The world is taking too long to start. The console shows why."}
}

// setProps меняет строки в server.properties, остальные не трогает.
func setProps(text string, set map[string]string) string {
	esc := func(s string) string {
		var b strings.Builder
		for _, u := range utf16.Encode([]rune(s)) {
			switch {
			case u == '\\':
				b.WriteString(`\\`)
			case u < 32 || u > 126:
				fmt.Fprintf(&b, `\u%04x`, u)
			default:
				b.WriteByte(byte(u))
			}
		}
		return b.String()
	}
	out, done := []string{}, map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(strings.TrimRight(text, "\r\n"), "\r", ""), "\n") {
		key, _, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if v, change := set[key]; ok && change {
			if !done[key] {
				out = append(out, key+"="+esc(v))
			}
			done[key] = true
			continue
		}
		if line != "" {
			out = append(out, line)
		}
	}
	keys := []string{}
	for k := range set {
		if !done[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+esc(set[k]))
	}
	return strings.Join(out, "\n") + "\n"
}

/* ---- whitelist ---- */

var dashRe = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

type camper struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

func (s *server) campers() ([]camper, error) {
	var in []camper
	if _, err := s.api("GET", "/players", nil, &in); err != nil {
		return nil, err
	}
	out := []camper{}
	for _, p := range in {
		if p.UUID = strings.ToLower(p.UUID); dashRe.MatchString(p.UUID) && p.Name != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

// whitelist приводит список сервера к людям пространства. Кто ещё ни разу не
// заходил в LANCamp, у того нет UUID: он попадёт в список сам, когда войдёт.
// Тех, кого вписали на сервере руками, не трогаем.
func (c *camp) whitelist(w *campWorld, on bool) error {
	all, err := c.s.campers()
	if err != nil {
		return userError{text: "The camp's accounts aren't answering. Try again later."}
	}
	sp, _ := findWorld(c.view(), w.ID)
	if sp == nil {
		return errNoWorld
	}
	next := map[string]string{}
	for _, p := range all {
		if sp.sees(p.Name, p.UUID) {
			next[p.UUID] = p.Name
		}
	}
	first := w.Listed == nil
	if !first && fmt.Sprint(next) == fmt.Sprint(w.Listed) { // fmt печатает map по порядку ключей
		return nil
	}
	text, err := c.p.read(w.Panel, "/whitelist.json")
	if err != nil && !missing(err) {
		return err
	}
	now := []camper{}
	if strings.TrimSpace(text) != "" {
		if err := json.Unmarshal([]byte(text), &now); err != nil {
			return userError{text: "The whitelist file on the server is broken."}
		}
	}
	list, seen := []camper{}, map[string]bool{}
	for _, p := range now {
		id := strings.ToLower(p.UUID)
		if _, ours := w.Listed[id]; ours && next[id] == "" {
			continue
		}
		if next[id] != "" {
			p.Name = next[id]
		}
		if !seen[id] {
			list = append(list, p)
		}
		seen[id] = true
	}
	ids := []string{}
	for id := range next {
		if !seen[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		list = append(list, camper{id, next[id]})
	}
	data, _ := json.MarshalIndent(list, "", "  ")
	if err := c.p.write(w.Panel, "/whitelist.json", string(data)+"\n"); err != nil {
		return err
	}
	if on && first { // сервер заводили руками: включаем проверку списка
		props, err := c.p.read(w.Panel, "/server.properties")
		if err != nil {
			return err
		}
		if err := c.p.write(w.Panel, "/server.properties", setProps(props, map[string]string{"white-list": "true", "enforce-whitelist": "true"})); err != nil {
			return err
		}
	}
	if on { // выключенный мир ответит 502 и прочитает список сам при запуске
		lines := []string{"whitelist reload"}
		if first {
			lines = []string{"whitelist on", "whitelist reload"}
		}
		for _, line := range lines {
			err := c.p.command(w.Panel, line)
			var e panelError
			if errors.As(err, &e) && e.code == http.StatusBadGateway {
				break
			}
			if err != nil {
				return err
			}
		}
	}
	w.Listed = next
	return nil
}

// guardAll обходит миры, где whitelist ведём мы.
func (c *camp) guardAll() {
	if all, err := c.s.campers(); err == nil {
		c.pinAll(all)
	}
	for _, sp := range c.view() {
		for _, w := range sp.Worlds {
			if !w.Guard || w.Stage != "" || w.Panel == "" {
				continue
			}
			before := fmt.Sprint(w.Listed == nil, w.Listed)
			if err := c.whitelist(&w, true); err != nil {
				log.Printf("whitelist of %s: %v", w.Name, err)
				continue
			}
			if fmt.Sprint(w.Listed == nil, w.Listed) == before {
				continue
			}
			if err := c.change(func(l *[]space) error {
				_, now := findWorld(*l, w.ID)
				if now == nil || !now.Guard {
					return errNoWorld
				}
				now.Listed = w.Listed
				return nil
			}); err != nil {
				log.Println("camp:", err)
			}
		}
	}
}
