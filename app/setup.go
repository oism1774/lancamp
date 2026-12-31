package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Установка. LANCamp-Setup.exe - только установщик: спрашивает папку, кладёт
// туда LANCamp.exe и набор игры, запускает его и закрывается. Внутри это тот же
// файл, что и сама программа: уже установленные копии обновляются из него же.
// Кто он сейчас, решает setupMode.

// place - что скажем о папке, которую выбрали для установки.
type place struct {
	Dir   string `json:"dir"`   // куда встанет на самом деле, всегда ...\LANCamp
	Old   string `json:"old"`   // где LANCamp стоит сейчас, пусто - нигде
	Move  bool   `json:"move"`  // переедет из Old вместе с мирами
	Free  int64  `json:"free"`  // свободно на диске
	Need  int64  `json:"need"`  // сколько понадобится
	Error string `json:"error"` // почему сюда нельзя
}

func fileExists(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }

// isOurs - в папке уже стоит LANCamp или осталась его недоделанная установка.
func isOurs(dir string) bool {
	return fileExists(filepath.Join(dir, "state.json")) || launcherPath(filepath.Join(dir, "kit")) != ""
}

// leftBehind - что с собой не берём: временное и то, что создастся само.
func leftBehind(name string) bool {
	switch strings.ToLower(name) {
	case "webview", "lock", "kit.new", "mods.new", "lancamp.exe.old", "lancamp.exe.new":
		return true
	}
	return strings.HasPrefix(name, "download-") || strings.HasPrefix(name, "send-")
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

func treeSize(dir string) (total int64) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if st, err := d.Info(); err == nil {
				total += st.Size()
			}
		}
		return nil
	})
	return total
}

var rename = os.Rename // в тестах подменяем, чтобы проверить переезд на другой диск

// moveTree переносит установку в пустую или ещё не созданную папку. На том же
// диске это переименование, на другой - копия. Старую папку здесь не удаляем:
// ответ copied говорит, что она ещё на месте.
func moveTree(from, to string, progress func(done, total int64)) (copied bool, err error) {
	if list, err := os.ReadDir(to); err == nil {
		for _, e := range list {
			if leftBehind(e.Name()) {
				os.RemoveAll(filepath.Join(to, e.Name()))
			}
		}
	}
	if err := os.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return false, err
	}
	if rename(from, to) == nil {
		return false, nil
	}
	total, done := treeSize(from), int64(0)
	err = filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		if rel != "." && !strings.ContainsRune(rel, filepath.Separator) && leftBehind(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return nil
		}
		if err := copyFile(p, target); err != nil {
			return err
		}
		if now, err := os.Stat(target); err != nil || now.Size() != st.Size() {
			return errors.New("copy of " + rel + " is not complete")
		}
		os.Chtimes(target, st.ModTime(), st.ModTime())
		done += st.Size()
		progress(done, total)
		return nil
	})
	if err != nil {
		os.RemoveAll(to) // до нас тут было пусто
		return false, err
	}
	return true, nil
}

