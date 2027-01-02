package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"log"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

const (
	holdTime    = 600 * time.Millisecond
	overlayTime = 1500 * time.Millisecond
	showPause   = 20 * time.Millisecond
	callTimeout = 10 * time.Second
	stepTime    = 350 * time.Millisecond // tyle ząbków naraz to jedna zmiana utworu
)

// Looks to komunikat na sześć klawiszy; na większym ekranie zajmuje jego część.
type Looks [config.Keys]render.Look

// Engine trzyma bieżący stan i decyduje, co widać na panelu.
type Engine struct {
	ID      string // ekran z ustawień; pusty to panel AKP03E z samej góry
	Cfg     *config.Store
	Dismiss func() // naciśnięcie czegokolwiek, gdy panel jest zajęty komunikatem
	// Picture zwraca nazwę pobranej okładki albo pusty tekst i zaczyna ją pobierać; potem trzeba wywołać Touch.
	Picture func(module, url string) string
	Title   func(module string) string // nazwa modułu dla użytkownika
	Relay   func(*Alert)               // przekazuje przypomnienie pozostałym panelom w domu; nil je zdejmuje
	Seen    func(entity string)        // mówi im, że ktoś zauważył migający klawisz

	mu          sync.Mutex
	layout      config.Layout
	pcfg        config.Panel
	names       map[string]string // własne nazwy urządzeń
	loc         *time.Location
	page        int
	entities    map[string]Entity
	providers   map[string]Provider
	jobs        map[string]*levelJob
	overlay     *Looks
	overEnd     time.Time
	card        *card             // okładka na nakładce
	browse      *browse           // przeglądanie listy pokrętłem
	edit        *editor           // ustawianie klawiszy z samego panelu
	lastPlaying string            // okładka tego, co grało ostatnio
	layoutRev   int               // rośnie, gdy układ zmienił się na panelu
	follow      *follow           // czekanie na okładkę następnego utworu
	failed      map[int]time.Time // klawisze, których polecenie się nie udało
	takeover    *Looks
	calib       *Calib
	alert       *Looks // przypomnienie z modułu; znika po naciśnięciu czegokolwiek
	alertEnd    time.Time
	alertOf     string // urządzenie, którego klawisz też miga
	asleep      bool
	canvas      *image.RGBA         // ekran panelu; tylko dla draw
	control     *control            // ekran sterowania jednym urządzeniem
	offs        *offs               // wyłącznik czasowy
	swapped     map[string]bool     // klawisze czujników, na których widać drugi odczyt
	parts       map[string][]string // odczyty i ustawienia urządzeń w kolejności z modułu
	offLast     int                 // ostatnio wybrany czas w sekundach
	dial        *dial               // ustawianie czasu minutnika
	saver       bool                // widać wygaszacz
	cover       string              // urządzenie, którego dużą okładkę widać zamiast zwykłego wygaszacza
	noCover     bool                // ktoś ją zamknął, więc sama nie wraca
	heard       time.Time           // kiedy ostatnio coś grało, gdy cover albo noCover
	locked      bool                // panel jest zablokowany; wtedy saver jest zawsze włączony
	unlocking   *lockView           // zamiast wygaszacza widać informację o blokadzie albo odblokowywanie
	wrong       int                 // złe kody pod rząd
	lockSave    sync.Mutex          // zapisy blokady po kolei, ostatni z aktualnym stanem
	lockedOut   time.Time           // do kiedy nie można próbować dalej
	lastInput   time.Time
	swallow     map[string]bool // naciśnięcia, które tylko obudziły panel
	holds       map[string]*hold
	stepped     [config.Knobs]struct { // ostatni ząbek pokrętła, które wykonuje polecenia
		at  time.Time
		dir int
	}
	shape   config.Shape
	dev     panel.Device
	saving  bool          // trwa zapis logo startowego
	drawing bool          // draw wysyła obrazki
	stuck   bool          // panel nie wraca mimo prób, więc trzeba wyjąć wtyczkę
	shown   []render.Look // co jest teraz na panelu; nil = trzeba wysłać wszystko
	lit     int           // ostatnio wysłana jasność
	wipe    bool          // zmienił się rozmiar obrazków, więc trzeba zmazać resztki starych
	version int
	subs    *listeners
	bright  [2]*time.Timer // jasność dzienna i nocna, które czekają na zapis

	subAt map[string]int // podstrona widoku na stronie
	spin  spin
	dirty chan struct{}

	parent *Engine   // nil dla głównego
	peers  []*Engine // pozostałe ekrany
	stop   func()
	raw    map[string]*rawList

	rules   []*rule              // tylko w głównym ekranie
	blinks  map[string]bool      // urządzenia, których klawisz miga
	ringing bool                 // sygnał się powtarza, aż ktoś zareaguje
	ringMu  sync.Mutex           // zmiana ringing na wszystkich ekranach naraz; zakładany zawsze przed mu
	rings   []*ring              // tylko w głównym ekranie
	born    map[string]time.Time // kiedy moduł zaczął pracę
}

// hold to wciśnięty klawisz, który ma też działanie po przytrzymaniu.
type hold struct {
	hint  bool // na ekranie jest podpowiedź „trzymaj dalej”
	timer *time.Timer
	tap   func()
}

type levelJob struct {
	target  float64
	max     float64 // koniec zakresu; inny oznacza inny utwór
	pending bool
	dead    bool // utwór się zmienił, więc nie ma już czego przewijać
	expires time.Time
}

func New(cfg *config.Store) *Engine { return open(cfg, "") }

func open(cfg *config.Store, id string) *Engine {
	e := &Engine{
		ID: id, Cfg: cfg, failed: map[int]time.Time{}, raw: map[string]*rawList{}, entities: map[string]Entity{}, providers: map[string]Provider{},
		jobs: map[string]*levelJob{}, swallow: map[string]bool{}, holds: map[string]*hold{},
		subs: &listeners{m: map[chan struct{}]bool{}}, dirty: make(chan struct{}, 1), offs: &offs{at: map[string]time.Time{}}, swapped: map[string]bool{}, subAt: map[string]int{}, blinks: map[string]bool{}, born: map[string]time.Time{}, parts: map[string][]string{}, offLast: 1800, lastInput: time.Now(),
	}
	c := cfg.Get()
	if p, ok := c.Of(id); ok {
		e.locked, e.saver = *p.Locked, *p.Locked
	}
	e.Reload()
	return e
}

// Reload wczytuje układ po zmianie ustawień, także na pozostałych ekranach.
func (e *Engine) Reload() {
	e.reload()
	for _, x := range e.others() {
		x.reload()
	}
}

