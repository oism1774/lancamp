package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Миры на другой версии Minecraft. Для каждой версии в лаунчере своя игра со своей
// папкой, основная не меняется. Саму игру, Java и вход ставит лаунчер при запуске.

// gameFor - версия мира, если она не такая, как во всём лагере.
func (a *app) gameFor(server string) string {
	for _, s := range loadSpaces(a.dir, a.kit) {
		for _, w := range s.Worlds {
			if w.Server == server {
				return w.Game
			}
		}
	}
	return ""
}

func instanceFor(game string) string {
	if game == "" {
		return defaultInstance
	}
	return "LANCamp-" + strings.ReplaceAll(game, ".", "-")
}

var errNewGame = errors.New("This world runs on another version of Minecraft. Close the game and the launcher, then press Play again.")

// readyGame готовит игру нужной версии к запуску.
func (a *app) readyGame(game string) error {
	if !versionRe.MatchString(game) {
		return errors.New("Something went wrong. Try again.")
	}
	inst := filepath.Join(a.kit, "instances", instanceFor(game))
	pack, cfg := filepath.Join(inst, "mmc-pack.json"), filepath.Join(inst, "instance.cfg")
	_, err := os.Stat(pack)
	if launcherRunning(a.kit) {
		if err != nil { // запущенный лаунчер новую игру может не заметить
			return errNewGame
		}
		return nil
	}
	s := loadSettings(a.dir)
	if err != nil {
		if err := os.MkdirAll(filepath.Join(inst, "minecraft"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(cfg, []byte("[General]\nConfigVersion=1.3\nInstanceType=OneSix\nname=LANCamp "+game+"\niconKey=default\n"), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(inst, "minecraft", "options.txt"), []byte(oldOptions(game, s.Lang)), 0o644); err != nil {
			return err
		}
		data, _ := json.MarshalIndent(map[string]any{"formatVersion": 1, "components": []any{map[string]any{"uid": "net.minecraft", "version": game, "important": true}}}, "", "    ")
		if err := os.WriteFile(pack, data, 0o644); err != nil { // последним: по нему видно, что игра готова
			return err
		}
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		return err
	}
	set := map[string]string{"OverrideMemory": strconv.FormatBool(s.Memory > 0), "OverrideWindow": strconv.FormatBool(s.Maximized), "LaunchMaximized": strconv.FormatBool(s.Maximized)}
	if s.Memory > 0 {
		set["MaxMemAlloc"] = strconv.Itoa(s.Memory)
	}
	if text := setKeys(string(data), set); text != string(data) {
		return os.WriteFile(cfg, []byte(text), 0o644)
	}
	return nil
}

// oldOptions - первые настройки. До 1.11 язык писали с большими буквами.
func oldOptions(game, lang string) string {
	code := "ru_ru"
	if lang == "en" {
		code = "en_us"
	}
	if n := strings.Split(game, "."); n[0] == "1" && len(n) > 1 {
		if minor, _ := strconv.Atoi(n[1]); minor < 11 {
			code = code[:3] + strings.ToUpper(code[3:])
		}
	}
	return "lang:" + code + "\nrenderDistance:10\nguiScale:3\nsoundCategory_music:0.4\ntutorialStep:none\nskipMultiplayerWarning:true\nonboardAccessibility:false\n"
}

/* ---- что за карта ---- */

type mapInfo struct {
	Game string // пусто - карта старше 1.9, там версию не писали
	Mode string
	Hard string
}

// mapAbout читает level.dat: в нём записана версия игры, режим и сложность.
func mapAbout(file string) (mapInfo, error) {
	var info mapInfo
	z, err := zip.OpenReader(file)
	if err != nil {
		return info, errors.New("This is not a .zip archive, or it's broken.")
	}
	defer z.Close()
	root, err := mapRoot(&z.Reader)
	if err != nil {
		return info, err
	}
	for _, f := range z.File {
		if cleanName(f.Name) != root+"level.dat" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			break
		}
		defer r.Close()
		g, err := gzip.NewReader(r)
		if err != nil {
			break
		}
		data, err := io.ReadAll(io.LimitReader(g, 16<<20))
		if err != nil {
			break
		}
		tags := nbt(data)
		info.Game = tags["Data/Version/Name"]
		// Автор часто оставляет творческий режим: для прохождения он не годится.
		info.Mode = map[string]string{"2": "adventure"}[tags["Data/GameType"]]
		if tags["Data/hardcore"] == "1" {
			info.Mode = "hardcore"
		}
		info.Hard = map[string]string{"0": "peaceful", "1": "easy", "2": "normal", "3": "hard"}[tags["Data/Difficulty"]]
		return info, nil
	}
	return info, errors.New("There is no Minecraft map in this archive: no level.dat.")
}

// nbt достаёт из level.dat простые значения по пути вида Data/Version/Name. Битый файл - что успели прочитать.
func nbt(data []byte) map[string]string {
	out := map[string]string{}
	r := bytes.NewReader(data)
	num := func(size int) (n int64, ok bool) {
		b := make([]byte, size)
		if _, err := io.ReadFull(r, b); err != nil {
			return 0, false
		}
		switch size {
		case 1:
			return int64(int8(b[0])), true
		case 2:
			return int64(int16(binary.BigEndian.Uint16(b))), true
		case 4:
			return int64(int32(binary.BigEndian.Uint32(b))), true
		}
		return int64(binary.BigEndian.Uint64(b)), true
	}
	text := func() (string, bool) {
		n, ok := num(2)
		b := make([]byte, uint16(n))
		if !ok {
			return "", false
		}
		_, err := io.ReadFull(r, b)
		return string(b), err == nil
	}
	skip := func(n int64) bool {
		if n < 0 || n > int64(r.Len()) {
			return false
		}
		_, err := r.Seek(n, io.SeekCurrent)
		return err == nil
	}
	sizes := map[int64]int{1: 1, 2: 2, 3: 4, 4: 8, 5: 4, 6: 8}
	arrays := map[int64]int64{7: 1, 11: 4, 12: 8}
	var value func(kind int64, at string, deep int) bool
	value = func(kind int64, at string, deep int) bool {
		if deep > 64 {
			return false
		}
		if size := sizes[kind]; size > 0 {
			n, ok := num(size)
			if ok && kind < 5 {
				out[at] = strconv.FormatInt(n, 10)
			}
			return ok
		}
		if size := arrays[kind]; size > 0 {
			n, ok := num(4)
			return ok && n >= 0 && skip(n*size)
		}
		switch kind {
		case 8:
			s, ok := text()
			if ok {
				out[at] = s
			}
			return ok
		case 9:
			of, ok1 := num(1)
			n, ok2 := num(4)
			if !ok1 || !ok2 {
				return false
			}
			for range n {
				if of == 0 || !value(of, at+"/[]", deep+1) {
					return of == 0
				}
			}
			return true
		case 10:
			for {
				k, ok := num(1)
				if !ok || k == 0 {
					return ok
				}
				name, ok := text()
				if !ok || !value(k, strings.TrimPrefix(at+"/"+name, "/"), deep+1) {
					return false
				}
			}
		}
		return false
	}
	if kind, ok := num(1); ok && kind == 10 {
		if _, ok := text(); ok {
			value(10, "", 0)
		}
	}
	return out
}

/* ---- новое событие из карты ---- */

type newEvent struct {
	Space, Name, Game string
	Memory            int
}

// foundMap - карта, из которой собираются делать событие: скачанная или выбранная руками.
type foundMap struct {
	file string // архив, где лежит сама карта
	dir  string // временная папка, если она понадобилась

	Name string `json:"name"`
	Game string `json:"game"`
	Old  bool   `json:"old"` // версии в карте нет: она старше 1.9
}

// openMap смотрит, что в архиве. Авторы часто кладут карту архивом внутрь архива.
func (a *app) openMap(file, name string) (foundMap, error) {
	m := foundMap{file: file, Name: mapName(name)}
	info, err := mapAbout(file)
	if err != nil {
		z, e := zip.OpenReader(file)
		if e != nil {
			return m, err
		}
		defer z.Close()
		for _, f := range z.File {
			if !strings.EqualFold(filepath.Ext(f.Name), ".zip") || strings.HasPrefix(f.Name, "__MACOSX") || f.UncompressedSize64 > maxMap {
				continue
			}
			if m.dir == "" {
				if m.dir, e = os.MkdirTemp(a.dir, "send-"); e != nil {
					return m, errors.New("There isn't enough space on the disk.")
				}
			}
			in := filepath.Join(m.dir, "inside.zip")
			if unzipOne(f, in) != nil {
				continue
			}
			if i, e := mapAbout(in); e == nil {
				m.file, info, err = in, i, nil
				break
			}
		}
		if err != nil {
			os.RemoveAll(m.dir)
			return m, err
		}
	}
	if m.Game = info.Game; m.Game == "" {
		m.Game, m.Old = "1.8.8", true // до 1.9 версию в карту не писали, а 1.8.8 открывает и те, что старше
	}
	return m, nil
}

func unzipOne(f *zip.File, to string) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(r, maxMap))
	if e := out.Close(); err == nil {
		err = e
	}
	return err
}

