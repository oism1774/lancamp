// Поддельный Wings: говорит с настоящей панелью Pelican, вместо контейнера - маленький сервер статуса Minecraft.
package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

type srv struct {
	state string
	files map[string]string
	port  int
	mem   int
	env   map[string]any
	ln    net.Listener
	since time.Time
	cfg   map[string]any
}

var (
	mu    sync.Mutex
	all   = map[string]*srv{}
	panel = os.Getenv("PANEL")
	token = os.Getenv("TOKEN")
)

func call(method, path string, body, out any) int {
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest(method, panel+"/api/remote"+path, bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		log.Println(err)
		return 0
	}
	defer resp.Body.Close()
	d, _ := io.ReadAll(resp.Body)
	if out != nil {
		json.Unmarshal(d, out)
	}
	if resp.StatusCode > 299 {
		log.Println(method, path, resp.StatusCode, string(d[:min(300, len(d))]))
	}
	return resp.StatusCode
}

func load(id string) *srv {
	var in struct {
		Settings map[string]any
	}
	call("GET", "/servers/"+id, nil, &in)
	s := all[id]
	if s == nil {
		s = &srv{state: "offline", files: map[string]string{}}
		all[id] = s
	}
	s.cfg = in.Settings
	a, _ := in.Settings["allocations"].(map[string]any)
	d, _ := a["default"].(map[string]any)
	if p, ok := d["port"].(float64); ok {
		s.port = int(p)
	}
	b, _ := in.Settings["build"].(map[string]any)
	if p, ok := b["memory_limit"].(float64); ok {
		s.mem = int(p)
	}
	return s
}

func (s *srv) logf(f string, a ...any) {
	s.files["/logs/latest.log"] += time.Now().Format("[15:04:05 INFO]: ") + fmt.Sprintf(f, a...) + "\n"
}

func start(id string) {
	s := load(id)
	mu.Lock()
	defer mu.Unlock()
	if s.state != "offline" {
		return
	}
	s.state = "starting"
	s.files["/logs/latest.log"] = ""
	s.logf("Starting minecraft server version 26.4.1")
	s.logf("Starting Minecraft server on *:%d", s.port)
	go func() {
		time.Sleep(3 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		if s.state != "starting" {
			return
		}
		if s.files["/eula.txt"] == "" || !strings.Contains(s.files["/eula.txt"], "eula=true") {
			s.logf("You need to agree to the EULA in order to run the server.")
			s.state = "offline"
			return
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", s.port))
		if err != nil {
			s.logf("**** FAILED TO BIND TO PORT! %v", err)
			s.state = "offline"
			return
		}
		s.ln, s.state, s.since = ln, "running", time.Now()
		s.logf(`Done (12.345s)! For help, type "help"`)
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go status(c)
			}
		}()
	}()
}

func status(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 1024)
	c.Read(buf)
	j := `{"version":{"name":"Paper 26.4.1","protocol":800},"players":{"online":1,"max":20,"sample":[{"name":"Player7","id":"0"}]},"description":""}`
	body := append([]byte{0}, binary.AppendUvarint(nil, uint64(len(j)))...)
	body = append(body, j...)
	c.Write(append(binary.AppendUvarint(nil, uint64(len(body))), body...))
	time.Sleep(200 * time.Millisecond)
}

func stop(id string) {
	mu.Lock()
	s := all[id]
	if s == nil || s.state == "offline" {
		mu.Unlock()
		return
	}
	s.state = "stopping"
	s.logf("Stopping the server")
	mu.Unlock()
	time.Sleep(2 * time.Second)
	mu.Lock()
	if false {
	}
	if s.ln != nil {
		s.ln.Close()
		s.ln = nil
	}
	s.state = "offline"
	mu.Unlock()
}

