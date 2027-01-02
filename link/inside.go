package main

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Что внутри мира: игроки, плагины и карта.

/* ---- файлы сервера ---- */

type pFile struct {
	Name     string    `json:"name"`
	File     bool      `json:"is_file"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified_at"`
}

// ls - что лежит в папке. Нет папки - пусто.
func (p *pelican) ls(uuid, dir string) ([]pFile, error) {
	var in pPage[pFile]
	if err := p.do("GET", p.client(uuid)+"/files/list?directory="+url.QueryEscape(dir), nil, &in); err != nil {
		if dir != "/" {
			root, name := path.Split(dir)
			up, err2 := p.ls(uuid, path.Clean(root))
			if err2 == nil && !slices.ContainsFunc(up, func(f pFile) bool { return f.Name == name }) {
				return nil, nil
			}
		}
		return nil, err
	}
	out := []pFile{}
	for _, d := range in.Data {
		out = append(out, d.Attributes)
	}
	return out, nil
}

func (p *pelican) rm(uuid, root string, names ...string) error {
	if len(names) == 0 {
		return nil
	}
	return p.do("POST", p.client(uuid)+"/files/delete", map[string]any{"root": root, "files": names}, nil)
}

func (p *pelican) mv(uuid string, pairs ...[2]string) error {
	if len(pairs) == 0 {
		return nil
	}
	files := []map[string]string{}
	for _, f := range pairs {
		files = append(files, map[string]string{"from": f[0], "to": f[1]})
	}
	return p.do("PUT", p.client(uuid)+"/files/rename", map[string]any{"root": "/", "files": files}, nil)
}

// uploadURL - одноразовая ссылка: по ней файл уходит прямо на машину, мимо панели.
func (p *pelican) uploadURL(uuid, dir string) (string, error) {
	var in struct{ Attributes struct{ URL string } }
	if err := p.do("GET", p.client(uuid)+"/files/upload", nil, &in); err != nil {
		return "", err
	}
	if in.Attributes.URL == "" {
		return "", errors.New("no upload url")
	}
	return in.Attributes.URL + "&directory=" + url.QueryEscape(dir), nil
}

func (p *pelican) upload(uuid, dir, name string, data []byte) error {
	link, err := p.uploadURL(uuid, dir)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	part, err := form.CreateFormFile("files", name)
	if err != nil {
		return err
	}
	part.Write(data)
	form.Close()
	resp, err := longClient.Post(link, form.FormDataContentType(), &b)
	if err != nil {
		return userError{text: "The machine didn't take the file. Try again."}
	}
	defer resp.Body.Close()
	if resp.StatusCode > 299 {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		log.Printf("upload %s: %d %s", name, resp.StatusCode, text)
		return userError{text: "The machine didn't take the file. Try again."}
	}
	return nil
}

var longClient = &http.Client{Timeout: 10 * time.Minute}

/* ---- игроки ---- */

type player struct {
	Name   string `json:"name"`
	UUID   string `json:"uuid"`
	Online bool   `json:"online"`
	Op     bool   `json:"op"`
	Banned bool   `json:"banned"`
	Reason string `json:"reason"`
	Listed bool   `json:"listed"` // есть в whitelist
	Here   bool   `json:"here"`   // есть в пространстве
}

// roster читает список с сервера: ops.json, banned-players.json или whitelist.json.
// Чужие поля сохраняем как есть.
func (c *camp) roster(uuid, file string) ([]map[string]any, error) {
	return c.parse(file)(c.p.read(uuid, file))
}

// rosterNow - то же, когда точно известно, что файл есть: на один запрос меньше.
func (c *camp) rosterNow(uuid, file string) ([]map[string]any, error) {
	return c.parse(file)(c.p.fetch(uuid, file))
}

func (c *camp) parse(file string) func(string, error) ([]map[string]any, error) {
	return func(text string, err error) ([]map[string]any, error) { return roster(file, text, err) }
}

func roster(file, text string, err error) ([]map[string]any, error) {
	if missing(err) || (err == nil && strings.TrimSpace(text) == "") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return list, nil
}

func text(m map[string]any, key string) string { s, _ := m[key].(string); return s }

