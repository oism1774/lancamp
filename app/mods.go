package main

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Моды из одобренного списка.
//
// Список с точными файлами даёт lancamp-link, сами файлы качаем с Modrinth.
// Перед каждым запуском игры приводим папку к выбору человека: недостающее
// докачиваем, выключенное убираем. Трогаем только те файлы, что положили сами.

type mod struct {
	ID     string    `json:"id"`
	Slug   string    `json:"slug"` // имя в адресе на Modrinth
	Title  string    `json:"title"`
	About  string    `json:"about"`
	Kind   string    `json:"kind"`
	Group  string    `json:"group"`
	Number string    `json:"number"`
	On     bool      `json:"on"`
	Name   string    `json:"name"`   // понятное имя для простой вкладки
	Simple bool      `json:"simple"` // показывать в простой вкладке
	Level  int       `json:"level"`  // сила шейдера 1-3
	Pic    string    `json:"pic"`
	Files  []modFile `json:"files"`
}

type modFile struct {
	Dir    string `json:"dir"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA512 string `json:"sha512"`
	Size   int64  `json:"size"`
}

type modList struct {
	Game   string `json:"game"`
	Fabric string `json:"fabric"`
	Mods   []mod  `json:"mods"`
}

// modState - что положили мы сами: путь внутри папки игры -> контрольная сумма.
type modState struct {
	Files  map[string]string `json:"files"`
	Fabric bool              `json:"fabric"`
	Packs  map[string]bool   `json:"packs,omitempty"`  // ресурс-паки, которые мы уже включили в настройках игры
	Shader bool              `json:"shader,omitempty"` // шейдеры в Iris включили мы
}

const fabricUID = "net.fabricmc.fabric-loader"

var (
	modCDN    = "https://cdn.modrinth.com/"
	modNameRe = regexp.MustCompile(`^[^/\\:*?"<>|\x00-\x1f]{1,150}\.(jar|zip)$`)
	versionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)+$`)
	modClient = &http.Client{Timeout: 10 * time.Minute}
)

func modsCache(dir string) string { return filepath.Join(dir, "mods.json") }
func modsState(dir string) string { return filepath.Join(dir, "mods-installed.json") }

func parseMods(data []byte) (modList, bool) {
	var l modList
	if json.Unmarshal(data, &l) != nil || l.Mods == nil {
		return l, false
	}
	for _, m := range l.Mods {
		for _, f := range m.Files {
			if (f.Dir != "mods" && f.Dir != "shaderpacks") || !modNameRe.MatchString(f.Name) || !strings.HasPrefix(f.URL, modCDN) || len(f.SHA512) != 128 {
				return l, false
			}
		}
	}
	return l, true
}

// loadMods спрашивает список. Нет связи - берём прошлый.
func loadMods(dir string) (modList, bool) {
	c := &http.Client{Timeout: 5 * time.Second}
	if resp, err := c.Get(linkURL + "/mods"); err == nil {
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err == nil && resp.StatusCode == http.StatusOK {
			if l, ok := parseMods(data); ok {
				_ = os.WriteFile(modsCache(dir), data, 0o644)
				return l, true
			}
		}
	}
	if data, err := os.ReadFile(modsCache(dir)); err == nil {
		return parseMods(data)
	}
	return modList{}, false
}

func (s settings) wants(m mod) bool {
	if on, chosen := s.Mods[m.ID]; chosen {
		return on
	}
	return m.On
}

// shader - какой шейдер выбран и включены ли шейдеры. Пока человек не выбрал сам,
// берём первый шейдер той силы, которую потянет видеокарта.
func (s settings) shader(list modList, card int) (id string, on bool) {
	var all []mod
	for _, m := range list.Mods {
		if m.Kind == "shader" {
			all = append(all, m)
		}
	}
	if s.Shaders != nil {
		on = *s.Shaders
	} else {
		for _, m := range all { // до простой вкладки шейдеры включали по одному
			if s.Mods[m.ID] {
				return m.ID, true
			}
		}
	}
	for _, m := range all {
		if m.ID == s.Shader {
			return m.ID, on
		}
	}
	level := s.Level
	if level == 0 {
		level = card
	}
	for _, l := range []int{level, level - 1, level - 2, level + 1, level + 2} {
		for _, m := range all {
			if l > 0 && m.Level == l {
				return m.ID, on
			}
		}
	}
	return "", false
}

// cardLevel - шейдеры какой силы потянет видеокарта. mb - её собственная память, 0 - неизвестно.
func cardLevel(name string, mb int) int {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "intel") && !strings.Contains(n, "arc"):
		return 1
	case mb >= 10000:
		return 3
	case mb >= 3000 || mb == 0 && (strings.Contains(n, "rtx") || strings.Contains(n, "gtx")):
		return 2
	}
	return 1
}

// turnShader говорит Iris, какой шейдер показывать: пустое имя - выключить.
// Остальные строки настроек Iris не трогаем.
func turnShader(root, name string) error {
	file := filepath.Join(root, "config", "iris.properties")
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	set := map[string]string{"enableShaders": strconv.FormatBool(name != "")}
	if name != "" {
		var v strings.Builder // формат .properties: всё, кроме латиницы, через \uXXXX
		for _, c := range utf16.Encode([]rune(name)) {
			if c < 0x80 {
				v.WriteByte(byte(c))
			} else {
				fmt.Fprintf(&v, `\u%04x`, c)
			}
		}
		set["shaderPack"] = v.String()
	}
	var lines []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		key, _, _ := strings.Cut(line, "=")
		if _, ours := set[strings.TrimSpace(key)]; !ours && line != "" {
			lines = append(lines, line)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(set)) {
		lines = append(lines, key+"="+set[key])
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// firstOptions кладёт хорошие настройки тому, кто открывает игру впервые. Дальше
// файл принадлежит игре и человеку: если он уже есть, не трогаем.
func firstOptions(root, lang string, card int) error {
	file := filepath.Join(root, "options.txt")
	if _, err := os.Stat(file); err == nil {
		return nil
	}
	if lang == "en" {
		lang = "en_us"
	} else {
		lang = "ru_ru"
	}
	far := map[int]int{1: 8, 2: 12, 3: 16}[card]
	text := strings.Join([]string{
		"lang:" + lang,
		"renderDistance:" + strconv.Itoa(far),
		"simulationDistance:" + strconv.Itoa(min(far, 10)),
		"guiScale:3",                  // сам Minecraft на обычном экране берёт 4, это крупно
		"soundCategory_music:0.4",     // музыка не глушит голоса друзей
		"tutorialStep:none",           // без подсказок, как ходить
		"skipMultiplayerWarning:true", // без предупреждения о чужих серверах
		sharedScreen,                  // полный экран без моргания
		"onboardAccessibility:false",  // без экрана спецвозможностей при первом запуске
	}, "\n") + "\n"
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(text), 0o644)
}

// sharedScreen: по умолчанию игра на полном экране забирает монитор себе, и он гаснет
// на секунду от каждого Alt+Tab, снимка экрана или ползунка яркости.
const sharedScreen = "exclusiveFullscreen:false"

// shareScreen один раз выключает это тем, у кого настройки уже были. Включит человек
// обратно в игре - больше не трогаем.
func shareScreen(dir, root string) error {
	// Sodium при первом запуске на компьютере сам включает такой экран, поэтому ждём, пока он отработает.
	if _, err := os.Stat(filepath.Join(root, "config", "sodium-fingerprint.json")); err != nil {
		return nil
	}
	mark := filepath.Join(dir, "screen-shared")
	if _, err := os.Stat(mark); err == nil {
		return nil
	}
	file := filepath.Join(root, "options.txt")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if strings.Contains(string(data), sharedScreen) {
		return os.WriteFile(mark, nil, 0o644)
	}
	out := strings.Replace(string(data), "exclusiveFullscreen:true", sharedScreen, 1)
	if out == string(data) {
		return nil // игра ещё не записала эту строку, вернёмся к ней в следующий раз
	}
	if err := os.WriteFile(file+".tmp", []byte(out), 0o644); err != nil {
		return err
	}
	if err := os.Rename(file+".tmp", file); err != nil {
		return err
	}
	return os.WriteFile(mark, nil, 0o644)
}

// ownSounds - звуки, которые играют на самом игроке. Игра создаёт их без места, в начале
// координат, и Sound Physics один раз считает, как глухо они слышны оттуда. Ветер за
// элитрами так и остаётся неслышным весь полёт, поэтому эти звуки он не трогает.
var ownSounds = []string{"item.elytra.flying", "entity.minecart.inside", "entity.minecart.inside.underwater", "entity.happy_ghast.riding", "entity.nautilus.riding", "entity.zombie_nautilus.riding"}

func freeSounds(root string) error {
	if jars, _ := filepath.Glob(filepath.Join(root, "mods", "sound-physics-remastered*.jar")); len(jars) == 0 {
		return nil
	}
	file := filepath.Join(root, "config", "sound_physics_remastered", "sound_rates.properties")
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out := string(data)
	for _, s := range ownSounds {
		key := `minecraft\:` + s + "="
		if !strings.Contains(out, key) {
			out += key + "0\n" // остальные мод допишет сам
			continue
		}
		out = strings.ReplaceAll(strings.ReplaceAll(out, key+"-1\r\n", key+"0\r\n"), key+"-1\n", key+"0\n")
	}
	if out == string(data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", []byte(out), 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// gameRoot - папка игры. Выбираем её так же, как лаунчер.
func gameRoot(kit string) string {
	inst := filepath.Join(kit, "instances", defaultInstance)
	plain, dot := filepath.Join(inst, "minecraft"), filepath.Join(inst, ".minecraft")
	if _, err := os.Stat(plain); err != nil {
		if _, err := os.Stat(dot); err == nil {
			return dot
		}
	}
	return plain
}

func packFile(kit string) string {
	return filepath.Join(kit, "instances", defaultInstance, "mmc-pack.json")
}

// gameVersion - версия Minecraft, которая записана в сборке.
func gameVersion(kit string) string {
	data, err := os.ReadFile(packFile(kit))
	if err != nil {
		return ""
	}
	var p struct {
		Components []struct{ UID, Version string }
	}
	_ = json.Unmarshal(data, &p)
	for _, c := range p.Components {
		if c.UID == "net.minecraft" {
			return c.Version
		}
	}
	return ""
}

// applyMods приводит папку игры к выбору человека. Не вышло - всё остаётся как
// было: играть с прошлыми модами лучше, чем с половиной новых.
//
// must - обязательные моды мира, выбор человека для них не важен. bare - запуск
// без них, один раз.
func (a *app) applyMods(must map[string]bool, bare bool) error {
	running := launcherRunning(a.kit)
	if running && len(must) == 0 {
		return nil // файлы заняты, сделаем при следующем запуске
	}
	list, ok := loadMods(a.dir)
	if !ok {
		return nil
	}
	if running { // менять нельзя, но если всё уже как надо, пускаем
		for _, m := range list.Mods {
			for _, f := range m.Files {
				if must[m.ID] && list.Game == gameVersion(a.kit) && fileThere(gameRoot(a.kit), f) == bare {
					return errCloseGame
				}
			}
		}
		return nil
	}
	var st modState
	if data, err := os.ReadFile(modsState(a.dir)); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	if st.Files == nil {
		st.Files = map[string]string{}
	}

	want, light := map[string]modFile{}, ""                                    // light - файл включённого шейдера
	if list.Game == gameVersion(a.kit) && versionRe.MatchString(list.Fabric) { // под другую версию игры эти моды не годятся
		s := loadSettings(a.dir)
		_, card := videoCard()
		shader, on := s.shader(list, card)
		for _, m := range list.Mods {
			mine := s.wants(m)
			if m.Kind == "shader" {
				mine = on && m.ID == shader
			}
			if mine && m.Kind == "shader" {
				for _, f := range m.Files {
					if f.Dir == "shaderpacks" {
						light = f.Name
					}
				}
			}
			if must[m.ID] && !bare || !must[m.ID] && mine {
				for _, f := range m.Files {
					want[f.Dir+"/"+f.Name] = f
				}
			}
		}
	}

	for _, p := range loadPacks(a.dir) {
		want[p.File.Dir+"/"+p.File.Name] = p.File
	}

	root, staging := gameRoot(a.kit), filepath.Join(a.dir, "mods.new")
	defer os.RemoveAll(staging)
	os.RemoveAll(staging)
	var missing []string
	var done, total int64
	for path, f := range want {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil || info.Size() != f.Size || st.Files[path] != f.SHA512 {
			missing = append(missing, path)
			total += f.Size
		}
	}
	for _, path := range missing {
		err := fetchMod(want[path], filepath.Join(staging, filepath.FromSlash(path)), func(n int64) {
			done += n
			a.show(view{Screen: "progress", Title: "Adding mods and packs", Text: "Downloading", Done: done, Total: total, Bytes: true})
		})
		if err != nil {
			return err
		}
	}

	// Всё скачано. Сначала записываем, за что отвечаем, потом меняем файлы:
	// если программу закроют посередине, следующий запуск доделает.
	next := modState{Files: map[string]string{}, Fabric: st.Fabric, Packs: st.Packs, Shader: st.Shader}
	for path, sum := range st.Files {
		if f, ok := want[path]; !ok || f.SHA512 != sum {
			next.Files[path] = "" // убрать или заменить
		} else {
			next.Files[path] = sum
		}
	}
	for _, path := range missing {
		next.Files[path] = ""
	}
	if err := saveModState(a.dir, next); err != nil {
		return err
	}
	for path := range next.Files {
		if !filepath.IsLocal(filepath.FromSlash(path)) {
			delete(next.Files, path)
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(path))
		f, wanted := want[path]
		if next.Files[path] != "" {
			continue
		}
		if !wanted {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			delete(next.Files, path)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(staging, filepath.FromSlash(path)), p); err != nil {
			return err
		}
		next.Files[path] = f.SHA512
	}

	if light != "" || next.Shader { // выключаем только то, что включали сами
		if err := turnShader(root, light); err != nil {
			return err
		}
		next.Shader = light != ""
	}
	if on, err := turnPacks(root, want, next.Packs); err == nil {
		next.Packs = on
	}

	// Fabric нужен, пока есть хоть один мод: наш или тот, что человек положил сам.
	need := false
	if jars, _ := filepath.Glob(filepath.Join(root, "mods", "*.jar")); len(jars) > 0 {
		need = true
	}
	if data, err := os.ReadFile(packFile(a.kit)); err == nil && (len(want) > 0 || next.Fabric) {
		out, ours, err := setFabric(data, list.Fabric, need, next.Fabric)
		if err != nil {
			return err
		}
		next.Fabric = ours
		if !bytes.Equal(out, data) {
			if err := os.WriteFile(packFile(a.kit)+".tmp", out, 0o644); err != nil {
				return err
			}
			if err := os.Rename(packFile(a.kit)+".tmp", packFile(a.kit)); err != nil {
				return err
			}
		}
	}
	return saveModState(a.dir, next)
}

func fileThere(root string, f modFile) bool {
	info, err := os.Stat(filepath.Join(root, f.Dir, f.Name))
	return err == nil && info.Size() == f.Size
}

func saveModState(dir string, s modState) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(modsState(dir), data, 0o644)
}

func fetchMod(f modFile, to string, progress func(int64)) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	resp, err := modClient.Get(f.URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", f.Name, resp.StatusCode)
	}
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	defer out.Close()
	sum := sha512.New()
	body := io.LimitReader(resp.Body, f.Size+1)
	buf := make([]byte, 256<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			sum.Write(buf[:n])
			if _, err := out.Write(buf[:n]); err != nil {
				return err
			}
			progress(int64(n))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if hex.EncodeToString(sum.Sum(nil)) != f.SHA512 {
		return fmt.Errorf("%s: wrong checksum", f.Name)
	}
	return out.Close()
}

// setFabric вписывает загрузчик Fabric в сборку или убирает его. Скачает его
// сам лаунчер при запуске. Fabric, который поставили не мы, не трогаем.
func setFabric(data []byte, version string, need, ours bool) ([]byte, bool, error) {
	var pack map[string]any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&pack); err != nil {
		return nil, ours, err
	}
	list, _ := pack["components"].([]any)
	at := -1
	for i, c := range list {
		if m, ok := c.(map[string]any); ok && m["uid"] == fabricUID {
			at = i
		}
	}
	switch {
	case need && at < 0:
		list, ours = append(list, map[string]any{"uid": fabricUID, "version": version}), true
	case need && ours && versionRe.MatchString(version) && list[at].(map[string]any)["version"] != version:
		list[at] = map[string]any{"uid": fabricUID, "version": version}
	case !need && ours:
		kept := []any{}
		for _, c := range list {
			m, _ := c.(map[string]any)
			if m["uid"] == fabricUID || (m["uid"] == "net.fabricmc.intermediary" && m["dependencyOnly"] == true) {
				continue
			}
			kept = append(kept, c)
		}
		list, ours = kept, false
	default:
		return data, ours && at >= 0, nil
	}
	pack["components"] = list
	out, err := json.MarshalIndent(pack, "", "    ")
	return out, ours, err
}

// modsPage - то, что показывает вкладка "Моды".
func (a *app) modsPage() map[string]any {
	list, ok := loadMods(a.dir)
	s := loadSettings(a.dir)
	type item struct {
		mod
		Mine bool `json:"mine"` // включён ли у этого человека
	}
	items := []item{}
	card, level := videoCard()
	shader, on := s.shader(list, level)
	for _, m := range list.Mods {
		m2 := m
		m2.Files = nil
		mine := s.wants(m)
		if m.Kind == "shader" {
			mine = on && m.ID == shader
		}
		items = append(items, item{m2, mine})
	}
	return map[string]any{"ok": ok, "fits": list.Game == gameVersion(a.kit), "mods": items,
		"shaders": map[string]any{"on": on, "id": shader, "card": card, "level": level, "auto": s.Shader == "" && s.Level == 0}}
}
