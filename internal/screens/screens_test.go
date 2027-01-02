package screens

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/panel"
)

type device struct {
	name string
	ev   chan panel.Event
	once sync.Once
	size image.Point
	seen chan color.Color // kolor środka obrazu startowego
}

func (d *device) Name() string               { return d.name }
func (d *device) SendsRelease() bool         { return true }
func (d *device) Events() <-chan panel.Event { return d.ev }
func (d *device) SetBrightness(int) error    { return nil }
func (d *device) Close() error               { d.once.Do(func() { close(d.ev) }); return nil }
func (d *device) Size() image.Point          { return image.Pt(480, 320) }
func (d *device) Draw(im *image.RGBA, _ []image.Rectangle) error {
	select {
	case d.seen <- im.At(240, 120):
	default:
	}
	return nil
}
func (d *device) Calibrate(context.Context) ([6]float64, error) { return [6]float64{1, 2, 3}, nil }

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("nie doczekałem się: " + what)
}

func TestScreens(t *testing.T) {
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Update(func(c *config.Config) error { c.Pages[0].Keys[4] = &config.Key{Entity: "core:clock"}; return nil }); err != nil {
		t.Fatal(err)
	}
	e := core.New(cfg)
	m := New(cfg, e)
	var mu sync.Mutex
	var usb []panel.Found
	open := map[string]*device{}
	broken, opened := false, 0
	seen := make(chan color.Color, 1)
	m.splash, m.File = 50*time.Millisecond, filepath.Join(t.TempDir(), "logo.png")
	m.find = func() ([]panel.Found, error) { mu.Lock(); defer mu.Unlock(); return usb, nil }
	m.usb = func(f panel.Found, _ int) (panel.Device, error) {
		d := &device{name: f.Dev, ev: make(chan panel.Event)}
		mu.Lock()
		open[f.Dev] = d
		mu.Unlock()
		return d, nil
	}
	m.gpio = func(s config.Screen) (touchable, error) {
		mu.Lock()
		defer mu.Unlock()
		if broken {
			return nil, errors.New("brak SPI")
		}
		opened++
		d := &device{name: s.Model, ev: make(chan panel.Event), seen: seen}
		open["gpio"] = d
		return d, nil
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	t.Cleanup(func() { stop(); <-done })
	plug := func(l ...panel.Found) { mu.Lock(); usb = l; mu.Unlock(); m.Kick() }
	r03, _ := panel.RevisionFor(0x0300, 0x3002)
	r153, _ := panel.RevisionFor(0x0300, 0x3010)
	a, b, c := panel.Found{Rev: r03, Known: true, Dev: "a"}, panel.Found{Rev: r153, Known: true, Dev: "b"}, panel.Found{Rev: r153, Known: true, Dev: "c"}
	name := func(id string) string {
		if x := e.Screen(id); x != nil {
			return x.View().Panel
		}
		return ""
	}

	// Sam AKP153E dostaje własny układ, dopasowany z tego, który już jest.
	plug(b)
	until(t, "153", func() bool { c := cfg.Get(); return len(c.Screens) == 1 && name(c.Screens[0].ID) == "b" })
	s := cfg.Get().Screens[0]
	if s.Name != "AKP153E" || s.Layout.Pages[0].Keys[6] == nil || e.View().Panel != "" {
		t.Errorf("%+v", s)
	}
	// AKP03E trafia na górę ustawień, a drugi AKP153E na nowe miejsce.
	plug(a, b, c)
	until(t, "trzy panele", func() bool {
		c := cfg.Get()
		return len(c.Screens) == 2 && e.View().Panel == "a" && name(c.Screens[1].ID) == "c"
	})
	// Po odłączeniu i podłączeniu wraca do swojego układu.
	mu.Lock()
	old := open["b"]
	mu.Unlock()
	plug(a, c)
	old.Close()
	until(t, "odłączony", func() bool { return name(s.ID) == "" })
	plug(a, c, b)
	until(t, "z powrotem", func() bool { return name(s.ID) == "b" })
	if len(cfg.Get().Screens) != 2 {
		t.Error("powstał zbędny ekran")
	}

	// Ekran na GPIO: błąd, potem działa, a po zmianie modelu otwiera się od nowa.
	broken = true
	g := config.Screen{Kind: config.GPIO, Name: "Dotykowy", Model: "ws35a", Grid: "4x3"}
	if err := m.Add(&g, ""); err != nil {
		t.Fatal(err)
	}
	m.Kick()
	until(t, "błąd", func() bool { return strings.Contains(m.Error(g.ID), "brak SPI") })
	if e.Visible() != true {
		t.Error("panele USB widać")
	}
	mu.Lock()
	broken = false
	mu.Unlock()
	m.Kick()
	first := func(what string, want color.Color) {
		t.Helper()
		select {
		case c := <-seen:
			if c != want {
				t.Errorf("%s: %v", what, c)
			}
		case <-time.After(4 * time.Second):
			t.Error("brak obrazu: " + what)
		}
	}
	first("logo KlikarOS przy starcie", color.RGBA{255, 176, 46, 255})
	until(t, "ekran", func() bool { return name(g.ID) == "ws35a" && m.Error(g.ID) == "" })
	// Własny obraz widać od razu, a po powrocie do KlikarOS plik znika.
	var file bytes.Buffer
	own := image.NewRGBA(image.Rect(0, 0, 30, 20))
	draw.Draw(own, own.Rect, image.NewUniform(color.RGBA{1, 2, 200, 255}), image.Point{}, draw.Src)
	if err := png.Encode(&file, own); err != nil {
		t.Fatal(err)
	}
	change := func(what string, png []byte, want color.Color) {
		t.Helper()
		mu.Lock()
		seen = make(chan color.Color, 1)
		mu.Unlock()
		if err := m.SetLogo(g.ID, png); err != nil {
			t.Fatal(err)
		}
		first(what, want)
		until(t, what, func() bool { return name(g.ID) == "ws35a" })
	}
	change("własny obraz", file.Bytes(), color.RGBA{1, 2, 200, 255})
	change("z powrotem KlikarOS", nil, color.RGBA{255, 176, 46, 255})
	if _, err := os.Stat(m.File); err == nil {
		t.Error("plik został")
	}
	if m.SetLogo(g.ID, []byte("nie")) == nil || m.SetLogo("", file.Bytes()) == nil {
		t.Error("przyjęty zły obraz albo ekran")
	}
	mu.Lock()
	opened = 1
	mu.Unlock()
	edit := func(f func(*config.Screen)) {
		t.Helper()
		if err := cfg.Update(func(c *config.Config) error { p, _ := c.Of(g.ID); f(p.Screen); return nil }); err != nil {
			t.Fatal(err)
		}
		e.Reload()
		m.Kick()
	}
	edit(func(s *config.Screen) { s.Model, s.Grid = "ws32b", "3x2" })
	until(t, "inny model", func() bool { return name(g.ID) == "ws32b" && len(e.Screen(g.ID).View().Looks) == 6 })
	if err := m.StartTouch(g.ID); err != nil || !m.Touching(g.ID) && m.TouchError(g.ID) != "" {
		t.Fatal(err)
	}
	until(t, "ustawiony dotyk", func() bool { return !m.Touching(g.ID) })
	if p, _ := (func() (config.Part, bool) { c := cfg.Get(); return c.Of(g.ID) })(); p.Screen.Touch == nil || !p.Screen.Seen {
		t.Error("dotyk nie zapisany")
	}
	if m.StartTouch("") == nil {
		t.Error("ustawianie dotyku na panelu USB")
	}
	until(t, "otwarty z nowym dotykiem", func() bool { mu.Lock(); defer mu.Unlock(); return opened == 3 })
	if err := cfg.Update(func(c *config.Config) error { c.Screens = c.Screens[:2]; return nil }); err != nil {
		t.Fatal(err)
	}
	m.Kick()
	until(t, "usunięty", func() bool { return e.Screen(g.ID) == nil })

	// Zmiana i usunięcie działają od razu, także gdy widać jeszcze obraz startowy.
	stop()
	<-done
	m.splash = time.Hour
	ctx, stop = context.WithCancel(context.Background())
	defer stop()
	done = make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	g.ID = ""
	if err := m.Add(&g, ""); err != nil {
		t.Fatal(err)
	}
	m.Kick()
	shown := func(model string) func() bool {
		return func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			r := m.on[g.ID]
			return r != nil && r.d.Name() == model
		}
	}
	until(t, "obraz startowy", shown("ws35a"))
	edit(func(s *config.Screen) { s.Model, s.Grid = "ws32b", "3x2" })
	until(t, "zmiana w trakcie", shown("ws32b"))
	edit(func(s *config.Screen) { s.Logo = "0" }) // nowy obraz, więc znowu go widać
	until(t, "nowy obraz", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		r := m.on[g.ID]
		return r != nil && r.conf == conf(&config.Screen{Model: "ws32b", Grid: "3x2", Logo: "0"})
	})
	if err := cfg.Update(func(c *config.Config) error { c.Screens = c.Screens[:2]; return nil }); err != nil {
		t.Fatal(err)
	}
	m.Kick()
	until(t, "usunięty w trakcie", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.on[g.ID] == nil })
}