func (c *camp) players(sp space, w campWorld) ([]player, error) {
	at := map[string]*player{}
	get := func(name, uuid string) *player {
		k := strings.ToLower(name)
		if !nickRe.MatchString(name) {
			return &player{} // мусор в файле не показываем
		}
		if at[k] == nil {
			at[k] = &player{Name: name}
		}
		if uuid != "" {
			at[k].UUID = strings.ToLower(uuid)
		}
		return at[k]
	}
	for _, n := range sp.Members {
		get(n, "").Here = true
	}
	files, err := c.p.ls(w.Panel, "/")
	if err != nil {
		return nil, err
	}
	have := names(files)
	for file, mark := range map[string]func(*player, map[string]any){
		"/ops.json":            func(p *player, _ map[string]any) { p.Op = true },
		"/whitelist.json":      func(p *player, _ map[string]any) { p.Listed = true },
		"/banned-players.json": func(p *player, m map[string]any) { p.Banned, p.Reason = true, text(m, "reason") },
	} {
		if !have[file[1:]] {
			continue
		}
		list, err := c.rosterNow(w.Panel, file)
		if err != nil {
			return nil, err
		}
		for _, m := range list {
			mark(get(text(m, "name"), text(m, "uuid")), m)
		}
	}
	if st, err := ping(w.Server); err == nil {
		for _, n := range st.names {
			get(n, "").Online = true
		}
	}
	out := []player{}
	for _, p := range at {
		p.Here = p.Here || sp.All && p.Listed
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Online != b.Online {
			return a.Online
		}
		if a.Banned != b.Banned {
			return b.Banned
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out, nil
}

var errOff = userError{text: "The world is off. Start it first."}

// say отправляет команду в консоль. Выключенный мир - errOff: сама панель в этом
// случае молча отвечает, что всё хорошо, поэтому проверяем до отправки.
func (c *camp) say(w campWorld, line string) error {
	if _, err := ping(w.Server); err != nil {
		if st := c.stateOf(w.Panel).State; st != "running" && st != "starting" {
			return errOff
		}
	}
	return c.p.command(w.Panel, line)
}

// playerAct делает с игроком то, что попросил хозяин. Опку и бан можно менять и у
// выключенного мира: тогда правим его файлы.
func (c *camp) playerAct(w campWorld, name, act, reason, who string) error {
	if !nickRe.MatchString(name) {
		return userError{text: "Minecraft can't use the nickname " + name + "."}
	}
	reason = strings.Join(strings.Fields(reason), " ")
	if r := []rune(reason); len(r) > 100 {
		reason = string(r[:100])
	}
	var line string
	switch act {
	case "op", "deop":
		line = act + " " + name
	case "kick", "ban":
		line = strings.TrimSpace(act + " " + name + " " + reason)
	case "unban":
		line = "pardon " + name
	case "survival", "creative", "adventure", "spectator":
		line = "gamemode " + act + " " + name
	case "here":
		line = "tp " + name + " " + who
	case "there":
		line = "tp " + who + " " + name
	default:
		return userError{text: "Update LANCamp: this version doesn't know that button."}
	}
	err := c.say(w, line)
	if err == nil {
		time.Sleep(700 * time.Millisecond) // сервер записывает свои списки сразу, но не мгновенно
		return nil
	}
	if err != errOff || !slices.Contains([]string{"op", "deop", "ban", "unban"}, act) {
		return err
	}
	file := "/ops.json"
	if strings.HasSuffix(act, "ban") {
		file = "/banned-players.json"
	}
	list, err := c.roster(w.Panel, file)
	if err != nil {
		return err
	}
	list = slices.DeleteFunc(list, func(m map[string]any) bool { return strings.EqualFold(text(m, "name"), name) })
	if act == "op" || act == "ban" {
		id := ""
		if all, err := c.s.campers(); err == nil {
			for _, p := range all {
				if strings.EqualFold(p.Name, name) {
					id, name = p.UUID, p.Name
				}
			}
		}
		if id == "" {
			for _, f := range []string{"/whitelist.json", "/usercache.json"} {
				known, _ := c.roster(w.Panel, f)
				for _, m := range known {
					if id == "" && strings.EqualFold(text(m, "name"), name) {
						id, name = text(m, "uuid"), text(m, "name")
					}
				}
			}
		}
		if id == "" {
			return userError{text: name + " hasn't signed in to LANCamp yet."}
		}
		m := map[string]any{"uuid": id, "name": name}
		if act == "op" {
			m["level"], m["bypassesPlayerLimit"] = 4, false
		} else {
			if reason == "" {
				reason = "Banned by an operator."
			}
			m["created"], m["source"], m["expires"], m["reason"] = time.Now().Format("2006-01-02 15:04:05 -0700"), who, "forever", reason
		}
		list = append(list, m)
	}
	if list == nil {
		list = []map[string]any{}
	}
	data, _ := json.MarshalIndent(list, "", "  ")
	return c.p.write(w.Panel, file, string(data)+"\n")
}

/* ---- плагины ---- */

type plugin struct {
	Project string `json:"project"`
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Version string `json:"version"`
	Number  string `json:"number"`
	File    string `json:"file"`
}

type pluginOut struct {
	plugin
	Size int64  `json:"size"`
	Dir  string `json:"dir"` // папка с настройками, если нашлась
}

var jarRe = regexp.MustCompile(`^[^/\\:*?"<>|\x00-\x1f]{1,150}\.jar$`)

func (c *camp) plugins(w campWorld) ([]pluginOut, error) {
	files, err := c.p.ls(w.Panel, "/plugins")
	if err != nil {
		return nil, err
	}
	out, dirs := []pluginOut{}, []string{}
	for _, f := range files {
		if !f.File {
			dirs = append(dirs, f.Name)
		}
	}
	for _, f := range files {
		if !f.File || !strings.HasSuffix(strings.ToLower(f.Name), ".jar") {
			continue
		}
		o := pluginOut{plugin{File: f.Name, Title: strings.TrimSuffix(f.Name, path.Ext(f.Name))}, f.Size, ""}
		for _, p := range w.Plugins {
			if p.File == f.Name {
				o.plugin = p
			}
		}
		o.Dir = settingsDir(o.Title, f.Name, dirs)
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
	return out, nil
}

// gameCmp сравнивает версии игры по числам: 26.4.1 новее 26.2, а та - новее 1.21.11.
func gameCmp(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(x), len(y)) {
		n, m := 0, 0
		if i < len(x) {
			n, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			m, _ = strconv.Atoi(y[i])
		}
		if n != m {
			return n - m
		}
	}
	return 0
}

var gameRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)+$`)

// newestGame - самая новая версия игры, которую назвал автор. Снапшоты не в счёт.
func newestGame(v modVersion) string {
	best := ""
	for _, g := range v.GameVersions {
		if gameRe.MatchString(g) && (best == "" || gameCmp(g, best) > 0) {
			best = g
		}
	}
	return best
}

// pluginFile находит сборку плагина: ту, что выбрали, или лучшую. Лучшая - под нашу
// игру, а если такой нет - под самую близкую к ней: плагины часто работают и на
// версиях новее заявленных, решать хозяину.
func (c *camp) pluginFile(id, version, game string) (modProject, modVersion, modFile, error) {
	m := c.s.mods
	var p modProject
	var v modVersion
	var f modFile
	if !projectRe.MatchString(id) {
		return p, v, f, userError{text: "Modrinth doesn't have this mod."}
	}
	if err := m.fetch(m.api+"/project/"+url.PathEscape(id), &p); err != nil {
		return p, v, f, err
	}
	var all []modVersion
	q := url.Values{"loaders": {`["paper","spigot","bukkit"]`}}
	if err := m.fetch(m.api+"/project/"+url.PathEscape(p.ID)+"/version?"+q.Encode(), &all); err != nil {
		return p, v, f, err
	}
	sort.SliceStable(all, func(i, j int) bool {
		if a, b := has(all[i].GameVersions, game), has(all[j].GameVersions, game); a != b {
			return a
		} else if !a {
			if n := gameCmp(newestGame(all[i]), newestGame(all[j])); n != 0 {
				return n > 0
			}
		}
		if a, b := all[i].VersionType == "release", all[j].VersionType == "release"; a != b {
			return a
		}
		return all[i].Published > all[j].Published
	})
	if len(all) == 0 {
		return p, v, f, userError{text: p.Title + " has no build for Paper."}
	}
	v = all[0]
	if version != "" {
		at := slices.IndexFunc(all, func(x modVersion) bool { return x.ID == version })
		if at < 0 {
			return p, v, f, userError{text: p.Title + " has no build for Paper."}
		}
		v = all[at]
	}
	for i, x := range v.Files {
		if x.Primary || i == 0 && f.Name == "" {
			f.Name, f.URL, f.SHA512, f.Size = x.Filename, x.URL, x.Hashes.SHA512, x.Size
		}
	}
	if !jarRe.MatchString(f.Name) || !strings.HasPrefix(f.URL, pluginCDN) || !sha512Re.MatchString(f.SHA512) || f.Size < 1 || f.Size > 90<<20 {
		return p, v, f, userError{text: p.Title + " has a file LANCamp can't use."}
	}
	return p, v, f, nil
}

var pluginCDN = "https://cdn.modrinth.com/"

// addPlugin ставит плагин и всё, без чего он не работает. Уже стоит - обновляет.
//
// version - сборка, которую выбрали руками, пусто - лучшая. Отдаёт, что поставили и
// под какую игру это заявлено, если не под нашу.
func (c *camp) addPlugin(w campWorld, id, version string) (map[string]any, error) {
	said := map[string]any{}
	have := slices.Clone(w.Plugins)
	seen := map[string]bool{}
	old := []string{}
	var add func(id string, need bool) error
	add = func(id string, need bool) error {
		if len(seen) > 15 {
			return userError{text: "Something went wrong. Try again."}
		}
		pick := version
		if need {
			pick = ""
		}
		p, v, f, err := c.pluginFile(id, pick, w.version(c.game))
		if err != nil || seen[p.ID] {
			return err
		}
		seen[p.ID] = true
		at := slices.IndexFunc(have, func(x plugin) bool { return x.Project == p.ID })
		if at >= 0 && need {
			return nil // нужный плагин уже стоит, его версию не трогаем
		}
		if !need {
			said["number"] = v.VersionNumber
			if !has(v.GameVersions, w.version(c.game)) {
				said["upto"] = newestGame(v)
			}
		}
		for _, d := range v.Dependencies {
			if d.Type == "required" && d.ProjectID != "" {
				if err := add(d.ProjectID, true); err != nil {
					return err
				}
			}
		}
		if at = slices.IndexFunc(have, func(x plugin) bool { return x.Project == p.ID }); at >= 0 && have[at].Version == v.ID {
			return nil
		}
		resp, err := longClient.Get(f.URL)
		if err != nil {
			return userError{text: "Modrinth isn't answering. Try again later."}
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, f.Size+1))
		resp.Body.Close()
		if sum := sha512.Sum512(data); err != nil || hex.EncodeToString(sum[:]) != f.SHA512 {
			return userError{text: "Modrinth isn't answering. Try again later."}
		}
		if err := c.p.upload(w.Panel, "/plugins", f.Name, data); err != nil {
			return err
		}
		n := plugin{p.ID, p.Slug, p.Title, v.ID, v.VersionNumber, f.Name}
		if at >= 0 {
			if have[at].File != f.Name {
				old = append(old, have[at].File)
			}
			have[at] = n
		} else {
			have = append(have, n)
		}
		return nil
	}
	err := add(id, false)
	// Даже если на полпути ошибка, помним то, что уже поставили.
	if e := c.change(func(l *[]space) error {
		_, now := findWorld(*l, w.ID)
		if now == nil {
			return errNoWorld
		}
		now.Plugins = have
		return nil
	}); err == nil {
		err = e
	}
	if e := c.p.rm(w.Panel, "/plugins", old...); err == nil {
		err = e
	}
	return said, err
}

func (c *camp) removePlugin(w campWorld, file string) error {
	if !jarRe.MatchString(file) {
		return userError{text: "Something went wrong. Try again."}
	}
	if err := c.p.rm(w.Panel, "/plugins", file); err != nil {
		return err
	}
	return c.change(func(l *[]space) error {
		_, now := findWorld(*l, w.ID)
		if now == nil {
			return errNoWorld
		}
		now.Plugins = slices.DeleteFunc(now.Plugins, func(p plugin) bool { return p.File == file })
		return nil
	})
}

/* ---- карта ---- */

// Карту программа заливает частями в отдельную папку, пока мир ещё работает.
// Останавливаем его только на замену папок, а прежняя карта остаётся рядом.
const mapDir = "lancamp-map"

var partRe = regexp.MustCompile(`^part-[0-9]{1,4}\.zip$`)

type job struct {
	Stage string `json:"stage"` // пусто - ничего не делаем
	Error string `json:"error"`
}

func (c *camp) work(id string) job { c.mu.Lock(); defer c.mu.Unlock(); return c.work_[id] }

// later делает долгую работу после ответа. Программа следит за ней через work.
func (c *camp) later(w campWorld, stage string, f func() error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.work_[w.ID].Stage != "" {
		return userError{text: "The map is being changed already. Wait a bit."}
	}
	c.work_[w.ID] = job{Stage: stage}
	go func() {
		err := f()
		j := job{}
		var ue userError
		if errors.As(err, &ue) {
			j.Error = ue.text
		} else if err != nil {
			j.Error = panelSays(err)
		}
		if err != nil {
			log.Printf("%s, %s: %v", w.Name, stage, err)
		}
		c.mu.Lock()
		c.work_[w.ID] = j
		c.mu.Unlock()
	}()
	return nil
}

func (c *camp) prepareMap(w campWorld) error {
	if err := c.p.rm(w.Panel, "/", mapDir); err != nil {
		return err
	}
	if own(w) {
		if err := c.p.rm(w.Panel, "/", keepDir); err != nil {
			return err
		}
		if err := c.p.mkdir(w.Panel, keepDir); err != nil {
			return err
		}
	}
	return c.p.mkdir(w.Panel, mapDir)
}

func (c *camp) unpackMap(w campWorld, file string) error {
	if !partRe.MatchString(file) {
		return userError{text: "Something went wrong. Try again."}
	}
	if err := c.p.do("POST", c.p.client(w.Panel)+"/files/decompress", map[string]any{"root": "/" + mapDir, "file": file}, nil); err != nil {
		return err
	}
	if own(w) { // пригодится, чтобы начать событие заново
		return c.p.mv(w.Panel, [2]string{mapDir + "/" + file, keepDir + "/" + file})
	}
	return c.p.rm(w.Panel, "/"+mapDir, file)
}

// Панель помнит состояние сервера до 20 секунд, поэтому "выключен" верим только
// ответу, который новее нашей просьбы хотя бы на столько.
var panelMemory = 21 * time.Second

// halt выключает мир и ждёт, пока он сохранится. Выключенному просьба не мешает.
func (c *camp) halt(uuid string) error {
	if err := c.p.power(uuid, "stop"); err != nil {
		return err
	}
	asked := time.Now()
	c.expect(uuid, "stopping")
	for time.Since(asked) < 3*time.Minute {
		time.Sleep(c.step)
		if time.Since(asked) < panelMemory {
			continue
		}
		c.p.mu.Lock()
		delete(c.p.stats, uuid)
		c.p.mu.Unlock()
		if c.p.stat(uuid).State == "offline" {
			return nil
		}
	}
	return userError{text: "The world doesn't turn off. Try again, or stop it in Pelican."}
}

// level - название папки мира на сервере.
func (c *camp) level(uuid string) (string, error) {
	props, err := c.p.read(uuid, "/server.properties")
	if err != nil && !missing(err) {
		return "", err
	}
	for _, line := range strings.Split(props, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "level-name="); ok && regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`).MatchString(v) {
			return v, nil
		}
	}
	return "world", nil
}