var mapTail = regexp.MustCompile(`(?i)[\s._-]*(\(\d+\)|package|map|world|v?\d+(\.\d+)+\w*)$`)

// mapName делает из имени файла название: "DIVERSITY 3 PACKAGE v1.6.6.zip" - "DIVERSITY 3".
func mapName(file string) string {
	n := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	for {
		short := mapTail.ReplaceAllString(n, "")
		if short == n || strings.TrimSpace(short) == "" {
			break
		}
		n = short
	}
	n = strings.Join(strings.Fields(strings.NewReplacer("_", " ", "+", " ").Replace(n)), " ")
	if r := []rune(n); len(r) > 40 {
		n = strings.TrimSpace(string(r[:40]))
	}
	return n
}

var curseSlug = regexp.MustCompile(`^[a-z0-9-]{1,80}$`)

// openCurse запоминает, что лежит в загрузках, и открывает страницу карты или поиск.
// Сам CurseForge отдаёт файлы программам только по личному ключу.
func (a *app) openCurse(slug, text string) error {
	link := "https://www.curseforge.com/minecraft/search?" + url.Values{"class": {"worlds"}, "search": {text}}.Encode()
	if slug != "" {
		if !curseSlug.MatchString(slug) {
			return errors.New("Something went wrong. Try again.")
		}
		link = "https://www.curseforge.com/minecraft/worlds/" + slug + "/files"
	}
	a.mu.Lock()
	a.hadMaps = archives(downloadDirs())
	a.mu.Unlock()
	return openBrowser(link)
}

