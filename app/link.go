package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// Сервис lancamp-link: заводит аккаунт LANCamp тому, кто вошёл через Ely.by.
var linkURL = "https://mcauth.dev.khandev.xyz/lancamp/ely"

// errNoLink: сервис не работает. Тогда играем прямо как игрок Ely.by.
var errNoLink = errors.New("the link service is not available")

type inviteError struct{ text string }

func (e inviteError) Error() string { return e.text }

// linkEly меняет вход Ely.by на вход LANCamp. Токен Ely.by уходит только в сам
// Ely.by: сервис узнаёт, кто мы, у него, как это делает сервер Minecraft.
func linkEly(ely *session, invite string) (*session, error) {
	var ticket struct{ ServerID string }
	code, err := postJSON(linkURL+"/start", struct{}{}, &ticket)
	if err != nil || code != http.StatusOK || ticket.ServerID == "" {
		return nil, errNoLink
	}
	code, err = postJSON(elyURL+"/sessionserver/session/minecraft/join", map[string]string{
		"accessToken": ely.AccessToken, "selectedProfile": ely.Profile.ID, "serverId": ticket.ServerID,
	}, nil)
	if err != nil || code >= 300 {
		return nil, errors.New("Ely.by didn't confirm your account. Try again.")
	}
	var out struct {
		session
		Error      string
		NeedInvite bool
	}
	code, err = postJSON(linkURL+"/finish", map[string]string{
		"username": ely.Profile.Name, "serverId": ticket.ServerID, "invite": strings.TrimSpace(invite),
	}, &out)
	switch {
	case err != nil:
		return nil, errors.New("The camp can't sign you in right now. Try again later.")
	case out.NeedInvite:
		return nil, inviteError{out.Error}
	case code != http.StatusOK && out.Error != "":
		return nil, errors.New(out.Error)
	case code != http.StatusOK || out.AccessToken == "" || out.ClientToken == "" || out.Profile.ID == "" || out.Profile.Name == "":
		return nil, errors.New("The camp can't sign you in right now. Try again later.")
	}
	s := out.session
	s.root = authURL
	return &s, nil
}

func postJSON(url string, in, out any) (int, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return 0, err
	}
	client := &http.Client{Timeout: 40 * time.Second}
	resp, err := client.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || out == nil {
		return resp.StatusCode, err
	}
	return resp.StatusCode, json.Unmarshal(data, out)
}