func (e *Engine) reload() {
	c := e.Cfg.Get()
	p, ok := c.Of(e.ID)
	if !ok {
		return // ekran właśnie usunięto
	}
	p.Layout.Scenes = c.Scenes
	loc, err := time.LoadLocation(c.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	id := ""
	if e.page < len(e.layout.Pages) {
		id = e.layout.Pages[e.page].ID
	}
	if e.bright[0] != nil {
		p.Panel.Brightness = e.pcfg.Brightness
	}
	if e.bright[1] != nil {
		p.Panel.BrightDark = e.pcfg.BrightDark
	}
	was, is := e.pcfg, *p.Panel
	format := was.ImageSize != is.ImageSize || !samePtr(was.Rotate, is.Rotate) || was.Fill != is.Fill || was.IconSize != is.IconSize || was.ShiftX != is.ShiftX || was.ShiftY != is.ShiftY || was.KeyFit != is.KeyFit || e.shape != p.Shape
	if !maps.Equal(e.names, c.Names) { // pozostałe panele w domu też mają zobaczyć nową nazwę
		for _, r := range e.raw {
			r.rev++
		}
	}
	e.layout, e.pcfg, e.names, e.loc, e.page, e.shape = *p.Layout, is, c.Names, loc, 0, p.Shape
	for i, p := range e.layout.Pages {
		if p.ID == id {
			e.page = i
		}
	}
	e.relayout(id)
	if e.ID == "" {
		e.setRules(c.Rules, c.Home.Main != nil)
	}
	if format {
		e.shown, e.wipe = nil, true
	}
	e.refreshCore()
	e.touch()
}

// glow to jasność na teraz; wygaszacz ma własną, w nocy słabszą. Wymaga trzymania mu.
func (e *Engine) glow() int {
	switch {
	case e.asleep:
		return 0
	case e.saver && time.Now().Before(e.spin.hold): // ktoś używa widoku na wygaszaczu
	case e.saver && e.unlocking == nil && e.takeover == nil && e.alert == nil && e.overlay == nil && e.edit == nil && e.calib == nil:
		if e.night() {
			return e.pcfg.SaverNight
		}
		return e.pcfg.SaverDay
	}
	return e.light()
}

// night mówi, czy jest teraz noc; wymaga trzymania mu.
func (e *Engine) night() bool { return e.pcfg.Night(time.Now().In(e.loc).Hour()) }

// light to jasność panelu na tę porę; wymaga trzymania mu.
func (e *Engine) light() int {
	if e.pcfg.BrightDark > 0 && e.night() {
		return e.pcfg.BrightDark
	}
	return e.pcfg.Brightness
}

func samePtr(a, b *int) bool { return a == b || a != nil && b != nil && *a == *b }

// touch oznacza zmianę stanu; wymaga trzymania mu.
func (e *Engine) touch() {
	e.version++
	select {
	case e.dirty <- struct{}{}:
	default:
	}
	e.subs.ring()
}

// listeners to otwarte strony konfiguratora i dołączone panele; wszystkie ekrany mają ich wspólną listę.
type listeners struct {
	mu sync.Mutex
	m  map[chan struct{}]bool
}

func (l *listeners) ring() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for ch := range l.m {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Subscribe zwraca kanał, który dostaje sygnał po każdej zmianie stanu.
func (e *Engine) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	l := e.subs
	l.mu.Lock()
	l.m[ch] = true
	l.mu.Unlock()
	return ch, func() { l.mu.Lock(); delete(l.m, ch); l.mu.Unlock() }
}

// refreshCore odświeża wbudowane elementy: strony, sceny, zegar i sam panel.
func (e *Engine) refreshCore() {
	for id := range e.entities {
		if strings.HasPrefix(id, "core:") {
			delete(e.entities, id)
		}
	}
	add := func(x Entity) { x.ID = "core:" + x.ID; e.entities[x.ID] = x }
	add(Entity{ID: "nav", Name: lang.T("Zmiana strony"), Kind: "nav", State: "nav", Icon: "next",
		Actions: []Choice{{ID: "next", Label: lang.T("Następna strona")}, {ID: "prev", Label: lang.T("Poprzednia strona")}, {ID: "home", Label: lang.T("Pierwsza strona")},
			{ID: "subnext", Label: lang.T("Następna podstrona")}, {ID: "subprev", Label: lang.T("Poprzednia podstrona")}, {ID: "up", Label: lang.T("Wróć z podstrony na stronę")}},
		Levels: []Level{{ID: "@page", Label: lang.T("Przełączanie stron")}, {ID: "@sub", Label: lang.T("Przełączanie podstron")}}})
	add(Entity{ID: "panel", Name: "Panel", Kind: "panel", State: "info", Icon: "sun", Label: lang.T("Jasność"),
		Actions: []Choice{{ID: "sleep", Label: lang.T("Wygaś ekrany")}, {ID: "saver", Label: lang.T("Włącz wygaszacz")}, {ID: "setup", Label: lang.T("Ustaw klawisze na panelu")}},
		Levels:  []Level{brightness(e.light())}}.withTurns())
	add(Entity{ID: "lights", Name: lang.T("Zgaś światła"), Kind: "scene", State: "info", Icon: "power",
		Actions: []Choice{{ID: "run", Label: lang.T("Zgaś wszystkie lampy")}}})
	lock := Entity{ID: "lock", Name: lang.T("Blokada panelu"), Kind: "button", State: "info", Icon: "lock", Label: lang.T("Zablokuj"), Status: lang.T("Wyłączona"), Actions: []Choice{{ID: "lock", Label: lang.T("Zablokuj panel")}}}
	if e.locked {
		lock.State, lock.Label, lock.Status = "on", lang.T("Zablokowany"), lang.T("Włączona")
	}
	add(lock)
	now := time.Now().In(e.loc)
	day := []string{lang.T("niedziela"), lang.T("poniedz."), lang.T("wtorek"), lang.T("środa"), lang.T("czwartek"), lang.T("piątek"), lang.T("sobota")}[now.Weekday()]
	add(Entity{ID: "clock", Name: lang.T("Zegar"), Kind: "value", State: "info", Icon: "clock", Big: now.Format("15:04"), Label: day})
	add(Entity{ID: "date", Name: lang.T("Data"), Kind: "value", State: "info", Icon: "calendar", Big: now.Format(map[string]string{lang.PL: "2.01", lang.EN: "2 Jan"}[lang.Get()]), Label: day})
	add(Entity{ID: "hour", Name: lang.T("Godzina"), Kind: "value", State: "info", Icon: "clock", Big: now.Format("15"), Label: lang.T("godzina")})
	add(Entity{ID: "minute", Name: lang.T("Minuty"), Kind: "value", State: "info", Icon: "clock", Big: now.Format("04"), Label: lang.T("minuty")})
	add(Entity{ID: "playing", Name: lang.T("Co teraz gra"), Kind: "cover", State: "off", Icon: "note", Label: lang.T("Cisza"), Actions: append(coverActions(), playingTurns()...)}) // resztę dopisuje entity
	for i, p := range e.layout.Pages {
		icon := "next"
		if i == 0 {
			icon = "home"
		}
		add(Entity{ID: "page." + p.ID, Name: p.Name, Detail: e.pageName(i), Kind: "page", State: "nav", Icon: icon, Actions: []Choice{{ID: "open", Label: lang.T("Otwórz stronę")}}})
	}
	for _, s := range e.layout.Scenes {
		add(Entity{ID: "scene." + s.ID, Name: s.Name, Kind: "scene", State: "info", Icon: "scene", Actions: []Choice{{ID: "run", Label: lang.T("Uruchom scenę")}}})
	}
}

func (e *Engine) replace(module string, list []Entity) {
	old := map[string]Entity{}
	for id, x := range e.entities {
		if strings.HasPrefix(id, module+":") {
			old[id] = x
			delete(e.entities, id)
		}
	}
	changed := len(old) != len(list)
	defer e.followed(module)
	defer e.watch(module)
	for id := range e.parts {
		if strings.HasPrefix(id, module+":") {
			delete(e.parts, id)
		}
	}
	known := make(map[string]bool, len(list))
	for _, x := range list {
		known[module+":"+x.ID] = true
		if x.Of != "" && x.Of != x.ID {
			e.parts[module+":"+x.Of] = append(e.parts[module+":"+x.Of], module+":"+x.ID)
		}
	}
	for _, x := range list {
		x.ID = module + ":" + x.ID
		if x.Swap != "" {
			x.Swap = module + ":" + x.Swap
		}
		if x.Of != "" {
			x.Of = module + ":" + x.Of
		}
		if x.steered() || x.grouped() && (len(e.parts[x.ID]) > 0 || known[x.Of]) {
			x.Actions = append(slices.Clip(x.Actions), controlChoice())
			if x.Kind == "checklist" { // naciśnięcie listy pokazuje ją na klawiszach
				x.Actions = append([]Choice{controlChoice()}, x.Actions[:len(x.Actions)-1]...)
			}
		}
		x.Actions = append(slices.Clip(x.Actions), x.turns()...)
		e.entities[x.ID] = x
	}
	for _, x := range list { // okładka steruje swoim odtwarzaczem
		x = e.entities[module+":"+x.ID]
		if y := e.entities[e.target(x.ID)]; x.Kind == "cover" && y.ID != x.ID {
			x.Actions = append(x.Actions, y.turns()...)
			e.entities[x.ID] = x
		}
		changed = changed || !same(old[x.ID], x)
	}
	if changed {
		e.touch()
	}
}

// same pomija miejsce w utworze, które zmienia się cały czas i nie jest nigdzie pokazane.
func same(a, b Entity) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Kind == b.Kind && a.Detail == b.Detail && a.Link == b.Link &&
		a.State == b.State && a.Status == b.Status && a.Icon == b.Icon && a.Big == b.Big && a.Label == b.Label && a.Color == b.Color && a.Plays == b.Plays && a.Swap == b.Swap && a.Of == b.Of && a.Part == b.Part && a.Skip == b.Skip && a.Wrap == b.Wrap && a.Art == b.Art && a.Media == b.Media &&
		reflect.DeepEqual(a.View, b.View) && slices.Equal(a.When, b.When) && slices.Equal(a.Checks, b.Checks) &&
		(a.Card == b.Card || a.Card != nil && b.Card != nil && *a.Card == *b.Card) &&
		slices.EqualFunc(a.Lists, b.Lists, func(x, y List) bool {
			return x.ID == y.ID && x.Label == y.Label && x.At == y.At && slices.Equal(x.Items, y.Items)
		}) &&
		slices.Equal(a.Actions, b.Actions) && slices.EqualFunc(a.Levels, b.Levels, func(x, y Level) bool {
		if x.Unit == Time && y.Unit == Time {
			x.Value, x.At = y.Value, y.At
		}
		return x == y
	})
}

// entity zwraca urządzenie z nazwą nadaną przez użytkownika.
func (e *Engine) entity(id string) (Entity, bool) {
	x, ok := e.entities[id]
	if id == playing {
		if y, found := e.playing(); found {
			x.State, x.Label, x.Status, x.Card = y.State, y.Label, y.Status, y.Card
		}
	}
	if n := e.names[id]; ok && n != "" {
		x.Orig, x.Name, x.Label = x.Name, n, ""
	} else if n := e.names[x.Of]; n != "" && x.Of != "" { // odczyt nazywa się jak jego urządzenie
		orig := e.entities[x.Of].Name
		if rest, found := strings.CutPrefix(x.Name, orig); found && orig != "" {
			x.Name = n + rest
		}
		if x.Label == orig {
			x.Label = n
		}
	}
	return x, ok
}

