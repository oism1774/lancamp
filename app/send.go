package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Свои файлы на сервер: карта одним .zip и плагины .jar. Файл уходит прямо на
// машину с игрой, мимо панели. Машина берёт за раз не больше 100 МБ, поэтому
// карту перекладываем в несколько архивов поменьше.

const maxMap = 8 << 30

var partSize int64 = 60 << 20

type sending struct {
	World string `json:"world"`
	Kind  string `json:"kind"`  // map, plugin или file
	Stage string `json:"stage"` // read, pack, send, apply; пусто - ничего не идёт
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
	Error string `json:"error"`
	OK    bool   `json:"ok"`
	Game  string `json:"game,omitempty"` // версия карты, когда делаем под неё событие
}

func (a *app) sendState() sending {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sent
}

func (a *app) sendStep(f func(s *sending)) { a.mu.Lock(); f(&a.sent); a.mu.Unlock() }

var (
	worldID    = regexp.MustCompile(`^[0-9a-f]{4,32}$`)
	fileName   = regexp.MustCompile(`^[^/\\:*?"<>|\x00-\x1f]{1,120}$`)
	pluginName = regexp.MustCompile(`^[^/\\:*?"<>|\x00-\x1f]{1,150}\.(?i:jar)$`)
)

// receive забирает файл со страницы во временный и отправляет его дальше уже в фоне.
func (a *app) receive(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	id, kind, name := q.Get("id"), q.Get("kind"), q.Get("name")
	if !worldID.MatchString(id) || (kind != "map" && kind != "plugin" && kind != "file") {
		return errors.New("Something went wrong. Try again.")
	}
	limit := int64(maxMap)
	if kind == "file" {
		limit = 95 << 20
		if !fileName.MatchString(name) || !strings.HasPrefix(q.Get("dir"), "/") {
			return errors.New("The server can't take a file with this name. Rename it first.")
		}
	} else if kind == "plugin" {
		limit = 95 << 20
		if !pluginName.MatchString(name) {
			return errors.New("A plugin is a .jar file.")
		}
	} else if !strings.EqualFold(path.Ext(name), ".zip") {
		return errors.New("LANCamp takes maps in .zip only. Unpack this archive and pack the map folder into a .zip.")
	}
	a.mu.Lock()
	busy := a.sent.Stage != ""
	if !busy {
		a.sent = sending{World: id, Kind: kind, Stage: "read"}
	}
	a.mu.Unlock()
	if busy {
		return errors.New("Another file is on its way. Wait until it's done.")
	}
	fail := func(err error) error { a.sendStep(func(s *sending) { *s = sending{} }); return err }
	dir, err := os.MkdirTemp(a.dir, "send-")
	if err != nil {
		return fail(errors.New("There isn't enough space on the disk."))
	}
	file := filepath.Join(dir, "file")
	f, err := os.Create(file)
	if err == nil {
		_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, limit))
		if e := f.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		os.RemoveAll(dir)
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return fail(errors.New("This file is too big."))
		}
		return fail(errors.New("There isn't enough space on the disk."))
	}
	go func() {
		defer os.RemoveAll(dir)
		var err error
		switch kind {
		case "plugin":
			err = a.sendFile(id, map[string]string{"op": "upload", "text": "plugin"}, file, name)
		case "file":
			err = a.sendFile(id, map[string]string{"op": "file.upload", "path": q.Get("dir")}, file, name)
		default:
			err = a.sendMap(id, dir, file)
		}
		a.sendStep(func(s *sending) {
			s.Stage, s.OK = "", err == nil
			if err != nil {
				s.Error = tr(err.Error())
			}
		})
	}()
	return nil
}

func (a *app) campDo(id string, in map[string]string) (map[string]any, error) {
	in["id"] = id
	body, _ := json.Marshal(in)
	data, err := adminCall(a.kit, http.MethodPost, "/admin/camp", body)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	_ = json.Unmarshal(data, &out)
	return out, nil
}

var workPause = time.Second

// mapWork просит службу сделать шаг и ждёт, пока он закончится.
func (a *app) mapWork(op, id, text string) error {
	if _, err := a.campDo(id, map[string]string{"op": op, "text": text}); err != nil {
		return err
	}
	fails := 0
	for end := time.Now().Add(20 * time.Minute); time.Now().Before(end); {
		time.Sleep(workPause)
		data, err := adminCall(a.kit, http.MethodGet, "/admin/world?tab=map&id="+id, nil)
		var in struct {
			Work  *struct{ Stage, Error string }
			Error string
		}
		if err != nil || json.Unmarshal(data, &in) != nil || in.Work == nil {
			if fails++; fails > 20 { // связь могла моргнуть
				return errors.New("Can't reach the camp. Check your internet and try again.")
			}
			continue
		}
		fails = 0
		if in.Work.Stage == "" {
			if in.Work.Error != "" {
				return errors.New(in.Work.Error)
			}
			return nil
		}
	}
	return errors.New("Something went wrong. Try again.")
}

