// Package screens pilnuje ekranów podłączonych do Raspberry Pi: sam wykrywa panele USB i otwiera ekran na GPIO z ustawień.
package screens

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/lcd"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// Logo to obraz, który ekran na GPIO pokazuje przez chwilę po uruchomieniu systemu.
//
//go:embed logo.png
var Logo []byte

type Manager struct {
	Cfg    *config.Store
	Engine *core.Engine
	File   string // własny obraz startowy ekranu na GPIO; taki ekran może być tylko jeden

	// Podmieniane w testach.
	find func() ([]panel.Found, error)
	usb  func(panel.Found, int) (panel.Device, error)
	gpio func(config.Screen) (touchable, error)
	fix  repair

	kernel func() []string // komunikaty jądra o USB
	splash time.Duration   // tyle widać obraz startowy

	mu      sync.Mutex
	on      map[string]*running // ekran → urządzenie
	errs    map[string]string
	touched map[string]string    // błędy ustawiania dotyku
	touch   string               // ekran, na którym trwa ustawianie dotyku
	trial   map[string]time.Time // do kiedy czekać na potwierdzenie, że na ekranie coś widać
	kick    chan struct{}
	said    string
	rev     int // ustawienia, z których jest c
	c       config.Config
	lost    map[string]*lost  // miejsce w USB, w którym był panel → od kiedy go nie ma; tylko dla Run
	greeted map[string]string // ekran GPIO → obraz startowy, który już pokazał; tylko dla Run
}

// repair to sposoby na zawieszony panel.
type repair struct {
	reset, replug func(string) error
	alone         func(string) bool
}

const giveUp = 2 // po tylu próbach pomoże już tylko wyjęcie wtyczki, bo Raspberry Pi nie potrafi odciąć jej zasilania

type lost struct {
	id    string    // ekran, który pokazywał ten panel
	next  time.Time // kiedy znów próbować; zero, gdy panel działa
	tries int
	since time.Time // od kiedy działa
	seen  []string  // komunikaty jądra, które już znamy
	looks int       // ile razy po awarii zajrzano do komunikatów jądra
	hung  bool      // panel zawiesił się, a nie został odłączony
	told  bool
}

// touchable to ekran, na którym można ustawić dotyk.
type touchable interface {
	panel.Canvas
	Calibrate(context.Context) ([6]float64, error)
}

type running struct {
	dev  string      // ścieżka urządzenia USB
	usb  string      // miejsce w USB
	conf string      // ustawienia ekranu GPIO, z którymi go otwarto
	logo *image.RGBA // pokaż najpierw ten obraz
	d    panel.Device
	off  chan struct{} // zamknięty razem z ekranem GPIO
	once sync.Once
}

func (r *running) close() { r.once.Do(func() { close(r.off); r.d.Close() }) }

func New(cfg *config.Store, e *core.Engine) *Manager {
	return &Manager{Cfg: cfg, Engine: e, on: map[string]*running{}, errs: map[string]string{}, touched: map[string]string{}, kick: make(chan struct{}, 1), find: panel.Find,
		lost: map[string]*lost{}, fix: repair{panel.ResetUSB, panel.ReplugUSB, panel.AloneUSB}, kernel: panel.KernelUSB,
		splash: 3 * time.Second, greeted: map[string]string{},
		usb: func(f panel.Found, bright int) (panel.Device, error) {
			p, err := panel.Open(f)
			if err != nil {
				return nil, err
			}
			if err := p.Init(bright); err != nil {
				p.Close()
				return nil, err
			}
			log.Printf(lang.T("panel: podłączony, %04x:%04x, %s, wersja %q, pakiet %d B, pobór do %s"), f.Rev.VID, f.Rev.PID, f.Rev.Name, p.Firmware(), f.Rev.Packet, f.MaxPower)
			return p, nil
		},
		gpio: func(s config.Screen) (touchable, error) {
			l, err := lcd.Open(s)
			if err != nil {
				return nil, err
			}
			log.Printf(lang.T("ekran: włączony, %s"), l.Name())
			return l, nil
		}}
}