// Entities zwraca wszystkie urządzenia, posortowane po nazwie.
func (e *Engine) Entities() []Entity {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Entity, 0, len(e.entities))
	for id := range e.entities {
		x, _ := e.entity(id)
		if x.Card != nil {
			x.Cover = e.picture(id, x.Card.Art)
		} else if x.Art != "" { // playlist bywa sto, więc okładki pobiera dopiero klawisz
			x.Cover, _ = render.Covers.Get(x.Art)
		}
		x.View = nil // galeria ma własną listę
		x.Lists = slices.Clone(x.Lists)
		for i := range x.Lists { // konfiguratorowi wystarczy, że lista jest
			x.Lists[i].Items = nil
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Entity) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Resolve wylicza wygląd klawisza. state wymusza stan (podgląd w edytorze), gdy nie jest pusty.
func (e *Engine) Resolve(k *config.Key, state string) render.Look {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.resolve(k, state)
}

func (e *Engine) resolve(k *config.Key, state string) render.Look {
	if k == nil || k.Entity == "" {
		return render.Look{State: "empty"}
	}
	x, ok := e.entity(k.Entity)
	if !ok {
		x = Entity{Name: cmp.Or(e.names[k.Entity], k.Name), Icon: k.Icon, State: "offline"}
	}
	l := render.Look{State: x.State, Icon: x.Icon, Big: x.Big, Label: x.Label}
	if l.Label == "" {
		l.Label = x.Name
	}
	if k.Entity == "core:nav" && k.Press != nil {
		l.Icon = map[string]string{"prev": "prev", "subprev": "prev", "home": "home", "up": "home"}[k.Press.Do]
		if l.Icon == "" {
			l.Icon = "next"
		}
		l.Label = navLabel(k.Press.Do)
	}
	step := l.State != "offline" && e.turnLook(k, &l) // klawisz „głośniej” ma wyglądać jak „głośniej”, a nie jak głośnik
	if k.Label != nil {
		l.Label = *k.Label
	}
	if state != "" && state != l.State {
		l.State = state
	}
	if l.State == "off" || l.State == "offline" {
		l.Big = ""
	}
	art, playing := x.Art, x.Art != "" && l.State == "on"
	if x.Kind == "cover" && x.Card != nil {
		art = x.Card.Art
	}
	if art != "" && l.State != "offline" && !step {
		if n := e.picture(k.Entity, art); n != "" {
			l.Icon, l.Big, l.Full, l.Mark = n, "", true, playing
		}
	}
	if o, ok := k.Looks[l.State]; ok {
		if o.Icon != "" {
			l.Icon, l.Big, l.Full, l.Mark = o.Icon, "", o.Full, false
		}
		if o.Big != "" {
			l.Big = o.Big
		}
		if o.Label != nil {
			l.Label = *o.Label
		}
		if o.Bg != "" {
			l.Bg = o.Bg
		}
		if o.Fg != "" {
			l.Fg = o.Fg
		}
		if o.Tint != "" {
			l.Tint = o.Tint
		}
	}
	if step {
		l.State = "info"
	}
	if c, ok := render.Color(x.Color); ok && !step && l.Bg == "" && (l.State == "on" || l.State == "info") {
		l.Bg = x.Color
		if l.Fg == "" {
			l.Fg = render.Ink(c)
		}
	}
	if x.Wrap && !step && l.Label != "" && l.Big != "" && l.Big == x.Big {
		l.Text, l.Label, l.Big = l.Label, l.Big, ""
	}
	l.Theme = e.pcfg.Theme
	return l
}

// navLabel to krótki napis na klawiszu, który zmienia stronę.
func navLabel(do string) string {
	switch do {
	case "prev", "subprev":
		return lang.T("Poprzednia")
	case "home":
		return lang.T("Pierwsza")
	case "up":
		return lang.T("Wróć")
	}
	return lang.T("Następna")
}

// current wylicza, co powinno być teraz na klawiszach; wymaga trzymania mu.
func (e *Engine) current(now time.Time) []render.Look {
	if e.takeover != nil {
		return e.near(*e.takeover)
	}
	if e.alert != nil {
		return e.alertView(now)
	}
	if e.calib != nil {
		return e.calibLooks()
	}
	if e.edit != nil {
		return e.editLooks(now)
	}
	if e.dial != nil {
		return e.dialLooks()
	}
	if e.unlocking != nil {
		return e.lockLooks(now)
	}
	if e.overlay != nil && now.Before(e.overEnd) {
		if e.card != nil {
			return e.cardLooks(*e.card)
		}
		return e.near(*e.overlay)
	}
	e.overlay = nil
	if e.control != nil {
		tiles, _ := e.controlGrid()
		return e.gridLooks(tiles)
	}
	if e.saver {
		l := e.saverLooks()
		if c, ok := e.poster(); ok {
			l = e.cardLooks(c)
		} else if e.spinning() {
			l = e.viewLooks(e.spin.page, now)
		}
		e.blink(l, now, e.saverBlinks())
		l[e.shape.Cols-1].Lock = e.locked
		return l
	}
	if e.layout.Pages[e.page].View != "" {
		out := e.viewLooks(e.page, now)
		e.blink(out, now, e.pageBlinks())
		return out
	}
	out := make([]render.Look, e.shape.Keys())
	for i := range out {
		out[i] = e.resolve(e.swap(e.keyAt(i), i), "")
		if now.Before(e.failed[i]) {
			out[i] = render.Look{State: "offline", Icon: "alert", Label: lang.T("Błąd"), Theme: e.pcfg.Theme}
		}
	}
	e.blink(out, now, e.pageBlinks())
	return out
}

// View to stan potrzebny konfiguratorowi.
type View struct {
	Version  int           `json:"version"`
	Page     string        `json:"page"`
	Looks    []render.Look `json:"looks"`
	Panel    string        `json:"panel"` // nazwa rewizji albo puste, gdy panelu nie ma
	Hold     bool          `json:"hold"`  // panel wykrywa przytrzymanie
	Asleep   bool          `json:"asleep"`
	Takeover bool          `json:"takeover"`
	Stuck    bool          `json:"stuck,omitempty"`  // zawieszonego panelu nie udało się ożywić
	Logo     bool          `json:"logo,omitempty"`   // da się zmienić logo startowe panelu
	Replug   bool          `json:"replug,omitempty"` // zapis logo się nie udał i trzeba wyjąć wtyczkę
	Saver    bool          `json:"saver,omitempty"`
	Locked   bool          `json:"locked,omitempty"`
	Editing  bool          `json:"editing,omitempty"` // trwa ustawianie na panelu
	Light    int           `json:"light"`             // jasność w dzień
	Dark     int           `json:"dark,omitempty"`    // i w nocy, jeśli jest inna
	Ring     bool          `json:"ring,omitempty"`    // sygnał się powtarza
	Layout   int           `json:"layout"`            // zmienia się, gdy układ zapisano na panelu
	Calib    *Calib        `json:"calib,omitempty"`
}

func (e *Engine) View() View {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := View{Version: e.version, Page: e.layout.Pages[e.page].ID, Looks: e.current(time.Now()), Asleep: e.asleep, Takeover: e.takeover != nil, Saver: e.saver, Locked: e.locked, Editing: e.edit != nil, Layout: e.layoutRev, Light: e.pcfg.Brightness, Dark: e.pcfg.BrightDark, Ring: e.ringing}
	if v.Takeover {
		v.Looks = make([]render.Look, e.shape.Keys()) // kod dostępu nie może trafić do przeglądarki
	}
	if e.calib != nil {
		c := *e.calib
		for i, w := range e.calibSizes() {
			c.Size[i] = [2]int{w.X, w.Y}
		}
		v.Calib = &c
	}
	v.Stuck = e.stuck
	if e.dev != nil {
		v.Panel, v.Hold = e.dev.Name(), e.dev.SendsRelease()
		if usb, ok := e.dev.(*panel.Panel); ok {
			v.Logo, v.Replug = e.canLogo(usb), usb.Muted()
		}
	}
	return v
}

// SetLogo zapisuje w panelu logo startowe z obrazka PNG.
func (e *Engine) SetLogo(picture []byte) error {
	e.mu.Lock()
	usb, _ := e.dev.(*panel.Panel)
	err := e.free()
	switch {
	case usb == nil:
		err = errors.New(lang.T("panel nie jest podłączony"))
	case err != nil:
	case !e.canLogo(usb):
		err = errors.New(lang.T("w tym panelu nie umiem zmienić logo"))
	case e.saving:
		err = ErrSaving
	}
	if err != nil {
		e.mu.Unlock()
		return err
	}
	e.saving = true
	e.wake()
	e.redraw()
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.saving = false
		e.redraw() // logo zajęło cały ekran
		e.mu.Unlock()
	}()
	if usb.Muted() {
		return errReplug
	}
	for end := time.Now().Add(5 * time.Second); !e.drawn(); time.Sleep(20 * time.Millisecond) { // zapis udaje się tylko wtedy, gdy klawisze coś pokazują
		if time.Now().After(end) {
			return errors.New(lang.T("panel nie zdążył narysować klawiszy, spróbuj jeszcze raz"))
		}
	}
	return usb.SetLogo(picture)
}

func (e *Engine) drawn() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.shown != nil && !e.drawing
}