var dims = []string{"", "_nether", "_the_end"}

func names(list []pFile) map[string]bool {
	out := map[string]bool{}
	for _, f := range list {
		out[f.Name] = true
	}
	return out
}

func (c *camp) applyMap(w campWorld) error {
	files, err := c.p.ls(w.Panel, "/"+mapDir+"/world")
	if err != nil {
		return err
	}
	if !names(files)["level.dat"] {
		return userError{text: "The map didn't arrive in one piece. Upload it again."}
	}
	if err := c.halt(w.Panel); err != nil {
		return err
	}
	if err := c.placeMap(w); err != nil {
		return err
	}
	if own(w) {
		return c.again(w.ID, "start")
	}
	return c.wake(w)
}

// placeMap ставит привезённую карту вместо нынешней, а нынешнюю оставляет рядом.
func (c *camp) placeMap(w campWorld) error {
	level, err := c.level(w.Panel)
	if err != nil {
		return err
	}
	list, err := c.p.ls(w.Panel, "/")
	if err != nil {
		return err
	}
	fresh, err := c.p.ls(w.Panel, "/"+mapDir)
	if err != nil {
		return err
	}
	now, came := names(list), names(fresh)
	gone, away, in := []string{}, [][2]string{}, [][2]string{}
	for _, d := range dims {
		if now[level+d+"-old"] {
			gone = append(gone, level+d+"-old")
		}
		if now[level+d] {
			away = append(away, [2]string{level + d, level + d + "-old"})
		}
		if came["world"+d] {
			in = append(in, [2]string{mapDir + "/world" + d, level + d})
		}
	}
	if err := c.p.rm(w.Panel, "/", gone...); err != nil {
		return err
	}
	if err := c.p.mv(w.Panel, away...); err != nil {
		return err
	}
	if err := c.p.mv(w.Panel, in...); err != nil {
		return err
	}
	_ = logPanel("map folder", c.p.rm(w.Panel, "/", mapDir))
	return nil
}

