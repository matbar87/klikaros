package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/matbar87/klikaros/internal/ble"
	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
)

// Manager instaluje moduły i pilnuje, żeby działały.
type Manager struct {
	Cfg    *config.Store
	Engine *core.Engine
	Host   *Host
	Dir    string // katalog danych modułów

	op  sync.Mutex // jedna zmiana naraz
	mu  sync.Mutex
	mod map[string]*entry
	art pictures

	// Ready zamyka się, gdy jest sieć i dobra godzina; nil oznacza, że nie trzeba czekać.
	Ready <-chan struct{}
	show  sync.Mutex // kolejność list urządzeń
	known map[string][]core.Entity
	quit  chan struct{}
	halt  sync.Once
	awake atomic.Bool

	// Remote pobiera okładkę z panelu głównego. Jeśli jest ustawione, moduły działają tam, a tu są wyłączone.
	Remote func(ctx context.Context, module, url string) ([]byte, error)
}

type entry struct {
	pkg     Package
	builtin *Package // wersja z obrazu systemu
	run     *Runtime
	status  string
	ok      bool
	busy    bool // jeszcze się łączy
	crashes int
	live    []core.Entity // to, co zgłosił moduł
	ghosts  []core.Entity // urządzenia z poprzedniego razu
	health
}

// Info opisuje moduł w konfiguratorze. Hasła zastępuje znacznikiem, że są zapisane.
type Info struct {
	Manifest
	Enabled bool            `json:"enabled"`
	Builtin bool            `json:"builtin"`
	Status  string          `json:"status"`
	OK      bool            `json:"ok"`
	Busy    bool            `json:"busy,omitempty"`
	Values  map[string]any  `json:"values"`
	Saved   map[string]bool `json:"saved"`
}

// LoadDir czyta moduły z katalogów zawierających module.json i module.js.
func LoadDir(f fs.FS) ([]Package, error) {
	dirs, err := fs.Glob(f, "*/module.json")
	if err != nil {
		return nil, err
	}
	var out []Package
	for _, p := range dirs {
		var pkg Package
		b, err := fs.ReadFile(f, p)
		if err == nil {
			err = json.Unmarshal(b, &pkg.Manifest)
		}
		if err == nil {
			err = pkg.Manifest.Validate()
		}
		if err == nil && pkg.Manifest.ID != strings.TrimSuffix(p, "/module.json") {
			err = errors.New(lang.T("nazwa katalogu różni się od identyfikatora"))
		}
		if err == nil {
			b, err = fs.ReadFile(f, strings.TrimSuffix(p, "on")) // module.js
			pkg.Code = string(b)
		}
		if err == nil {
			if b, err = fs.ReadFile(f, strings.TrimSuffix(p, "module.json")+"en.json"); err == nil {
				err = json.Unmarshal(b, &pkg.English)
			} else if errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		out = append(out, pkg)
	}
	return out, nil
}

func (m *Manager) pkgPath(id string) string { return filepath.Join(m.Dir, id, "package.json") }

// Init wczytuje moduły z obrazu i zainstalowane ze sklepu, a potem uruchamia włączone.
func (m *Manager) Init(builtin []Package) {
	m.mod = map[string]*entry{}
	m.Host.Entities = m.setEntities
	m.Host.Status = m.setStatus
	m.Host.Alert, m.Host.Zone = m.Engine.Alert, m.Engine.Zone
	m.Host.Players = m
	m.Engine.Picture = m.Picture
	if m.Remote != nil {
		return
	}
	m.Engine.Title = func(id string) string {
		m.mu.Lock()
		defer m.mu.Unlock()
		if e := m.mod[id]; e != nil {
			return lang.From(e.pkg.English, e.pkg.Manifest.Name)
		}
		return ""
	}
	if m.Host.BLE == nil {
		m.Host.BLE = &ble.Scanner{}
	}
	m.Host.Load = func(id string) map[string]any {
		b, err := os.ReadFile(filepath.Join(m.Dir, id, "data.json"))
		if err != nil {
			return nil
		}
		var x map[string]any
		_ = json.Unmarshal(b, &x)
		return x
	}
	m.Host.Save = func(id string, data map[string]any) error {
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		if len(b) > 1<<20 {
			return errors.New(lang.T("moduł zapisuje za dużo danych"))
		}
		if err := os.MkdirAll(filepath.Join(m.Dir, id), 0o700); err != nil {
			return err
		}
		return config.WriteFile(filepath.Join(m.Dir, id, "data.json"), b)
	}
	for _, p := range builtin {
		m.mod[p.Manifest.ID] = &entry{pkg: p, builtin: &p}
	}
	files, _ := filepath.Glob(filepath.Join(m.Dir, "*", "package.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		p, err := ParsePackage(b)
		if err != nil {
			log.Printf(lang.T("moduł %s: %v"), f, err)
			continue
		}
		e := m.mod[p.Manifest.ID]
		switch {
		case e == nil:
			m.mod[p.Manifest.ID] = &entry{pkg: p}
		case Newer(p.Manifest.Version, e.pkg.Manifest.Version):
			e.pkg = p
		}
		// Starszy pakiet zostaje na karcie: przyda się, gdy system wróci do poprzedniej wersji.
	}
	m.launch()
}

func (m *Manager) setStatus(id string, s State) {
	m.mu.Lock()
	e := m.mod[id]
	changed := e != nil && (State{e.status, e.ok, e.busy, e.final}) != s
	if changed {
		e.status, e.ok, e.busy, e.final = s.Status, s.OK, s.Busy, s.stop
	}
	m.mu.Unlock()
	if changed { // otwarte strony od razu to pokazują
		m.Engine.Touch()
	}
}

// State to stan modułu na teraz.
type State struct {
	Status string `json:"status"`
	OK     bool   `json:"ok"`
	Busy   bool   `json:"busy,omitempty"` // dopiero się łączy
	stop   bool   // czeka na użytkownika, np. po odrzuconym haśle; ponowne uruchomienie tylko by zaszkodziło
}

// States podaje stan wszystkich modułów; w odróżnieniu od List jest tanie, bo strona pyta o nie po każdej zmianie.
func (m *Manager) States() map[string]State {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]State, len(m.mod))
	for id, e := range m.mod {
		out[id] = State{e.status, e.ok, e.busy, e.final}
	}
	return out
}