// canLogo wymaga trzymania mu. Przy poprawionym obrocie obrazków logo byłoby zapisane obrócone.
func (e *Engine) canLogo(usb *panel.Panel) bool {
	return usb.CanLogo() && (e.pcfg.Rotate == nil || *e.pcfg.Rotate == usb.Rev.Format.Rotate)
}

var (
	ErrSaving error = lang.Err("trwa zapis logo w panelu, spróbuj za chwilę")
	errReplug error = lang.Err("najpierw wyjmij wtyczkę USB panelu i włóż ją ponownie, bo nie potwierdził zapisu logo")
)

// LogoBusy mówi, dlaczego nie wolno teraz uruchomić systemu ponownie: zapis logo trwa albo panel czeka na wyjęcie wtyczki.
// Nowy start wysłałby mu obrazki, a po nich zostałoby czarne logo.
func (e *Engine) LogoBusy() error {
	for _, x := range append(e.others(), e) {
		x.mu.Lock()
		usb, _ := x.dev.(*panel.Panel)
		saving := x.saving
		x.mu.Unlock()
		switch {
		case saving:
			return ErrSaving
		case usb != nil && usb.Muted():
			return errReplug
		}
	}
	if panel.AnyWaiting() { // ten panel może być właśnie zamknięty
		return errReplug
	}
	return nil
}

// Takeover zajmuje wszystkie ekrany, np. kodem dostępu. nil oddaje je stronom.
func (e *Engine) Takeover(l *Looks) {
	e.take(l)
	for _, x := range e.others() {
		x.take(l)
	}
}

func (e *Engine) take(l *Looks) {
	e.mu.Lock()
	e.takeover = l
	wake := l != nil && e.asleep
	e.touch()
	e.mu.Unlock()
	if wake {
		e.Wake()
	}
}

// Alert to przypomnienie na cały panel, np. koniec odliczania.
type Alert struct {
	Icon string `json:"icon"`
	Big  string `json:"big"`
	Text string `json:"text"`

	Full  bool   `json:"full,omitempty"`  // wielki napis na wszystkich klawiszach
	Sound string `json:"sound,omitempty"` // głośnik, który zagra sygnał
	Again int    `json:"again,omitempty"` // powtarzaj go co tyle minut, aż ktoś zareaguje
	Night bool   `json:"night,omitempty"` // sygnał także w nocy
	Stop  bool   `json:"stop,omitempty"`  // nie pokazuj nic, tylko przestań powtarzać sygnał komunikatu o tej treści
	Key   string `json:"key,omitempty"`   // rozróżnia komunikaty modułu, które mogą mieć tę samą treść
	From  string `json:"-"`               // moduł, od którego przyszedł
	Ring  bool   `json:"ring,omitempty"`  // dla pozostałych paneli: pierwsze naciśnięcie czegokolwiek ma uciszyć sygnał
	Blink string `json:"blink,omitempty"` // klawisz tego urządzenia ma potem migać, aż ktoś go naciśnie
}

// Alert budzi panel i miga komunikatem przez minutę albo do naciśnięcia czegokolwiek.
func (e *Engine) Alert(a Alert) {
	if a.Stop {
		e.unring(a)
		return
	}
	a.Again = min(max(a.Again, 0), 60)
	if a.Sound == "" {
		e.announce(a)
		return
	}
	e.mu.Lock()
	e.rings = slices.DeleteFunc(e.rings, func(r *ring) bool { return r.rule == "" && r.From == a.From && r.Key == a.Key && r.Text == a.Text })
	e.startRing(a, "", time.Now())
	e.mu.Unlock()
	e.announce(a)
	go func() {
		if err := e.chime(a); err != nil {
			log.Printf(lang.T("sygnał: %v"), err)
		}
	}()
}

// announce pokazuje komunikat na wszystkich ekranach i panelach, bez sygnału.
func (e *Engine) announce(a Alert) {
	if a.Ring || a.Sound != "" && a.Again > 0 {
		e.ringMu.Lock() // rung nie może zgasić sygnału, który właśnie się zaczyna
		defer e.ringMu.Unlock()
		e.mu.Lock()
		a.Ring = a.Ring || len(e.rings) > 0 // sygnał tego panelu mógł się już skończyć
		e.mu.Unlock()
	}
	a.Sound = "" // gra tylko panel główny
	if e.Relay != nil {
		e.Relay(&a)
	}
	if a.Blink != "" {
		e.startBlink(a.Blink)
	}
	if a.Ring {
		for _, x := range append(e.others(), e) {
			x.mu.Lock()
			x.ringing = true
			x.touch()
			x.mu.Unlock()
		}
	}
	if a.Big == "" && a.Text == "" {
		return
	}
	l := a.looks()
	for _, x := range append(e.others(), e) {
		x.mu.Lock()
		o := l
		for i := range o {
			o[i].Theme = x.pcfg.Theme
		}
		x.alert, x.alertEnd, x.alertOf = &o, time.Now().Add(time.Minute), a.Blink
		x.touch()
		x.mu.Unlock()
		x.Wake()
	}
}

// looks rozkłada komunikat na sześć klawiszy: obok ikony stoi nazwa, a pod nimi największa treść, np. „Koniec” przez cały rząd.
// Długi tekst zamienia się z nią miejscem.
func (a Alert) looks() Looks {
	l := Looks{{Icon: cmp.Or(a.Icon, "bell")}}
	top, low := a.Text, a.Big
	if !a.Full && len([]rune(a.Text)) > 20 {
		top, low = a.Big, a.Text
	}
	letters := func(s string) bool {
		return !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) })
	}
	put := func(i int, s string) { // jedno słowo jest wielkie, a dłuższy tekst łamie się na wiersze
		if l[i] = (render.Look{Text: s}); !strings.Contains(s, " ") && render.Fits(s, 0.2) {
			l[i] = render.Look{Big: s}
		}
	}
	w := strings.Fields(top)
	if c := render.Spread(top, 2); c != nil && letters(top) {
		copy(l[1:], c)
	} else if len(w) == 1 {
		put(1, top)
	} else if len(w) > 1 { // słowa po równo na dwóch klawiszach
		n := (len(w) + 1) / 2
		put(1, strings.Join(w[:n], " "))
		put(2, strings.Join(w[n:], " "))
	}
	w = strings.Fields(low)
	if c := render.Spread(low, 3); c != nil && letters(low) {
		copy(l[3:], c)
		return l
	} else if n := len([]rune(low)); len(w) == 1 || len(w) == 2 && n < 9 || n < 16 && unicode.IsDigit([]rune(strings.TrimLeft(low, "-−+ ") + " ")[0]) { // godzina, „5 dni” albo odczyt z jednostką
		if put(4, low); len(w) > 1 && render.Fits(low, 0.26) {
			l[4] = render.Look{Big: low}
		}
		return l
	}
	rows := make([]string, 0, 3)
	for _, x := range w {
		if n := len(rows); n > 0 && (n == 3 || len(w) > 3 && len([]rune(rows[n-1]+x)) < 9) {
			rows[n-1] += " " + x
		} else {
			rows = append(rows, x)
		}
	}
	for i, x := range rows {
		put(3+i, x)
	}
	return l
}

// alertColors to tła komunikatów, gdy barwa ikony byłaby zbyt blada albo zbyt zwyczajna.
var alertColors = map[string]string{"alert": "#C4281F", "storm": "#C4281F", "timer": "#D9580F", "": "#D9580F", "washer": "#1C74D1", "calendar": "#A83253", "trash": "#2C7A4B"}

// alertView pokazuje komunikat na całym panelu: od ikony na środku rozchodzą się fale, które na zmianę jaśnieją i gasną.
func (e *Engine) alertView(now time.Time) []render.Look {
	l, c := *e.alert, e.shape.Cols
	tint := cmp.Or(alertColors[l[0].Icon], render.Hue(l[0].Icon), alertColors[""])
	first := e.shape.Near(0)
	if c >= 3 && e.shape.Rows >= 2 {
		first = (e.shape.Rows-2)/2*c + (c-3)/2
	}
	step := 1 + e.gap()
	back := render.Back{Kind: "burst", Color: tint, X: 0.5 + float64(first%c)*step, Y: 0.5 + float64(first/c)*step, Cols: c, Rows: e.shape.Rows, Gap: e.gap()}
	if now.UnixMilli()/500%2 == 1 {
		back.Fill = 1
	}
	out := make([]render.Look, e.shape.Keys())
	for i := range out {
		if out[i].State = "empty"; i < e.shape.Main() {
			out[i] = render.Look{State: "on", View: &render.Spot{Back: back, At: i}}
		}
	}
	for i, x := range l {
		at := e.shape.Near(i)
		if c >= 3 && e.shape.Rows >= 2 {
			at = first + i/3*c + i%3
		}
		if at >= e.shape.Main() {
			continue
		}
		y := render.Item{Icon: x.Icon, Big: x.Big, Text: x.Text}
		if i == 0 && x.Icon != "" {
			y = render.Item{Icon: x.Icon, Color: tint, Badge: true}
		}
		if x.Cut != nil {
			y.Cut = *x.Cut
		}
		out[at].View.Item = y
	}
	return out
}

// Wake włącza wygaszone ekrany.
func (e *Engine) Wake() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.wake()
}

