package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Файлы сервера и правила мира в админке.

const maxEdit = 512 << 10 // текст больше в окне программы не правят

type fileOut struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
	At   int64  `json:"at"`
	Text bool   `json:"text"` // можно открыть и править
}

var errPath = userError{text: "Something went wrong. Try again."}

// goodPath пропускает только обычный полный путь: без "..", обратных косых и мусора.
func goodPath(p string) (string, error) {
	if !strings.HasPrefix(p, "/") || len(p) > 500 || !utf8.ValidString(p) || strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r == 127 || r == '\\' }) || path.Clean(p) != p {
		return "", errPath
	}
	return p, nil
}

func goodFileName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || n == "." || n == ".." || utf8.RuneCountInString(n) > 120 || strings.ContainsAny(n, `/\:*?"<>|`) || strings.ContainsFunc(n, func(r rune) bool { return r < ' ' || r == 127 }) {
		return "", userError{text: `This name won't do. It can't have these characters: / \ : * ? " < > |`}
	}
	return n, nil
}

var notText = []string{".jar", ".zip", ".gz", ".tgz", ".rar", ".7z", ".mca", ".mcr", ".dat", ".dat_old", ".nbt", ".schem", ".schematic", ".db", ".sqlite", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".ogg", ".mp3", ".wav", ".class", ".so", ".dll", ".exe", ".lock", ".bin", ".linear"}

func isText(name string, size int64) bool {
	return size <= maxEdit && !slices.Contains(notText, strings.ToLower(path.Ext(name)))
}

func isArchive(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".zip") || strings.HasSuffix(n, ".tar.gz") || strings.HasSuffix(n, ".tgz")
}

const maxList = 500

