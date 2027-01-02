package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Одобренные моды.
//
// Хозяин одобряет мод, а сервис записывает точные файлы: версию мода и всего,
// что ему нужно, с контрольными суммами. Друзья получают именно их. Вышло
// обновление на Modrinth - ни у кого ничего не меняется, пока хозяин не нажмёт
// "Обновить".

type modFile struct {
	Project string            `json:"project"`
	Title   string            `json:"title"`
	Version string            `json:"version"` // id версии на Modrinth
	Number  string            `json:"number"`  // то же для людей: 0.9.4
	Dir     string            `json:"dir"`     // mods или shaderpacks
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	SHA512  string            `json:"sha512"`
	Size    int64             `json:"size"`
	Needs   []string          `json:"needs"` // без чего не работает
	Pins    map[string]string `json:"pins"`  // нужна строго эта версия соседа
	Bad     []string          `json:"bad"`   // с чем не работает
}

type approvedMod struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
	About string `json:"about"`
	Kind  string `json:"kind"`  // mod или shader
	On    bool   `json:"on"`    // включён сразу у всех
	Group string `json:"group"` // раздел во вкладке: speed, look, sound, handy, other

	// Простая вкладка. Всё это хозяин меняет в админке.
	Name   string `json:"name,omitempty"`   // понятное имя: "Свет от факела в руке"
	Simple bool   `json:"simple,omitempty"` // показывать переключателем в простой вкладке
	Level  int    `json:"level,omitempty"`  // шейдер: 1 слабый, 2 средний, 3 сильный. Первый в списке включается сам
	Pic    string `json:"pic,omitempty"`    // снимок с Modrinth
}

type modList struct {
	Fabric string             `json:"fabric"`
	Mods   []approvedMod      `json:"mods"`
	Files  map[string]modFile `json:"files"` // один проект - одна версия на весь лагерь
	Seed   int                `json:"seed"`  // какой начальный набор уже добавлен
}

type mods struct {
	api, meta string
	game      string // версия Minecraft в сборке
	file      string

	op   sync.Mutex // одна правка за раз: она ходит в интернет
	mu   sync.Mutex
	list modList
}

func newMods(dir, game string) *mods {
	if game == "" {
		game = "26.4.1"
	}
	m := &mods{api: "https://api.modrinth.com/v2", meta: "https://meta.freesmlauncher.org/v1", game: game, file: filepath.Join(dir, "mods.json")}
	if data, err := os.ReadFile(m.file); err == nil {
		if err := json.Unmarshal(data, &m.list); err != nil {
			log.Println("mods.json is broken:", err)
		}
	}
	return m
}

func (m *mods) get() modList { m.mu.Lock(); defer m.mu.Unlock(); return m.list }