func (e *Engine) sleep() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.asleep && e.takeover == nil {
		e.autoLock()
		e.asleep, e.dial, e.control, e.unlocking = true, nil, nil, nil
		e.touch()
	}
}

// Run odświeża panel aż do zakończenia ctx.
func (e *Engine) Run(ctx context.Context) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	minute, second, beat := -1, -1, -1
	overlay := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.dirty:
		case now := <-tick.C:
			e.mu.Lock()
			if m := now.Minute(); m != minute {
				minute = m
				e.refreshCore()
				e.touch()
			}
			// Koniec nakładki albo komunikatu o błędzie wymaga ponownego rysowania.
			visible := e.overlay != nil && now.Before(e.overEnd)
			for _, t := range e.failed {
				visible = visible || now.Before(t)
			}
			if overlay && !visible {
				e.touch()
			}
			overlay = visible
			if e.alert != nil {
				if now.After(e.alertEnd) {
					e.alert = nil
				}
				e.touch() // miganie
			}
			if e.calib != nil && now.Sub(e.lastInput) > calibIdle {
				e.endCalib()
			}
			if e.edit != nil && now.Sub(e.lastInput) > editIdle {
				e.stopEdit()
			}
			if e.dial != nil && now.Sub(e.lastInput) > dialIdle {
				e.dial = nil
				e.touch()
			}
			if e.control != nil && e.dial == nil && now.Sub(e.lastInput) > controlIdle {
				e.dropControl()
				e.touch()
			}
			if e.unlocking != nil {
				if now.Sub(e.lastInput) > lockIdle {
					e.unlocking = nil
					e.touch()
				} else if now.Second() != second && now.Before(e.lockedOut.Add(time.Second)) { // widać, ile trzeba czekać
					second = now.Second()
					e.touch()
				}
			}
			if e.edit != nil && !e.edit.title.IsZero() && now.After(e.edit.title) {
				e.edit.title, e.edit.bad = time.Time{}, false
				e.touch()
			}
			if e.offs.any() {
				if e.parent == nil {
					e.offDue(now)
				}
				if e.control != nil && now.Second() != second { // widać, ile zostało do wyłączenia
					second = now.Second()
					e.touch()
				}
			}
			e.posterTick(now)
			if now.Second() != beat {
				beat = now.Second()
				e.watch("")
				e.ringDue(now)
				e.spinTick(now)
				_, view := e.viewing()
				if len(e.blinks) > 0 || view != nil { // bez wołania przeglądarek, bo nic się nie zmieniło
					select {
					case e.dirty <- struct{}{}:
					default:
					}
				}
			}
			idle := e.pcfg.SleepMin > 0 && now.Sub(e.lastInput) > time.Duration(e.pcfg.SleepMin)*time.Minute
			if !idle && !e.saver && !e.asleep && e.edit == nil && e.calib == nil && e.dial == nil && e.control == nil && e.pcfg.SaverMin > 0 && now.Sub(e.lastInput) > time.Duration(e.pcfg.SaverMin)*time.Minute {
				e.saver, e.spin.hold = true, time.Time{}
				e.spinTick(now)
				e.autoLock()
				e.touch()
			}
			e.mu.Unlock()
			if idle {
				e.sleep()
			}
			continue
		}
		e.draw()
	}
}

// draw wysyła na panel tylko te klawisze, które się zmieniły.
func (e *Engine) draw() {
	e.mu.Lock()
	dev, asleep := e.dev, e.asleep
	if dev == nil {
		e.mu.Unlock()
		return
	}
	e.drawing = true
	defer func() {
		e.mu.Lock()
		e.drawing = false
		e.mu.Unlock()
	}()
	want, had := e.current(time.Now()), e.shown
	bright := e.glow() // po e.current, które sprząta stare nakładki
	light := had == nil || bright != e.lit
	e.lit = bright
	if asleep {
		want = e.fill(nil)
	}
	if c, ok := dev.(panel.Canvas); ok {
		fresh := light // ten ekran ściemnia się w obrazie, więc po zmianie trzeba go wysłać całego
		shape, pcfg := e.shape, e.pcfg
		e.shown, e.wipe = want, false
		e.mu.Unlock()
		var err error
		if light {
			err = dev.SetBrightness(bright)
		}
		if err = errors.Join(err, e.spread(c, shape, pcfg, want, had, fresh)); err != nil {
			log.Printf("panel: %v", err)
			dev.Close()
		}
		return
	}
	usb := dev.(*panel.Panel)
	rev := &usb.Rev
	f := rev.Format
	if e.pcfg.ImageSize > 0 {
		f.Size = e.pcfg.ImageSize
	}
	if e.pcfg.Rotate != nil {
		f.Rotate = *e.pcfg.Rotate
	}
	wipe, pcfg := e.wipe, e.pcfg
	if e.calib != nil {
		pcfg.ShiftX, pcfg.ShiftY, pcfg.KeyFit = 0, 0, e.calib.Fit
	}
	e.shown, e.wipe = want, false
	e.mu.Unlock()

	var changed []int
	for i := range want {
		if had == nil || !sameLook(had[i], want[i]) {
			changed = append(changed, i)
		}
	}
	var steps []map[int][]byte
	var err error
	if s := rev.Screen; s != nil && pcfg.Fill != config.FillOld && f.Rotate == rev.Format.Rotate {
		steps, err = e.paint(s, pcfg, want, changed, had == nil)
	} else if len(changed) > 0 {
		images := map[int][]byte{}
		for _, i := range changed {
			one := f
			if e.ImageAuto(pcfg) {
				one.Size = rev.SizeOf(i)
			}
			jpg, bad := one.Encode(render.Key(want[i], one.Size))
			err = errors.Join(err, bad)
			images[i] = jpg
		}
		steps = append(steps, images)
	}
	if err != nil {
		log.Printf(lang.T("rysowanie klawiszy: %v"), err)
		return
	}
	if wipe {
		err = usb.Clear()
	}
	for i, images := range steps {
		if i > 0 { // duża okładka to do 50 kB naraz, a panel musi ją jeszcze rozpakować
			time.Sleep(showPause)
		}
		if err == nil { // zawieszony panel odpowiada błędem dopiero po kilku sekundach
			err = usb.Show(images)
		}
	}
	if light && err == nil {
		err = dev.SetBrightness(bright)
	}
	if err != nil {
		log.Printf("panel: %v", err)
		dev.Close() // czytnik zdarzeń zakończy się i panel zostanie otwarty na nowo
	}
}

// paint rysuje zmienione klawisze na wspólnym ekranie i zwraca obrazki do pokazania po kolei: same klawisze, gdy wystarczą,
// a gdy zmienia się brzeg, którego nie obejmują, albo większość klawiszy, jeden na cały ekran. Gdy po zmieszczeniu się
// w buforze panelu traci on ostrość, np. przy okładkach, po nim idą jeszcze klawisze.
func (e *Engine) paint(s *panel.Screen, p config.Panel, want []render.Look, changed []int, fresh bool) ([]map[int][]byte, error) {
	all := image.Rectangle{Max: s.Size}
	if e.canvas == nil || fresh {
		e.canvas = image.NewRGBA(all)
		draw.Draw(e.canvas, all, image.Black, image.Point{}, draw.Src)
	}
	tiles := p.Fill == config.FillTiles
	p.IconSize = min(max(p.IconSize, 0), 80) // kopia ustawień może mieć cokolwiek
	if p.IconSize < 40 {
		p.IconSize = 0
	}
	var steps []map[int][]byte
	var err error
	whole := fresh || len(changed) > 3
	var old []uint8
	if !whole && !tiles {
		old = slices.Clone(e.canvas.Pix)
	}
	for _, i := range changed {
		size, can := cmp.Or(p.IconSize, 74), all
		if tiles {
			size, can = cmp.Or(p.IconSize, 66), s.Tile(i)
		}
		fit := p.Fit(i)
		render.Paint(e.canvas, fit.Apply(s.Windows[i]), can, want[i], size+min(fit[2], fit[3]))
	}
	for y := 0; old != nil && y < s.Size.Y && !whole; y++ {
		for x := range s.Size.X {
			o := e.canvas.PixOffset(x, y)
			if [4]uint8(old[o:o+4]) != [4]uint8(e.canvas.Pix[o:o+4]) && !slices.ContainsFunc(changed, func(i int) bool { return image.Pt(x, y).In(s.Strip(i)) }) {
				whole = true
				break
			}
		}
	}
	encode := func(r image.Rectangle) ([]byte, int) {
		b, q, bad := s.Encode(e.canvas, r)
		err = errors.Join(err, bad)
		return b, q
	}
	if tiles {
		images := map[int][]byte{}
		for _, i := range changed {
			images[i], _ = encode(s.Tile(i))
		}
		if len(images) > 0 {
			steps = append(steps, images)
		}
		return steps, err
	}
	if whole {
		b, q := encode(all)
		steps = append(steps, map[int][]byte{0: b})
		if err != nil || q >= panel.Sharp {
			return steps, err
		}
		changed = nil
		for i := range want {
			if want[i] != (render.Look{State: "empty"}) {
				changed = append(changed, i)
			}
		}
	}
	// Obrazek dolnego klawisza obejmuje też górny. Osobno trzeba go wysłać tylko wtedy, gdy stracił na tym ostrość.
	top, bottom := map[int][]byte{}, map[int][]byte{}
	for i := range 3 {
		upper, q := slices.Contains(changed, i), panel.Sharp
		if slices.Contains(changed, i+3) {
			bottom[i+3], q = encode(s.Strip(i + 3))
			upper = want[i] != (render.Look{State: "empty"})
		}
		if upper && (q < panel.Sharp || bottom[i+3] == nil) {
			top[i], _ = encode(s.Strip(i))
		}
	}
	for _, m := range []map[int][]byte{bottom, top} {
		if len(m) > 0 {
			steps = append(steps, m)
		}
	}
	return steps, err
}