func (a *app) sendMap(id, dir, file string) error {
	a.sendStep(func(s *sending) { s.Stage = "pack" })
	parts, err := splitMap(file, dir)
	if err != nil {
		return err
	}
	total := int64(0)
	for _, p := range parts {
		if info, err := os.Stat(p); err == nil {
			total += info.Size()
		}
	}
	a.sendStep(func(s *sending) { s.Stage, s.Done, s.Total = "send", 0, total })
	if err := a.mapWork("map.prepare", id, ""); err != nil {
		return err
	}
	for _, p := range parts {
		name := filepath.Base(p)
		if err := a.sendFile(id, map[string]string{"op": "upload", "text": "map"}, p, name); err != nil {
			return err
		}
		if err := a.mapWork("map.unpack", id, name); err != nil {
			return err
		}
		os.Remove(p)
	}
	a.sendStep(func(s *sending) { s.Stage = "apply" })
	return a.mapWork("map.apply", id, "")
}

type counter struct {
	r io.Reader
	f func(int64)
}

func (c counter) Read(b []byte) (int, error) { n, err := c.r.Read(b); c.f(int64(n)); return n, err }

// sendFile отправляет файл на машину. Сорвалось - пробует ещё дважды.
func (a *app) sendFile(id string, ask map[string]string, file, name string) error {
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	a.sendStep(func(s *sending) {
		if s.Total == 0 {
			s.Stage, s.Total = "send", info.Size()
		}
	})
	last := errors.New("The file didn't get to the server. Check your internet and try again.")
	for try := range 3 {
		if try > 0 {
			time.Sleep(3 * workPause)
		}
		out, err := a.campDo(id, ask)
		if err != nil {
			return err
		}
		link, _ := out["url"].(string)
		if !strings.HasPrefix(link, "https://") && !strings.HasPrefix(linkURL, "http://127.0.0.1") {
			return errors.New("Something went wrong. Try again.")
		}
		before := a.sendState().Done
		ok, err := a.post(link, file, name)
		if ok {
			return nil
		}
		if err != nil {
			last = err
		}
		a.sendStep(func(s *sending) { s.Done = before })
	}
	return last
}