func (m *Manager) start(id string) error {
	c := m.Cfg.Get().Modules[id]
	if m.Remote != nil || c != nil && c.Off {
		return nil
	}
	var settings map[string]any
	if c != nil {
		settings = c.Settings
	}
	m.mu.Lock()
	e := m.mod[id]
	if e == nil || e.run != nil {
		m.mu.Unlock()
		return nil
	}
	e.status, e.ok, e.busy, e.final = lang.T("Uruchamianie"), true, true, false
	pkg := e.pkg
	m.mu.Unlock()
	proxy := &proxy{}
	m.Engine.SetProvider(id, proxy)
	m.mu.Lock()
	e.started = time.Now()
	ghosts := e.ghosts
	m.mu.Unlock()
	m.haunt(id, ghosts)
	run, err := Start(pkg, settings, m.Host)
	if err != nil {
		log.Printf(lang.T("moduł %s: %v"), id, err)
		m.setStatus(id, State{Status: lang.T("Błąd: ") + err.Error()})
		m.Engine.SetProvider(id, nil)
		return err
	}
	proxy.set(run)
	m.mu.Lock()
	e.run = run
	m.mu.Unlock()
	go m.watch(id, run)
	return nil
}

// proxy pozwala zarejestrować moduł, zanim jego kod zacznie zgłaszać urządzenia.
type proxy struct {
	mu  sync.Mutex
	run *Runtime
}

func (p *proxy) set(r *Runtime) { p.mu.Lock(); p.run = r; p.mu.Unlock() }
func (p *proxy) get() (*Runtime, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run == nil {
		return nil, errors.New(lang.T("moduł jeszcze się uruchamia"))
	}
	return p.run, nil
}
func (p *proxy) Action(ctx context.Context, id, a, v string) error {
	r, err := p.get()
	if err != nil {
		return err
	}
	return r.Action(ctx, id, a, v)
}
func (p *proxy) Level(ctx context.Context, id, l string, v float64) error {
	r, err := p.get()
	if err != nil {
		return err
	}
	return r.Level(ctx, id, l, v)
}