func sameLook(a, b render.Look) bool {
	if a.Bar != nil && b.Bar != nil {
		if math.Abs(a.Bar.Fill-b.Bar.Fill) > 0.001 {
			return false
		}
		a.Bar, b.Bar = nil, nil
	}
	if a.View != nil && b.View != nil {
		if *a.View != *b.View {
			return false
		}
		a.View, b.View = nil, nil
	}
	return a == b
}

// Stuck zapamiętuje, że zawieszonego panelu nie udało się ożywić.
func (e *Engine) Stuck(on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stuck != on {
		e.stuck = on
		e.touch()
	}
}

// Notify każe otwartym konfiguratorom odczytać stan od nowa.
func (e *Engine) Notify() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.touch()
}

// Attach przejmuje panel i obsługuje jego zdarzenia, dopóki jest podłączony.
func (e *Engine) Attach(p panel.Device) {
	e.mu.Lock()
	e.dev, e.shown, e.asleep, e.stuck, e.lastInput = p, nil, false, false, time.Now()
	e.touch()
	e.mu.Unlock()
	for ev := range p.Events() {
		e.Input(ev)
	}
	p.Close()
	e.mu.Lock()
	e.dev = nil
	for id, h := range e.holds { // puszczenie już nie nadejdzie
		h.timer.Stop()
		delete(e.holds, id)
	}
	e.touch()
	e.mu.Unlock()
}

// Input obsługuje zdarzenie z panelu lub z podglądu w przeglądarce.
func (e *Engine) Input(ev panel.Event) {
	if ev.Kind == panel.Unknown {
		log.Printf(lang.T("panel: nieznany kod 0x%02x"), ev.Code)
		return
	}
	id := fmt.Sprint(ev.Kind, ".", ev.Index)
	moves := ev.Kind == panel.Turn || ev.Kind == panel.Swipe // ruch nie ma puszczenia
	down := moves || ev.Down
	e.mu.Lock()
	if ev.Kind == panel.Key && ev.Index >= e.shape.Main() { // małe ekraniki tylko pokazują
		e.mu.Unlock()
		return
	}
	e.lastInput = time.Now()
	if e.ringing && down && e.alert == nil { // komunikat zamyka się niżej i też ucisza sygnał
		e.ringing, e.rings = false, nil
		go e.hush()
	}
	var held *hold
	if !moves {
		if held = e.holds[id]; held != nil {
			held.timer.Stop()
			delete(e.holds, id)
		}
	}
	if e.takeover != nil {
		dismiss := e.Dismiss
		if down && !moves {
			e.swallow[id] = true
		} else {
			dismiss = nil
			delete(e.swallow, id)
		}
		e.mu.Unlock()
		if dismiss != nil {
			go dismiss()
		}
		return
	}
	if !down && e.swallow[id] {
		delete(e.swallow, id)
		e.mu.Unlock()
		return
	}
	if e.alert != nil && down {
		e.alert = nil
		go e.hush()
		e.swallow[id] = !moves
		e.alertSeen()
		e.touch()
		e.mu.Unlock()
		return
	}
	if ev.Kind == panel.Key && down && e.noticed(ev.Index) { // naciśnięcie migającego klawisza tylko go uspokaja
		e.swallow[id] = true
		e.mu.Unlock()
		return
	}
	if e.locked {
		if down && (!moves || ev.Delta != 0) {
			e.lockInput(ev)
		}
		e.mu.Unlock()
		return
	}
	if e.saver && !e.asleep && down {
		if e.spinning() && e.spinInput(ev) {
			e.swallow[id] = !moves
			e.mu.Unlock()
			return
		}
		if e.saver && e.posterInput(ev) {
			e.swallow[id] = !moves
			e.mu.Unlock()
			return
		}
	}
	if e.asleep && down {
		acts := e.pcfg.WakeActs
		if !acts && !moves {
			e.swallow[id] = true
		}
		e.mu.Unlock()
		e.Wake()
		if !acts {
			return
		}
		e.mu.Lock()
	}
	if !down {
		if held != nil {
			if held.hint {
				e.overlay = nil
				e.touch()
			}
			held.tap() // także wtedy, gdy w międzyczasie zmieniła się strona
		}
		e.mu.Unlock()
		return
	}
	release := e.dev != nil && e.dev.SendsRelease()
	if !release {
		clear(e.swallow) // puszczenie i tak nie nadejdzie
	}
	if moves && ev.Delta == 0 {
		e.mu.Unlock()
		return
	}
	if e.calib != nil {
		e.calibInput(ev)
		e.mu.Unlock()
		return
	}
	if e.edit != nil {
		e.editInput(ev)
		e.mu.Unlock()
		return
	}
	if e.dial != nil {
		e.dialInput(ev)
		e.mu.Unlock()
		return
	}
	if e.control != nil {
		e.controlInput(ev)
		e.mu.Unlock()
		return
	}
	if ev.Kind == panel.Swipe {
		e.overlay = nil
		if ev.Index == 0 {
			e.turnPage(ev.Delta)
		} else {
			e.turnSub(ev.Delta)
		}
		e.mu.Unlock()
		return
	}
	pg := &e.layout.Pages[e.page]
	var press, long *config.Action
	var swap func() // zmiana odczytu czujnika
	key := -1
	switch ev.Kind {
	case panel.Key:
		if k := pg.Keys[ev.Index]; k != nil {
			press, long, key = k.Press, k.Hold, ev.Index
			if press == nil && e.swaps(k) {
				at := e.spot(k, key)
				swap = func() {
					e.mu.Lock()
					defer e.mu.Unlock()
					e.swapped[at] = !e.swapped[at]
					e.touch()
				}
			}
			if long == nil {
				long = e.held(k)
			}
		} else if pg.View != "" {
			if a := e.viewAct(e.page, ev.Index); a != nil {
				if strings.HasPrefix(a.Do, viewPick) {
					e.runView(*a, e.page, ev.Index)
				} else {
					press, key = a, ev.Index
					if _, _, _, ok := turned(a.Do); ok {
						key = -2 // nowy poziom widać na klawiszach widoku
					}
				}
			}
			if x := e.entities[e.target(pg.View)]; x.can(controlDo) { // wszystkie ustawienia urządzenia
				long = &config.Action{Entity: x.ID, Do: controlDo}
			}
		}
	case panel.Round:
		if c := e.assigned(func(p *config.Page) *config.Control { return p.Rounds[ev.Index] }, e.layout.Rounds[ev.Index]); c != nil {
			press, long = c.Press, c.Hold
		}
	case panel.Knob, panel.Turn:
		if b := e.browse; ev.Kind == panel.Knob && b != nil && !b.picked && b.knob == ev.Index {
			e.pick(b) // naciśnięcie zatwierdza to, co widać
			e.swallow[id] = release
			e.mu.Unlock()
			return
		}
		c := e.assigned(func(p *config.Page) *config.Control { return p.Knobs[ev.Index] }, e.layout.Knobs[ev.Index])
		if pg.View != "" {
			switch v := e.viewKnob(e.page, ev.Index); {
			case v == nil:
			case ev.Kind == panel.Turn && v.Turn.Level == "@view":
				if e.flipView(ev.Delta) {
					e.mu.Unlock()
					return
				}
			case ev.Kind == panel.Turn || v.Press != nil:
				c = v
			}
		}
		if c != nil {
			press, long = c.Press, c.Hold
			if ev.Kind == panel.Turn {
				if c.Turn != nil {
					e.turn(ev.Index, *c.Turn, ev.Delta)
				}
				e.mu.Unlock()
				return
			}
		} else if ev.Kind == panel.Turn {
			e.mu.Unlock()
			return
		}
	}
	page := pg.ID
	run := func(a *config.Action) {
		if a != nil {
			go e.runFor(*a, page, key)
		}
	}
	tap := func() {
		if run(press); swap != nil {
			go swap()
		}
	}
	// Długie przytrzymanie środkowego przycisku otwiera ustawianie, o ile użytkownik nie dał mu innego zadania.
	// Na ekranie bez tych przycisków robi to pusty klawisz.
	setup := long == nil && (ev.Kind == panel.Round && ev.Index == big || ev.Kind == panel.Key && key < 0 && e.shape.Rounds == 0)
	if !release || long == nil && !setup {
		tap()
	} else {
		h, wait := &hold{tap: tap}, holdTime
		if setup {
			wait = editHint
		}
		var fire func()
		fire = func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.holds[id] != h {
				return
			}
			if setup && wait == editHint { // trzeba trzymać dalej
				wait = editHold - editHint
				if e.takeover == nil && e.edit == nil && e.calib == nil {
					h.hint = true
					e.show(Looks{{State: "nav", Icon: "key", Label: lang.T("Ustawianie")}, {State: "info", Text: lang.T("trzymaj dalej")}, {State: "info", Text: lang.T("aby ustawić klawisze")}})
					e.touch()
				}
				h.timer = time.AfterFunc(wait, fire)
				return
			}
			delete(e.holds, id)
			if setup {
				e.startEdit()
			} else if e.takeover == nil {
				run(long)
			}
		}
		h.timer = time.AfterFunc(wait, fire)
		e.holds[id] = h
	}
	e.mu.Unlock()
}

