package main

import (
	"errors"
	"log"
	"slices"
	"strings"
)

// Обязательные моды мира: хозяин выбирает, программа ставит их всем, кто в этот
// мир заходит. Проверить игрока сам Paper не может, поэтому всё держится на
// программе. MustOff - рубильник: список остаётся, но никому не ставится.

const maxMust = 30

type mustOut struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// mustOf - что программа должна поставить для мира.
func (s *server) mustOf(w campWorld) []mustOut {
	out := []mustOut{}
	if s.mods == nil || w.MustOff || w.Game != "" { // моды лагеря собраны под его версию
		return out
	}
	for _, a := range s.mods.get().Mods {
		if slices.Contains(w.Must, a.ID) {
			out = append(out, mustOut{a.ID, a.Title})
		}
	}
	return out
}

// mustPage - вкладка "Моды" в админке мира.
func (c *camp) mustPage(w campWorld) map[string]any {
	type item struct {
		mustOut
		Slug   string `json:"slug"`
		Number string `json:"number"`
	}
	list := []item{}
	if c.s.mods != nil {
		l := c.s.mods.get()
		for _, a := range l.Mods {
			if slices.Contains(w.Must, a.ID) {
				list = append(list, item{mustOut{a.ID, a.Title}, a.Slug, l.Files[a.ID].Number})
			}
		}
	}
	return map[string]any{"must": list, "off": w.MustOff}
}

func (c *camp) setMust(w campWorld, id, act string) error {
	edit := func(f func(w *campWorld) error) error {
		return c.change(func(l *[]space) error {
			_, now := findWorld(*l, w.ID)
			if now == nil {
				return errNoWorld
			}
			return f(now)
		})
	}
	switch act {
	case "on", "off":
		return edit(func(w *campWorld) error { w.MustOff = act == "off"; return nil })
	case "remove":
		return edit(func(w *campWorld) error {
			w.Must = slices.DeleteFunc(w.Must, func(x string) bool { return x == id })
			return nil
		})
	case "add", "update":
	default:
		return errPath
	}
	m := c.s.mods
	if m == nil {
		return errPath
	}
	m.op.Lock() // держим до конца: пока вписываем мод в мир, его не уберут из одобренных
	defer m.op.Unlock()
	l := m.get()
	if act == "update" || !l.approved(id) {
		next, err := m.approve(l, id)
		if err != nil {
			var ue userError
			if errors.As(err, &ue) {
				return err
			}
			log.Println("mods:", err)
			return userError{text: "Modrinth isn't answering. Try again later."}
		}
		if err := m.save(next); err != nil {
			return err
		}
		l = next
	}
	for _, a := range l.Mods {
		if a.ID == id && a.Kind != "mod" {
			return userError{text: a.Title + " is not a mod."}
		}
	}
	return edit(func(w *campWorld) error {
		if slices.Contains(w.Must, id) {
			return nil
		}
		if len(w.Must) >= maxMust {
			return userError{text: "Too many mods for one world."}
		}
		w.Must = append(w.Must, id)
		return nil
	})
}

func (l modList) approved(id string) bool {
	return slices.ContainsFunc(l.Mods, func(a approvedMod) bool { return a.ID == id })
}

// needed: в каких мирах мод обязателен. Такой из одобренных убирать нельзя.
func (c *camp) needed(id string) error {
	names := []string{}
	for _, sp := range c.view() {
		for _, w := range sp.Worlds {
			if slices.Contains(w.Must, id) {
				names = append(names, w.Name)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	return userError{text: "This mod is required in: " + strings.Join(names, ", ") + ". Take it out there first."}
}
