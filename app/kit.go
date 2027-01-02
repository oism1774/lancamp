package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Набор (лаунчер, настройки, Java) лежит в S3. var - чтобы подменять в тестах.
var filesURL = "https://lancamp-files-khandev.s3.eu-north-1.amazonaws.com"

var errOffline = errors.New("Can't reach the camp. Check your internet and try again.")

// Общего таймаута нет: набор качается долго. Зависшее соединение ловит download.
var web = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
	TLSHandshakeTimeout:   10 * time.Second,
	ResponseHeaderTimeout: 15 * time.Second,
}}

// state - что установлено. ETag - отпечаток файла в S3: файл заменили, ETag другой.
type state struct {
	KitETag string            `json:"kitETag"`
	AppETag string            `json:"appETag"`
	Files   map[string]string `json:"files"` // файл набора -> отпечаток того, что мы поставили
}

func loadState(dir string) state {
	var s state
	if data, err := os.ReadFile(filepath.Join(dir, "state.json")); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func saveState(dir string, s state) error {
	data, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "state.json")
	if err := os.WriteFile(file+".tmp", data, 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

type remoteFile struct {
	etag     string
	size     int64
	modified time.Time
	version  string // у самой программы
}

// head спрашивает у S3 только заголовки файла, сам файл не качает.
func head(name string, timeout time.Duration) (remoteFile, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, filesURL+"/"+name, nil)
	if err != nil {
		return remoteFile{}, err
	}
	resp, err := web.Do(req)
	if err != nil {
		return remoteFile{}, errOffline
	}
	resp.Body.Close()
	r := remoteFile{etag: resp.Header.Get("ETag"), size: resp.ContentLength}
	if resp.StatusCode != http.StatusOK || r.etag == "" || r.size <= 0 {
		return remoteFile{}, fmt.Errorf("The camp's files are not available (%d). Try again later.", resp.StatusCode)
	}
	r.modified, _ = http.ParseTime(resp.Header.Get("Last-Modified"))
	if v := resp.Header.Get("x-amz-meta-version"); versionRe.MatchString(v) {
		r.version = v
	}
	return r, nil
}

// download качает файл. Связь оборвалась - продолжает с того же места.
func download(name, dst string, want remoteFile, progress func(done, total int64)) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()

	var done int64
	for try := 0; try < 6; {
		before := done
		err = downloadPart(f, name, want, &done, progress)
		if err == nil && done == want.size {
			return f.Close()
		}
		if errors.Is(err, errChanged) || errors.Is(err, errDisk) {
			return err
		}
		if done > before {
			try = 0 // дело идёт, счётчик неудач заново
		} else {
			try++
		}
		time.Sleep(retryPause)
	}
	return errOffline
}

var (
	retryPause   = 2 * time.Second
	stallTimeout = 30 * time.Second
	errChanged   = errors.New("The camp's files changed during the download. Try again.")
	errDisk      = errors.New("Can't save the download. Check the free space on your disk.")
)