// runFor wykonuje polecenie z panelu i pokazuje, że się nie udało: na naciśniętym klawiszu,
// jeśli nadal go widać, a po użyciu przycisku lub pokrętła (key < 0) na górnych klawiszach.
// key -2 to obrót, przy którym klawisze mają zostać bez zmian.
func (e *Engine) runFor(a config.Action, page string, key int) {
	var err error
	if _, _, _, ok := turned(a.Do); ok {
		err = e.doTurn(a, key == -2 || e.showsTurn(a, page, key), false)
	} else {
		err = e.Do(a)
	}
	if err == nil {
		if key == -1 { // przycisk i pokrętło nie mają ekranu, a po minutniku trzeba widzieć, co się teraz ustawia
			e.mu.Lock()
			defer e.mu.Unlock()
			if x, ok := e.entity(a.Entity); ok && x.Kind == "timer" && e.dial == nil {
				e.show(Looks{{State: "info", Icon: x.Icon, Label: x.Name}, {State: cmp.Or(x.State, "info"), Big: cmp.Or(x.Big, "0:00"), Label: e.entities[a.Entity].Label}})
				e.touch()
			}
		}
		return
	}
	log.Printf("%s %s: %v", a.Entity, a.Do, err)
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case key < 0:
		e.showError(a.Entity)
	case e.layout.Pages[e.page].ID == page:
		e.failed[key] = time.Now().Add(overlayTime)
	}
	e.touch()
}

// showError mówi, że urządzenie sterowane przyciskiem lub pokrętłem nie posłuchało; wymaga trzymania mu.
func (e *Engine) showError(entity string) {
	x, _ := e.entity(entity)
	e.show(Looks{{State: "offline", Icon: "alert", Label: lang.T("Błąd")}, {State: "info", Icon: x.Icon, Label: x.Name}})
	e.touch()
}

// show na chwilę zasłania klawisze; wymaga trzymania mu.
func (e *Engine) show(o Looks) {
	for i := range o {
		o[i].Theme, o[i].State = e.pcfg.Theme, cmp.Or(o[i].State, "empty")
	}
	e.overlay, e.overEnd, e.card = &o, time.Now().Add(overlayTime), nil
}

// wake budzi panel, jakby ktoś go dotknął; wymaga trzymania mu.
func (e *Engine) wake() {
	e.lastInput = time.Now()
	if e.asleep {
		e.asleep, e.saver, e.shown = false, e.locked, nil // po obudzeniu od razu widać stronę
		e.touch()
	}
}

func (e *Engine) goTo(i int) {
	if e.edit != nil {
		e.stopEdit()
	}
	n := len(e.layout.Pages)
	e.page = ((i % n) + n) % n
	if _, big := e.poster(); big && !e.locked {
		e.saver, e.cover, e.noCover = false, "", false
	}
	e.overlay, e.dial, e.control = nil, nil, nil
	e.dropBrowse()
	clear(e.failed)
	e.touch()
}

// Do wykonuje jedno polecenie i czeka na wynik.
func (e *Engine) Do(a config.Action) error { return e.do(a, 0) }

