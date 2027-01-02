package core

import (
	"image"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// glass udaje ekran dotykowy.
type glass struct {
	mu    sync.Mutex
	parts [][]image.Rectangle
	light int
	ev    chan panel.Event
	once  sync.Once
}

func (l *glass) Name() string               { return "ekran" }
func (l *glass) SendsRelease() bool         { return true }
func (l *glass) Events() <-chan panel.Event { return l.ev }
func (l *glass) SetBrightness(v int) error  { l.mu.Lock(); l.light = v; l.mu.Unlock(); return nil }
func (l *glass) Close() error               { l.once.Do(func() { close(l.ev) }); return nil }
func (l *glass) Size() image.Point          { return image.Pt(480, 320) }
func (l *glass) Draw(_ *image.RGBA, p []image.Rectangle) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.parts = append(l.parts, slices.Clone(p))
	return nil
}
func (l *glass) last() []image.Rectangle {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.parts) == 0 {
		return nil
	}
	return l.parts[len(l.parts)-1]
}

// second dodaje drugi ekran.
func second(t *testing.T, e *Engine, s config.Screen) (*Engine, *glass) {
	t.Helper()
	s.ID, s.Name, s.Panel, s.Layout = "drugi", "Drugi", config.Panel{Brightness: 60}, config.NewLayout(s.Shape())
	if err := e.Cfg.Update(func(c *config.Config) error { c.Screens = append(c.Screens, s); return nil }); err != nil {
		t.Fatal(err)
	}
	x, l := e.Open("drugi"), &glass{ev: make(chan panel.Event)}
	go x.Attach(l)
	t.Cleanup(func() { e.Drop("drugi") })
	until(t, "drugi ekran", func() bool { return x.View().Panel == "ekran" && l.last() != nil })
	return x, l
}

func see(t *testing.T, e *Engine, what string, ok func(render.Look) bool) int {
	t.Helper()
	at := -1
	until(t, what, func() bool { at = slices.IndexFunc(e.View().Looks, ok); return at >= 0 })
	return at
}

func label(s string) func(render.Look) bool {
	return func(l render.Look) bool { return l.Label == s || l.Text == s }
}

