package main

import (
	"encoding/binary"
	"strings"
	"sync"

	"golang.org/x/sys/windows/registry"
)

// videoCard - самая мощная видеокарта компьютера и сила шейдеров, которую она потянет.
// В ноутбуке их часто две, поэтому смотрим все, а не ту, что рисует наше окно.
var videoCard = sync.OnceValues(func() (string, int) {
	const class = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`
	name, level := "", 1
	root, err := registry.OpenKey(registry.LOCAL_MACHINE, class, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return name, level
	}
	defer root.Close()
	keys, _ := root.ReadSubKeyNames(-1)
	for _, k := range keys {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, class+`\`+k, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		n, _, _ := key.GetStringValue("DriverDesc")
		size, _, err := key.GetIntegerValue("HardwareInformation.qwMemorySize")
		if err != nil { // старые драйверы пишут четыре байта
			if b, _, err := key.GetBinaryValue("HardwareInformation.MemorySize"); err == nil && len(b) == 4 {
				size = uint64(binary.LittleEndian.Uint32(b))
			}
		}
		key.Close()
		if n == "" || strings.HasPrefix(n, "Microsoft ") {
			continue
		}
		if l := cardLevel(n, int(size>>20)); name == "" || l > level {
			name, level = n, l
		}
	}
	return name, level
})