func (a *app) post(link, file, name string) (bool, error) {
	f, err := os.Open(file)
	if err != nil {
		return false, err
	}
	defer f.Close()
	r, w := io.Pipe()
	form := multipart.NewWriter(w)
	go func() {
		part, err := form.CreateFormFile("files", name)
		if err == nil {
			_, err = io.Copy(part, counter{f, func(n int64) { a.sendStep(func(s *sending) { s.Done += n }) }})
		}
		if err == nil {
			err = form.Close()
		}
		w.CloseWithError(err)
	}()
	resp, err := (&http.Client{Timeout: time.Hour}).Post(link, form.FormDataContentType(), r)
	r.Close()
	if err != nil {
		return false, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 {
		return true, nil
	}
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
	if strings.Contains(string(text), "maximum file upload size") {
		return false, errors.New("One file in the map is too big for the server.")
	}
	return false, nil
}

// takeFile скачивает файл с сервера в загрузки и отдаёт имя, под которым он там лёг.
func (a *app) takeFile(id, from string) (string, error) {
	if !worldID.MatchString(id) || !strings.HasPrefix(from, "/") {
		return "", errors.New("Something went wrong. Try again.")
	}
	out, err := a.campDo(id, map[string]string{"op": "file.link", "path": from})
	if err != nil {
		return "", err
	}
	link, _ := out["url"].(string)
	if !strings.HasPrefix(link, "https://") && !strings.HasPrefix(linkURL, "http://127.0.0.1") {
		return "", errors.New("Something went wrong. Try again.")
	}
	dir := ""
	for _, d := range downloadDirs() {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			dir = d
			break
		}
	}
	if dir == "" {
		return "", errors.New("Can't find your Downloads folder.")
	}
	resp, err := (&http.Client{Timeout: time.Hour}).Get(link)
	if err != nil {
		return "", errors.New("The file didn't download. Check your internet and try again.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("The file didn't download. Check your internet and try again.")
	}
	// Имя с Linux может не подойти Windows, а путь из него собрать нельзя.
	name := strings.TrimRight(regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]`).ReplaceAllString(path.Base(from), "_"), ". ")
	if name == "" || reservedName.MatchString(name) {
		name = "_" + name
	}
	ext := path.Ext(name)
	if ext == name { // .env и похожие: это имя, а не расширение
		ext = ""
	}
	base := strings.TrimSuffix(name, ext)
	var f *os.File
	for i := 1; ; i++ {
		f, err = os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) || i > 200 {
			return "", errors.New("Can't write to your Downloads folder.")
		}
		name = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
	_, err = io.Copy(f, resp.Body)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(f.Name())
		return "", errors.New("The file didn't download. Check your internet and try again.")
	}
	return name, nil
}

var reservedName = regexp.MustCompile(`^(?i:con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)`)

// splitMap находит карту внутри архива и перекладывает её в part-1.zip, part-2.zip...
// Внутри папка всегда называется world, как её ни назвали в архиве. Сами данные не
// пережимаем, поэтому это быстро.
func splitMap(file, dir string) ([]string, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, errors.New("This is not a .zip archive, or it's broken.")
	}
	defer z.Close()

	root, err := mapRoot(&z.Reader)
	if err != nil {
		return nil, err
	}
	clean := cleanName
	where := map[string]string{root: "world/"}
	if root != "" {
		base := strings.TrimSuffix(root, "/")
		where[base+"_nether/"], where[base+"_the_end/"] = "world_nether/", "world_the_end/"
	}

	type item struct {
		f    *zip.File
		name string
	}
	list, java, bedrock := []item{}, false, false
	for _, f := range z.File {
		n := clean(f.Name)
		if n == "" || strings.HasSuffix(f.Name, "/") || strings.HasSuffix(f.Name, `\`) || !f.Mode().IsRegular() {
			continue
		}
		for from, to := range where {
			rest, ok := strings.CutPrefix(n, from)
			if !ok || rest == "session.lock" || strings.HasPrefix(rest, "__MACOSX/") {
				continue
			}
			java = java || strings.HasSuffix(rest, ".mca")
			bedrock = bedrock || strings.HasPrefix(rest, "db/")
			if f.Flags&1 != 0 {
				return nil, errors.New("The archive has a password. Pack the map without it.")
			}
			if f.Method != zip.Store && f.Method != zip.Deflate {
				return nil, errors.New("The archive is packed in an unusual way. Pack the map folder again as a normal .zip.")
			}
			list = append(list, item{f, to + rest})
		}
	}
	if !java {
		if bedrock {
			return nil, errors.New("This map is from Minecraft Bedrock. The camp plays Java Edition.")
		}
		return nil, errors.New("There is no Minecraft map in this archive: no level.dat.")
	}

	parts := []string{}
	var out *os.File
	var zw *zip.Writer
	var size int64
	finish := func() error {
		if zw == nil {
			return nil
		}
		err := zw.Close()
		if e := out.Close(); err == nil {
			err = e
		}
		zw = nil
		return err
	}
	noSpace := errors.New("There isn't enough space on the disk.")
	for _, it := range list {
		n := int64(it.f.CompressedSize64)
		if zw == nil || size+n > partSize {
			if err := finish(); err != nil {
				return nil, noSpace
			}
			name := filepath.Join(dir, fmt.Sprintf("part-%d.zip", len(parts)+1))
			if out, err = os.Create(name); err != nil {
				return nil, noSpace
			}
			parts, zw, size = append(parts, name), zip.NewWriter(out), 0
		}
		src, err := it.f.OpenRaw()
		if err != nil {
			out.Close()
			return nil, errors.New("This is not a .zip archive, or it's broken.")
		}
		h := it.f.FileHeader
		h.Name, h.Extra, h.Comment, h.NonUTF8 = it.name, nil, "", false
		h.SetMode(0o644)
		dst, err := zw.CreateRaw(&h)
		if err == nil {
			_, err = io.Copy(dst, src)
		}
		if err != nil {
			out.Close()
			return nil, noSpace
		}
		size += n + int64(len(it.name)) + 150
	}
	if err := finish(); err != nil {
		return nil, noSpace
	}
	return parts, nil
}

// cleanSends убирает временные файлы, если прошлый раз программу закрыли на полпути.
func cleanSends(dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, "send-*"))
	for _, d := range old {
		os.RemoveAll(d)
	}
}

func cleanName(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	if path.IsAbs(name) || strings.Contains("/"+name+"/", "/../") {
		return ""
	}
	return strings.TrimPrefix(path.Clean(name), "./")
}

// mapRoot находит папку карты в архиве: "" - карта лежит прямо в корне.
func mapRoot(z *zip.Reader) (string, error) {
	// Папки с level.dat, из них самые верхние.
	found, depth := []string{}, 0
	for _, f := range z.File {
		n := cleanName(f.Name)
		if path.Base(n) != "level.dat" || strings.HasPrefix(n, "__MACOSX") {
			continue
		}
		d := strings.Count(n, "/")
		if len(found) > 0 && d > depth {
			continue
		}
		if d < depth || len(found) == 0 {
			found, depth = nil, d
		}
		found = append(found, strings.TrimSuffix(n, "level.dat"))
	}
	main := []string{}
	for _, d := range found {
		if !strings.HasSuffix(d, "_nether/") && !strings.HasSuffix(d, "_the_end/") {
			main = append(main, d)
		}
	}
	root := ""
	switch {
	case len(main) == 0:
		return "", errors.New("There is no Minecraft map in this archive: no level.dat.")
	case len(main) == 1:
		root = main[0]
	default: // архив целого сервера: берём мир с обычным именем
		for _, d := range main {
			if path.Base(d) == "world" {
				root = d
			}
		}
		if root == "" {
			return "", errors.New("There are several maps in this archive. Leave only one.")
		}
	}
	return root, nil
}