func archives(dirs []string) map[string]time.Time {
	seen := map[string]time.Time{}
	for _, dir := range dirs {
		list, _ := os.ReadDir(dir)
		for _, e := range list {
			if info, err := e.Info(); err == nil && !e.IsDir() && info.Size() > 0 && strings.EqualFold(filepath.Ext(e.Name()), ".zip") {
				seen[filepath.Join(dir, e.Name())] = info.ModTime()
			}
		}
	}
	return seen
}

// freshMap ищет в загрузках карту, которой там не было. Недокачанный архив не откроется, и мы зайдём позже.
func (a *app) freshMap(dirs []string) (foundMap, bool) {
	a.mu.Lock()
	had := a.hadMaps
	a.mu.Unlock()
	if had == nil {
		return foundMap{}, false
	}
	for file, at := range archives(dirs) {
		if old, ok := had[file]; ok && old.Equal(at) {
			continue
		}
		if m, err := a.openMap(file, file); err == nil {
			a.keepMap(m)
			return m, true
		}
	}
	return foundMap{}, false
}

func (a *app) keepMap(m foundMap) {
	a.mu.Lock()
	old := a.found
	a.found, a.hadMaps = &m, nil
	a.mu.Unlock()
	if old != nil && old.dir != "" && old.dir != m.dir {
		os.RemoveAll(old.dir)
	}
}