// Panel, który nie odpowiada albo zniknął, jest resetowany, a potem podłączany od nowa, coraz rzadziej.
func TestMend(t *testing.T) {
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := New(cfg, core.New(cfg))
	did, alone := "", true
	kernel := []string{"usb 1-1: new device"}
	m.kernel = func() []string { return slices.Clone(kernel) }
	m.fix = repair{func(s string) error { did += "r" + s + " "; return nil }, func(s string) error { did += "p" + s + " "; return errors.New("nie") }, func(string) bool { return alone }}
	rev, _ := panel.RevisionFor(0x0300, 0x3002)
	usb := []panel.Found{{Rev: rev, Known: true, Dev: "a", USB: "1-1"}}
	hung := true
	var d *device
	m.find = func() ([]panel.Found, error) { return usb, nil }
	m.usb = func(f panel.Found, _ int) (panel.Device, error) {
		if hung {
			return nil, errors.New("czas minął")
		}
		d = &device{name: f.Dev, ev: make(chan panel.Event)}
		return d, nil
	}
	c := cfg.Get()
	now := time.Now()
	after := func(pause time.Duration, want string) {
		t.Helper()
		did, now = "", now.Add(pause)
		m.mend(usb, now)
		if did != want {
			t.Errorf("po %v: %q, powinno być %q", pause, did, want)
		}
	}
	m.checkUSB(&c)
	now = now.Add(time.Second)
	after(0, "")
	after(4*time.Second, "r1-1 ")
	after(5*time.Second, "")
	after(5*time.Second, "p1-1 ")
	if m.Engine.View().Stuck {
		t.Error("za wcześnie na wyjmowanie wtyczki")
	}
	usb = nil // zniknął całkiem
	after(30*time.Second, "p1-1 ")
	after(time.Minute, "p1-1 ")
	if !m.Engine.View().Stuck {
		t.Error("nie widać, że trzeba wyjąć wtyczkę")
	}
	after(time.Minute, "")
	alone = false // obok jest karta sieciowa, której nie wolno odłączyć
	after(4*time.Minute, "")
	after(time.Hour, "")
	usb = []panel.Found{{Rev: rev, Known: true, Dev: "a", USB: "1-1"}}
	after(time.Hour, "r1-1 ")
	after(time.Hour, "r1-1 ")
	alone, hung = true, false
	m.checkUSB(&c)
	until(t, "panel wrócił", func() bool { v := m.Engine.View(); return v.Panel == "a" && !v.Stuck })
	after(time.Second, "")
	after(time.Minute, "")
	d.Close() // krótko działał, więc próby liczą się dalej
	until(t, "panel zniknął", func() bool { return !m.working("1-1") })
	after(0, "")
	after(4*time.Second, "r1-1 ")
	after(5*time.Minute, "p1-1 ")
	m.checkUSB(&c)
	after(time.Second, "")
	after(time.Hour, "")
	d.Close()
	until(t, "panel zniknął", func() bool { return !m.working("1-1") })
	after(0, "")
	after(4*time.Second, "r1-1 ") // liczy od początku
	usb[0].USB = "1-2"
	m.checkUSB(&c) // przełożony do innego gniazda
	if m.lost["1-1"] != nil {
		t.Error("stare gniazdo dalej jest naprawiane")
	}
	d.Close()
}

