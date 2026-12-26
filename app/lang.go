package main

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
	"sync/atomic"
)

// Словарь: английский текст -> русский. {0}, {1} - места для подстановок.
// Один и тот же файл нужен и странице, и системным окошкам.
//
//go:embed ui/ru.json
var ruJSON string

type pattern struct {
	re *regexp.Regexp
	ru string
}

var (
	russian  = map[string]string{}
	patterns []pattern
	english  atomic.Bool // по умолчанию интерфейс русский
)

func init() {
	if err := json.Unmarshal([]byte(ruJSON), &russian); err != nil {
		panic(err)
	}
	hole := regexp.MustCompile(`\\\{\d\\\}`)
	for en, ru := range russian {
		if strings.Contains(en, "{0}") && strings.Trim(en, "{}0123456789 ") != "" {
			patterns = append(patterns, pattern{regexp.MustCompile(`(?s)^` + hole.ReplaceAllString(regexp.QuoteMeta(en), `(.+)`) + `$`), ru})
		}
	}
}

func setLang(lang string) { english.Store(lang == "en") }

func langName() string {
	if english.Load() {
		return "en"
	}
	return "ru"
}

// tr переводит готовое сообщение. Чего нет в словаре, остаётся как есть.
func tr(s string) string {
	if english.Load() || s == "" {
		return s
	}
	if ru, ok := russian[s]; ok {
		return ru
	}
	best, out := -1, s
	for _, p := range patterns {
		m := p.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		fixed := len(s) - len(strings.Join(m[1:], "")) // чем больше совпало дословно, тем точнее
		if fixed <= best {
			continue
		}
		best, out = fixed, p.ru
		for i, v := range m[1:] {
			if ru, ok := russian[v]; ok {
				v = ru
			}
			out = strings.ReplaceAll(out, "{"+string(rune('0'+i))+"}", v)
		}
	}
	return out
}