// backMap меняет местами нынешнюю карту и прежнюю.
func (c *camp) backMap(w campWorld) error {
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
	now := names(list)
	if !now[level+"-old"] {
		return userError{text: "There is no previous map."}
	}
	a, b, z := [][2]string{}, [][2]string{}, [][2]string{}
	for _, d := range dims {
		if now[level+d] {
			a = append(a, [2]string{level + d, level + d + "-swap"})
			z = append(z, [2]string{level + d + "-swap", level + d + "-old"})
		}
		if now[level+d+"-old"] {
			b = append(b, [2]string{level + d + "-old", level + d})
		}
	}
	for _, step := range [][][2]string{a, b, z} {
		if err := c.p.mv(w.Panel, step...); err != nil {
			return err
		}
	}
	return c.wake(w)
}

func (c *camp) wake(w campWorld) error {
	if err := c.room(w.Panel); err != nil {
		return err
	}
	if err := c.p.power(w.Panel, "start"); err != nil {
		return err
	}
	c.expect(w.Panel, "starting")
	return nil
}

// inside - правки того, что внутри мира.
func (c *camp) inside(in campOp, w campWorld) (map[string]any, error) {
	ok := map[string]any{}
	if w.Stage != "" {
		return nil, userError{text: "Wait until the world is ready."}
	}
	if strings.HasPrefix(in.Op, "file.") {
		return c.fileAct(in, w)
	}
	switch in.Op {
	case "world.must":
		return ok, c.setMust(w, in.Text, in.Act)
	case "world.rules":
		return ok, c.setRules(w, in.Rules)
	case "player":
		return ok, c.playerAct(w, in.Player, in.Act, in.Text, in.who)
	case "plugin.add":
		return c.addPlugin(w, in.Text, in.Act)
	case "plugin.remove":
		return ok, c.removePlugin(w, in.Text)
	case "upload":
		dir := "/plugins"
		if in.Text == "map" {
			dir = "/" + mapDir
		}
		link, err := c.p.uploadURL(w.Panel, dir)
		return map[string]any{"url": link}, err
	case "map.prepare":
		return ok, c.later(w, "prepare", func() error { return c.prepareMap(w) })
	case "map.unpack":
		return ok, c.later(w, "unpack", func() error { return c.unpackMap(w, in.Text) })
	case "map.apply":
		return ok, c.later(w, "apply", func() error { return c.applyMap(w) })
	case "map.back":
		return ok, c.later(w, "back", func() error { return c.backMap(w) })
	}
	return nil, userError{text: "Update LANCamp: this version doesn't know that button."}
}

// getInside - одна вкладка страницы мира.
func (c *camp) getInside(sp space, w campWorld, tab, file string) (map[string]any, error) {
	switch tab {
	case "mods":
		return c.mustPage(w), nil
	case "rules":
		return c.rules(w)
	case "files", "file":
		if file == "" {
			file = "/"
		}
		file, err := goodPath(file)
		if err != nil {
			return nil, err
		}
		if tab == "file" {
			return c.openFile(w, file)
		}
		return c.files(w, file)
	case "players":
		list, err := c.players(sp, w)
		return map[string]any{"players": list}, err
	case "plugins":
		list, err := c.plugins(w)
		return map[string]any{"plugins": list, "must": append([]string{}, w.Must...)}, err
	}
	j := c.work(w.ID)
	out := map[string]any{"work": j, "previous": false}
	if j.Stage != "" { // пока папки меняются, на сервер не смотрим
		return out, nil
	}
	level, err := c.level(w.Panel)
	if err != nil {
		return nil, err
	}
	list, err := c.p.ls(w.Panel, "/")
	if err != nil {
		return nil, err
	}
	out["previous"] = names(list)[level+"-old"]
	return out, nil
}