// takeMap - карта, которую выбрали на странице руками.
func (a *app) takeMap(w http.ResponseWriter, r *http.Request) (foundMap, error) {
	name := r.URL.Query().Get("name")
	if !strings.EqualFold(filepath.Ext(name), ".zip") {
		return foundMap{}, errors.New("LANCamp takes maps in .zip only. Unpack this archive and pack the map folder into a .zip.")
	}
	dir, err := os.MkdirTemp(a.dir, "send-")
	if err != nil {
		return foundMap{}, errors.New("There isn't enough space on the disk.")
	}
	file := filepath.Join(dir, "map.zip")
	f, err := os.Create(file)
	if err == nil {
		_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, maxMap))
		if e := f.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		os.RemoveAll(dir)
		return foundMap{}, errors.New("There isn't enough space on the disk.")
	}
	m, err := a.openMap(file, name)
	if err != nil {
		os.RemoveAll(dir)
		return m, err
	}
	if m.dir != "" { // карта была внутри: внешний архив больше не нужен
		os.RemoveAll(dir)
	} else {
		m.dir = dir
	}
	a.keepMap(m)
	return m, nil
}

// startOwn запускает событие из найденной карты. Дальше всё идёт в фоне.
func (a *app) startOwn(e newEvent) error {
	if !worldID.MatchString(e.Space) || e.Game != "" && !versionRe.MatchString(e.Game) {
		return errors.New("Something went wrong. Try again.")
	}
	a.mu.Lock()
	m, busy := a.found, a.sent.Stage != ""
	if m != nil && !busy {
		a.sent, a.found = sending{Kind: "event", Stage: "build"}, nil
	}
	a.mu.Unlock()
	if busy {
		return errors.New("Another file is on its way. Wait until it's done.")
	}
	if m == nil {
		return errors.New("Pick the map again.")
	}
	go func() {
		dir, err := os.MkdirTemp(a.dir, "send-")
		if err == nil {
			err = a.sendEvent(e, dir, m.file)
			os.RemoveAll(dir)
		}
		if m.dir != "" {
			os.RemoveAll(m.dir)
		}
		a.sendStep(func(s *sending) {
			s.Stage, s.OK = "", err == nil
			if err != nil {
				s.Error = tr(err.Error())
			}
		})
	}()
	return nil
}

// sendEvent: узнаёт версию карты, просит лагерь сделать под неё мир и везёт карту туда.
func (a *app) sendEvent(e newEvent, dir, file string) error {
	info, err := mapAbout(file)
	if err != nil {
		return err
	}
	if e.Game == "" {
		if e.Game = info.Game; e.Game == "" {
			e.Game = "1.8.8"
		}
	}
	a.sendStep(func(s *sending) { s.Stage, s.Game = "build", e.Game })
	body, _ := json.Marshal(map[string]any{"op": "event.create", "space": e.Space, "name": e.Name, "memory": e.Memory, "game": e.Game, "mode": info.Mode, "difficulty": info.Hard})
	data, err := adminCall(a.kit, "POST", "/admin/camp", body)
	if err != nil {
		return err
	}
	var made struct{ ID, Game string }
	if json.Unmarshal(data, &made) != nil || !worldID.MatchString(made.ID) {
		return errors.New("Something went wrong. Try again.")
	}
	a.sendStep(func(s *sending) { s.World, s.Game = made.ID, made.Game })
	if err := a.waitBuilt(made.ID); err != nil {
		return err
	}
	return a.sendMap(made.ID, dir, file)
}

// waitBuilt ждёт, пока лагерь поставит сервер и остановится перед первым запуском.
func (a *app) waitBuilt(id string) error {
	fails := 0
	for range 20 * 60 {
		time.Sleep(workPause)
		var in struct {
			Spaces []struct {
				Worlds []struct{ ID, Stage, Error string }
			}
		}
		data, err := adminCall(a.kit, "GET", "/admin/camp", nil)
		if err != nil || json.Unmarshal(data, &in) != nil {
			if fails++; fails > 20 {
				return errors.New("Can't reach the camp. Check your internet and try again.")
			}
			continue
		}
		found := false
		for _, s := range in.Spaces {
			for _, w := range s.Worlds {
				if w.ID != id {
					continue
				}
				found, fails = true, 0
				if w.Stage == "" {
					return nil
				} // ошибку показывает страница мира, там же кнопка «Продолжить»
			}
		}
		if !found {
			return errors.New("Somebody deleted this world.")
		}
	}
	return errors.New("Something went wrong. Try again.")
}