// Odłączony panel to nie zawieszony, a zawieszony drugi raz z rzędu też ma być opisany.
func TestHung(t *testing.T) {
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := New(cfg, core.New(cfg))
	m.fix = repair{func(string) error { return nil }, func(string) error { return nil }, func(string) bool { return true }}
	kernel := []string{"[1] usb 1-1: device descriptor read/64, error -71"} // stara awaria
	m.kernel = func() []string { return slices.Clone(kernel) }
	rev, _ := panel.RevisionFor(0x0300, 0x3002)
	usb := []panel.Found{{Rev: rev, Known: true, Dev: "a", USB: "1-1"}}
	var d *device
	m.find = func() ([]panel.Found, error) { return usb, nil }
	m.usb = func(f panel.Found, _ int) (panel.Device, error) {
		d = &device{name: f.Dev, ev: make(chan panel.Event)}
		return d, nil
	}
	c, now := cfg.Get(), time.Now()
	for i, line := range []string{"[2] usb 1-1: USB disconnect", "[3] usb 1-1: device not accepting address 3, error -71", "[4] usb 1-1: device descriptor read/64, error -110"} {
		usb = []panel.Found{{Rev: rev, Known: true, Dev: "a", USB: "1-1"}}
		m.checkUSB(&c)
		until(t, "panel działa", func() bool { v := m.Engine.View(); return v.Panel == "a" && !v.Stuck })
		usb = nil
		kernel = append(kernel, line)
		d.Close()
		until(t, "panel zniknął", func() bool { return !m.working("1-1") })
		for range 4 {
			now = now.Add(10 * time.Minute)
			m.mend(nil, now)
		}
		if m.Engine.View().Stuck != (i > 0) {
			t.Errorf("awaria %d: zawieszony %v", i, m.Engine.View().Stuck)
		}
	}
}