func downloadPart(f *os.File, name string, want remoteFile, done *int64, progress func(done, total int64)) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stall := time.AfterFunc(stallTimeout, cancel) // 30 секунд ни байта - рвём и пробуем снова
	defer stall.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, filesURL+"/"+name, nil)
	if err != nil {
		return err
	}
	req.Header.Set("If-Match", want.etag) // только та же версия файла
	status := http.StatusOK
	if *done > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", *done))
		status = http.StatusPartialContent
	}
	resp, err := web.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed {
		return errChanged
	}
	if resp.StatusCode != status {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	body := io.LimitReader(resp.Body, want.size-*done)
	buf := make([]byte, 128<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			stall.Reset(stallTimeout)
			if _, werr := f.WriteAt(buf[:n], *done); werr != nil {
				return errDisk
			}
			*done += int64(n)
			progress(*done, want.size)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// skipped - файлы, которые из архива не берём: чужой вход и старую версию программы.
func skipped(name string) bool {
	switch strings.ToLower(path.Base(name)) {
	case "accounts.json", "lancamp", "lancamp.exe":
		return strings.Count(name, "/") <= 1 // в корне архива или в его единственной папке
	}
	return false
}

// unpack распаковывает архив в пустую папку и возвращает отпечатки файлов.
// CRC внутри zip и gzip проверяется сам: битый архив даст ошибку.
func unpack(archive, dst string, progress func(done, total int64)) (map[string]string, error) {
	files := map[string]string{}
	var err error
	if strings.HasSuffix(archive, ".zip") {
		err = unpackZip(archive, dst, files, progress)
	} else {
		err = unpackTar(archive, dst, files, progress)
	}
	return files, err
}

func unpackZip(archive, dst string, files map[string]string, progress func(done, total int64)) error {
	z, err := zip.OpenReader(archive)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return err
	}
	defer z.Close()
	var done, total int64
	for _, f := range z.File {
		total += int64(f.UncompressedSize64)
	}
	for _, f := range z.File {
		name := strings.ReplaceAll(f.Name, `\`, "/") // PowerShell пишет пути с обратной чертой
		if strings.HasSuffix(name, "/") || skipped(name) {
			continue
		}
		if !f.Mode().IsRegular() {
			return fmt.Errorf("unexpected entry %q", name)
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		err = writeFile(dst, name, r, 0o755, files)
		r.Close()
		if err != nil {
			return err
		}
		done += int64(f.UncompressedSize64)
		progress(done, total)
	}
	return nil
}

func unpackTar(archive, dst string, files map[string]string, progress func(done, total int64)) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	g, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	t := tar.NewReader(g)
	for {
		h, err := t.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, g) // дочитываем до CRC в конце
			return err
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return err
		}
		name := path.Clean(h.Name)
		if h.Typeflag == tar.TypeDir || h.Typeflag == tar.TypeXGlobalHeader || skipped(name) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeReg:
			err = writeFile(dst, name, t, h.FileInfo().Mode().Perm()|0o600, files)
		case tar.TypeSymlink:
			err = writeLink(dst, name, h.Linkname, files)
		case tar.TypeLink:
			err = copyInside(dst, name, path.Clean(h.Linkname), files)
		default:
			err = fmt.Errorf("unexpected entry %q", name)
		}
		if err != nil {
			return err
		}
		if pos, err := f.Seek(0, io.SeekCurrent); err == nil {
			progress(pos, st.Size())
		}
	}
}

// safePath не выпускает файлы архива за пределы папки (../../ и абсолютные пути).
func safePath(dst, name string) (string, error) {
	local := filepath.FromSlash(name)
	if !filepath.IsLocal(local) {
		return "", fmt.Errorf("unsafe path %q", name)
	}
	p := filepath.Join(dst, local)
	return p, os.MkdirAll(filepath.Dir(p), 0o755)
}

func writeFile(dst, name string, r io.Reader, mode fs.FileMode, files map[string]string) error {
	p, err := safePath(dst, name)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	files[name] = hex.EncodeToString(h.Sum(nil))
	return err
}

func writeLink(dst, name, link string, files map[string]string) error {
	p, err := safePath(dst, name)
	if err != nil {
		return err
	}
	if path.IsAbs(link) || !filepath.IsLocal(filepath.FromSlash(path.Join(path.Dir(name), link))) {
		return fmt.Errorf("unsafe link %q", name)
	}
	files[name] = "link:" + link
	return os.Symlink(link, p)
}

func copyInside(dst, name, from string, files map[string]string) error {
	src, err := safePath(dst, from)
	if err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	return writeFile(dst, name, f, st.Mode().Perm(), files)
}

// kitRoot: в архиве всё лежит в одной папке LANCamp/. Находим её и убираем
// из имён файлов.
func kitRoot(dir string, files map[string]string) (string, map[string]string, error) {
	if launcherPath(dir) != "" {
		return dir, files, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, err
	}
	if len(entries) == 1 && entries[0].IsDir() && launcherPath(filepath.Join(dir, entries[0].Name())) != "" {
		prefix := entries[0].Name() + "/"
		out := make(map[string]string, len(files))
		for k, v := range files {
			out[strings.TrimPrefix(k, prefix)] = v
		}
		return filepath.Join(dir, entries[0].Name()), out, nil
	}
	return "", nil, errors.New("there is no launcher in the archive")
}

// applyKit переносит новый набор поверх старого и не трогает лишнего:
//   - файл набора не менялся с прошлого раза - остаётся как есть, со всеми правками игрока;
//   - файл пропал из набора - удаляется;
//   - всё, чего в наборе не было (миры, настройки, вход, скачанная игра), не трогаем.
func applyKit(root, kit string, old, files map[string]string) error {
	for name, sum := range files {
		p, err := safePath(kit, name)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(p); err == nil && old[name] == sum {
			continue
		}
		if err := os.Rename(filepath.Join(root, filepath.FromSlash(name)), p); err != nil {
			return err
		}
	}
	for name := range old {
		if _, ok := files[name]; ok || !filepath.IsLocal(filepath.FromSlash(name)) {
			continue
		}
		if err := os.Remove(filepath.Join(kit, filepath.FromSlash(name))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// etagMatches сверяет файл с ETag. Для целой загрузки ETag - это MD5 файла,
// для загрузки частями - MD5 от MD5 частей, размер части перебираем.
func etagMatches(file, etag string) bool {
	etag = strings.Trim(etag, `"`)
	data, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	sum, parts, multi := strings.Cut(etag, "-")
	if !multi {
		m := md5.Sum(data)
		return hex.EncodeToString(m[:]) == sum
	}
	n, _ := strconv.Atoi(parts)
	for _, mb := range []int{5, 8, 10, 16, 32, 64} {
		size := mb << 20
		if (len(data)+size-1)/size != n {
			continue
		}
		var all []byte
		for i := 0; i < len(data); i += size {
			m := md5.Sum(data[i:min(i+size, len(data))])
			all = append(all, m[:]...)
		}
		m := md5.Sum(all)
		if hex.EncodeToString(m[:]) == sum {
			return true
		}
	}
	return false
}

// launcherSource - исходники той версии Freesm, что лежит в наборе: этого просит GPLv3.
// Обновил Freesm в наборе - поменяй версию здесь, в page.html, ui/ru.json и ui/licenses.txt.
const launcherSource = "https://github.com/FreesmTeam/FreesmLauncher/tree/3.0.0"

// ownSource - исходники самого LANCamp.
const ownSource = "https://github.com/oism1774/lancamp"
