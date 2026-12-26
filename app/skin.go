package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var skinClient = &http.Client{Timeout: 15 * time.Second}

// Ely.by и Mojang отдают профиль игрока в одном и том же формате.
var (
	elyURL        = "https://account.ely.by/api/authlib-injector"
	mojangURL     = "https://api.mojang.com"
	mojangSession = "https://sessionserver.mojang.com"
)

var errNoPlayer = errors.New("no such player")

// skinRef - где лежит скин и какие у него руки. Пустой адрес - скина нет.
type skinRef struct{ URL, Model string }

func getJSON(link string, out any) error {
	resp, err := skinClient.Get(link)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
	case http.StatusNoContent, http.StatusNotFound:
		return errNoPlayer
	}
	return fmt.Errorf("status %d", resp.StatusCode)
}

func profileSkin(link string) (skinRef, error) {
	var p struct {
		Properties []struct{ Name, Value string }
	}
	if err := getJSON(link, &p); err != nil {
		return skinRef{}, err
	}
	var t struct {
		Textures struct {
			Skin struct {
				URL      string
				Metadata struct{ Model string }
			}
		}
	}
	for _, prop := range p.Properties {
		if prop.Name == "textures" {
			value, err := base64.StdEncoding.DecodeString(prop.Value)
			if err != nil {
				return skinRef{}, err
			}
			_ = json.Unmarshal(value, &t) // пустые текстуры - скина нет
		}
	}
	return skinRef{t.Textures.Skin.URL, t.Textures.Skin.Metadata.Model}, nil
}

func (s skinRef) image() ([]byte, error) {
	u, err := url.Parse(s.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("bad skin address")
	}
	resp, err := skinClient.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode != http.StatusOK || !bytes.HasPrefix(data, []byte("\x89PNG")) {
		return nil, fmt.Errorf("skin image: status %d", resp.StatusCode)
	}
	return data, nil
}

// currentSkin берёт из Drasl скин игрока: картинку и модель. nil - скина нет.
func currentSkin(kit string) (image []byte, model string, err error) {
	id, _ := playerToken(kit)
	if id == "" {
		return nil, "", errors.New("Sign in first.")
	}
	ref, err := profileSkin(authURL + "/sessionserver/session/minecraft/profile/" + url.PathEscape(id))
	if err != nil || ref.URL == "" {
		return nil, "", err
	}
	image, err = ref.image()
	return image, ref.Model, err
}

// elySkin - какой скин сейчас надет на Ely.by. Аккаунт, созданный через
// Ely.by, носит тот же UUID. errNoPlayer - это аккаунт лагеря, с Ely.by он не связан.
func elySkin(kit string) (skinRef, error) {
	id, _ := playerToken(kit)
	if id == "" {
		return skinRef{}, errors.New("Sign in first.")
	}
	return profileSkin(elyURL + "/sessionserver/session/minecraft/profile/" + url.PathEscape(strings.ReplaceAll(id, "-", "")))
}

// wearEly надевает скин, который сейчас на игроке Ely.by с этим ником.
func wearEly(kit, nick string) error {
	ref, err := playerSkin(elyURL+"/api", elyURL+"/sessionserver", nick)
	if errors.Is(err, errNoPlayer) || (err == nil && ref.URL == "") {
		return errors.New("There is no skin on this Ely.by account yet.")
	}
	var image []byte
	if err == nil {
		image, err = ref.image()
	}
	if err != nil {
		return errors.New("Can't look that up right now. Try again.")
	}
	return uploadSkin(kit, image, ref.Model == "slim")
}

func playerSkin(api, session, nick string) (skinRef, error) {
	id, err := playerID(api, nick)
	if err != nil {
		return skinRef{}, err
	}
	return profileSkin(session + "/session/minecraft/profile/" + url.PathEscape(id))
}

func playerID(api, nick string) (string, error) {
	var p struct{ ID string }
	if err := getJSON(api+"/users/profiles/minecraft/"+url.PathEscape(nick), &p); err != nil {
		return "", err
	}
	if p.ID == "" {
		return "", errNoPlayer
	}
	return p.ID, nil
}

// skinOf находит скин по нику: сначала среди лицензий, потом на Ely.by.
func skinOf(nick string) (image []byte, model string, err error) {
	ref, err := playerSkin(mojangURL, mojangSession, nick)
	if err != nil || ref.URL == "" {
		if other, err2 := playerSkin(elyURL+"/api", elyURL+"/sessionserver", nick); err2 == nil {
			ref, err = other, nil
		} else if err == nil || errors.Is(err, errNoPlayer) {
			err = err2
		}
	}
	if err != nil {
		return nil, "", err
	}
	if ref.URL == "" {
		return nil, "", errNoPlayer
	}
	image, err = ref.image()
	return image, ref.Model, err
}

// uploadSkin ставит свой скин. Ошибки - текстом, который можно показать.
func uploadSkin(kit string, image []byte, slim bool) error {
	cfg, err := png.DecodeConfig(bytes.NewReader(image))
	if err != nil {
		return errors.New("This is not a PNG picture.")
	}
	if cfg.Width != 64 || (cfg.Height != 64 && cfg.Height != 32) { // 64x32 - старый формат
		return fmt.Errorf("This picture is %d by %d. A skin is 64 by 64.", cfg.Width, cfg.Height)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if slim {
		form.WriteField("model", "slim")
	} else {
		form.WriteField("model", "")
	}
	f, err := form.CreateFormFile("file", "skin.png")
	if err != nil {
		return err
	}
	f.Write(image)
	form.Close()
	return skinRequest(kit, http.MethodPut, form.FormDataContentType(), &body)
}

// resetSkin убирает свой скин и просит lancamp-link сразу принести скин с Ely.by.
func resetSkin(kit string) error {
	// Сначала убеждаемся, что взамен есть что надеть, и только потом снимаем.
	if _, err := elySkin(kit); errors.Is(err, errNoPlayer) {
		return errors.New("This account isn't linked to Ely.by.")
	} else if err != nil {
		return errors.New("Can't look that up right now. Try again.")
	}
	if err := skinRequest(kit, http.MethodDelete, "", nil); err != nil {
		return err
	}
	id, _ := playerToken(kit)
	// Не вышло - не беда: сервис сам обходит всех раз в 5 минут.
	if resp, err := skinClient.Post(linkURL+"/skin?player="+url.QueryEscape(id), "", nil); err == nil {
		resp.Body.Close()
	}
	return nil
}

func skinRequest(kit, method, contentType string, body io.Reader) error {
	id, token := playerToken(kit)
	if id == "" {
		return errors.New("Sign in first.")
	}
	req, err := http.NewRequest(method, authURL+"/api/user/profile/"+url.PathEscape(strings.ReplaceAll(id, "-", ""))+"/skin", body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := skinClient.Do(req)
	if err != nil {
		return errors.New("Can't reach the camp. Check your internet and try again.")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errors.New("Your sign-in has expired. Sign out and sign in again.")
	}
	return fmt.Errorf("The camp didn't take this skin (error %d). Try again later.", resp.StatusCode)
}