func (e *Engine) do(a config.Action, depth int) error {
	if _, _, _, ok := turned(a.Do); ok {
		return e.doTurn(a, true, depth > 0)
	}
	module, id, _ := strings.Cut(a.Entity, ":")
	if module == "core" {
		return e.doCore(id, a, depth)
	}
	switch a.Do {
	case "@cover":
		return e.showCover(a.Entity)
	case controlDo:
		return e.openControl(a.Entity)
	}
	if lv, ok := strings.CutPrefix(a.Do, "level:"); ok {
		v, err := strconv.ParseFloat(strings.Replace(a.Value, ",", ".", 1), 64)
		if err != nil {
			return fmt.Errorf(lang.T("poziom %q nie jest liczbą"), a.Value)
		}
		return e.setLevel(a.Entity, lv, v)
	}
	e.mu.Lock()
	if e.entities[a.Entity].Kind == "timer" { // kliknięcie zaraz po obrocie nie może wyprzedzić ustawionego czasu
		for end := time.Now().Add(time.Second); e.sending(a.Entity) && time.Now().Before(end); {
			e.mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			e.mu.Lock()
		}
	}
	if a.Do == "step" && e.dials(a.Entity) {
		defer e.mu.Unlock()
		return e.openDial(a.Entity)
	}
	p := e.providers[module]
	if a.Do == "next" || a.Do == "prev" || strings.HasPrefix(a.Do, "play") || strings.HasPrefix(a.Do, "pick:") {
		for key, j := range e.jobs { // nowy utwór zaczyna się od początku, także w innych głośnikach grupy
			if strings.HasPrefix(key, module+":") && strings.HasSuffix(key, "/position") {
				j.dead = true
				delete(e.jobs, key)
			}
		}
	}
	e.mu.Unlock()
	if p == nil {
		return fmt.Errorf(lang.T("moduł %q nie działa"), module)
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	err := p.Action(ctx, id, a.Do, a.Value)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.entities[a.Entity].Kind == "timer" { // ten sam poziom znaczy teraz co innego, np. sekundy zamiast minut
		for key, j := range e.jobs {
			if strings.HasPrefix(key, a.Entity+"/") {
				j.expires = time.Time{}
			}
		}
	}
	return err
}

func (e *Engine) doCore(id string, a config.Action, depth int) error {
	kind, arg, _ := strings.Cut(id, ".")
	switch kind {
	case "nav":
		e.mu.Lock()
		defer e.mu.Unlock()
		switch a.Do {
		case "next":
			e.turnPage(1)
		case "prev":
			e.turnPage(-1)
		case "subnext":
			e.turnSub(1)
		case "subprev":
			e.turnSub(-1)
		case "up":
			e.goUp()
		default:
			e.goTo(0)
		}
	case "page":
		e.mu.Lock()
		defer e.mu.Unlock()
		for i, p := range e.layout.Pages {
			if p.ID == arg {
				e.goTo(i)
				return nil
			}
		}
		return errors.New(lang.T("nie ma takiej strony"))
	case "lock":
		e.mu.Lock()
		defer e.mu.Unlock()
		if a.Do == "unlock" { // z przeglądarki, np. gdy ktoś zapomniał kodu
			e.unlock()
			e.wake()
			return nil
		}
		e.wake()
		return e.lock()
	case "panel":
		if a.Do == "sleep" {
			e.sleep()
			return nil
		}
		if a.Do == "saver" {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.locked || e.pcfg.LockAuto {
				e.wake()
				return e.lock()
			}
			if err := e.free(); err != nil {
				return err
			}
			e.wake()
			e.saver, e.overlay, e.dial, e.control, e.spin.hold = true, nil, nil, nil, time.Time{}
			e.spinTick(time.Now())
			e.touch()
			return nil
		}
		if a.Do == "setup" {
			e.mu.Lock()
			defer e.mu.Unlock()
			if err := e.free(); err != nil && e.edit == nil {
				return err
			}
			e.startEdit()
			return nil
		}
		v, err := strconv.ParseFloat(a.Value, 64)
		if err != nil {
			return err
		}
		return e.setLevel("core:panel", "brightness", v)
	case "playing":
		if a.Do == controlDo {
			return e.openControl(a.Entity)
		}
		e.mu.Lock()
		x, ok := e.playing()
		if !ok { // nic nie gra: wznów to, co grało ostatnio
			x, ok = e.entities[e.lastPlaying]
		}
		e.mu.Unlock()
		if !ok {
			return errors.New(lang.T("nic teraz nie gra"))
		}
		return e.do(config.Action{Entity: x.ID, Do: a.Do, Value: a.Value}, depth)
	case "scene":
		if depth > 3 {
			return errors.New(lang.T("sceny wywołują się nawzajem"))
		}
		e.mu.Lock()
		var steps []config.Action
		for _, s := range e.layout.Scenes {
			if s.ID == arg {
				steps = s.Steps
			}
		}
		e.mu.Unlock()
		return e.all(steps, depth+1)
	case "lights":
		var steps []config.Action
		for _, x := range e.Entities() {
			if x.Kind == "light" && x.State == "on" {
				steps = append(steps, config.Action{Entity: x.ID, Do: "off"})
			}
		}
		return e.all(steps, depth+1)
	}
	return nil
}

// all wykonuje polecenia jednocześnie, żeby jedno wolne urządzenie nie wstrzymywało reszty.
func (e *Engine) all(steps []config.Action, depth int) error {
	errs := make([]error, len(steps))
	var wg sync.WaitGroup
	for i, s := range steps {
		wg.Go(func() {
			if err := e.do(s, depth); err != nil {
				errs[i] = fmt.Errorf("%s: %w", s.Entity, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// step wykonuje polecenie przypisane do kierunku obrotu; wymaga trzymania mu.
func (e *Engine) step(knob int, t config.Turn, delta int) {
	a := t.Right
	if delta < 0 {
		a = t.Left
	}
	// Kolejne ząbki tego samego ruchu przedłużają przerwę, a zmiana kierunku działa od razu.
	s := &e.stepped[knob]
	same := s.dir == delta && time.Since(s.at) < stepTime
	s.at, s.dir = time.Now(), delta
	if a == nil || same {
		return
	}
	x, _ := e.entity(a.Entity)
	if !t.Quiet && !strings.HasPrefix(a.Entity, "core:") {
		icon, label := x.Icon, ""
		for _, c := range x.Actions {
			if c.ID == a.Do {
				label = c.Label
			}
		}
		switch a.Do {
		case "next":
			icon, label = "skip", lang.T("Następny")
		case "prev":
			icon, label = "back", lang.T("Poprzedni")
		}
		e.show(Looks{{State: "info", Icon: x.Icon, Label: x.Name}, {State: "info", Icon: icon, Label: label}})
		if x.Card != nil && (a.Do == "next" || a.Do == "prev") {
			e.follow = &follow{a.Entity, *x.Card, time.Now().Add(5 * time.Second)}
		}
		e.touch()
	}
	from := -1
	if t.Quiet {
		from = -2
	}
	go e.runFor(*a, "", from)
}

func clock(v float64) string { return fmt.Sprintf("%d:%02d", int(v)/60, int(v)%60) }

// turn obsługuje obrót pokrętła; wymaga trzymania mu.
func (e *Engine) turn(knob int, t config.Turn, delta int) {
	switch t.Level {
	case "@page":
		e.turnPage(delta)
		return
	case "@sub":
		e.turnSub(delta)
		return
	case "@do":
		e.step(knob, t, delta)
		return
	}
	if id, ok := strings.CutPrefix(t.Level, "list:"); ok {
		e.scroll(knob, t.Entity, id, delta)
		return
	}
	x, ok := e.entity(t.Entity)
	if !ok || x.State == "offline" {
		return
	}
	if t.Level == "set" && e.dials(t.Entity) {
		if e.openDial(t.Entity) == nil {
			e.dial.turn(delta)
		}
		return
	}
	l := x.level(t.Level)
	if l == nil {
		return
	}
	lo, hi, unit := l.bounds()
	if hi <= lo {
		return // nic nie gra albo to radio, więc nie ma czego przewijać
	}
	key := t.Entity + "/" + t.Level
	v := l.Value
	if l.At > 0 {
		v += max(time.Since(time.UnixMilli(l.At)).Seconds(), 0)
	}
	if j := e.jobs[key]; j != nil && j.max == hi && time.Now().Before(j.expires) {
		v = j.target
	}
	step := t.Step
	switch {
	case l.Step > 0:
		step = l.Step
	case unit == Time && step <= 0:
		step = 10
	case unit != Time:
		if step <= 0 {
			step = 2
		}
		step = max(math.Round(step*(hi-lo)/100), 1) // krok jest procentem zakresu
	}
	grain := 1.0 // termostaty zmienia się też co pół stopnia
	if l.Step > 0 && l.Step < 1 {
		grain = l.Step
	}
	v = min(max(math.Round((v+float64(delta)*step)/grain)*grain, lo), hi)
	v = math.Round(v*1000) / 1000
	if !t.Quiet {
		pct := measure(figure(v), unit)
		if unit == Time {
			pct = clock(v)
		}
		icon := x.Icon
		o := Looks{
			{State: "info", Icon: icon, Label: x.Name}, {State: "info", Big: pct, Label: strings.ToLower(l.Label)}, {State: "empty"}}
		if t.Entity == "core:panel" {
			o[0].Label, o[1].Label = "Panel", lang.T("jasność")
		}
		for i := range 3 {
			o[3+i] = render.Look{State: "empty", Bar: &render.Bar{Fill: min(max((v-lo)/(hi-lo)*3-float64(i), 0), 1)}}
		}
		e.show(o)
	}
	settle := time.Duration(0)
	if unit == Time {
		settle = 300 * time.Millisecond // każde przewinięcie przerywa dźwięk, więc czekamy na koniec kręcenia
	}
	e.queueLevel(key, t.Entity, t.Level, v, hi, settle)
	e.touch()
}

// sending mówi, czy poziom z pokrętła jest jeszcze w drodze do modułu; wymaga trzymania mu.
func (e *Engine) sending(entity string) bool {
	for key, j := range e.jobs {
		if j.pending && strings.HasPrefix(key, entity+"/") {
			return true
		}
	}
	return false
}

// queueLevel zapamiętuje cel; wysyła go od razu albo po zakończeniu poprzedniego polecenia.
func (e *Engine) queueLevel(key, entity, level string, v, hi float64, settle time.Duration) {
	j := e.jobs[key]
	if j == nil {
		j = &levelJob{}
		e.jobs[key] = j
	}
	j.target, j.max, j.expires = v, hi, time.Now().Add(3*time.Second)
	if j.pending {
		return
	}
	j.pending = true
	go func() {
		for {
			for last := math.NaN(); settle > 0; time.Sleep(settle) {
				e.mu.Lock()
				now := j.target
				e.mu.Unlock()
				if now == last {
					break
				}
				last = now
			}
			e.mu.Lock()
			sent, dead := j.target, j.dead
			e.mu.Unlock()
			if dead {
				return
			}
			err := e.setLevel(entity, level, sent)
			e.mu.Lock()
			if err != nil {
				log.Printf("%s %s: %v", entity, level, err)
				j.expires = time.Time{} // urządzenie zostało przy starej wartości
				e.showError(entity)
			}
			if j.target == sent {
				j.pending = false
				e.mu.Unlock()
				return
			}
			e.mu.Unlock()
		}
	}()
}

func (e *Engine) setLevel(entity, level string, v float64) error {
	e.mu.Lock()
	x := e.entities[entity]
	lo, hi, _ := x.level(level).bounds()
	e.mu.Unlock()
	v = min(max(v, lo), hi)
	module, id, _ := strings.Cut(entity, ":")
	if module == "core" {
		e.mu.Lock()
		dark := e.pcfg.BrightDark > 0 && e.night()
		if dark {
			e.pcfg.BrightDark = int(v)
		} else {
			e.pcfg.Brightness = int(v)
		}
		if x, ok := e.entities["core:panel"]; ok {
			x.Levels = []Level{brightness(int(v))}
			e.entities["core:panel"] = x
		}
		e.touch()
		e.mu.Unlock()
		e.saveBrightness(int(v), dark)
		return nil
	}
	e.mu.Lock()
	p := e.providers[module]
	e.mu.Unlock()
	if p == nil {
		return fmt.Errorf(lang.T("moduł %q nie działa"), module)
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return p.Level(ctx, id, level, v)
}

// brightness nie schodzi do zera, bo czarny panel wygląda na zepsuty. Do gaszenia służy „Wygaś ekrany”.
func brightness(v int) Level {
	return Level{ID: "brightness", Label: lang.T("Jasność panelu"), Value: float64(v), Min: 5, Max: 100, Unit: "%"}
}

// saveBrightness zapisuje jasność dopiero po chwili spokoju, żeby kręcenie nie męczyło karty.
func (e *Engine) saveBrightness(v int, dark bool) {
	at := &e.bright[0]
	if dark {
		at = &e.bright[1]
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if *at != nil {
		(*at).Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(5*time.Second, func() {
		if err := e.update(func(p config.Part) error {
			if dark {
				p.Panel.BrightDark = v
			} else {
				p.Panel.Brightness = v
			}
			return nil
		}); err != nil {
			log.Printf(lang.T("zapis jasności: %v"), err)
		}
		e.mu.Lock()
		if *at == t {
			*at = nil
		}
		e.mu.Unlock()
	})
	*at = t
}

// ForgetBrightness odwołuje zapis jasności z pokrętła, bo właśnie ustawiła ją przeglądarka.
func (e *Engine) ForgetBrightness(dark bool) {
	at := &e.bright[0]
	if dark {
		at = &e.bright[1]
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if *at != nil {
		(*at).Stop()
		*at = nil
	}
}

// Zone zwraca strefę czasową użytkownika.
func (e *Engine) Zone() *time.Location { e.mu.Lock(); defer e.mu.Unlock(); return e.loc }

// Idle mówi, czy od czasu d nikt nie używa panelu i nic na nim nie odlicza, więc można go uruchomić ponownie.
func (e *Engine) Idle(d time.Duration) bool {
	for _, x := range e.others() {
		if !x.Idle(d) {
			return false
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if time.Since(e.lastInput) < d || e.takeover != nil || e.alert != nil || len(e.rings) > 0 || e.offs.any() {
		return false
	}
	for _, x := range e.entities {
		if x.Kind == "timer" && x.State == "on" {
			return false
		}
	}
	return true
}
