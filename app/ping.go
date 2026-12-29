package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// serverStatus - то, что сервер Minecraft сам говорит о себе в списке серверов.
type serverStatus struct {
	Online  bool     `json:"online"`
	Version string   `json:"version"`
	Players int      `json:"players"`
	Max     int      `json:"max"`
	Names   []string `json:"names"`
}

func varint(n int) []byte { return binary.AppendUvarint(nil, uint64(n)) }

func packet(body []byte) []byte { return append(varint(len(body)), body...) }

// ping: рукопожатие "хочу статус", запрос, ответ в JSON.
func ping(server string) (serverStatus, error) {
	var st serverStatus
	host, port, err := net.SplitHostPort(server)
	if err != nil {
		host, port = server, "25565"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return st, err
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 3*time.Second)
	if err != nil {
		return st, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))

	hello := append([]byte{0}, varint(0)...) // пакет 0, версия протокола не важна
	hello = append(hello, varint(len(host))...)
	hello = append(hello, host...)
	hello = binary.BigEndian.AppendUint16(hello, uint16(n))
	hello = append(hello, 1) // дальше - статус
	if _, err := c.Write(append(packet(hello), packet([]byte{0})...)); err != nil {
		return st, err
	}

	r := bufio.NewReader(c)
	size, err := binary.ReadUvarint(r)
	if err != nil || size > 1<<20 {
		return st, errors.New("bad status packet")
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return st, err
	}
	b := bytes.NewReader(body)
	id, err1 := binary.ReadUvarint(b)
	length, err2 := binary.ReadUvarint(b)
	if err1 != nil || err2 != nil || id != 0 || length > uint64(b.Len()) {
		return st, errors.New("bad status packet")
	}
	var in struct {
		Version struct{ Name string }
		Players struct {
			Online, Max int
			Sample      []struct{ Name string }
		}
	}
	if err := json.Unmarshal(body[len(body)-b.Len():][:length], &in); err != nil {
		return st, err
	}
	st = serverStatus{Online: true, Version: in.Version.Name, Players: in.Players.Online, Max: in.Players.Max, Names: []string{}}
	for _, p := range in.Players.Sample {
		if len(st.Names) < 12 && nickRe.MatchString(p.Name) {
			st.Names = append(st.Names, p.Name)
		}
	}
	return st, nil
}

var nickRe = regexp.MustCompile(`^[A-Za-z0-9_]{3,16}$`)

type worldStatus struct {
	world
	serverStatus
	Trouble bool `json:"trouble"` // с модами этого мира игра в прошлый раз не дошла до него
}

func pingAll(list []world) []worldStatus {
	out := make([]worldStatus, len(list))
	var wg sync.WaitGroup
	for i, w := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, _ := ping(w.Server)
			out[i] = worldStatus{world: w, serverStatus: st}
		}()
	}
	wg.Wait()
	return out
}