// Kick od razu sprawdza ekrany, np. po zmianie ustawień.
func (m *Manager) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *Manager) Run(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		m.check()
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
		case <-tick.C:
		}
	}
}

func (m *Manager) say(s string) {
	if s != m.said {
		m.said = s
		log.Print(s)
	}
}

// conf to te ustawienia, po których zmianie ekran trzeba otworzyć od nowa.
func conf(s *config.Screen) string {
	t := ""
	if s.Touch != nil {
		t = fmt.Sprint(*s.Touch)
	}
	if s.Own != nil {
		t += fmt.Sprint(*s.Own)
	}
	return fmt.Sprint(s.Model, s.Grid, s.Turn, s.Swap, s.Negative, t, s.Logo)
}

func (m *Manager) check() {
	if r := m.Cfg.Rev(); r != m.rev || m.c.Modules == nil {
		m.rev, m.c = r, m.Cfg.Get()
	}
	c := m.c
	ids := map[string]bool{}
	for i := range c.Screens {
		s := &c.Screens[i]
		ids[s.ID] = true
		e := m.Engine.Screen(s.ID)
		if e == nil {
			e = m.Engine.Open(s.ID)
		}
		if s.Kind == config.GPIO {
			if s.Was != nil && m.expired(s.ID) {
				m.goBack(s.ID)
				continue // z przywróconymi ustawieniami przy następnym sprawdzeniu, czyli zaraz
			}
			m.checkGPIO(e, s)
		}
	}
	for _, id := range m.Engine.Screens() {
		if id != "" && !ids[id] { // usunięty w konfiguratorze
			m.Engine.Drop(id)
			m.mu.Lock()
			delete(m.errs, id)
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	for id, r := range m.on { // ekran z obrazem startowym silnik jeszcze nie zna, więc sam go nie zamknie
		if id != "" && !ids[id] && r.dev == "" {
			r.close()
		}
	}
	m.mu.Unlock()
	m.checkUSB(&c)
}

// TrialTime to czas na potwierdzenie, że na zmienionym ekranie coś widać.
const TrialTime = 2 * time.Minute

// Try zaczyna odliczanie przed zmianą modelu działającego ekranu. Po restarcie nikt już nie odlicza, więc poprzedni ekran wraca od razu.
func (m *Manager) Try(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial == nil {
		m.trial = map[string]time.Time{}
	}
	m.trial[id] = time.Now().Add(TrialTime)
}

func (m *Manager) expired(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.touch != id && !time.Now().Before(m.trial[id]) // kto właśnie ustawia dotyk, ten coś widzi
}

func (m *Manager) goBack(id string) {
	err := m.Cfg.Update(func(c *config.Config) error {
		if p, ok := c.Of(id); ok && p.Screen != nil && p.Screen.Was != nil {
			log.Printf(lang.T("ekran: nikt nie potwierdził, że widać obraz, więc wraca poprzedni ekran zamiast %s"), p.Screen.Label())
			p.Screen.Revert()
		}
		return nil
	})
	if err != nil {
		m.say(fmt.Sprintf(lang.T("ustawienia: %v"), err))
		return
	}
	m.Engine.Reload()
	m.Engine.Touch()
	m.Kick()
}

func (m *Manager) checkGPIO(e *core.Engine, s *config.Screen) {
	m.mu.Lock()
	r := m.on[s.ID]
	m.mu.Unlock()
	want := conf(s)
	if r != nil {
		if r.conf != want {
			r.close() // otworzy się od nowa, gdy attach go odda
		}
		return
	}
	d, err := m.gpio(*s)
	m.mu.Lock()
	if err != nil {
		msg := fmt.Sprintf(lang.T("nie mogę włączyć ekranu na złączu GPIO (%v)"), err)
		if m.errs[s.ID] != msg {
			log.Print(msg)
		}
		m.errs[s.ID] = msg
		m.mu.Unlock()
		return
	}
	delete(m.errs, s.ID)
	m.mu.Unlock()
	r = &running{conf: want, d: d, off: make(chan struct{})}
	if was, ok := m.greeted[s.ID]; !ok || was != s.Logo { // przy starcie i od razu po zmianie obrazu
		m.greeted[s.ID] = s.Logo
		if r.logo, err = m.picture(s, d.Size()); err != nil {
			log.Printf(lang.T("ekran: obraz startowy: %v"), err)
		}
	}
	m.attach(e, r)
}

// picture zwraca obraz startowy ekranu: własny albo logo KlikarOS.
func (m *Manager) picture(s *config.Screen, size image.Point) (*image.RGBA, error) {
	if s.Logo != "" {
		b, err := os.ReadFile(m.File)
		if err == nil {
			var im *image.RGBA
			if im, err = render.Picture(b, size, false); err == nil {
				return im, nil
			}
		}
		log.Printf(lang.T("ekran: obraz startowy: %v"), err)
	}
	return render.Picture(Logo, size, true)
}

// SetLogo zapisuje własny obraz startowy PNG ekranu na GPIO, a bez niego wraca do logo KlikarOS. Ekran od razu go pokazuje.
func (m *Manager) SetLogo(id string, png []byte) error {
	name := ""
	if len(png) > 0 {
		if _, err := render.Picture(png, image.Pt(8, 8), false); err != nil {
			return err
		}
		h := sha256.Sum256(png)
		name = hex.EncodeToString(h[:8])
		if err := config.WriteFile(m.File, png); err != nil {
			return err
		}
	}
	if err := m.Cfg.Update(func(c *config.Config) error {
		p, ok := c.Of(id)
		if !ok || p.Screen == nil || p.Screen.Kind != config.GPIO {
			return errors.New(lang.T("nie ma takiego ekranu"))
		}
		p.Screen.Logo = name
		return nil
	}); err != nil {
		return err
	}
	if name == "" {
		_ = os.Remove(m.File)
	}
	m.Kick()
	return nil
}

func (m *Manager) attach(e *core.Engine, r *running) {
	m.mu.Lock()
	m.on[e.ID] = r
	m.mu.Unlock()
	go func() {
		if c, ok := r.d.(panel.Canvas); ok && r.logo != nil {
			if err := c.Draw(r.logo, []image.Rectangle{r.logo.Rect}); err == nil { // błąd powtórzy się przy rysowaniu klawiszy
				select {
				case <-time.After(m.splash):
				case <-r.off:
				}
			}
			r.logo = nil
		}
		e.Attach(r.d) // zamknięty oddaje od razu
		m.mu.Lock()
		delete(m.on, e.ID)
		m.mu.Unlock()
		if r.dev != "" {
			s := lang.T("panel: odłączony")
			if p, ok := r.d.(*panel.Panel); ok {
				s += " (" + p.Trace() + ")"
			}
			log.Print(s)
		}
		m.Kick()
	}()
}

func (m *Manager) checkUSB(c *config.Config) {
	found, err := m.find()
	defer func() { m.mend(found, time.Now()) }()
	if err != nil || len(found) == 0 {
		if slices.ContainsFunc(c.Screens, func(s config.Screen) bool { return s.Kind == config.GPIO }) {
			return // panelu USB może tu nie być wcale
		}
		s := lang.T("panel: nie jest podłączony")
		if d := panel.Devices(); len(d) > 0 {
			s = lang.T("panel: nie rozpoznaję go wśród urządzeń USB: ") + strings.Join(d, "; ")
		} else if m.said == "" && len(m.lost) == 0 { // od uruchomienia go nie było, a jądro mogło napisać dlaczego
			for _, l := range m.kernel() {
				log.Print(l)
			}
		}
		m.say(s)
		return
	}
	known := slices.ContainsFunc(found, func(f panel.Found) bool { return f.Known })
	for _, f := range found {
		if known && !f.Known { // inne urządzenie tego samego producenta
			continue
		}
		m.mu.Lock()
		busy := false
		for _, r := range m.on {
			busy = busy || r.dev == f.Dev
		}
		m.mu.Unlock()
		if busy {
			continue
		}
		e, err := m.home(f)
		if err != nil {
			m.say(fmt.Sprintf("panel: %v", err))
			continue
		}
		if f.USB != "" && m.lost[f.USB] == nil {
			m.lost[f.USB] = &lost{id: e.ID}
		}
		d, err := m.usb(f, e.Brightness())
		if err != nil {
			m.say(fmt.Sprintf("panel: %v", err))
			continue
		}
		m.said = ""
		if l := m.lost[f.USB]; l != nil {
			l.seen, l.looks, l.hung, l.told = m.kernel(), 0, false, false
		}
		m.attach(e, &running{dev: f.Dev, usb: f.USB, d: d})
		for usb, l := range m.lost { // panel przełożony do innego gniazda
			if usb != f.USB && l.id == e.ID {
				delete(m.lost, usb)
			}
		}
	}
}

func (m *Manager) working(usb string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.on {
		if r.usb == usb {
			return true
		}
	}
	return false
}

// mend próbuje ożywić panel, który przestał odpowiadać albo zniknął z USB. Bez tego trzeba by wyjąć i włożyć wtyczkę.
func (m *Manager) mend(found []panel.Found, now time.Time) {
	for usb, l := range m.lost {
		if panel.Waiting(usb) { // pomoże tylko wyjęcie wtyczki
			l.next = time.Time{}
			continue
		}
		if m.working(usb) {
			if l.next = (time.Time{}); l.since.IsZero() {
				l.since = now
			}
			if now.Sub(l.since) > 5*time.Minute { // jeśli zawiesi się wcześniej, próby liczą się dalej
				l.tries = 0
			}
			continue
		}
		l.since = time.Time{}
		if l.next.IsZero() {
			l.next = now.Add(4 * time.Second) // zwykle wraca sam
		}
		if now.Before(l.next) {
			continue
		}
		do, what := m.fix.replug, lang.T("uruchamiam port USB od nowa")
		here, alone := slices.ContainsFunc(found, func(f panel.Found) bool { return f.USB == usb }), m.fix.alone(usb)
		if here && (l.tries%2 == 0 || !alone) {
			do, what = m.fix.reset, lang.T("resetuję panel")
		} else if !alone { // panel pewnie odłączono, a obok jest na przykład karta sieciowa, której nie wolno przerwać
			l.next = now.Add(time.Minute)
			continue
		}
		l.hung = l.hung || here
		if l.looks <= giveUp { // widać też, jak panel odpowiedział na poprzednią próbę
			l.looks++
			for _, s := range m.kernel() {
				if !slices.Contains(l.seen, s) {
					l.seen = append(l.seen, s)
					l.hung = l.hung || strings.Contains(s, "error -")
					log.Print(s)
				}
			}
		}
		if l.tries >= giveUp && l.hung && !l.told {
			l.told = true
			log.Print(lang.T("panel: nie wraca mimo prób, więc wyjmij jego wtyczkę USB i włóż ponownie"))
			if e := m.Engine.Screen(l.id); e != nil {
				e.Stuck(true)
			}
		}
		if err := do(usb); err != nil {
			what += fmt.Sprintf(": %v", err)
		}
		if l.tries < 4 {
			log.Print("panel: ", what)
		}
		wait := []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute}
		l.next = now.Add(wait[min(l.tries, len(wait)-1)])
		l.tries++
	}
}

// home wybiera ustawienia dla panelu USB: pierwsze wolne tego rodzaju albo nowe.
func (m *Manager) home(f panel.Found) (*core.Engine, error) {
	kind := f.Rev.Kind
	free := func(id string) bool { m.mu.Lock(); defer m.mu.Unlock(); return m.on[id] == nil }
	if kind == "" {
		if kind = config.AKP03; free("") {
			return m.Engine, nil
		}
	}
	count := 1
	c := m.Cfg.Get()
	for _, s := range c.Screens {
		if s.Kind != kind {
			continue
		}
		if e := m.Engine.Screen(s.ID); e != nil && free(s.ID) {
			return e, nil
		}
		count++
	}
	name := map[string]string{config.AKP03: "AKP03E", config.AKP153: "AKP153E"}[kind]
	if kind == config.AKP03 {
		count++ // pierwszy jest na górze ustawień
	}
	if count > 1 {
		name = fmt.Sprint(name, " ", count)
	}
	s := config.Screen{Kind: kind, Name: name}
	if err := m.Add(&s, ""); err != nil {
		return nil, err
	}
	return m.Engine.Open(s.ID), nil
}

// Add dopisuje ekran do ustawień. Układ bierze z ekranu from i dopasowuje, a gdy tam nic nie ma, zaczyna od pustego.
func (m *Manager) Add(s *config.Screen, from string) error {
	s.ID = config.NewID()
	return m.Cfg.Update(func(c *config.Config) error {
		s.Panel = c.Panel
		s.Panel.OwnLogo = false // to inne urządzenie, ma swoje logo
		s.Panel.Fill, s.Panel.IconSize, s.Panel.ImageSize, s.Panel.Rotate = "", 0, 0, nil
		s.Panel.ShiftX, s.Panel.ShiftY, s.Panel.KeyFit = 0, 0, [config.Keys]config.Fit{}
		s.Layout = config.NewLayout(s.Shape())
		if p, ok := c.Of(from); ok && p.Layout.Used() {
			s.Layout = p.Layout.Adapt(p.Shape, s.Shape())
		}
		c.Screens = append(c.Screens, *s)
		return nil
	})
}

// Error mówi, czemu ekran nie działa; pusty, gdy wszystko jest dobrze.
func (m *Manager) Error(id string) string { m.mu.Lock(); defer m.mu.Unlock(); return m.errs[id] }

// Touching mówi, czy na ekranie są teraz krzyżyki.
func (m *Manager) Touching(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return id != "" && m.touch == id
}

// StartTouch zaczyna ustawianie dotyku i od razu wraca, bo człowiek potrzebuje chwili.
func (m *Manager) StartTouch(id string) error {
	d, err := m.claim(id)
	if err != nil {
		return err
	}
	go func() {
		err := m.setTouch(context.Background(), id, d)
		m.mu.Lock()
		if m.touch = ""; err != nil {
			m.touched[id] = err.Error()
		}
		m.mu.Unlock()
		m.Engine.Reload() // rysuje ekran od nowa i odświeża konfigurator
		m.Engine.Touch()
		m.Kick()
	}()
	return nil
}

// claim zajmuje ekran na czas ustawiania dotyku.
func (m *Manager) claim(id string) (touchable, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.on[id]; r != nil && r.dev == "" && m.touch == "" {
		if d, ok := r.d.(touchable); ok {
			m.touch = id
			delete(m.touched, id)
			return d, nil
		}
	}
	return nil, errors.New(lang.T("tego ekranu nie da się teraz ustawić"))
}

// TouchError mówi, czemu ostatnie ustawianie dotyku się nie udało.
func (m *Manager) TouchError(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.touched[id]
}

// setTouch pokazuje krzyżyki i czeka, aż ktoś ich dotknie, a potem zapisuje położenie dotyku.
func (m *Manager) setTouch(ctx context.Context, id string, d touchable) error {
	if e := m.Engine.Screen(id); e != nil {
		defer e.Refresh()
		e.Wake()
	}
	t, err := d.Calibrate(ctx)
	if err != nil {
		return err
	}
	return m.Cfg.Update(func(c *config.Config) error {
		p, ok := c.Of(id)
		if !ok || p.Screen == nil {
			return errors.New(lang.T("nie ma takiego ekranu"))
		}
		p.Screen.Touch, p.Screen.Seen, p.Screen.Was = &t, true, nil // kto trafił w krzyżyki, ten je widzi
		return nil
	})
}
