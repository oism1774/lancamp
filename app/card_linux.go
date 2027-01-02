package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// videoCard - самая мощная видеокарта компьютера и сила шейдеров, которую она потянет.
var videoCard = sync.OnceValues(func() (string, int) {
	return findCard("/sys/class/drm", "/proc/driver/nvidia/gpus")
})

func findCard(drm, nvidia string) (string, int) {
	name, level := "", 1
	found := func(n string, mb int) {
		if l := cardLevel(n, mb); name == "" || l > level {
			name, level = n, l
		}
	}
	files, _ := filepath.Glob(filepath.Join(nvidia, "*", "information"))
	for _, f := range files {
		data, _ := os.ReadFile(f)
		for _, line := range strings.Split(string(data), "\n") {
			if model, ok := strings.CutPrefix(line, "Model:"); ok {
				found(strings.TrimSpace(model), 0) // сколько памяти, драйвер здесь не говорит
			}
		}
	}
	cards, _ := filepath.Glob(filepath.Join(drm, "card[0-9]*", "device", "vendor"))
	for _, f := range cards {
		vendor, _ := os.ReadFile(f)
		switch strings.TrimSpace(string(vendor)) {
		case "0x1002":
			data, _ := os.ReadFile(filepath.Join(filepath.Dir(f), "mem_info_vram_total"))
			size, _ := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
			found("AMD Radeon", int(size>>20))
		case "0x8086":
			found("Intel", 0)
		}
	}
	return name, level
}
