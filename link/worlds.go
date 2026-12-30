package main

import (
	"log"
	"regexp"
	"strings"
)

// Прежний список миров, написанный руками: текстовый файл, по строке на мир:
//
//	Название | адрес | ники через запятую
//
// Без ников мир видят все. Из этого файла один раз получаются пространства, дальше
// список живёт в camp.json.
const worldsFile = "/etc/lancamp-worlds.txt"

type world struct {
	Name   string `json:"name"`
	Server string `json:"server"`
}

var worldAddrRe = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.khandev\.xyz(:[0-9]{1,5})?$`)

type worldLine struct {
	world
	players string // ники через запятую, пусто - видят все
}

func worldLines(text string) []worldLine {
	list := []worldLine{}
	for i, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "|")
		for j := range f {
			f[j] = strings.TrimSpace(f[j])
		}
		if len(f) < 2 || len(f) > 3 || f[0] == "" || !worldAddrRe.MatchString(f[1]) {
			log.Printf("worlds: line %d is wrong, skipped: %q", i+1, line)
			continue
		}
		l := worldLine{world: world{f[0], f[1]}}
		if len(f) == 3 {
			l.players = f[2]
		}
		list = append(list, l)
	}
	return list
}
