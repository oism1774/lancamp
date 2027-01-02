package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Разговор с панелью Pelican. Нужен один ключ: Profile - API Keys у главного
// админа панели. Он открывает и Application API (создать сервер), и Client API
// (включить, файлы, бэкап).

type pelican struct {
	url, key string

	mu    sync.Mutex
	owner int // id хозяина ключа: на него записываются новые серверы
	stats map[string]stat
	list  []pServer
	at    time.Time

	machines   []pNode
	machinesAt time.Time
}

type stat struct {
	State  string
	Memory int64
	CPU    float64
	Disk   int64
	Uptime int64 // мс
	at     time.Time
}

type pServer struct {
	ID         int    `json:"id"`
	ExternalID string `json:"external_id"`
	UUID       string `json:"uuid"`
	Name       string `json:"name"`
	Status     string `json:"status"` // пусто - готов
	Node       int    `json:"node"`
	Allocation int    `json:"allocation"`
	User       int    `json:"user"`
	Egg        int    `json:"egg"`
	Limits     struct {
		Memory  int     `json:"memory"`
		Swap    int     `json:"swap"`
		Disk    int     `json:"disk"`
		IO      int     `json:"io"`
		CPU     int     `json:"cpu"`
		Threads *string `json:"threads"`
	} `json:"limits"`
	Features struct {
		Databases   int `json:"databases"`
		Allocations int `json:"allocations"`
		Backups     int `json:"backups"`
	} `json:"feature_limits"`
	Rel struct {
		Allocations struct {
			Data []struct{ Attributes pAllocation }
		}
	} `json:"relationships"`
}

type pAllocation struct {
	ID       int    `json:"id"`
	IP       string `json:"ip"`
	Alias    string `json:"alias"`
	Port     int    `json:"port"`
	Assigned bool   `json:"assigned"`
}

func (s pServer) port() int {
	for _, a := range s.Rel.Allocations.Data {
		if a.Attributes.ID == s.Allocation {
			return a.Attributes.Port
		}
	}
	return 0
}

type pNode struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	FQDN   string `json:"fqdn"`
	Memory int    `json:"memory"`
}

type pEgg struct {
	ID       int               `json:"id"`
	Name     string            `json:"name"`
	Startup  string            `json:"startup"`
	Startups map[string]string `json:"startup_commands"`
	Image    string            `json:"docker_image"`
	Images   map[string]string `json:"docker_images"`
	Rel      struct {
		Variables struct {
			Data []struct {
				Attributes struct {
					Name    string `json:"name"`
					Env     string `json:"env_variable"`
					Default string `json:"default_value"`
				}
			}
		}
	} `json:"relationships"`
}

// panelError - ответ панели, который стоит показать хозяину.
type panelError struct {
	code int
	text string
}

func (e panelError) Error() string { return fmt.Sprintf("pelican %d: %s", e.code, e.text) }

var panelClient = &http.Client{Timeout: 40 * time.Second}

