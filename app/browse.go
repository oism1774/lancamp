package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Каталог Modrinth внутри программы: поиск, разделы, страницы. Им пользуется
// хозяин, когда одобряет моды и шейдеры, и все - когда выбирают ресурс-паки.

var modrinthURL = "https://api.modrinth.com/v2"

const pageSize = 20

var (
	catRe  = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	projRe = regexp.MustCompile(`^[A-Za-z0-9]{8}$`)
	slugRe = regexp.MustCompile(`^[A-Za-z0-9_!@$()+,.'-]{2,64}$`)
	sorts  = []string{"relevance", "downloads", "follows", "newest", "updated"}
)

type hit struct {
	ID        string   `json:"id"`
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	About     string   `json:"about"`
	Author    string   `json:"author"`
	Icon      string   `json:"icon"`
	Downloads int64    `json:"downloads"`
	Tags      []string `json:"tags"`
	Client    string   `json:"client"` // у плагина: нужен ли мод в игре
}

func modrinth(link string, out any) error {
	req, err := http.NewRequest(http.MethodGet, modrinthURL+link, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "oism1774/LANCamp/"+version+" (lancamp.khandev.xyz)") // Modrinth просит представляться
	resp, err := skinClient.Do(req)
	if err != nil {
		return errors.New("Modrinth isn't answering. Try again later.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("Modrinth isn't answering. Try again later.")
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out) != nil {
		return errors.New("Modrinth isn't answering. Try again later.")
	}
	return nil
}

// browse ищет то, что подходит нашей версии игры. Плагины можно смотреть все (all).
func (a *app) browse(q url.Values) (map[string]any, error) {
	game := gameVersion(a.kit)
	if game == "" {
		return nil, errors.New("The game isn't installed yet.")
	}
	kind := q.Get("kind")
	facets := [][]string{{"versions:" + game}, {"project_type:" + kind}}
	switch kind {
	case "mod":
		facets = append(facets, []string{"categories:fabric"}, []string{"client_side:required", "client_side:optional"})
	case "shader":
		facets = append(facets, []string{"categories:iris"})
	case "resourcepack":
	case "datapack": // датапак тоже отличается только загрузчиком
		facets[1] = []string{"categories:datapack"}
	case "plugin": // у Modrinth плагины отличаются от модов только загрузчиком
		facets[1] = []string{"categories:paper", "categories:spigot", "categories:bukkit"}
	default:
		return nil, errors.New("Modrinth isn't answering. Try again later.")
	}
	if kind == "plugin" && q.Get("all") == "1" {
		facets = facets[1:]
	}
	if c := q.Get("cat"); catRe.MatchString(c) {
		facets = append(facets, []string{"categories:" + c})
	}
	text := []rune(strings.TrimSpace(q.Get("q")))
	if len(text) > 100 {
		text = text[:100]
	}
	order := q.Get("sort")
	if !slices.Contains(sorts, order) {
		order = "relevance"
	}
	page, _ := strconv.Atoi(q.Get("page"))
	page = min(max(page, 0), 200)
	f, _ := json.Marshal(facets)
	var in struct {
		Hits []struct {
			ID         string   `json:"project_id"`
			Slug       string   `json:"slug"`
			Title      string   `json:"title"`
			About      string   `json:"description"`
			Author     string   `json:"author"`
			Icon       string   `json:"icon_url"`
			Downloads  int64    `json:"downloads"`
			Categories []string `json:"display_categories"`
			Loaders    []string `json:"categories"`
			ClientSide string   `json:"client_side"`
		} `json:"hits"`
		Total int `json:"total_hits"`
	}
	link := "/search?" + url.Values{"query": {string(text)}, "facets": {string(f)}, "index": {order},
		"offset": {strconv.Itoa(page * pageSize)}, "limit": {strconv.Itoa(pageSize)}}.Encode()
	if err := modrinth(link, &in); err != nil {
		return nil, err
	}
	hits := []hit{}
	for _, h := range in.Hits {
		if projRe.MatchString(h.ID) && h.Title != "" {
			tags := h.Categories
			if tags == nil {
				tags = []string{}
			}
			hits = append(hits, hit{h.ID, h.Slug, h.Title, h.About, h.Author, h.Icon, h.Downloads, tags, clientMod(kind, h.Loaders, h.ClientSide)})
		}
	}
	return map[string]any{"hits": hits, "total": in.Total, "page": page, "pages": min((in.Total+pageSize-1)/pageSize, 200)}, nil
}

// clientMod: есть ли у плагина мод для игры. Видно, только если автор держит плагин и
// мод в одном проекте. "required" - без мода не работает, "optional" - есть, но можно и без.
// Сборка под Fabric сама по себе ни о чём не говорит: у серверных плагинов она тоже бывает.
func clientMod(kind string, loaders []string, side string) string {
	if kind == "plugin" && slices.Contains(loaders, "fabric") && (side == "required" || side == "optional") {
		return side
	}
	return ""
}

// companions отвечает, у каких из плагинов есть мод для игры.
func (a *app) companions(ids string) (map[string]string, error) {
	list := []string{}
	for _, id := range strings.Split(ids, ",") {
		if projRe.MatchString(id) && len(list) < 100 {
			list = append(list, id)
		}
	}
	out := map[string]string{}
	if len(list) == 0 {
		return out, nil
	}
	ask, _ := json.Marshal(list)
	var in []struct {
		ID         string   `json:"id"`
		Loaders    []string `json:"loaders"`
		ClientSide string   `json:"client_side"`
	}
	if err := modrinth("/projects?"+url.Values{"ids": {string(ask)}}.Encode(), &in); err != nil {
		return nil, err
	}
	for _, p := range in {
		out[p.ID] = clientMod("plugin", p.Loaders, p.ClientSide)
	}
	return out, nil
}

type build struct {
	ID     string   `json:"id"`
	Number string   `json:"number"`
	Type   string   `json:"type"`
	At     string   `json:"at"`
	Games  []string `json:"games"`
	Fits   bool     `json:"fits"`
}

type sentBuild struct {
	ID     string   `json:"id"`
	Number string   `json:"version_number"`
	Type   string   `json:"version_type"`
	At     string   `json:"date_published"`
	Games  []string `json:"game_versions"`
}

// builds - сборки плагина под Paper, новые сверху: хозяин выбирает сам.
func (a *app) builds(id string) (map[string]any, error) {
	if !projRe.MatchString(id) {
		return nil, errors.New("Modrinth isn't answering. Try again later.")
	}
	var all []sentBuild
	if err := modrinth("/project/"+id+"/version?"+url.Values{"loaders": {`["paper","spigot","bukkit"]`}}.Encode(), &all); err != nil {
		return nil, err
	}
	slices.SortStableFunc(all, func(x, y sentBuild) int { return strings.Compare(y.At, x.At) })
	game, out := gameVersion(a.kit), []build{}
	for _, v := range all[:min(len(all), 40)] {
		if v.Games == nil {
			v.Games = []string{}
		}
		out = append(out, build{v.ID, v.Number, v.Type, v.At, v.Games, slices.Contains(v.Games, game)})
	}
	return map[string]any{"builds": out, "game": game}, nil
}

// icon отдаёт странице картинку проекта. Сама страница в интернет не ходит.
func icon(w http.ResponseWriter, link string) {
	if !strings.HasPrefix(link, modCDN) {
		http.Error(w, "icon", http.StatusBadRequest)
		return
	}
	resp, err := skinClient.Get(link)
	if err != nil {
		http.Error(w, "icon", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	kind := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(kind, "image/") {
		http.Error(w, "icon", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	io.Copy(w, io.LimitReader(resp.Body, 20<<20))
}

// project - всё для окошка с модом: снимки и описание автора. Браузер открываем только по кнопке.
func project(kind, slug string) (map[string]any, error) {
	if _, err := modrinthPage(kind, slug); err != nil {
		return nil, err
	}
	var in struct {
		Title, Description, Body, Updated string
		Icon                              string `json:"icon_url"`
		Downloads                         int64
		Gallery                           []struct {
			URL, Title string
			Raw        string `json:"raw_url"`
			Featured   bool
			Ordering   int
		}
	}
	if err := modrinth("/project/"+url.PathEscape(slug), &in); err != nil {
		return nil, err
	}
	sort.SliceStable(in.Gallery, func(i, j int) bool {
		x, y := in.Gallery[i], in.Gallery[j]
		if x.Featured != y.Featured {
			return x.Featured
		}
		return x.Ordering < y.Ordering
	})
	pics := []map[string]string{}
	for _, g := range in.Gallery {
		if strings.HasPrefix(g.URL, modCDN) && len(pics) < 16 {
			if !strings.HasPrefix(g.Raw, modCDN) {
				g.Raw = g.URL
			}
			pics = append(pics, map[string]string{"small": g.URL, "big": g.Raw, "title": g.Title})
		}
	}
	if body := []rune(in.Body); len(body) > 40000 {
		in.Body = string(body[:40000])
	}
	return map[string]any{"title": in.Title, "about": in.Description, "body": in.Body, "icon": in.Icon, "downloads": in.Downloads, "updated": in.Updated, "pics": pics}, nil
}

func modrinthPage(kind, slug string) (string, error) {
	if !slices.Contains([]string{"mod", "shader", "resourcepack", "plugin", "datapack"}, kind) || !slugRe.MatchString(slug) {
		return "", errors.New("Modrinth doesn't have this page.")
	}
	return "https://modrinth.com/" + kind + "/" + url.PathEscape(slug), nil
}

/* ---- ресурс-паки: каждый выбирает сам, без одобрения ---- */

type pack struct {
	ID     string  `json:"id"`
	Slug   string  `json:"slug"`
	Title  string  `json:"title"`
	About  string  `json:"about"`
	Icon   string  `json:"icon"`
	Number string  `json:"number"`
	File   modFile `json:"file"`
}

func packsFile(dir string) string { return filepath.Join(dir, "packs.json") }

func loadPacks(dir string) []pack {
	list := []pack{}
	if data, err := os.ReadFile(packsFile(dir)); err == nil {
		_ = json.Unmarshal(data, &list)
	}
	good := []pack{}
	for _, p := range list {
		if p.File.Dir == "resourcepacks" && goodFile(p.File) {
			good = append(good, p)
		}
	}
	return good
}

func savePacks(dir string, list []pack) error {
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(packsFile(dir), data, 0o644)
}

func goodFile(f modFile) bool {
	return modNameRe.MatchString(f.Name) && strings.HasPrefix(f.URL, modCDN) && len(f.SHA512) == 128 && f.Size > 0
}

// addPack запоминает точный файл пака. Скачается он вместе с модами, перед игрой.
func (a *app) addPack(id string) error {
	if !projRe.MatchString(id) {
		return errors.New("Modrinth doesn't have this page.")
	}
	var p struct {
		Slug, Title, Description string
		Icon                     string `json:"icon_url"`
		Type                     string `json:"project_type"`
	}
	if err := modrinth("/project/"+id, &p); err != nil {
		return err
	}
	var all []struct {
		Number    string    `json:"version_number"`
		Type      string    `json:"version_type"`
		Published time.Time `json:"date_published"`
		Files     []struct {
			Hashes   struct{ SHA512 string }
			URL      string
			Filename string
			Primary  bool
			Size     int64
		}
	}
	if err := modrinth("/project/"+id+"/version?"+url.Values{"game_versions": {`["` + gameVersion(a.kit) + `"]`}}.Encode(), &all); err != nil {
		return err
	}
	if p.Type != "resourcepack" || len(all) == 0 {
		return fmt.Errorf("%s has no version for this Minecraft yet.", p.Title)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if a, b := all[i].Type == "release", all[j].Type == "release"; a != b {
			return a
		}
		return all[i].Published.After(all[j].Published)
	})
	v := all[0]
	if len(v.Files) == 0 {
		return fmt.Errorf("%s has no version for this Minecraft yet.", p.Title)
	}
	f := v.Files[0]
	for _, x := range v.Files {
		if x.Primary {
			f = x
		}
	}
	file := modFile{"resourcepacks", f.Filename, f.URL, f.Hashes.SHA512, f.Size}
	if !goodFile(file) || f.Size > 1<<30 || !strings.HasSuffix(f.Filename, ".zip") {
		return fmt.Errorf("%s has a file LANCamp can't use.", p.Title)
	}
	list := slices.DeleteFunc(loadPacks(a.dir), func(x pack) bool { return x.ID == id })
	return savePacks(a.dir, append(list, pack{id, p.Slug, p.Title, p.Description, p.Icon, v.Number, file}))
}

func (a *app) removePack(id string) error {
	return savePacks(a.dir, slices.DeleteFunc(loadPacks(a.dir), func(x pack) bool { return x.ID == id }))
}

// turnPacks включает новые паки в настройках игры и выключает убранные.
// Остальные строки options.txt и паки, которые человек включил сам, не трогаем.
func turnPacks(root string, want map[string]modFile, on map[string]bool) (map[string]bool, error) {
	file := filepath.Join(root, "options.txt")
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return on, nil // игру ещё ни разу не открывали, включим в следующий раз
	}
	if err != nil {
		return on, err
	}
	next, add := map[string]bool{}, []string{}
	for path, f := range want {
		if f.Dir == "resourcepacks" {
			if !on[path] {
				add = append(add, "file/"+f.Name)
			}
			next[path] = true
		}
	}
	gone := map[string]bool{}
	for path := range on {
		if !next[path] {
			gone["file/"+strings.TrimPrefix(path, "resourcepacks/")] = true
		}
	}
	if len(add) == 0 && len(gone) == 0 {
		return next, nil
	}
	sort.Strings(add)
	lines, found := strings.Split(string(data), "\n"), false
	for i, line := range lines {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "resourcePacks:")
		if !ok {
			continue
		}
		var list []string
		if json.Unmarshal([]byte(value), &list) != nil {
			return on, nil
		}
		found = true
		list = slices.DeleteFunc(list, func(s string) bool { return gone[s] || slices.Contains(add, s) })
		out, _ := json.Marshal(append(list, add...)) // последний в списке - самый верхний
		lines[i] = "resourcePacks:" + string(out)
		if strings.HasSuffix(line, "\r") {
			lines[i] += "\r"
		}
	}
	if !found {
		return on, nil
	}
	if err := os.WriteFile(file+".tmp", []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		return on, err
	}
	return next, os.Rename(file+".tmp", file)
}