func (m *mods) save(l modList) error {
	data, err := json.MarshalIndent(l, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(m.file+".tmp", data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(m.file+".tmp", m.file); err != nil {
		return err
	}
	m.mu.Lock()
	m.list = l
	m.mu.Unlock()
	return nil
}

// starter - с чего начинает новый лагерь. Дальше список живёт в mods.json, и хозяин
// меняет в нём что угодно: этот набор добавляется один раз и больше не навязывается.
var starter = []approvedMod{
	{Slug: "sodium", About: "More FPS.", Group: "speed", On: true},
	{Slug: "ferrite-core", About: "The game uses less memory.", Group: "speed", On: true},
	{Slug: "immediatelyfast", About: "Draws text, maps and creatures faster.", Group: "speed", On: true},
	{Slug: "entityculling", About: "Doesn't draw what is behind a wall.", Group: "speed", On: true},
	{Slug: "dynamic-fps", About: "The computer rests while the game is minimized.", Group: "speed", On: true},
	{Slug: "iris", About: "Shows shaders in the game.", Group: "look"},

	{Slug: "lambdynamiclights", Name: "Light from a torch in your hand", About: "Torches and lava buckets light up everything around you.", Group: "look", On: true, Simple: true},
	{Slug: "visuality", Name: "Sparks and splashes", About: "Crystals sparkle, skeletons drop bones, rain makes rings on water.", Group: "look", Simple: true},
	{Slug: "particle-effects", Name: "Potion effects you can tell apart", About: "Every effect gets its own little particles.", Group: "look", Simple: true},
	{Slug: "fallingleaves", Name: "Falling leaves", About: "Leaves slowly fall from every tree.", Group: "look", Simple: true},
	{Slug: "subtle-effects", Name: "Living details", About: "Fireflies, steam, dust under your feet and much more.", Group: "look", Simple: true},
	{Slug: "wakes", Name: "Waves behind a boat", About: "Boats and swimmers leave real waves.", Group: "look", Simple: true},
	{Slug: "cool-rain", Name: "Loud rain and storms", About: "Rain sounds different on glass, metal and leaves.", Group: "sound", Simple: true},
	{Slug: "continuity", Name: "Seamless glass", About: "Glass blocks join into one big window.", Group: "look", Simple: true},
	{Slug: "distanthorizons", Name: "See very far", About: "Land you have visited stays visible for hundreds of blocks. Needs a good computer.", Group: "look", Simple: true},
	{Slug: "3dskinlayers", Name: "3D skins", About: "Hair, hoods and sleeves of a skin get real volume.", Group: "motion", Simple: true},
	{Slug: "first-person-model", Name: "See your own body", About: "Look down and you see your legs and arms.", Group: "motion", Simple: true},
	{Slug: "cameraoverhaul", Name: "Lively camera", About: "The camera leans when you run, turn and fly.", Group: "motion", Simple: true},
	{Slug: "not-enough-animations", Name: "Lively movements", About: "You see how others eat, look at a map or climb a ladder.", Group: "motion", Simple: true},
	{Slug: "smooth-swapping", Name: "Items glide", About: "Things fly smoothly between slots in the inventory.", Group: "motion", Simple: true},
	{Slug: "chat-animation", Name: "Smooth chat", About: "New messages slide in softly.", Group: "motion", Simple: true},
	{Slug: "sound-physics-remastered", Name: "Echo and muffled walls", About: "Echo in caves, quiet sounds from behind a wall.", Group: "sound", Simple: true},
	{Slug: "ambientsounds", Name: "Sounds of nature", About: "Birds in the forest, wind in the mountains, crickets at night.", Group: "sound", Simple: true},
	{Slug: "presence-footsteps", Name: "Different footsteps", About: "Steps sound different on grass, stone and wood.", Group: "sound", Simple: true},
	{Slug: "sound", Name: "Sounds for everything", About: "Inventory, chat and items get quiet pleasant sounds.", Group: "sound", Simple: true},
	{Slug: "mouse-tweaks", Name: "Quick mouse in chests", About: "Hold a button and drag to move many things at once.", Group: "handy", On: true, Simple: true},
	{Slug: "appleskin", Name: "How filling the food is", About: "Shows how much hunger the food takes away.", Group: "handy", On: true, Simple: true},
	{Slug: "inventory-profiles-next", Name: "Sort chests", About: "One button puts a chest or your inventory in order.", Group: "handy", Simple: true},
	{Slug: "shulkerboxtooltip", Name: "Look inside a shulker box", About: "Point at it and hold Shift to see what is inside.", Group: "handy", Simple: true},
	{Slug: "jade", Name: "What am I looking at", About: "A hint at the top: what block or creature is in front of you.", Group: "handy", Simple: true},
	{Slug: "zoomify", Name: "Zoom", About: "Hold C to look far away.", Group: "handy", Simple: true},
	{Slug: "jei", Name: "All recipes", About: "A list of every item and how to craft it.", Group: "handy", Simple: true},
	{Slug: "chat-heads", Name: "Faces in chat", About: "A friend's face next to each message.", Group: "handy", Simple: true},
	{Slug: "status-effect-bars", Name: "Time left on potions", About: "A small bar shows when an effect ends.", Group: "handy", Simple: true},
	{Slug: "betterf3", Name: "Clear F3 screen", About: "The technical screen becomes short and readable.", Group: "handy", Simple: true},
	{Slug: "litematica", Name: "Building plans", About: "Shows a ghost of a building, so you can copy it block by block.", Group: "handy", Simple: true},
	{Slug: "flashback", Name: "Record the game", About: "Record a game, then fly around it with a camera and make a video.", Group: "handy", Simple: true},
	{Slug: "xaeros-minimap", Name: "Xaero", About: "The lightest one, with friends and marks.", Group: "map", Simple: true},
	{Slug: "journeymap", Name: "JourneyMap", About: "Detailed, with a big map on J.", Group: "map", Simple: true},
	{Slug: "voxelmap-updated", Name: "VoxelMap", About: "A simple classic one.", Group: "map", Simple: true},
	{Slug: "xaeros-world-map", Name: "Big map", About: "Opens the whole explored world on M. Goes well with Xaero.", Group: "map", Simple: true},

	{Slug: "mellow", About: "Soft, like a drawing.", Level: 1},
	{Slug: "makeup-ultra-fast-shaders", About: "Simple and quick.", Level: 1},
	{Slug: "bsl-shaders", About: "Warm and bright.", Level: 2},
	{Slug: "sildurs-vibrant-shaders", About: "Rich colors.", Level: 2},
	{Slug: "complementary-unbound", About: "Closer to real life.", Level: 3},
	{Slug: "solas-shader", About: "Like a fairy tale, with colored light from blocks.", Level: 3},
}

const starterVersion = 2 // 1 - первые три мода, до простой вкладки

// first один раз добавляет начальный набор. Что хозяин уже настроил, остаётся как было.
func (m *mods) first() {
	for m.get().Seed < starterVersion {
		err := func() error {
			m.op.Lock()
			defer m.op.Unlock()
			l := m.get()
			l.Mods = slices.Clone(l.Mods)
			for _, b := range starter {
				at := slices.IndexFunc(l.Mods, func(a approvedMod) bool { return a.Slug == b.Slug })
				if at < 0 {
					next, err := m.approve(l, b.Slug)
					var ue userError
					if errors.As(err, &ue) { // нет под нашу версию игры или не уживается с остальными
						log.Printf("mod %s: %v", b.Slug, err)
						continue
					}
					if err != nil {
						return err
					}
					l = next
					at = slices.IndexFunc(l.Mods, func(a approvedMod) bool { return a.Slug == b.Slug })
					if at < 0 {
						continue
					}
					l.Mods[at].About, l.Mods[at].On = b.About, b.On
				} else if b.Slug == "iris" && l.Mods[at].About == "Lets you turn on shaders in the video settings." {
					l.Mods[at].About = b.About
				}
				a := &l.Mods[at]
				a.Name, a.Simple, a.Level = b.Name, b.Simple, b.Level
				if b.Group != "" {
					a.Group = b.Group
				}
			}
			l.Seed = starterVersion
			return m.save(l)
		}()
		if err == nil {
			log.Printf("mods: %d approved to start with", len(m.get().Mods))
			return
		}
		log.Println("mods:", err)
		time.Sleep(10 * time.Minute)
	}
}

func (m *mods) fetch(link string, out any) error {
	req, err := http.NewRequest("GET", link, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "oism1774/LANCamp (lancamp.khandev.xyz)") // Modrinth просит представляться
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return userError{text: "Modrinth doesn't have this mod."}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", req.URL.Host, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out)
}

type modVersion struct {
	ID            string   `json:"id"`
	ProjectID     string   `json:"project_id"`
	VersionNumber string   `json:"version_number"`
	VersionType   string   `json:"version_type"`
	Published     string   `json:"date_published"`
	GameVersions  []string `json:"game_versions"`
	Loaders       []string `json:"loaders"`
	Dependencies  []struct {
		ProjectID string `json:"project_id"`
		VersionID string `json:"version_id"`
		Type      string `json:"dependency_type"`
	} `json:"dependencies"`
	Files []struct {
		Hashes   struct{ SHA512 string } `json:"hashes"`
		URL      string                  `json:"url"`
		Filename string                  `json:"filename"`
		Primary  bool                    `json:"primary"`
		Size     int64                   `json:"size"`
	} `json:"files"`
}

type modProject struct {
	ID          string   `json:"id"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Type        string   `json:"project_type"`
	Categories  []string `json:"categories"`
	Loaders     []string `json:"loaders"`
	Gallery     []struct {
		URL      string `json:"url"`
		Featured bool   `json:"featured"`
	} `json:"gallery"`
}

// picture - снимок для карточки: главный из галереи, а если его нет, первый.
func (p modProject) picture() string {
	pic := ""
	for _, g := range p.Gallery {
		if strings.HasPrefix(g.URL, "https://cdn.modrinth.com/") && len(g.URL) < 500 && (pic == "" || g.Featured) {
			pic = g.URL
			if g.Featured {
				break
			}
		}
	}
	return pic
}

var groups = []string{"speed", "look", "motion", "sound", "handy", "map", "other"}

// groupOf угадывает раздел по категориям Modrinth. Хозяин может поменять его сам.
func groupOf(p modProject) string {
	is := func(names ...string) bool {
		for _, n := range names {
			if has(p.Categories, n) {
				return true
			}
		}
		return false
	}
	switch {
	case p.Type == "shader" || p.Slug == "iris" || is("decoration"):
		return "look"
	case p.Slug == "sodium" || p.Slug == "ferrite-core" || is("optimization"):
		return "speed"
	case is("utility", "management", "storage", "social", "transportation"):
		return "handy"
	}
	return "other"
}

var (
	projectRe  = regexp.MustCompile(`^[A-Za-z0-9_!@$()` + "`" + `.+,"\-']{2,64}$`)
	fileNameRe = regexp.MustCompile(`^[^/\\:*?"<>|\x00-\x1f]{1,150}\.(jar|zip)$`)
	sha512Re   = regexp.MustCompile(`^[0-9a-f]{128}$`)
)

func has(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// approve добавляет мод или обновляет его до последней версии. Возвращает новый
// список, старый не трогает: не сошлось - ничего не поменялось.
func (m *mods) approve(old modList, id string) (modList, error) {
	l := modList{Seed: old.Seed, Fabric: old.Fabric, Mods: append([]approvedMod{}, old.Mods...), Files: map[string]modFile{}}
	for k, v := range old.Files {
		l.Files[k] = v
	}
	fabric, err := m.newestFabric()
	if err != nil {
		return old, err
	}
	l.Fabric = fabric
	p, err := m.project(id)
	if err != nil {
		return old, err
	}
	if err := m.resolve(&l, p, "", map[string]bool{}); err != nil {
		return old, err
	}
	found := false
	for i := range l.Mods {
		if l.Mods[i].ID == p.ID {
			l.Mods[i].Title, l.Mods[i].Slug, l.Mods[i].Pic, found = p.Title, p.Slug, p.picture(), true
		}
	}
	if !found {
		kind := "mod"
		if p.Type == "shader" {
			kind = "shader"
		}
		l.Mods = append(l.Mods, approvedMod{ID: p.ID, Slug: p.Slug, Title: p.Title, About: p.Description, Kind: kind, Group: groupOf(p), Pic: p.picture()})
	}
	l.prune()
	if err := l.check(); err != nil {
		return old, err
	}
	return l, nil
}

func (m *mods) project(id string) (modProject, error) {
	var p modProject
	if !projectRe.MatchString(id) {
		return p, userError{text: "Modrinth doesn't have this mod."}
	}
	if err := m.fetch(m.api+"/project/"+url.PathEscape(id), &p); err != nil {
		return p, err
	}
	if p.ID == "" || (p.Type != "mod" && p.Type != "shader") {
		return p, userError{text: p.Title + " is not a mod or a shader."}
	}
	return p, nil
}

// resolve находит файл проекта и всё, что ему нужно.
func (m *mods) resolve(l *modList, p modProject, version string, seen map[string]bool) error {
	if seen[p.ID] {
		return nil
	}
	seen[p.ID] = true
	loader, dir := "fabric", "mods"
	if p.Type == "shader" {
		loader, dir = "iris", "shaderpacks"
	}
	var v modVersion
	if version != "" {
		if err := m.fetch(m.api+"/version/"+url.PathEscape(version), &v); err != nil {
			return err
		}
		if v.ProjectID != p.ID || !has(v.GameVersions, m.game) {
			return userError{text: p.Title + " has no version for Minecraft " + m.game + " yet."}
		}
	} else {
		var all []modVersion
		q := url.Values{"loaders": {`["` + loader + `"]`}, "game_versions": {`["` + m.game + `"]`}}
		if err := m.fetch(m.api+"/project/"+url.PathEscape(p.ID)+"/version?"+q.Encode(), &all); err != nil {
			return err
		}
		// Сначала готовые версии, потом бета, внутри - самые новые.
		rank := map[string]int{"release": 0, "beta": 1}
		sort.SliceStable(all, func(i, j int) bool {
			a, ok := rank[all[i].VersionType]
			if !ok {
				a = 2
			}
			b, ok := rank[all[j].VersionType]
			if !ok {
				b = 2
			}
			if a != b {
				return a < b
			}
			return all[i].Published > all[j].Published
		})
		if len(all) == 0 {
			return userError{text: p.Title + " has no version for Minecraft " + m.game + " yet."}
		}
		v = all[0]
	}

	f := modFile{Project: p.ID, Title: p.Title, Version: v.ID, Number: v.VersionNumber, Dir: dir, Needs: []string{}, Pins: map[string]string{}, Bad: []string{}}
	for i, file := range v.Files {
		if file.Primary || (i == 0 && f.Name == "") {
			f.Name, f.URL, f.SHA512, f.Size = file.Filename, file.URL, file.Hashes.SHA512, file.Size
		}
	}
	if !fileNameRe.MatchString(f.Name) || !strings.HasPrefix(f.URL, "https://cdn.modrinth.com/") || !sha512Re.MatchString(f.SHA512) || f.Size < 1 || f.Size > 300<<20 {
		return userError{text: p.Title + " has a file LANCamp can't use."}
	}

	need := func(id, version string) error {
		dep, err := m.project(id)
		if err != nil {
			return err
		}
		if dep.Type == "mod" && len(dep.Loaders) > 0 && !has(dep.Loaders, "fabric") {
			return nil // файл сразу для нескольких загрузчиков, и это нужно не нам
		}
		if !has(f.Needs, dep.ID) {
			f.Needs = append(f.Needs, dep.ID)
		}
		if version != "" {
			f.Pins[dep.ID] = version
		}
		if have, ok := l.Files[dep.ID]; ok && (version == "" || have.Version == version) {
			return nil // уже есть подходящая
		}
		return m.resolve(l, dep, version, seen)
	}
	l.Files[p.ID] = f // до зависимостей: они могут ссылаться по кругу
	for _, d := range v.Dependencies {
		id := d.ProjectID
		if id == "" && d.VersionID != "" && d.Type == "required" {
			var dv modVersion
			if err := m.fetch(m.api+"/version/"+url.PathEscape(d.VersionID), &dv); err != nil {
				return err
			}
			id = dv.ProjectID
		}
		switch {
		case id == "":
		case d.Type == "required":
			if err := need(id, d.VersionID); err != nil {
				return err
			}
		case d.Type == "incompatible" && d.VersionID == "":
			f.Bad = append(f.Bad, id)
		}
	}
	if p.Type == "shader" { // шейдеры показывает Iris
		if err := need("iris", ""); err != nil {
			return err
		}
	}
	l.Files[p.ID] = f
	return nil
}

// closure - файлы мода вместе со всем, что ему нужно.
func (l modList) closure(id string, out map[string]bool) {
	f, ok := l.Files[id]
	if !ok || out[id] {
		return
	}
	out[id] = true
	for _, n := range f.Needs {
		l.closure(n, out)
	}
}

func (l modList) prune() {
	used := map[string]bool{}
	for _, m := range l.Mods {
		l.closure(m.ID, used)
	}
	for id := range l.Files {
		if !used[id] {
			delete(l.Files, id)
		}
	}
}

// check: любые моды из списка должны уживаться, потому что друзья включают их как хотят.
func (l modList) check() error {
	for _, f := range l.Files {
		for id, version := range f.Pins {
			if l.Files[id].Version != version {
				return userError{text: f.Title + " needs another version of " + l.Files[id].Title + ". Update " + f.Title + " first or remove it."}
			}
		}
		for _, id := range f.Bad {
			if other, ok := l.Files[id]; ok {
				return userError{text: f.Title + " and " + other.Title + " don't work together."}
			}
		}
	}
	return nil
}

// newestFabric берём из каталога лаунчера: ставить загрузчик будет он.
func (m *mods) newestFabric() (string, error) {
	var in struct {
		Versions []struct {
			Version     string
			ReleaseTime string
			Recommended bool
		}
	}
	if err := m.fetch(m.meta+"/net.fabricmc.fabric-loader/index.json", &in); err != nil {
		return "", err
	}
	best := -1
	for i, v := range in.Versions {
		if !regexp.MustCompile(`^[0-9]+(\.[0-9]+)+$`).MatchString(v.Version) {
			continue
		}
		if best < 0 || v.ReleaseTime > in.Versions[best].ReleaseTime {
			best = i
		}
	}
	if best < 0 {
		return "", errors.New("no fabric loader in the launcher's catalog")
	}
	return in.Versions[best].Version, nil
}

type sentFile struct {
	Dir    string `json:"dir"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA512 string `json:"sha512"`
	Size   int64  `json:"size"`
}

type sentMod struct {
	approvedMod
	Number string     `json:"number"`
	Files  []sentFile `json:"files"`
}

func (m *mods) answer() map[string]any {
	l := m.get()
	out := []sentMod{}
	for _, a := range l.Mods {
		ids := map[string]bool{}
		l.closure(a.ID, ids)
		if a.Group == "" { // одобрен до того, как появились разделы
			a.Group = groupOf(modProject{Slug: a.Slug, Type: a.Kind})
		}
		s := sentMod{approvedMod: a, Number: l.Files[a.ID].Number, Files: []sentFile{}}
		for id := range ids {
			f := l.Files[id]
			s.Files = append(s.Files, sentFile{f.Dir, f.Name, f.URL, f.SHA512, f.Size})
		}
		sort.Slice(s.Files, func(i, j int) bool { return s.Files[i].Name < s.Files[j].Name })
		out = append(out, s)
	}
	return map[string]any{"game": m.game, "fabric": l.Fabric, "mods": out}
}

func sendJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *server) getMods(w http.ResponseWriter, _ *http.Request) {
	sendJSON(w, http.StatusOK, s.mods.answer())
}

// searchMods ищет на Modrinth только то, что подходит нашей сборке.
func (s *server) searchMods(w http.ResponseWriter, r *http.Request, _ string) {
	q := r.URL.Query()
	facets := `["versions:` + s.mods.game + `"],["project_type:mod"],["categories:fabric"],["client_side:required","client_side:optional"]`
	if q.Get("kind") == "shader" {
		facets = `["versions:` + s.mods.game + `"],["project_type:shader"],["categories:iris"]`
	}
	var in struct {
		Hits []struct {
			ID          string `json:"project_id"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Downloads   int64  `json:"downloads"`
		} `json:"hits"`
	}
	query := q.Get("q")
	if len(query) > 200 {
		query = query[:200]
	}
	if err := s.mods.fetch(s.mods.api+"/search?"+url.Values{"query": {query}, "limit": {"12"}, "facets": {"[" + facets + "]"}}.Encode(), &in); err != nil {
		log.Println("mod search:", err)
		sendJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "Modrinth isn't answering. Try again later."})
		return
	}
	hits := []map[string]any{}
	for _, h := range in.Hits {
		hits = append(hits, map[string]any{"id": h.ID, "title": h.Title, "about": h.Description, "downloads": h.Downloads})
	}
	sendJSON(w, http.StatusOK, map[string]any{"hits": hits})
}