// Działający ekran wraca, gdy nikt nie potwierdzi, że na nowym coś widać, także po restarcie.
func TestTrial(t *testing.T) {
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := New(cfg, core.New(cfg))
	m.find = func() ([]panel.Found, error) { return nil, nil }
	m.gpio = func(config.Screen) (touchable, error) { return nil, errors.New("brak SPI") }
	s := config.Screen{Kind: config.GPIO, Name: "Biurko", Model: "ws32b", Grid: "4x3", Seen: true, Turn: 180}
	if err := m.Add(&s, ""); err != nil {
		t.Fatal(err)
	}
	own := &config.Display{Format: 1, Name: "Nowy", Width: 480, Height: 320, Speed: 16, Pins: config.Pins{DC: 24, Touch: 17}, Init: []string{"11"}}
	choose := func(model string, own *config.Display) {
		t.Helper()
		if err := cfg.Update(func(c *config.Config) error {
			x := &c.Screens[0]
			was := x.Shape()
			x.Choose(model, own)
			x.Layout = x.Layout.Adapt(was, x.Shape())
			x.Layout.Pages[0].Name = "W trakcie"
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	get := func() config.Screen { return cfg.Get().Screens[0] }
	m.Try(s.ID)
	choose("", own)
	choose("ws35a", nil) // kolejna próba nie zmienia tego, do czego się wraca
	choose("", own)
	m.check()
	if g := get(); g.Own == nil || g.Was == nil || g.Was.Was != nil || g.Was.Model != "ws32b" {
		t.Fatalf("za wcześnie: %+v", g)
	}
	m.trial[s.ID] = time.Now().Add(-time.Second)
	m.touch = s.ID // ktoś właśnie dotyka krzyżyków
	if m.check(); get().Own == nil {
		t.Error("wrócił w trakcie ustawiania dotyku")
	}
	m.touch = ""
	if m.check(); get().Was != nil {
		t.Error("nie wrócił")
	}
	if g := get(); g.Model != "ws32b" || g.Own != nil || !g.Seen || g.Turn != 180 || g.Layout.Pages[0].Name == "W trakcie" {
		t.Errorf("wrócił inny ekran: %+v", g)
	}
	// Model z tą samą liczbą przycisków zachowuje zmiany układu. Po restarcie nikt nie odlicza.
	own.Pins.DC, own.Pins.Buttons = 22, []int{18, 23, 24}
	m.Try(s.ID)
	if choose("", own); get().Model != "ws32b" { // starsza wersja systemu nie może sterować pinem przycisku
		t.Error("model zapasowy", get().Model)
	}
	m.trial = nil
	if m.check(); get().Own != nil || get().Layout.Pages[0].Name != "W trakcie" {
		t.Error("po restarcie")
	}
}
