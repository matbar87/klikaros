package core

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// AKP153E ma 15 klawiszy i trzy małe ekraniki, a nie ma pokręteł ani przycisków.
func TestViewBigScreen(t *testing.T) {
	e, _, _ := viewing(t)
	x, _ := second(t, e, config.Screen{Kind: config.AKP153})
	var spots []Spot
	for i := range 20 {
		spots = append(spots, Spot{Item: render.Item{Big: fmt.Sprint(i)}})
	}
	e.say(Entity{ID: "dluga", Kind: "value", State: "info", View: &Vista{Pages: []Scene{{Keys: []Spot{{Item: render.Item{Big: "a"}}}}, {Keys: spots}}}})
	nav := func(do string) *config.Key {
		return &config.Key{Entity: "core:nav", Press: &config.Action{Entity: "core:nav", Do: do}}
	}
	if err := x.update(func(p config.Part) error {
		n := p.Shape.Keys()
		p.Layout.Pages = []config.Page{{ID: "a", Name: "A", Keys: make([]*config.Key, n)}, {ID: "w", Name: "W", View: "m:dluga", Keys: make([]*config.Key, n)}}
		p.Layout.Pages[0].Keys[15] = &config.Key{Entity: "m:lampa"}
		p.Layout.Pages[1].Keys[10], p.Layout.Pages[1].Keys[14] = nav("prev"), nav("next")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	x.Reload()
	open1(t, x, "w")
	l := x.View().Looks
	if l[0].View == nil || l[10].View != nil || l[14].View != nil || l[15].State == "empty" {
		t.Errorf("widok z własnymi klawiszami: %+v %+v", l[14], l[15])
	}
	all := func() (s string) {
		for i := range 15 {
			s += item(x, i).Big + " "
		}
		return
	}
	seen := ""
	for range 3 { // klawisz „następna” przechodzi najpierw po podstronach widoku
		now := all()
		seen += now
		tap(x, panel.Key, 14)
		until(t, "dalej", func() bool { return all() != now })
	}
	for i := range 20 {
		if !strings.Contains(" "+seen, fmt.Sprintf(" %d ", i)) {
			t.Errorf("nie da się zobaczyć pola %d: %s", i, seen)
		}
	}
	until(t, "następna strona", func() bool { return x.View().Page == "a" })
}

// Klawisz zmiany strony na widoku działa także w wygaszaczu.
func TestViewSaverNav(t *testing.T) {
	e, _, _ := viewing(t)
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Panel.SaverViews = true
		for i := 2; i < len(c.Pages); i++ {
			if c.Pages[i].View != "" {
				c.Pages[i].Keys[5] = &config.Key{Entity: "core:nav", Press: &config.Action{Entity: "core:nav", Do: "home"}}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	_ = e.Do(config.Action{Entity: "core:panel", Do: "saver"})
	until(t, "widok", func() bool { return e.View().Saver && e.View().Looks[5].View == nil })
	tap(e, panel.Key, 5)
	until(t, "pierwsza strona", func() bool { v := e.View(); return !v.Saver && v.Page == e.layout.Pages[0].ID })
}

// Wyłączony telewizor da się z widoku włączyć, a własna nazwa kalendarza nie zabiera treści z widoku „Dziś”.
func TestViewOdd(t *testing.T) {
	e, _, _ := viewing(t)
	tv := Entity{ID: "tv", Name: "TV", Kind: "screen", State: "off", Actions: []Choice{{ID: "power"}, {ID: "toggle"}, {ID: "prev"}, {ID: "next"}}}
	e.say(tv)
	e.mu.Lock()
	k := e.viewOf("m:tv").Pages[0].Keys
	e.mu.Unlock()
	if k[4].Do != "power" || k[1].Text != "Wyłączony" || k[3].Do != "" || k[5].Do != "" {
		t.Errorf("wyłączony telewizor: %+v", k)
	}
	e.SetProvider("calendar", &module{})
	e.SetEntities("calendar", []Entity{{ID: "next", Name: "Następne", Kind: "value", State: "info", Big: "za 1 h", Label: "Dentysta"}})
	e.SetProvider("gra", &module{})
	e.SetEntities("gra", []Entity{{ID: "p", Name: "P", Kind: "player", State: "on", Card: &Item{Name: "Utwór", Art: "https://x/a.jpg"}, Actions: []Choice{{ID: "toggle"}}}})
	var from []string
	e.Picture = func(module, url string) string { from = append(from, module); return "" }
	e.mu.Lock()
	defer e.mu.Unlock()
	e.names["calendar:next"] = "Kalendarz"
	if v := e.viewOf(Home); !slices.ContainsFunc(v.Pages[0].Keys, func(s Spot) bool { return s.Text == "Dentysta" }) {
		t.Errorf("brak wydarzenia: %+v", v.Pages[0].Keys)
	}
	e.lastPlaying = "gra:p"
	for _, x := range e.entities {
		if x.Kind != "player" && x.Card != nil {
			x.State = "off"
			e.entities[x.ID] = x
		}
	}
	e.sheet(playing, e.viewOf(playing), 0, nil)
	if len(from) == 0 || slices.Contains(from, "core") {
		t.Errorf("okładkę pobiera %v", from)
	}
}

// Na planszy alarmu nic się nie ucina, a odczyt z jednostką zostaje na jednym klawiszu.
func TestAlertBoards(t *testing.T) {
	at := func(l render.Look) string {
		if l.Cut != nil {
			return l.Cut.Text
		}
		return l.Big + l.Text
	}
	for _, c := range []struct{ big, text, want string }{
		{"Koniec", "Herbata", "HERB|ATA|KO|NI|EC"},
		{"Koniec", "Sos Pomidorów", "Sos|Pomidorów|KO|NI|EC"},
		{"450 µg/m³", "PM10 w salonie", "PM10 w|salonie||450 µg/m³|"},
		{"1 250 W", "Suszarka", "SUSZ|ARKA||1 250 W|"},
		{"−3,5°", "Mróz", "MR|ÓZ||−3,5°|"},
		{"za 15 min", "Dentysta", "DENT|YSTA|za|15|min"},
		{"Jutro", "Wystaw: Papier i plastik", "JUT|RO|Wystaw:|Papier i|plastik"},
		{"", "Weź leki", "Weź|leki|||"},
	} {
		l := (Alert{Big: c.big, Text: c.text}).looks()
		var got []string
		for _, x := range l[1:] {
			got = append(got, at(x))
			if x.Big != "" && !render.Fits(x.Big, 0.2) {
				t.Errorf("ucięte: %q", x.Big)
			}
		}
		if s := strings.Join(got, "|"); s != c.want {
			t.Errorf("%s / %s: %s", c.big, c.text, s)
		}
	}
}