// watch uruchamia ponownie moduł, który się zawiesił, najwyżej trzy razy od razu, a potem coraz rzadziej (check).
func (m *Manager) watch(id string, run *Runtime) {
	<-run.Done()
	if !run.Crashed() {
		return
	}
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	e := m.mod[id]
	if e == nil || e.run != run {
		m.mu.Unlock()
		return
	}
	e.run = nil
	e.ghosts, e.live = remember(e.merged()), nil // sprzed awarii wiadomo tylko, jakie są
	e.crashes++
	again := e.crashes <= maxCrashes
	m.mu.Unlock()
	m.Engine.SetProvider(id, nil)
	if again {
		time.Sleep(2 * time.Second)
		m.start(id)
	}
}

func (m *Manager) stop(id string) {
	m.mu.Lock()
	e := m.mod[id]
	var run *Runtime
	if e != nil {
		run, e.run = e.run, nil
		e.status, e.ok, e.busy, e.crashes = "", false, false, 0
		e.live, e.ghosts, e.sick, e.well, e.tries = nil, nil, time.Time{}, time.Time{}, 0
	}
	m.mu.Unlock()
	if run != nil {
		run.Stop()
	}
	m.Host.Boards.Drop(id)
	m.Engine.SetProvider(id, nil)
}

// KeepDefaults zapisuje domyślne teksty ustawień w dotychczasowym języku. Od nazw minutników zależą przypisania klawiszy.
func (m *Manager) KeepDefaults(c *config.Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, e := range m.mod {
		for i, f := range e.pkg.Manifest.Settings {
			s, ok := f.Default.(string)
			if !ok || e.pkg.English[s] == "" {
				continue
			}
			if c.Modules[id] == nil {
				c.Modules[id] = &config.Module{}
			}
			if c.Modules[id].Settings == nil {
				c.Modules[id].Settings = map[string]any{}
			}
			if _, set := c.Modules[id].Settings[f.ID]; !set {
				c.Modules[id].Settings[f.ID] = e.pkg.Manifest.In(e.pkg.English).Settings[i].Default
			}
		}
	}
}

// Relaunch uruchamia od nowa działające moduły, np. po zmianie języka.
func (m *Manager) Relaunch() {
	go func() {
		for id := range m.Versions() {
			if m.stopped() {
				return
			}
			m.op.Lock()
			if e, err := m.get(id); err == nil && e.run != nil {
				_ = m.renew(id, e.pkg)
			}
			m.op.Unlock()
		}
	}()
}

// renew uruchamia moduł od nowa z pakietem p. Urządzenia zostają na klawiszach, także te, które odzywają się rzadko.
func (m *Manager) renew(id string, p Package) error {
	m.mu.Lock()
	e := m.mod[id]
	var ghosts []core.Entity
	if e.run != nil || e.crashes > 0 || len(e.ghosts) > 0 {
		ghosts = remember(e.merged())
	}
	m.mu.Unlock()
	m.stop(id)
	m.mu.Lock()
	e.pkg, e.ghosts = p, ghosts
	m.mu.Unlock()
	return m.start(id)
}

// restart uruchamia moduł z nowymi ustawieniami. Dawny sygnał cichnie, zanim moduł zacznie swój.
func (m *Manager) restart(id string) {
	m.stop(id)
	m.Engine.Unring(id)
	m.start(id)
}