func main() {
	mux := http.NewServeMux()
	js := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /api/system", func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"architecture": "amd64", "cpu_count": 2, "kernel_version": "6", "os": "linux", "version": "1.0.0-rc.4"})
	})
	mux.HandleFunc("POST /api/servers", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			UUID  string
			Start bool `json:"start_on_completion"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		go func() {
			time.Sleep(4 * time.Second)
			s := load(in.UUID)
			mu.Lock()
			s.files["/server.properties"] = "motd=A Minecraft Server\nonline-mode=true\npvp=true\nallow-flight=false\ngamemode=survival\nforce-gamemode=false\nmax-players=20\nview-distance=10\nsimulation-distance=10\nspawn-protection=16\nenable-command-block=false\n"
			s.files["/server.jar"] = "x"
			mu.Unlock()
			call("POST", "/servers/"+in.UUID+"/install", map[string]any{"successful": os.Getenv("FAIL") == "", "reinstall": false}, nil)
			if in.Start {
				start(in.UUID)
			}
		}()
		w.WriteHeader(202)
	})
	one := func(f func(w http.ResponseWriter, r *http.Request, id string, s *srv)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("id")
			mu.Lock()
			s := all[id]
			mu.Unlock()
			if s == nil {
				s = load(id)
				if s.cfg == nil {
					delete(all, id)
					http.Error(w, `{"error":"no server"}`, 404)
					return
				}
			}
			log.Println(r.Method, r.URL)
			f(w, r, id, s)
		}
	}
	mux.HandleFunc("GET /api/servers/{id}", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		mu.Lock()
		defer mu.Unlock()
		u := map[string]any{"memory_bytes": 0, "cpu_absolute": 0, "disk_bytes": 734003200, "uptime": 0, "network": map[string]int{"rx_bytes": 1, "tx_bytes": 1}}
		if s.state == "running" {
			u["memory_bytes"], u["cpu_absolute"], u["uptime"] = 2254857830, 18.4, time.Since(s.since).Milliseconds()
		}
		js(w, map[string]any{"state": s.state, "is_suspended": false, "utilization": u, "configuration": s.cfg})
	}))
	mux.HandleFunc("DELETE /api/servers/{id}", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		stop(id)
		mu.Lock()
		delete(all, id)
		mu.Unlock()
		w.WriteHeader(204)
	}))
	mux.HandleFunc("POST /api/servers/{id}/sync", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) { load(id); w.WriteHeader(204) }))
	mux.HandleFunc("POST /api/servers/{id}/power", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		var in struct{ Action string }
		json.NewDecoder(r.Body).Decode(&in)
		go func() {
			switch in.Action {
			case "start":
				start(id)
			case "stop", "kill":
				stop(id)
			case "restart":
				stop(id)
				start(id)
			}
		}()
		w.WriteHeader(202)
	}))
	mux.HandleFunc("POST /api/servers/{id}/commands", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		var in struct{ Commands []string }
		json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		defer mu.Unlock()
		if s.state != "running" {
			http.Error(w, `{"error":"offline"}`, 502)
			return
		}
		for _, c := range in.Commands {
			s.logf("issued server command: /%s", c)
		}
		w.WriteHeader(204)
	}))
	mux.HandleFunc("GET /api/servers/{id}/files/contents", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		mu.Lock()
		defer mu.Unlock()
		f, ok := s.files["/"+strings.TrimPrefix(r.URL.Query().Get("file"), "/")]
		if !ok {
			http.Error(w, `{"error":"not found"}`, 404)
			return
		}
		io.WriteString(w, f)
	}))
	mux.HandleFunc("GET /api/servers/{id}/files/list-directory", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		mu.Lock()
		defer mu.Unlock()
		dir := path.Clean("/" + r.URL.Query().Get("directory"))
		if dir != "/" {
			dir += "/"
		}
		out, seen := []map[string]any{}, map[string]bool{}
		add := func(name string, file bool, size int) {
			if !seen[name] && name != "" {
				seen[name] = true
				now := time.Now().Format(time.RFC3339)
				out = append(out, map[string]any{"name": name, "created": now, "modified": now, "mode": "-rw-r--r--", "mode_bits": "644", "size": size, "directory": !file, "file": file, "symlink": false, "mime": "text/plain"})
			}
		}
		found := dir == "/"
		for n, b := range s.files {
			if rest, ok := strings.CutPrefix(n, dir); ok {
				found = true
				name, _, deep := strings.Cut(rest, "/")
				add(name, !deep, len(b))
			}
		}
		if !found {
			http.Error(w, `{"error":"no dir"}`, 404)
			return
		}
		js(w, out)
	}))
	type names struct {
		Root  string
		Files json.RawMessage
		File  string
		Name  string
		Path  string
	}
	mux.HandleFunc("POST /api/servers/{id}/files/delete", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		var in names
		json.NewDecoder(r.Body).Decode(&in)
		var list []string
		json.Unmarshal(in.Files, &list)
		mu.Lock()
		for _, f := range list {
			p := path.Join("/", in.Root, f)
			for n := range s.files {
				if n == p || strings.HasPrefix(n, p+"/") {
					delete(s.files, n)
				}
			}
		}
		mu.Unlock()
		w.WriteHeader(204)
	}))
	mux.HandleFunc("PUT /api/servers/{id}/files/rename", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		var in names
		json.NewDecoder(r.Body).Decode(&in)
		var list []struct{ From, To string }
		json.Unmarshal(in.Files, &list)
		mu.Lock()
		defer mu.Unlock()
		if s.state != "offline" {
			log.Println("!!! rename while", s.state)
		}
		for _, f := range list {
			a, b := path.Join("/", in.Root, f.From), path.Join("/", in.Root, f.To)
			for n := range s.files {
				if n == b || strings.HasPrefix(n, b+"/") {
					http.Error(w, `{"error":"target exists"}`, 400)
					return
				}
			}
			for n, v := range s.files {
				if n == a || strings.HasPrefix(n, a+"/") {
					delete(s.files, n)
					s.files[b+n[len(a):]] = v
				}
			}
		}
		w.WriteHeader(204)
	}))
	mux.HandleFunc("POST /api/servers/{id}/files/create-directory", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		var in names
		json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		s.files[path.Join("/", in.Path, in.Name)+"/"] = ""
		mu.Unlock()
		w.WriteHeader(204)
	}))
	mux.HandleFunc("POST /api/servers/{id}/files/decompress", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		var in names
		json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		defer mu.Unlock()
		b := s.files[path.Join("/", in.Root, in.File)]
		z, err := zip.NewReader(strings.NewReader(b), int64(len(b)))
		if err != nil {
			http.Error(w, `{"error":"`+err.Error()+`"}`, 500)
			return
		}
		for _, f := range z.File {
			rc, _ := f.Open()
			d, err := io.ReadAll(rc)
			if err != nil {
				http.Error(w, `{"error":"`+err.Error()+`"}`, 500)
				return
			}
			s.files[path.Join("/", in.Root, f.Name)] = string(d)
		}
		w.WriteHeader(204)
	}))
	mux.HandleFunc("GET /download/file", func(w http.ResponseWriter, r *http.Request) {
		part := strings.Split(r.URL.Query().Get("token"), ".")
		b, _ := base64.RawURLEncoding.DecodeString(part[1])
		var c struct {
			ID   string `json:"server_uuid"`
			File string `json:"file_path"`
		}
		json.Unmarshal(b, &c)
		mu.Lock()
		defer mu.Unlock()
		io.WriteString(w, all[c.ID].files[path.Join("/", c.File)])
	})
	mux.HandleFunc("POST /upload/file", func(w http.ResponseWriter, r *http.Request) {
		part := strings.Split(r.URL.Query().Get("token"), ".")
		b, _ := base64.RawURLEncoding.DecodeString(part[1])
		var c struct {
			ID string `json:"server_uuid"`
		}
		json.Unmarshal(b, &c)
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, "bad", 400)
			return
		}
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			d, _ := io.ReadAll(p)
			if len(d) > 100<<20 {
				http.Error(w, "too large", 400)
				return
			}
			mu.Lock()
			all[c.ID].files[path.Join("/", r.URL.Query().Get("directory"), p.FileName())] = string(d)
			mu.Unlock()
			log.Println("upload", r.URL.Query().Get("directory"), p.FileName(), len(d))
		}
	})
	mux.HandleFunc("POST /api/servers/{id}/files/write", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		s.files["/"+strings.TrimPrefix(r.URL.Query().Get("file"), "/")] = string(b)
		mu.Unlock()
		w.WriteHeader(204)
	}))
	mux.HandleFunc("POST /api/servers/{id}/backup", one(func(w http.ResponseWriter, r *http.Request, id string, s *srv) {
		var in struct{ UUID string }
		json.NewDecoder(r.Body).Decode(&in)
		go func() {
			time.Sleep(2 * time.Second)
			call("POST", "/backups/"+in.UUID, map[string]any{"checksum": "abc", "checksum_type": "sha1", "size": 104857600, "successful": true}, nil)
		}()
		w.WriteHeader(202)
	}))
	// для проверок: файлы сервера
	mux.HandleFunc("GET /debug", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		out := map[string]any{}
		for id, s := range all {
			out[id] = map[string]any{"state": s.state, "files": s.files, "port": s.port, "mem": s.mem, "invocation": s.cfg["invocation"], "env": s.cfg["environment"], "container": s.cfg["container"]}
		}
		js(w, out)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { log.Println("??", r.Method, r.URL); w.WriteHeader(204) })
	log.Fatal(http.ListenAndServe("127.0.0.1:8089", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("User-Agent", "Pelican Wings/v1.0.0 (id:testtokenid12345)")
		mux.ServeHTTP(w, r)
	})))
}