func (p *pelican) do(method, link string, in, out any) error {
	var body io.Reader
	kind := "application/json"
	switch v := in.(type) {
	case nil:
	case string: // содержимое файла
		body, kind = strings.NewReader(v), "text/plain"
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, p.url+link, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", kind)
	}
	client := panelClient
	if strings.HasSuffix(link, "/files/decompress") {
		client = longClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode > 299 {
		var e struct {
			Errors []struct{ Detail string }
		}
		_ = json.Unmarshal(data, &e)
		text := http.StatusText(resp.StatusCode)
		if len(e.Errors) > 0 && e.Errors[0].Detail != "" {
			text = e.Errors[0].Detail
		}
		if len(text) > 300 {
			text = text[:300]
		}
		return panelError{resp.StatusCode, text}
	}
	switch v := out.(type) {
	case nil:
		return nil
	case *string:
		*v = string(data)
		return nil
	}
	return json.Unmarshal(data, out)
}

func missing(err error) bool {
	var e panelError
	return errors.Is(err, errNoFile) || errors.As(err, &e) && e.code == http.StatusNotFound
}

type pPage[T any] struct {
	Data []struct{ Attributes T }
	Meta struct {
		Pagination struct {
			TotalPages int `json:"total_pages"`
		}
	}
}

func all[T any](p *pelican, link string) ([]T, error) {
	list := []T{}
	sep := "?"
	if strings.Contains(link, "?") {
		sep = "&"
	}
	for n := 1; n <= 20; n++ {
		var in pPage[T]
		if err := p.do("GET", link+sep+"per_page=100&page="+strconv.Itoa(n), nil, &in); err != nil {
			return nil, err
		}
		for _, d := range in.Data {
			list = append(list, d.Attributes)
		}
		if n >= in.Meta.Pagination.TotalPages {
			break
		}
	}
	return list, nil
}

// servers - все серверы панели. Программа спрашивает часто, поэтому ответ живёт 4 секунды.
func (p *pelican) servers(fresh bool) ([]pServer, error) {
	p.mu.Lock()
	if !fresh && time.Since(p.at) < 4*time.Second {
		defer p.mu.Unlock()
		return p.list, nil
	}
	p.mu.Unlock()
	list, err := all[pServer](p, "/api/application/servers?include=allocations")
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.list, p.at = list, time.Now()
	p.mu.Unlock()
	return list, nil
}

func (p *pelican) forget() { p.mu.Lock(); p.at = time.Time{}; p.mu.Unlock() }

func (p *pelican) client(uuid string) string { return "/api/client/servers/" + url.PathEscape(uuid) }

// stat - включён ли сервер и сколько ест. Панель сама держит ответ до 20 секунд.
func (p *pelican) stat(uuid string) stat {
	p.mu.Lock()
	if s, ok := p.stats[uuid]; ok && time.Since(s.at) < 4*time.Second {
		p.mu.Unlock()
		return s
	}
	p.mu.Unlock()
	var in struct {
		Attributes struct {
			State     string `json:"current_state"`
			Resources struct {
				Memory int64   `json:"memory_bytes"`
				CPU    float64 `json:"cpu_absolute"`
				Disk   int64   `json:"disk_bytes"`
				Uptime int64   `json:"uptime"`
			}
		}
	}
	s := stat{State: "unknown", at: time.Now()}
	if err := p.do("GET", p.client(uuid)+"/resources", nil, &in); err == nil {
		r := in.Attributes.Resources
		s.State, s.Memory, s.CPU, s.Disk, s.Uptime = in.Attributes.State, r.Memory, r.CPU, r.Disk, r.Uptime
	}
	p.mu.Lock()
	if p.stats == nil {
		p.stats = map[string]stat{}
	}
	p.stats[uuid] = s
	p.mu.Unlock()
	return s
}

func (p *pelican) power(uuid, signal string) error {
	err := p.do("POST", p.client(uuid)+"/power", map[string]string{"signal": signal}, nil)
	p.mu.Lock()
	delete(p.stats, uuid)
	p.mu.Unlock()
	return err
}

func (p *pelican) command(uuid, line string) error {
	return p.do("POST", p.client(uuid)+"/command", map[string]string{"command": line}, nil)
}

// errNoFile: файла на сервере нет. Сама панель на это отвечает просто "500",
// поэтому сначала смотрим, есть ли он в папке.
var errNoFile = errors.New("no such file")

func (p *pelican) read(uuid, file string) (string, error) {
	dir, name := path.Split(file)
	var in struct {
		Data []struct{ Attributes struct{ Name string } }
	}
	if err := p.do("GET", p.client(uuid)+"/files/list?directory="+url.QueryEscape(path.Clean(dir)), nil, &in); err != nil {
		if dir != "/" {
			return "", errNoFile // папки logs нет, пока сервер ни разу не включали
		}
		return "", err
	}
	found := false
	for _, f := range in.Data {
		found = found || f.Attributes.Name == name
	}
	if !found {
		return "", errNoFile
	}
	return p.fetch(uuid, file)
}

func (p *pelican) fetch(uuid, file string) (string, error) {
	var out string
	err := p.do("GET", p.client(uuid)+"/files/contents?file="+url.QueryEscape(file), nil, &out)
	return out, err
}

func (p *pelican) write(uuid, file, text string) error {
	return p.do("POST", p.client(uuid)+"/files/write?file="+url.QueryEscape(file), text, nil)
}

// nodes - машины. Меняются редко, поэтому помним полминуты.
func (p *pelican) nodes() ([]pNode, error) {
	p.mu.Lock()
	list, at := p.machines, p.machinesAt
	p.mu.Unlock()
	if time.Since(at) < 30*time.Second {
		return append([]pNode{}, list...), nil
	}
	list, err := all[pNode](p, "/api/application/nodes")
	if err == nil {
		p.mu.Lock()
		p.machines, p.machinesAt = append([]pNode{}, list...), time.Now()
		p.mu.Unlock()
	}
	return list, err
}

func (p *pelican) allocations(node int) ([]pAllocation, error) {
	return all[pAllocation](p, fmt.Sprintf("/api/application/nodes/%d/allocations", node))
}

// ownerID - хозяин ключа.
func (p *pelican) ownerID() (int, error) {
	p.mu.Lock()
	id := p.owner
	p.mu.Unlock()
	if id != 0 {
		return id, nil
	}
	var me struct{ Attributes struct{ UUID string } }
	if err := p.do("GET", "/api/client/account", nil, &me); err != nil {
		return 0, err
	}
	users, err := all[struct {
		ID   int
		UUID string
	}](p, "/api/application/users")
	if err != nil {
		return 0, err
	}
	for _, u := range users {
		if u.UUID == me.Attributes.UUID {
			p.mu.Lock()
			p.owner = u.ID
			p.mu.Unlock()
			return u.ID, nil
		}
	}
	return 0, errors.New("the owner of the key is not in the list of users")
}

func (p *pelican) paperEgg() (pEgg, error) {
	eggs, err := all[pEgg](p, "/api/application/eggs?include=variables")
	if err != nil {
		return pEgg{}, err
	}
	for _, e := range eggs {
		if strings.EqualFold(e.Name, "Paper") {
			return e, nil
		}
	}
	return pEgg{}, userError{text: "Pelican has no Paper egg. Import it once: Admin, Eggs, Import."}
}

// image - образ с самой новой Java: её требует новый Minecraft. Старой версии игры
// нужна своя, новая её не запустит.
func (e pEgg) image(game string) string {
	num := regexp.MustCompile(`[0-9]+$`)
	names := []string{}
	for _, v := range e.Images {
		names = append(names, v)
	}
	java := func(s string) int { n, _ := strconv.Atoi(num.FindString(s)); return n }
	sort.Slice(names, func(i, j int) bool { return java(names[i]) > java(names[j]) })
	best := e.Image
	if len(names) > 0 {
		best = names[0]
	}
	if game == "" {
		return best
	}
	need := javaFor(game)
	for _, n := range names {
		if java(n) == need {
			return n
		}
	}
	return num.ReplaceAllString(best, strconv.Itoa(need)) // образы называются одинаково: java_8, java_17
}

// startup - команда из egg плюс адрес нашего сервера входа вместо Mojang.
//
// У другой версии игры этих настроек может не быть, поэтому там адрес подставляет
// authlib-injector. Второй ключ закрывает Log4Shell в серверах до 1.18.
func (e pEgg) startup(auth, game string) (string, error) {
	line := e.Startups["Default"]
	if line == "" {
		line = e.Startup
	}
	at := strings.Index(line, "-jar ")
	if !strings.HasPrefix(line, "java ") || at < 0 {
		return "", userError{text: "LANCamp doesn't understand the startup command of the Paper egg."}
	}
	if game != "" {
		return line[:at] + "-Dlog4j2.formatMsgNoLookups=true -javaagent:" + injectorJar + "=" + auth + "/authlib-injector " + line[at:], nil
	}
	return line[:at] + "-Dminecraft.api.session.host=" + auth + "/session -Dminecraft.api.services.host=" + auth +
		"/services -Dminecraft.api.discovery.host=" + auth + "/discovery/minecraft/client " + line[at:], nil
}

func (e pEgg) environment(game string) map[string]string {
	env := map[string]string{}
	for _, v := range e.Rel.Variables.Data {
		a := v.Attributes
		env[a.Env] = a.Default
		switch {
		case a.Env == "MINECRAFT_VERSION":
			env[a.Env] = game
		case a.Env == "USER_AGENT" || strings.EqualFold(a.Name, "User Agent"):
			env[a.Env] = "LANCamp/1.0 (https://khandev.xyz)"
		}
	}
	return env
}

func (p *pelican) backups(uuid string) ([]pBackup, error) {
	return all[pBackup](p, p.client(uuid)+"/backups")
}

type pBackup struct {
	UUID      string     `json:"uuid"`
	Name      string     `json:"name"`
	OK        bool       `json:"is_successful"`
	Locked    bool       `json:"is_locked"`
	Bytes     int64      `json:"bytes"`
	Created   time.Time  `json:"created_at"`
	Completed *time.Time `json:"completed_at"`
}

// nightly - бэкап каждую ночь. Повторный вызов ничего не дублирует.
func (p *pelican) nightly(uuid, zone string) error {
	type schedule struct {
		ID   int
		Name string
		Rel  struct {
			Tasks struct{ Data []any }
		} `json:"relationships"`
	}
	const name = "LANCamp nightly backup"
	var in pPage[schedule]
	base := p.client(uuid) + "/schedules"
	if err := p.do("GET", base, nil, &in); err != nil {
		return err
	}
	id := 0
	for _, d := range in.Data {
		if d.Attributes.Name == name {
			if len(d.Attributes.Rel.Tasks.Data) > 0 {
				return nil
			}
			id = d.Attributes.ID
		}
	}
	if id == 0 {
		var made struct{ Attributes schedule }
		err := p.do("POST", base, map[string]any{"name": name, "is_active": true, "only_when_online": true,
			"minute": "0", "hour": "5", "day_of_month": "*", "month": "*", "day_of_week": "*", "timezone": zone}, &made)
		if err != nil {
			return err
		}
		id = made.Attributes.ID
	}
	return p.do("POST", fmt.Sprintf("%s/%d/tasks", base, id), map[string]any{"action": "backup", "payload": "", "time_offset": 0, "sequence_id": 1}, nil)
}

func logPanel(what string, err error) error {
	if err != nil {
		log.Println(what+":", err)
	}
	return err
}