// short - текст от хозяина одной строкой и не длиннее n букв.
func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n]))
	}
	return s
}

// changeMods: одобрить (или обновить), убрать, поменять описание и "включён сразу".
func (s *server) changeMods(w http.ResponseWriter, r *http.Request, who string) {
	var in struct {
		Op, ID string
		On     *bool
		Simple *bool
		Name   *string
		About  *string
		Level  *int
		First  bool // шейдер включается первым в своей силе
		Group  string
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	m := s.mods
	m.op.Lock()
	defer m.op.Unlock()
	l := m.get()
	var err error
	switch in.Op {
	case "approve":
		l, err = m.approve(l, in.ID)
	case "remove", "set":
		if in.Op == "remove" && s.camp != nil {
			if err = s.camp.needed(in.ID); err != nil {
				break
			}
		}
		next := modList{Seed: l.Seed, Fabric: l.Fabric, Files: map[string]modFile{}}
		for k, v := range l.Files {
			next.Files[k] = v
		}
		for _, a := range l.Mods {
			if a.ID == in.ID && in.Op == "remove" {
				continue
			}
			if a.ID == in.ID && in.On != nil {
				a.On = *in.On
			}
			if a.ID == in.ID && has(groups, in.Group) {
				a.Group = in.Group
			}
			if a.ID == in.ID && in.About != nil {
				a.About = short(*in.About, 200)
			}
			if a.ID == in.ID && in.Name != nil {
				a.Name = short(*in.Name, 60)
			}
			if a.ID == in.ID && in.Simple != nil {
				a.Simple = *in.Simple && a.Kind != "shader"
			}
			if a.ID == in.ID && in.Level != nil && *in.Level >= 0 && *in.Level <= 3 && a.Kind == "shader" {
				a.Level = *in.Level
			}
			if a.ID == in.ID && in.First {
				next.Mods = append([]approvedMod{a}, next.Mods...)
				continue
			}
			next.Mods = append(next.Mods, a)
		}
		next.prune()
		l = next
	default:
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var ue userError
	if err != nil && !errors.As(err, &ue) {
		log.Println("mods:", err)
		ue.text = "Modrinth isn't answering. Try again later."
	}
	if err == nil {
		if err = m.save(l); err != nil {
			log.Println("save mods:", err)
			http.Error(w, "mods", http.StatusInternalServerError)
			return
		}
		log.Printf("%s: mods %s %s", who, in.Op, in.ID)
		sendJSON(w, http.StatusOK, m.answer())
		return
	}
	sendJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": ue.text})
}
