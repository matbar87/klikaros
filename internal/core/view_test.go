package core

import (
	"slices"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// viewing daje panel z trzema stronami widoków: głośnik, klimatyzator i widok modułu z dwiema podstronami.
func viewing(t *testing.T) (*Engine, *module, *usb) {
	t.Helper()
	e, m, u := setup(t, true)
	e.SetEntities("m", []Entity{
		{ID: "box", Name: "Salon", Kind: "speaker", State: "on", Icon: "speaker", Card: &Item{Name: "Utwór", Detail: "Zespół"}, Levels: []Level{{ID: "volume", Label: "Głośność", Value: 30}, {ID: "position", Max: 200, Value: 50, Unit: Time}},
			Actions: []Choice{{ID: "toggle"}, {ID: "next"}, {ID: "prev"}, {ID: "mute"}}},
		{ID: "ac", Name: "Klima", Kind: "climate", State: "on", Levels: []Level{{ID: "temp", Label: "Temperatura", Value: 22, Min: 16, Max: 30, Unit: "°"}}, Actions: []Choice{{ID: "toggle"}, {ID: "mode:cool", On: true}, {ID: "quiet"}}},
		{ID: "pogoda", Name: "Pogoda", Kind: "value", State: "info", Big: "21°", View: &Vista{Pages: []Scene{
			{Back: render.Back{Kind: "sky", Sky: "sun", Hour: 2}, Keys: []Spot{{}, {Item: render.Item{Big: "21°"}}, {Item: render.Item{Low: "Dalej", Press: true}, Do: "@view:1"}, {Item: render.Item{Icon: "lamp", Press: true}, Entity: "ac", Do: "toggle"}}},
			{Back: render.Back{Kind: "sky", Plain: true}, Auto: true, Keys: []Spot{{Item: render.Item{Big: "dni"}}}}}}},
	})
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Panel.ViewSec, c.Panel.ViewWait, c.Panel.SaverMin = 1, 1, 0
		c.Pages = append(c.Pages, config.Page{ID: "vg", Name: "Gra", View: "m:box"}, config.Page{ID: "vk", Name: "Klima", View: "m:ac"}, config.Page{ID: "vp", Name: "Pogoda", View: "m:pogoda"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	return e, m, u
}

func (m *module) list() []string { m.mu.Lock(); defer m.mu.Unlock(); return slices.Clone(m.calls) }

func open1(t *testing.T, e *Engine, id string) {
	t.Helper()
	if err := e.Do(config.Action{Entity: "core:page." + id, Do: "open"}); err != nil {
		t.Fatal(err)
	}
}

func item(e *Engine, i int) render.Item {
	if v := e.View().Looks[i].View; v != nil {
		return v.Item
	}
	return render.Item{}
}

func tap(e *Engine, k panel.Kind, i int) {
	e.Input(panel.Event{Kind: k, Index: i, Down: true})
	e.Input(panel.Event{Kind: k, Index: i})
}

func TestViewPages(t *testing.T) {
	e, m, _ := viewing(t)
	open1(t, e, "vg")
	if item(e, 1).Text != "Utwór" || !item(e, 4).Press || !item(e, 4).On || item(e, 4).Ring < 0.2 {
		t.Fatalf("odtwarzacz: %+v", e.View().Looks)
	}
	tap(e, panel.Key, 5)
	until(t, "następny utwór", func() bool { return slices.Contains(m.list(), "box next") })
	tap(e, panel.Knob, left)
	until(t, "wyciszenie", func() bool { return slices.Contains(m.list(), "box mute") })
	e.Input(panel.Event{Kind: panel.Turn, Index: right, Delta: -1})
	until(t, "poprzedni utwór", func() bool { return slices.Contains(m.list(), "box prev") })

	e.Input(panel.Event{Kind: panel.Turn, Index: big, Delta: 1}) // duże pokrętło przechodzi do następnego widoku
	until(t, "klimatyzator", func() bool { return e.View().Page == "vk" && item(e, 2).Low == "Chłodzenie" })
	tap(e, panel.Key, 5)
	until(t, "cieplej", func() bool { return item(e, 1).Big == "23°" })
	e.Input(panel.Event{Kind: panel.Turn, Index: big, Delta: 1})
	until(t, "druga podstrona klimatyzatora", func() bool { return item(e, 0).Low == "Cicho" || item(e, 0).Icon != "" && item(e, 0).Press })
	e.Input(panel.Event{Kind: panel.Turn, Index: big, Delta: 1})
	until(t, "pogoda", func() bool { return e.View().Page == "vp" && item(e, 1).Big == "21°" })
	tap(e, panel.Key, 3) // polecenie dla innego urządzenia tego modułu
	until(t, "przełączenie", func() bool { return slices.Contains(m.list(), "ac toggle") })
	tap(e, panel.Key, 2)
	until(t, "podstrona", func() bool { return item(e, 0).Big == "dni" })
	e.Input(panel.Event{Kind: panel.Turn, Index: big, Delta: 1})
	until(t, "od początku", func() bool { return e.View().Page == "vg" })

	// Klawisz użytkownika leży na widoku, a jego pokrętło jest ważniejsze.
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[3].Keys = make([]*config.Key, 6)
		c.Pages[3].Keys[1] = &config.Key{Entity: "m:ac"}
		c.Pages[3].Knobs[left] = &config.Control{Press: &config.Action{Entity: "m:ac", Do: "quiet"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	until(t, "własny klawisz", func() bool { l := e.View().Looks; return l[1].View == nil && l[0].View != nil })
	tap(e, panel.Knob, left)
	until(t, "własne pokrętło", func() bool { return slices.Contains(m.list(), "ac quiet") })
}

func TestViewGallery(t *testing.T) {
	e, _, _ := viewing(t)
	var ids []string
	for _, v := range e.Views() {
		ids = append(ids, v.ID)
		if l, _, ok := e.ViewLooks(v.ID, 0); !ok || l[0].View == nil {
			t.Errorf("widok %s nie ma obrazu", v.ID)
		}
	}
	if !slices.Equal(ids, []string{"core:home", "core:playing", "m:ac", "m:pogoda", "m:box"}) {
		t.Error(ids)
	}
	for _, x := range e.Entities() {
		if x.View != nil {
			t.Error("widok nie powinien trafiać do listy urządzeń")
		}
	}
	// Na większym ekranie następne podstrony mieszczą się obok pierwszej.
	e.mu.Lock()
	defer e.mu.Unlock()
	e.shape = config.Shape{Cols: 5, Rows: 3}
	l, _, n := e.sheet("m:pogoda", e.viewOf("m:pogoda"), 0, nil)
	if n != 1 || l[1].View.Item.Big != "21°" || l[3].View.Item.Big != "dni" {
		t.Errorf("duży ekran: %d %+v", n, l[3].View.Item)
	}
}

func TestViewTurning(t *testing.T) {
	e, m, _ := viewing(t)
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Panel.SaverViews = true
		c.Pages[4].Still = true // klimatyzator nie bierze udziału
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	if err := e.Do(config.Action{Entity: "core:panel", Do: "saver"}); err != nil {
		t.Fatal(err)
	}
	until(t, "odtwarzacz na wygaszaczu", func() bool { return e.View().Saver && item(e, 1).Text == "Utwór" })
	until(t, "pogoda po chwili", func() bool { return item(e, 1).Big == "21°" })
	until(t, "podstrona po chwili", func() bool { return item(e, 0).Big == "dni" })
	until(t, "znowu odtwarzacz", func() bool { return item(e, 1).Text == "Utwór" })
	tap(e, panel.Key, 5) // przycisk działa, a wygaszacz zostaje
	until(t, "następny utwór", func() bool { return slices.Contains(m.list(), "box next") })
	if !e.View().Saver {
		t.Error("przycisk widoku wyłączył wygaszacz")
	}
	e.mu.Lock()
	if e.glow() != e.light() {
		t.Error("używany widok powinien świecić normalnie")
	}
	e.mu.Unlock()
	tap(e, panel.Key, 1)
	until(t, "koniec wygaszacza", func() bool { return !e.View().Saver })

	// Bez niczego do pokazania wracają klawisze wygaszacza.
	e.SetEntities("m", nil)
	if err := e.Do(config.Action{Entity: "core:panel", Do: "saver"}); err != nil {
		t.Fatal(err)
	}
	until(t, "klawisze wygaszacza", func() bool { return e.View().Looks[1].View == nil })

	// Widoki zmieniają się też bez wygaszacza, ale dopiero chwilę po dotknięciu.
	e, _, _ = viewing(t)
	if err := e.Cfg.Update(func(c *config.Config) error { c.Panel.ViewAuto = true; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	open1(t, e, "vg")
	until(t, "sam przeszedł dalej", func() bool { return e.View().Page != "vg" })
	open1(t, e, "dwa")
	time.Sleep(1500 * time.Millisecond)
	if e.View().Page != "dwa" {
		t.Error("zwykła strona nie może się zmieniać")
	}
	e.mu.Lock()
	e.layout.Pages[1].Still, e.page = true, 1
	e.mu.Unlock()
	time.Sleep(1500 * time.Millisecond)
	if e.View().Page != e.layout.Pages[1].ID {
		t.Error("widok wyłączony ze zmieniania nie może się zmieniać")
	}
}