// List zwraca moduły do pokazania w konfiguratorze.
func (m *Manager) List() []Info {
	cfg := m.Cfg.Get()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Info{}
	for id, e := range m.mod {
		man := e.pkg.Manifest.In(e.pkg.English)
		i := Info{Manifest: man, Builtin: e.builtin != nil, Status: e.status, OK: e.ok, Busy: e.busy,
			Values: map[string]any{}, Saved: map[string]bool{}, Enabled: true}
		var s map[string]any
		if c := cfg.Modules[id]; c != nil {
			i.Enabled, s = !c.Off, c.Settings
		}
		for _, f := range man.Settings {
			v, ok := s[f.ID]
			if !ok {
				v = f.Default
			}
			if f.Type == "password" {
				i.Saved[f.ID] = v != nil && v != ""
			} else {
				i.Values[f.ID] = v
			}
		}
		out = append(out, i)
	}
	slices.SortFunc(out, func(a, b Info) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (m *Manager) get(id string) (*entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.mod[id]; e != nil {
		return e, nil
	}
	return nil, errors.New(lang.T("nie ma takiego modułu"))
}

// Enable włącza lub wyłącza moduł.
func (m *Manager) Enable(id string, on bool) error {
	m.op.Lock()
	defer m.op.Unlock()
	if _, err := m.get(id); err != nil {
		return err
	}
	if err := m.Cfg.Update(func(c *config.Config) error {
		if c.Modules[id] == nil {
			c.Modules[id] = &config.Module{}
		}
		c.Modules[id].Off = !on
		return nil
	}); err != nil {
		return err
	}
	if on {
		m.start(id)
	} else {
		m.stop(id)
		m.Engine.Unring(id)
	}
	return nil
}

// Configure zapisuje ustawienia i uruchamia moduł ponownie. Puste hasło zostawia poprzednie, a nil je usuwa.
func (m *Manager) Configure(id string, values map[string]any) error {
	m.op.Lock()
	defer m.op.Unlock()
	e, err := m.get(id)
	if err != nil {
		return err
	}
	if err := m.Cfg.Update(func(c *config.Config) error {
		if c.Modules[id] == nil {
			c.Modules[id] = &config.Module{}
		}
		s := c.Modules[id].Settings
		if s == nil {
			s = map[string]any{}
			c.Modules[id].Settings = s
		}
		for _, f := range e.pkg.Manifest.Settings {
			v, ok := values[f.ID]
			if !ok || f.Type == "password" && v == "" {
				continue
			}
			if v == nil {
				delete(s, f.ID)
				continue
			}
			if t, isText := v.(string); isText {
				v = strings.TrimSpace(t)
			}
			s[f.ID] = v
		}
		return nil
	}); err != nil {
		return err
	}
	m.touched(id)
	m.restart(id)
	m.forget(id) // po zmianie ustawień liczy się tylko to, co moduł zgłosi teraz
	return nil
}

// touched zapisuje, że użytkownik właśnie ustawia moduł, więc nie wolno mu w tym przeszkodzić.
func (m *Manager) touched(id string) {
	m.mu.Lock()
	if e := m.mod[id]; e != nil {
		e.setup = time.Now()
	}
	m.mu.Unlock()
}

// Setup uruchamia czynność z ustawień modułu, np. pobranie kluczy.
func (m *Manager) Setup(id, step string, input map[string]any) (any, error) {
	m.op.Lock() // moduł, który się zawiesił, użytkownik uruchamia, wchodząc w jego ustawienia
	m.start(id)
	m.op.Unlock()
	run, err := m.running(id)
	if err != nil {
		return nil, err
	}
	m.touched(id)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	out, err := run.Setup(ctx, step, input)
	if e, bad := m.get(id); err == nil && bad == nil && e.pkg.Manifest.removes(step) {
		time.Sleep(50 * time.Millisecond) // moduł ogłasza krótszą listę chwilę po odpowiedzi
		m.forget(id)
	}
	return out, err
}

// Suggest zwraca podpowiedzi do pola w ustawieniach modułu.
func (m *Manager) Suggest(ctx context.Context, id, field, text string, form any) (any, error) {
	run, err := m.running(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return run.Suggest(ctx, field, text, form)
}

func (m *Manager) running(id string) (*Runtime, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.mod[id]; e != nil && e.run != nil {
		return e.run, nil
	}
	return nil, errors.New(lang.T("moduł nie działa"))
}

// Install zapisuje i uruchamia moduł ze sklepu.
func (m *Manager) Install(raw []byte) error {
	p, err := ParsePackage(raw)
	if err != nil {
		return err
	}
	m.op.Lock()
	defer m.op.Unlock()
	return m.install(p, raw)
}

// Upgrade zastępuje starszą wersję zainstalowanego modułu, jeśli ready dalej pozwala. Od pobrania mogło minąć trochę czasu
// i użytkownik mógł moduł usunąć albo zacząć coś robić.
func (m *Manager) Upgrade(raw []byte, ready func() bool) (done bool, err error) {
	p, err := ParsePackage(raw)
	if err != nil {
		return false, err
	}
	m.op.Lock()
	defer m.op.Unlock()
	if e, err := m.get(p.Manifest.ID); err != nil || !Newer(p.Manifest.Version, e.pkg.Manifest.Version) || !ready() {
		return false, nil
	}
	err = m.install(p, raw)
	return err == nil, err
}

// FaultyError mówi, że ta wersja modułu się nie uruchomiła.
type FaultyError struct{ Err error }

func (e FaultyError) Error() string { return lang.T("ta wersja modułu nie działa: ") + e.Err.Error() }
func (e FaultyError) Unwrap() error { return e.Err }

// install wymaga blokady op. Na kartę trafia dopiero wersja, która ruszyła, a gdy nie rusza, wraca poprzednia.
func (m *Manager) install(p Package, raw []byte) error {
	if m.stopped() { // na przykład kopia ustawień jest właśnie wczytywana
		return errors.New(lang.T("panel się wyłącza"))
	}
	id := p.Manifest.ID
	m.mu.Lock()
	e := m.mod[id]
	known := e != nil
	if !known {
		e = &entry{pkg: p}
		m.mod[id] = e
	}
	old := e.pkg
	m.mu.Unlock()
	err := m.renew(id, p)
	if run := e.run; err == nil && run != nil {
		err = run.begun(3 * time.Second)
	}
	if err != nil {
		err = FaultyError{err}
	} else if err = os.MkdirAll(filepath.Dir(m.pkgPath(id)), 0o700); err == nil {
		err = config.WriteFile(m.pkgPath(id), raw)
	}
	switch {
	case err == nil:
		return nil
	case known:
		_ = m.renew(id, old)
	default:
		m.stop(id)
		m.mu.Lock()
		delete(m.mod, id)
		m.mu.Unlock()
	}
	return err
}

// Remove usuwa moduł razem z jego danymi. Moduł z obrazu systemu tylko się wyłącza.
func (m *Manager) Remove(id string) error {
	m.op.Lock()
	defer m.op.Unlock()
	e, err := m.get(id)
	if err != nil {
		return err
	}
	m.stop(id)
	m.Engine.Unring(id)
	if err := os.RemoveAll(filepath.Join(m.Dir, id)); err != nil {
		return err
	}
	m.mu.Lock()
	if e.builtin != nil {
		e.pkg = *e.builtin
	} else {
		delete(m.mod, id)
	}
	m.mu.Unlock()
	m.forget(id)
	return m.Cfg.Update(func(c *config.Config) error {
		if e.builtin != nil {
			c.Modules[id] = &config.Module{Off: true}
		} else {
			delete(c.Modules, id)
		}
		return nil
	})
}

// Versions zwraca zainstalowane wersje modułów.
func (m *Manager) Versions() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for id, e := range m.mod {
		out[id] = e.pkg.Manifest.Version
	}
	return out
}

// Active wymienia zainstalowane i włączone moduły, nawet jeśli jeszcze nie ruszyły.
func (m *Manager) Active() []string {
	c, out := m.Cfg.Get(), []string{}
	for id := range m.Versions() {
		if x := c.Modules[id]; x == nil || !x.Off {
			out = append(out, id)
		}
	}
	return out
}

// StopAll zatrzymuje wszystkie moduły przed wyłączeniem programu.
func (m *Manager) StopAll() {
	m.op.Lock()
	defer m.op.Unlock()
	if m.quit != nil {
		m.halt.Do(func() { close(m.quit) })
	}
	for id := range m.Versions() {
		m.stop(id)
	}
}