func (c *camp) files(w campWorld, dir string) (map[string]any, error) {
	list, err := c.p.ls(w.Panel, dir)
	if err != nil {
		return nil, err
	}
	out := []fileOut{}
	for _, f := range list {
		if dir == "/" && f.Name == mapDir { // временная папка загрузки карты
			continue
		}
		o := fileOut{Name: f.Name, Dir: !f.File, Size: f.Size, Text: f.File && isText(f.Name, f.Size)}
		if !f.Modified.IsZero() {
			o.At = f.Modified.UnixMilli()
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	total := len(out)
	if total > maxList {
		out = out[:maxList]
	}
	return map[string]any{"path": dir, "files": out, "total": total}, nil
}

func mark(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

func (c *camp) find(w campWorld, file string) (*pFile, error) {
	dir, name := path.Split(file)
	list, err := c.p.ls(w.Panel, path.Clean(dir))
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Name == name {
			return &list[i], nil
		}
	}
	return nil, nil
}

var errGone = userError{text: "This file isn't on the server anymore."}

func (c *camp) openFile(w campWorld, file string) (map[string]any, error) {
	f, err := c.find(w, file)
	if err != nil {
		return nil, err
	}
	if f == nil {
		return nil, errGone
	}
	if !f.File || !isText(f.Name, f.Size) {
		return nil, userError{text: "This file isn't text, or it's too big to edit here. Download it instead."}
	}
	text, err := c.p.fetch(w.Panel, file)
	if err != nil {
		return nil, err
	}
	if strings.ContainsRune(text, 0) || !utf8.ValidString(text) {
		return nil, userError{text: "This file isn't text, or it's too big to edit here. Download it instead."}
	}
	return map[string]any{"path": file, "text": text, "mark": mark(text)}, nil
}

// saveFile пишет файл, только если на сервере лежит то же, что человек открывал:
// плагины и сам сервер тоже правят свои файлы. was пустой - файл новый.
func (c *camp) saveFile(w campWorld, file, text, was string) (map[string]any, error) {
	if _, err := goodFileName(path.Base(file)); err != nil {
		return nil, err
	}
	if len(text) > maxEdit || strings.ContainsRune(text, 0) {
		return nil, userError{text: "This text is too big to save here."}
	}
	f, err := c.find(w, file)
	if err != nil {
		return nil, err
	}
	switch {
	case was == "" && f != nil:
		return nil, userError{text: "There is a file or a folder with this name already."}
	case was != "" && f == nil:
		return nil, errGone
	case was != "":
		now, err := c.p.fetch(w.Panel, file)
		if err != nil {
			return nil, err
		}
		if mark(now) != was {
			return nil, userError{text: "The server changed this file after you opened it. Copy your text, open the file again and repeat the change."}
		}
	}
	if file == "/server.properties" {
		if v, ok := props(text)["online-mode"]; !ok || v != "true" {
			return nil, userError{text: "online-mode must stay true. Without it anyone can enter under someone else's nickname."}
		}
	}
	if err := c.p.write(w.Panel, file, text); err != nil {
		return nil, err
	}
	return map[string]any{"mark": mark(text)}, nil
}

// quiet: папки мира сервер держит открытыми. Менять их на ходу - верный способ испортить мир.
func (c *camp) quiet(w campWorld, file string) error {
	level, err := c.level(w.Panel)
	if err != nil {
		return err
	}
	top, rest, _ := strings.Cut(strings.TrimPrefix(file, "/"), "/")
	for _, d := range dims {
		if top != level+d || strings.HasPrefix(rest+"/", "datapacks/") && rest != "datapacks" {
			continue
		}
		if c.stateOf(w.Panel).State != "offline" {
			return userError{text: "This is the world itself, and it is on. Turn it off first."}
		}
	}
	return nil
}

func (c *camp) fileAct(in campOp, w campWorld) (map[string]any, error) {
	ok := map[string]any{}
	file, err := goodPath(in.Path)
	if err != nil {
		return nil, err
	}
	if c.work(w.ID).Stage != "" {
		return nil, userError{text: "The map is being changed already. Wait a bit."}
	}
	switch in.Op {
	case "file.save":
		return c.saveFile(w, file, in.Text, in.Act)
	case "file.upload":
		link, err := c.p.uploadURL(w.Panel, file)
		return map[string]any{"url": link}, err
	}
	if file == "/" {
		return nil, errPath
	}
	dir, name := path.Split(file)
	dir = path.Clean(dir)
	f, err := c.find(w, file)
	if err != nil {
		return nil, err
	}
	if in.Op == "file.folder" {
		if _, err := goodFileName(name); err != nil {
			return nil, err
		}
		if f != nil {
			return nil, userError{text: "There is a file or a folder with this name already."}
		}
		return ok, c.p.do("POST", c.p.client(w.Panel)+"/files/create-folder", map[string]any{"root": dir, "name": name}, nil)
	}
	if f == nil {
		return nil, errGone
	}
	if in.Op == "file.link" {
		if !f.File {
			return nil, errPath
		}
		var out struct{ Attributes struct{ URL string } }
		if err := c.p.do("GET", c.p.client(w.Panel)+"/files/download?file="+url.QueryEscape(file), nil, &out); err != nil {
			return nil, err
		}
		return map[string]any{"url": out.Attributes.URL}, nil
	}
	if err := c.quiet(w, file); err != nil {
		return nil, err
	}
	switch in.Op {
	case "file.rename":
		to, err := goodFileName(in.Text)
		if err != nil {
			return nil, err
		}
		target := path.Join(dir, to)
		if target == file {
			return ok, nil
		}
		if there, err := c.find(w, target); err != nil {
			return nil, err
		} else if there != nil && !strings.EqualFold(to, name) {
			return nil, userError{text: "There is a file or a folder with this name already."}
		}
		return ok, c.p.mv(w.Panel, [2]string{strings.TrimPrefix(file, "/"), strings.TrimPrefix(target, "/")})
	case "file.remove":
		return ok, c.p.rm(w.Panel, dir, name)
	case "file.unzip":
		if !f.File || !isArchive(name) {
			return nil, errPath
		}
		return ok, c.p.do("POST", c.p.client(w.Panel)+"/files/decompress", map[string]any{"root": dir, "file": name}, nil)
	}
	return nil, userError{text: "Update LANCamp: this version doesn't know that button."}
}

/* ---- правила мира: server.properties понятными кнопками ---- */

func props(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(line, "#") {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func oneOf(list ...string) func(string) bool {
	return func(v string) bool { return slices.Contains(list, v) }
}

func number(from, to int) func(string) bool {
	return func(v string) bool {
		n, err := strconv.Atoi(v)
		return err == nil && n >= from && n <= to && strconv.Itoa(n) == v
	}
}

// Что разрешаем менять. Показываем только те строки, которые есть в файле: набор
// настроек от версии к версии меняется, и лишних у сервера не появится.
var ruleKeys = map[string]func(string) bool{
	"difficulty": oneOf("peaceful", "easy", "normal", "hard"), "gamemode": oneOf("survival", "creative", "adventure", "spectator"),
	"force-gamemode": oneOf("true", "false"), "pvp": oneOf("true", "false"), "allow-flight": oneOf("true", "false"), "enable-command-block": oneOf("true", "false"),
	"max-players": number(1, 200), "view-distance": number(3, 32), "simulation-distance": number(3, 32), "spawn-protection": number(0, 100),
}

func (c *camp) rules(w campWorld) (map[string]any, error) {
	text, err := c.p.read(w.Panel, "/server.properties")
	if err != nil && !missing(err) {
		return nil, err
	}
	now, out := props(text), map[string]string{}
	for k, good := range ruleKeys {
		if v, ok := now[k]; ok && good(v) {
			out[k] = v
		}
	}
	return map[string]any{"rules": out}, nil
}

func (c *camp) setRules(w campWorld, set map[string]string) error {
	if len(set) == 0 {
		return errPath
	}
	for k, v := range set {
		if good := ruleKeys[k]; good == nil || !good(v) {
			return errPath
		}
	}
	text, err := c.p.read(w.Panel, "/server.properties")
	if errors.Is(err, errNoFile) {
		return errGone
	}
	if err != nil {
		return err
	}
	return c.p.write(w.Panel, "/server.properties", setProps(text, set))
}

// settingsDir - папка настроек плагина среди dirs: обычно это его имя.
func settingsDir(title, file string, dirs []string) string {
	plain := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, strings.ToLower(s))
	}
	best := ""
	for _, d := range dirs {
		p := plain(d)
		if p == "" {
			continue
		}
		if p == plain(title) {
			return d
		}
		if strings.HasPrefix(plain(strings.TrimSuffix(file, path.Ext(file))), p) && len(d) > len(best) {
			best = d
		}
	}
	return best
}