// Dwa ekrany dzielą urządzenia, ale każdy ma własne strony i wygaszacz.
func TestSecondScreen(t *testing.T) {
	e, m, _ := setup(t, true)
	x, l := second(t, e, config.Screen{Kind: config.GPIO, Model: "ws35a", Grid: "4x3"})
	if n := len(x.View().Looks); n != 12 {
		t.Fatalf("klawiszy: %d", n)
	}
	if r := l.last(); len(r) != 1 || r[0] != image.Rect(0, 0, 480, 320) {
		t.Errorf("pierwszy obraz ma być cały: %v", r)
	}
	lay := x.layout
	lay.Pages[0].Keys[7] = &config.Key{Entity: "m:lampa", Press: &config.Action{Entity: "m:lampa", Do: "toggle"}}
	lay.Pages = append(lay.Pages, config.Page{ID: "b", Name: "B"})
	if err := e.Cfg.Update(func(c *config.Config) error { c.Screens[0].Layout = lay; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	until(t, "lampa na drugim ekranie", func() bool { return x.View().Looks[7].Big == "40%" })
	m.take()
	until(t, "tylko jedno pole", func() bool { r := l.last(); return len(r) == 1 && r[0] == image.Rect(360, 106, 480, 213) })
	l.ev <- panel.Event{Kind: panel.Key, Index: 7, Down: true}
	l.ev <- panel.Event{Kind: panel.Key, Index: 7}
	until(t, "polecenie", func() bool { return slices.Contains(m.take(), "lampa toggle") })

	l.ev <- panel.Event{Kind: panel.Swipe, Delta: 1}
	until(t, "druga strona", func() bool { return x.View().Page == "b" })
	if e.View().Page != "dom" {
		t.Error("strona zmieniła się też na pierwszym ekranie")
	}
	// Moduł, który zgłasza się później, widać na obu, a po wyłączeniu na żadnym.
	n := &module{}
	e.SetProvider("n", n)
	e.SetEntities("n", []Entity{{ID: "a", Name: "Nowe", State: "on"}})
	if _, ok := x.entity("n:a"); !ok {
		t.Error("drugi ekran nie dostał urządzenia")
	}
	e.SetProvider("n", nil)
	if _, ok := x.entity("n:a"); ok {
		t.Error("urządzenie zostało na drugim ekranie")
	}
	// Przypomnienie jest na obu i znika z obu.
	e.Alert(Alert{Text: "Minutnik", Big: "Koniec"})
	on := func(x *Engine) bool { return item(x, 1).Cut.Text == "MINU" }
	until(t, "alarm na obu", func() bool { return on(e) && on(x) })
	l.ev <- panel.Event{Kind: panel.Swipe, Delta: 1}
	until(t, "alarm zdjęty", func() bool { return !on(e) && !on(x) })
	// Blokada dotyczy jednego ekranu.
	if err := x.Do(config.Action{Entity: "core:lock", Do: "lock"}); err != nil {
		t.Fatal(err)
	}
	until(t, "zapis blokady", func() bool { return e.Cfg.Get().Screens[0].Locked })
	if c := e.Cfg.Get(); c.Locked || e.View().Locked || !x.View().Locked {
		t.Error("blokada objęła zły ekran")
	}
}

// Na ekranie z samymi klawiszami da się zrobić wszystko to co z pokrętłami.
func TestKeysOnly(t *testing.T) {
	for _, s := range []config.Screen{{Kind: config.AKP153}, {Kind: config.GPIO, Model: "ws35a", Grid: "3x2"}, {Kind: config.GPIO, Model: "ws35a", Grid: "4x3"}, {Kind: config.GPIO, Model: "ws35b", Grid: "5x3", Turn: 90}} {
		t.Run(s.Kind+s.Grid, func(t *testing.T) {
			e, m, _ := setup(t, true)
			x, _ := second(t, e, s)
			sh := s.Shape()
			press := func(i int) {
				x.Input(panel.Event{Kind: panel.Key, Index: i, Down: true})
				x.Input(panel.Event{Kind: panel.Key, Index: i})
			}
			tap := func(what string) { t.Helper(); press(see(t, x, what, label(what))) }

			// Ekran sterowania ma plus i minus zamiast pokręteł.
			if err := x.Do(config.Action{Entity: "m:klima", Do: controlDo}); err != nil {
				t.Fatal(err)
			}
			m.take()
			press(see(t, x, "cieplej", func(l render.Look) bool { return l.Icon == "temp-up" }))
			until(t, "temperatura", func() bool { return slices.Contains(m.take(), "klima temp=23") })
			if x.View().Looks[sh.Back()].Label != "Wstecz" {
				t.Error("nie ma „Wstecz” w rogu")
			}
			press(sh.Back())

			// Minutnik.
			x.mu.Lock()
			got := 0
			x.dial = newDial("Próba", "timer", 120, func(n int) { got = n })
			x.touch()
			x.mu.Unlock()
			tap("więcej")
			tap("minuty")
			tap("sekundy")
			tap("więcej")
			tap("mniej")
			tap("więcej")
			tap("Start")
			x.mu.Lock()
			if got != 190 {
				t.Errorf("minutnik: %d", got)
			}
			x.mu.Unlock()

			// Ustawianie klawisza od przytrzymania pustego pola.
			empty := sh.Main() - 1
			x.Input(panel.Event{Kind: panel.Key, Index: empty, Down: true})
			until(t, "ustawianie", func() bool { return x.View().Editing })
			x.Input(panel.Event{Kind: panel.Key, Index: empty})
			press(1) // zdejmuje planszę
			press(1)
			tap("m")
			tap("Lampa")
			if k := x.editPage().Keys[1]; k == nil || k.Entity != "m:lampa" {
				t.Fatalf("klawisz: %+v", k)
			}
			if x.edit.menu { // strona i koniec tylko z planszy
				if sh.Touch {
					t.Error("plansza na ekranie dotykowym")
				}
				tap("Strona")
				see(t, x, "wygaszacz", label("Wygaszacz"))
				tap("Zakończ")
			} else {
				x.Input(panel.Event{Kind: panel.Swipe, Delta: 1})
				see(t, x, "wygaszacz", label("Wygaszacz"))
				tap("Zakończ")
			}
			until(t, "koniec", func() bool { return !x.View().Editing })

			// Z nowej strony da się wyjść, a na ekranie z samymi klawiszami służą do tego klawisze.
			x.mu.Lock()
			x.startEdit()
			x.mu.Unlock()
			tap("Strony")
			press(see(t, x, "nowa strona", func(l render.Look) bool { return l.Text == "Dodaj stronę" }))
			tap("Zakończ")
			was := x.View().Page
			if k := x.layout.Pages[x.page].Keys[sh.Back()]; (k != nil) != x.plain() && !sh.Touch || sh.Touch && k != nil {
				t.Errorf("wyjście z nowej strony: %+v", k)
			}
			if sh.Touch {
				x.Input(panel.Event{Kind: panel.Swipe, Delta: 1})
			} else {
				press(sh.Next())
			}
			until(t, "wyjście z nowej strony", func() bool { v := x.View(); return !v.Editing && v.Page != was })
			x.mu.Lock()
			x.goTo(0)
			x.mu.Unlock()

			// Własny kod i kod losowy.
			x.mu.Lock()
			x.pcfg.LockCode = "1564"
			_ = x.lock()
			x.mu.Unlock()
			press(0)
			tap("Odblokuj")
			for _, d := range []string{"1", "5", "6", "4"} {
				press(see(t, x, "cyfra "+d, func(l render.Look) bool { return l.Big == d }))
			}
			if x.View().Locked {
				t.Error("kod nie zadziałał")
			}
			x.mu.Lock()
			x.pcfg.LockCode = ""
			_ = x.lock()
			x.mu.Unlock()
			press(0)
			tap("Odblokuj")
			for _, d := range []string{"1", "2", "3", "4"} {
				press(see(t, x, "numer "+d, func(l render.Look) bool { return l.Big == d }))
			}
			if x.View().Locked {
				t.Error("numery nie zadziałały")
			}
			time.Sleep(20 * time.Millisecond) // zapisy blokady czekają w kolejce
			x.saveLocked()
		})
	}
}

// Na ekranie bez pokręteł ustawienie z liczbą otwiera się osobno i pokazuje wartość obok plusa i minusa.
func TestNumberWithoutKnobs(t *testing.T) {
	e, m, _ := setup(t, true)
	e.SetEntities("m", []Entity{
		{ID: "g", Name: "Gniazdko", Kind: "switch", State: "on", Icon: "plug", Actions: []Choice{{ID: "toggle", Label: "Przełącz"}, {ID: "off", Label: "Wyłącz"}}},
		{ID: "g.za", Of: "g", Part: "Wyłącz za", Name: "Gniazdko: wyłącz za", Kind: "number", State: "info", Status: "Nieustawiony", Levels: []Level{{ID: "set", Label: "Wyłącz za", Value: 0, Max: 60, Unit: "min", Step: 5}}},
		{ID: "g.zepsute", Of: "g", Part: "Bez zakresu", Name: "Gniazdko: bez zakresu", Kind: "number", State: "info", Big: "7"},
	})
	x, _ := second(t, e, config.Screen{Kind: config.AKP153})
	if err := x.Do(config.Action{Entity: "m:g", Do: "@panel"}); err != nil {
		t.Fatal(err)
	}
	see(t, x, "odczyt bez zakresu", func(l render.Look) bool { return l.Label == "7" && l.Text == "Bez zakresu" })
	tap := func(i int) {
		x.Input(panel.Event{Kind: panel.Key, Index: i, Down: true})
		x.Input(panel.Event{Kind: panel.Key, Index: i})
	}
	tap(see(t, x, "ustawienie", func(l render.Look) bool { return l.Text == "Nieustawiony" && l.Label == "Wyłącz za" }))
	see(t, x, "wartość", func(l render.Look) bool { return l.Big == "0 min" })
	tap(see(t, x, "plus", func(l render.Look) bool { return l.Icon == "plus" }))
	see(t, x, "nowa wartość", func(l render.Look) bool { return l.Big == "5 min" })
	expect(t, m, "g.za set=5")
}

// Klawisz wydarzenia pokazuje całą nazwę, a pod nią termin; własna nazwa, ikona i brak sieci działają jak zwykle.
func TestWrap(t *testing.T) {
	e, _, _ := setup(t, true)
	name, x := "Lekarz", Entity{ID: "w", Name: "Wydarzenie", Kind: "value", State: "info", Icon: "calendar", Big: "czw. 10:30", Label: "Laryngolog Kostek", Wrap: true}
	e.SetEntities("m", []Entity{x})
	k := &config.Key{Entity: "m:w"}
	if l := e.Resolve(k, ""); l.Text != x.Label || l.Label != x.Big || l.Big != "" {
		t.Errorf("wydarzenie: %+v", l)
	}
	if l := e.Resolve(k, "offline"); l.Text != "" || l.Icon != "calendar" || l.Label != x.Label {
		t.Errorf("bez sieci: %+v", l)
	}
	k.Label = &name
	if l := e.Resolve(k, ""); l.Text != name || l.Label != x.Big {
		t.Errorf("własna nazwa: %+v", l)
	}
	k.Looks = map[string]config.Override{"info": {Icon: "heart"}}
	if l := e.Resolve(k, ""); l.Text != "" || l.Icon != "heart" || l.Label != name {
		t.Errorf("własna ikona: %+v", l)
	}
}

// Małe ekraniki AKP153E na każdej stronie pokazują to samo, dopóki strona nie ma własnych, i nie da się ich nacisnąć.
func TestSideScreens(t *testing.T) {
	e, _, _ := setup(t, true)
	x, _ := second(t, e, config.Screen{Kind: config.AKP153})
	if l := x.View().Looks; len(l) != 18 || l[15].Big != time.Now().In(x.loc).Format("15:04") {
		t.Errorf("zegar z boku: %+v", l[15:])
	}
	x.Input(panel.Event{Kind: panel.Key, Index: 15, Down: true})
	x.Input(panel.Event{Kind: panel.Key, Index: 40, Down: true})
	x.mu.Lock()
	x.layout.Pages = append(x.layout.Pages, config.Page{ID: "b", Keys: make([]*config.Key, 18)})
	x.goTo(1)
	x.mu.Unlock()
	if l := x.View().Looks; l[15].Big == "" {
		t.Error("na drugiej stronie nie ma zegara")
	}
}

// Naciśnięcie klawisza czujnika zamienia temperaturę na wilgotność, a następne z powrotem.
func TestSwap(t *testing.T) {
	e, m, _ := setup(t, true)
	e.SetProvider("s", &module{})
	e.SetEntities("s", []Entity{{ID: "t", Name: "Sypialnia: temperatura", Label: "Sypialnia", Kind: "value", State: "info", Big: "21°", Swap: "h"}, {ID: "h", Name: "Sypialnia: wilgotność", Label: "Sypialnia", Kind: "value", State: "info", Big: "45%", Swap: "t"}})
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[0].Keys[4] = &config.Key{Entity: "s:t", Hold: &config.Action{Entity: "m:lampa", Do: "toggle"}}
		c.Pages[0].Keys[5] = &config.Key{Entity: "s:t", Press: &config.Action{Entity: "m:lampa", Do: "toggle"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	e.Input(panel.Event{Kind: panel.Key, Index: 4, Down: true})
	expect(t, m, "lampa toggle") // przytrzymanie robi tylko swoje
	e.Input(panel.Event{Kind: panel.Key, Index: 4})
	time.Sleep(50 * time.Millisecond)
	if l := e.View().Looks[4]; l.Big != "21°" {
		t.Errorf("po przytrzymaniu: %+v", l)
	}
	for _, want := range []string{"45%", "21°", "45%"} {
		e.press(panel.Key, 4, 0)
		until(t, want, func() bool {
			l := e.View().Looks
			return l[4].Big == want && l[4].Label == "Sypialnia" && l[5].Big == "21°"
		})
	}
	if err := e.Cfg.Update(func(c *config.Config) error { c.Names = map[string]string{"s:t": "Pokój"}; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	if l := e.View().Looks[4]; l.Big != "45%" || l.Label != "Pokój" {
		t.Errorf("własna nazwa: %+v", l)
	}
	e.mu.Lock()
	e.layout.Saver.Keys[0] = &config.Key{Entity: "s:t"}
	if l := e.saverLooks()[0]; l.Big != "21°" {
		t.Errorf("zmiana na stronie przeszła na wygaszacz: %+v", l)
	}
	e.mu.Unlock()
}

// Ekrany mają wspólny wyłącznik czasowy, a aktualizacja czeka, aż nikt nie używa żadnego z nich.
func TestGroup(t *testing.T) {
	e, m, _ := setup(t, true)
	x, _ := second(t, e, config.Screen{Kind: config.GPIO, Model: "ws35a", Grid: "4x3"})
	e.SetEntities("m", []Entity{{ID: "lampa", Name: "Lampa", Kind: "light", State: "on", Actions: []Choice{{ID: "toggle"}, {ID: "off"}}}})
	e.mu.Lock()
	e.lastInput = time.Time{}
	e.mu.Unlock()
	if e.Idle(time.Minute) {
		t.Error("ktoś używa drugiego ekranu")
	}
	x.mu.Lock()
	x.lastInput = time.Time{}
	x.mu.Unlock()
	if !e.Idle(time.Minute) {
		t.Error("nikt już nie używa ekranów")
	}
	x.offs.set("m:lampa", time.Now().Add(time.Hour))
	e.mu.Lock()
	lamp := e.entities["m:lampa"]
	look := e.offTile(&lamp).look
	e.mu.Unlock()
	if look.Label != "do wyłącz." || e.Idle(time.Minute) {
		t.Errorf("główny ekran nie widzi wyłącznika: %+v", look)
	}
	m.take()
	x.offs.set("m:lampa", time.Now())
	expect(t, m, "lampa off")
	time.Sleep(600 * time.Millisecond)
	if got := m.take(); len(got) != 0 {
		t.Errorf("wyłączone więcej niż raz: %v", got)
	}

	// Mniej klawiszy w trakcie ustawiania ostatniego z nich.
	x.mu.Lock()
	x.layout.Pages[0].Keys[11] = &config.Key{Entity: "m:lampa"}
	x.startEdit()
	x.edit.key, x.edit.view = 11, viewKey
	x.mu.Unlock()
	if err := e.Cfg.Update(func(c *config.Config) error {
		s := &c.Screens[0]
		was := s.Shape()
		s.Grid = "3x2"
		s.Layout = s.Layout.Adapt(was, s.Shape())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	done := make(chan bool)
	go func() { e.Alive(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ekran się zawiesił")
	}
	if len(x.View().Looks) != 6 {
		t.Errorf("klawiszy: %d", len(x.View().Looks))
	}
}