// fixPaths: лаунчер мог записать в свои настройки полный путь к Java или папкам.
func fixPaths(from, to string) {
	files, _ := filepath.Glob(filepath.Join(to, "kit", "instances", "*", "instance.cfg"))
	files = append(files, filepath.Join(to, "kit", "freesmlauncher.cfg"))
	slash := func(s string) string { return strings.ReplaceAll(s, `\`, "/") }
	double := func(s string) string { return strings.ReplaceAll(s, `\`, `\\`) }
	r := strings.NewReplacer(double(from), double(to), from, to, slash(from), slash(to))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if text := r.Replace(string(data)); text != string(data) {
			os.WriteFile(f, []byte(text), 0o644)
		}
	}
}

var errOpen = errors.New("LANCamp is open. Close its window and try again.")

// setupBusy - LANCamp или игра из этой папки сейчас работают, трогать её нельзя.
func setupBusy(dir string) error {
	if !dirExists(dir) {
		return nil
	}
	unlock, err := lockFile(filepath.Join(dir, "lock"))
	if err != nil {
		return errOpen
	}
	unlock()
	if launcherRunning(filepath.Join(dir, "kit")) {
		return errors.New("The game is running. Close it and the launcher, then try again.")
	}
	return nil
}

// setupInto ставит LANCamp в выбранную папку и запускает его оттуда.
func (a *app) setupInto(raw string) error {
	const title = "Installing LANCamp"
	p := checkPlace(raw)
	if p.Error != "" {
		return errors.New(p.Error)
	}
	a.show(view{Screen: "progress", Title: title, Text: "Getting ready"})
	if p.Old != "" {
		if err := setupBusy(p.Old); err != nil {
			return err
		}
	}
	if isOurs(p.Dir) {
		if err := setupBusy(p.Dir); err != nil {
			return err
		}
	}
	program, err := head(appName, 10*time.Second) // нет связи - узнаем до того, как что-то тронули
	if err != nil {
		return err
	}
	kit, err := head(kitName, 10*time.Second)
	if err != nil {
		return err
	}

	copied := false
	if p.Move {
		copied, err = moveTree(p.Old, p.Dir, func(done, total int64) {
			a.show(view{Screen: "progress", Title: "Moving LANCamp", Text: "Your worlds and sign-in move too", Done: done, Total: total, Bytes: true})
		})
		if err != nil {
			return fmt.Errorf("Can't move LANCamp: %w. Everything stays in the old folder.", err)
		}
		fixPaths(p.Old, p.Dir)
	}
	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		return errors.New("Can't create the LANCamp folder: " + err.Error())
	}
	a.dir, a.kit = p.Dir, filepath.Join(p.Dir, "kit")
	unlock, err := lockFile(filepath.Join(a.dir, "lock"))
	if err != nil {
		return errOpen
	}
	defer unlock()

	s := loadState(a.dir)
	s.AppETag = program.etag
	if err := saveState(a.dir, s); err != nil { // этот файл и метит папку как нашу
		return errDisk
	}
	if err := a.putProgram(program); err != nil {
		return err
	}
	if p.Move { // программа уже на новом месте: ярлык и ссылки должны вести туда, что бы ни случилось дальше
		if err := register(a.dir); err != nil {
			return errors.New("Can't set up LANCamp on this computer: " + err.Error())
		}
	}
	if kit.etag != loadState(a.dir).KitETag || launcherPath(a.kit) == "" {
		if err := a.installKit(kit, title); err != nil {
			return err
		}
	}
	if set := loadSettings(a.dir); a.lang != "" && a.lang != set.Lang {
		set.Lang = a.lang
		saveSettings(a.dir, set)
	}
	if err := register(a.dir); err != nil {
		return errors.New("Can't set up LANCamp on this computer: " + err.Error())
	}
	if copied {
		for i := 0; i < 5 && os.RemoveAll(p.Old) != nil; i++ { // движок окна отпускает файлы не сразу
			time.Sleep(500 * time.Millisecond)
		}
	}
	unlock()
	if err := startInstalled(a.dir); err != nil {
		return errors.New("LANCamp is installed, but doesn't start: " + err.Error())
	}
	a.close()
	return nil
}

// putProgram кладёт в папку самую новую программу: свою, если свежее нет.
func (a *app) putProgram(r remoteFile) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	exe := exePath(a.dir)
	next := exe + ".new"
	defer os.Remove(next)
	buildTime, _ := strconv.ParseInt(built, 10, 64)
	if r.modified.Unix() <= buildTime || etagMatches(self, r.etag) {
		err = copyFile(self, next)
	} else if err = download(appName, next, r, func(done, total int64) {
		a.show(view{Screen: "progress", Title: "Installing LANCamp", Text: "Downloading", Done: done, Total: total, Bytes: true})
	}); err == nil && !etagMatches(next, r.etag) {
		err = errOffline
	}
	if err != nil {
		return err
	}
	os.Remove(exe + ".old")
	if err := os.Rename(exe, exe+".old"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(next, exe)
}

// setupPost - кнопки окна установщика.
func (a *app) setupPost(w http.ResponseWriter, r *http.Request, action string) {
	var in struct{ Dir, Lang string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil && action != "retry" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	say := func(p place) { p.Error = tr(p.Error); writeJSON(w, p) }
	switch action {
	case "place":
		say(checkPlace(in.Dir))
	case "browse":
		dir, err := chooseFolder(checkPlace(in.Dir).Dir)
		if err != nil {
			say(place{Dir: in.Dir, Error: "Can't open the folder window. Type the path by hand."})
			return
		}
		if dir == "" {
			dir = in.Dir
		}
		say(checkPlace(dir))
	case "settings":
		if in.Lang == "ru" || in.Lang == "en" {
			a.lang = in.Lang
			setLang(in.Lang)
		}
		answer(w, nil)
	case "setup":
		a.run(func() error { return a.setupInto(in.Dir) })
		answer(w, nil)
	case "retry":
		a.show(view{Screen: "setup"})
		answer(w, nil)
	default:
		http.NotFound(w, r)
	}
}

// newerPackage - версия свежего пакета, если стоит старая. У .deb и Arch она одна. На Windows программа обновляется сама.
func newerPackage() string {
	if appName != "" {
		return ""
	}
	req, err := http.NewRequest(http.MethodHead, filesURL+"/lancamp.deb", nil)
	if err != nil {
		return ""
	}
	resp, err := web.Do(req)
	if err != nil {
		return ""
	}
	resp.Body.Close()
	if v := resp.Header.Get("x-amz-meta-version"); resp.StatusCode == http.StatusOK && versionRe.MatchString(v) && v != version {
		return v
	}
	return ""
}
