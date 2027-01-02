package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// settings - то, что человек меняет на экране Settings.
type settings struct {
	Memory      int             `json:"memory"` // МБ для Minecraft, 0 - решает лаунчер
	Maximized   bool            `json:"maximized"`
	CloseOnPlay bool            `json:"closeOnPlay"`
	Still       bool            `json:"still"` // без анимации
	LastWorld   string          `json:"lastWorld"`
	LastSpace   string          `json:"lastSpace"`
	Mods        map[string]bool `json:"mods"`    // моды, которые человек включил или выключил сам
	Shaders     *bool           `json:"shaders"` // тумблер шейдеров, пусто - ещё не трогали
	Level       int             `json:"level"`   // сила шейдеров 1-3, 0 - решает LANCamp по видеокарте
	Shader      string          `json:"shader"`  // шейдер, который человек выбрал сам
	Size        int             `json:"size"`    // размер интерфейса в процентах, 0 - 100
	Camera      int             `json:"camera"`  // лагерь ближе или дальше обычного, в шагах
	Lang        string          `json:"lang"`    // ru или en, пусто - ru
	Seen        string          `json:"seen"`    // версия, про которую уже рассказали, что в ней нового
}

func settingsFile(dir string) string { return filepath.Join(dir, "settings.json") }

func loadSettings(dir string) settings {
	var s settings
	if data, err := os.ReadFile(settingsFile(dir)); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func saveSettings(dir string, s settings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(settingsFile(dir), data, 0o644)
}

// maxMemory - сколько МБ можно отдать игре: три четверти памяти компьютера, не больше 16 ГБ.
func maxMemory() int {
	total := totalMemory()
	if total == 0 {
		return 8192
	}
	return min(max(total*3/4/1024*1024, 2048), 16384)
}

// applySettings записывает настройки в instance.cfg лаунчера. Вызывается перед
// каждым запуском: лаунчер читает этот файл при старте.
func applySettings(kit string, s settings) error {
	file := filepath.Join(kit, "instances", defaultInstance, "instance.cfg")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	set := map[string]string{
		"OverrideMemory":  strconv.FormatBool(s.Memory > 0),
		"OverrideWindow":  strconv.FormatBool(s.Maximized),
		"LaunchMaximized": strconv.FormatBool(s.Maximized),
	}
	if s.Memory > 0 {
		set["MaxMemAlloc"] = strconv.Itoa(s.Memory)
	}
	far := farWorld(gameRoot(kit))
	if s.Memory == 0 && far && maxMemory() >= 9216 { // дальнему миру четырёх гигабайт мало
		set["OverrideMemory"], set["MaxMemAlloc"] = "true", "6144"
	}
	old := map[string]string{"OverrideJavaArgs": "", "JvmArgs": ""}
	readKeys(string(data), old)
	if args, on := javaArgs(old["JvmArgs"], old["OverrideJavaArgs"] == "true", far); args != old["JvmArgs"] || on != (old["OverrideJavaArgs"] == "true") {
		set["OverrideJavaArgs"], set["JvmArgs"] = strconv.FormatBool(on), args
	}
	text := setKeys(string(data), set)
	if text == string(data) {
		return nil
	}
	if err := os.WriteFile(file+".tmp", []byte(text), 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// farWorld - стоит ли Distant Horizons. Ему мало памяти по умолчанию, а обычная сборка
// мусора Java (G1) останавливает с ним игру на доли секунды.
func farWorld(root string) bool {
	jars, _ := filepath.Glob(filepath.Join(root, "mods", "*.jar"))
	for _, j := range jars {
		if strings.Contains(strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "").Replace(filepath.Base(j))), "distanthorizons") {
			return true
		}
	}
	return false
}

const calmGC = "-XX:+UseZGC" // чистит память, не останавливая игру

// javaArgs добавляет или убирает calmGC. Остальное, что человек вписал сам, не трогаем,
// а если он сам выбрал сборщик, оставляем его.
func javaArgs(args string, on, far bool) (string, bool) {
	var own []string
	had := false
	for _, a := range strings.Fields(strings.Trim(args, `"`)) {
		if a == calmGC {
			had = true
			continue
		}
		own = append(own, a)
	}
	if !on {
		own = nil // записано, но выключено
	}
	rest := strings.Join(own, " ")
	switch {
	case far && strings.Contains(rest, "GC"), !far && !had:
		return args, on
	case far:
		return strings.Join(append(own, calmGC), " "), true
	}
	return rest, rest != ""
}

// readKeys достаёт значения из секции [General].
func readKeys(text string, out map[string]string) {
	section := ""
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			section = t
		}
		if key, v, ok := strings.Cut(t, "="); ok && section == "[General]" {
			if _, want := out[key]; want {
				out[key] = v
			}
		}
	}
}

// setKeys меняет ключи в секции [General] и не трогает остальные строки.
func setKeys(text string, set map[string]string) string {
	left := map[string]string{}
	for k, v := range set {
		left[k] = v
	}
	lines := strings.Split(text, "\n")
	section, end := "", -1
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			section = t
		}
		if section != "[General]" || t == "" {
			continue
		}
		end = i
		key, _, ok := strings.Cut(t, "=")
		if v, want := left[key]; ok && want {
			cr := ""
			if strings.HasSuffix(line, "\r") {
				cr = "\r"
			}
			lines[i] = key + "=" + v + cr
			delete(left, key)
		}
	}
	if end < 0 {
		return text
	}
	var add []string
	for _, k := range []string{"JvmArgs", "LaunchMaximized", "MaxMemAlloc", "OverrideJavaArgs", "OverrideMemory", "OverrideWindow"} {
		if v, ok := left[k]; ok {
			add = append(add, k+"="+v)
		}
	}
	return strings.Join(append(lines[:end+1:end+1], append(add, lines[end+1:]...)...), "\n")
}
