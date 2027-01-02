package core

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// Ekran sterowania: przytrzymany klawisz oddaje cały panel jednemu urządzeniu. Układ powstaje z poleceń
// i poziomów modułu, więc działa też dla modułów, które o nim nie wiedzą.

const (
	controlDo   = "@panel"
	controlIdle = 30 * time.Second
	offWait     = 15 * time.Minute // tyle wyłącznik czasowy czeka na niedostępne urządzenie
)

// Klawisz czujnika pokazuje na zmianę temperaturę i wilgotność. Robi to naciśnięcie, któremu nic nie przypisano.

// spot wskazuje klawisz na tej stronie, dopóki jest na nim to samo urządzenie.
func (e *Engine) spot(k *config.Key, i int) string {
	return fmt.Sprint(e.layout.Pages[e.page].ID, "/", i, "/", k.Entity)
}

// swap zwraca klawisz i z drugim odczytem, jeśli ma go teraz pokazywać; wymaga trzymania mu.
func (e *Engine) swap(k *config.Key, i int) *config.Key {
	if k == nil || k.Press != nil || len(e.swapped) == 0 || !e.swapped[e.spot(k, i)] || !e.swaps(k) {
		return k
	}
	n := *k
	n.Entity = e.entities[k.Entity].Swap
	if name := e.names[k.Entity]; n.Label == nil && name != "" { // czujnik ma nazwę od użytkownika
		n.Label = &name
	}
	return &n
}

// swaps mówi, czy klawisz ma drugi odczyt do pokazania; wymaga trzymania mu.
func (e *Engine) swaps(k *config.Key) bool { _, ok := e.entities[e.entities[k.Entity].Swap]; return ok }

// pressName mówi, co robi naciśnięcie, któremu nic nie przypisano.
func (e *Engine) pressName(k *config.Key) string {
	if e.swaps(k) {
		return lang.T("Zmień odczyt")
	}
	return lang.T("Nic")
}

func controlChoice() Choice { return Choice{ID: controlDo, Label: lang.T("Otwórz ekran sterowania")} }

type control struct {
	entity string
	page   int
	up     *control // ekran urządzenia, z którego otwarto jedno z jego ustawień
	hint   int      // klawisz, który mówi teraz, czym kręcić; liczony od 1
	hintTo time.Time
}

// Napisy w tych listach tłumaczą się dopiero przy rysowaniu, bo listy powstają, zanim wiadomo, jaki jest język.

// short to krótki napis i ikona polecenia, które mają te same identyfikatory w wielu modułach. Kolejność to kolejność na ekranie.
var short = []struct{ id, icon, label string }{
	{"power", "power", ""}, {"toggle", "power", ""}, {"open", "", "Otwórz"}, {"open_cover", "", "Otwórz"}, {"stop", "stop", "Zatrzymaj"}, {"close", "", "Zamknij"}, {"close_cover", "", "Zamknij"},
	{"start", "play", "Sprzątaj"}, {"pause", "pause", "Wstrzymaj"}, {"dock", "home", "Do stacji"}, {"fan", "fan", "Ssanie"}, {"find", "volume", "Odezwij się"},
	{"mode:next", "ac", "Tryb"}, {"prev", "back", "Poprzedni"}, {"next", "skip", "Następny"}, {"mute", "mute", "Wycisz"}, {"like", "heart", "Polub"}, {"@cover", "image", "Okładka"},
	{"motion", "shield", "Monitoring"}, {"led", "lamp", "Dioda"}, {"quiet", "mute", "Cichy"}, {"turbo", "wind", "Turbo"}, {"eco", "leaf", "Eco"}, {"sleep", "moon", "Nocny"}, {"swing", "gate", "Żaluzje"}, {"light", "sun", "Ekranik"},
	{"fan:auto", "", "Nawiew auto"}, {"mode:cool", "snow", "Chłodzenie"}, {"mode:heat", "heater", "Grzanie"}, {"mode:dry", "drop", "Osuszanie"}, {"mode:fan", "wind", "Nawiew"}, {"mode:auto", "ac", "Auto"},
	{"on", "power", "Włącz"}, {"off", "power", "Wyłącz"},
}

// levelNames to krótsze nazwy poziomów, które nie mieszczą się pod liczbą.
var levelNames = map[string]string{"temp": "temp.", "warmth": "ciepło", "position": "położenie"}

var listNames = map[string]string{"songs": "Utwór", "albums": "Album", "playlists": "Playlista", "favs": "Ulubione"}

func (x *Entity) can(do string) bool {
	return slices.ContainsFunc(x.Actions, func(a Choice) bool { return a.ID == do })
}

// steered mówi, czy urządzenie ma ekran sterowania.
func (x *Entity) steered() bool {
	switch x.Kind {
	case "value", "button", "page", "scene", "timer", "check", "checklist":
		return false
	}
	return !strings.HasPrefix(x.ID, "core:") && (len(x.Levels)+len(x.Lists) > 0 || len(x.Actions) > 1)
}

// grouped mówi, czy to może pokazać ekran z odczytami i ustawieniami urządzenia: swoimi albo tego, do którego należy.
func (x *Entity) grouped() bool {
	return slices.Contains([]string{"value", "button", "check", "checklist"}, x.Kind)
}

// own to polecenie, które dostaje nowy klawisz. Sam odczyt nie dostaje ekranu sterowania, bo otwiera go przytrzymanie.
func (x *Entity) own() *config.Action {
	if len(x.Actions) == 0 || x.Kind == "value" && x.Actions[0].ID == controlDo || x.Kind == "checklist" && x.Actions[0].ID != controlDo { // lista bez klawiszy z pozycjami nie może przy naciśnięciu usuwać odhaczonych
		return nil
	}
	return &config.Action{Entity: x.ID, Do: x.Actions[0].ID}
}

// target zamienia okładkę na odtwarzacz, bo to on ma głośność i listy, a odczyt na jego urządzenie; wymaga trzymania mu.
func (e *Engine) target(id string) string {
	if id == playing {
		if _, ok := e.playing(); !ok && e.lastPlaying == "" {
			return ""
		}
		id = e.lastPlaying
	}
	if x := e.entities[id]; x.Kind != "cover" {
		if _, ok := e.entities[x.Of]; ok && x.grouped() && len(e.parts[id]) == 0 {
			return x.Of
		}
		return id
	}
	module, _, _ := strings.Cut(id, ":")
	for _, y := range []string{strings.TrimSuffix(id, ".cover"), module + ":player"} {
		if x, ok := e.entities[y]; ok && x.Kind != "cover" {
			return y
		}
	}
	return id
}

// held to działanie po przytrzymaniu klawisza, któremu użytkownik nic nie przypisał; wymaga trzymania mu.
func (e *Engine) held(k *config.Key) *config.Action {
	x := e.entities[k.Entity]
	switch {
	case x.can(controlDo):
		return &config.Action{Entity: k.Entity, Do: controlDo}
	case x.Dial > 0 && x.can("step") && (k.Press == nil || k.Press.Do != "step"):
		return &config.Action{Entity: k.Entity, Do: "step"}
	}
	return nil
}

// free mówi, czy można przejąć ekran; wymaga trzymania mu.
func (e *Engine) free() error {
	switch {
	case e.takeover != nil:
		return errors.New(lang.T("panel pokazuje teraz coś innego"))
	case e.edit != nil:
		return errors.New(lang.T("na panelu trwa ustawianie klawiszy"))
	case e.calib != nil:
		return errors.New(lang.T("na panelu trwa kalibracja"))
	case e.locked:
		return errors.New(lang.T("panel jest zablokowany"))
	}
	return nil
}

func (e *Engine) openControl(entity string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.free(); err != nil {
		return err
	}
	id := e.target(entity)
	switch x, ok := e.entity(id); {
	case id == "":
		return errors.New(lang.T("nic teraz nie gra"))
	case !ok || e.dead(&x):
		return errors.New(lang.T("urządzenie jest niedostępne"))
	}
	e.dropBrowse()
	e.wake()
	e.overlay, e.follow, e.saver, e.dial = nil, nil, false, nil
	e.control = &control{entity: id}
	e.touch()
	return nil
}

// closeControl zamyka ekran sterowania, a z ustawienia wraca do jego urządzenia.
func (e *Engine) closeControl() {
	e.dropBrowse()
	e.control, e.overlay = e.control.up, nil
}

func (e *Engine) dropControl() {
	e.dropBrowse()
	e.control, e.overlay = nil, nil
}

// dialed to poziom albo lista pod pokrętłem.
type dialed struct{ entity, what string }

// inside zwraca odczyty i ustawienia urządzenia; niedostępne pomija. Wymaga trzymania mu.
func (e *Engine) inside(id string) (out []Entity) {
	for _, y := range e.parts[id] {
		if x, ok := e.entity(y); ok && x.State != "offline" && !x.Skip {
			out = append(out, x)
		}
	}
	return
}

// dead mówi, że nie ma czego pokazać ani czym sterować. Główny wpis bywa niedostępny, choć inne odczyty urządzenia przychodzą.
func (e *Engine) dead(x *Entity) bool { return x.State == "offline" && len(e.inside(x.ID)) == 0 }

// knobs mówi, co zmieniają pokrętła: najważniejsze jest na dużym. Wolne zmieniają ustawienia urządzenia, a gdy ich nie ma, to samo co duże.
func (e *Engine) knobs(x *Entity) (at [config.Knobs]dialed, own [config.Knobs]bool) {
	var list, last []dialed
	for i := range x.Levels {
		switch lo, hi, unit := x.Levels[i].bounds(); {
		case hi <= lo || x.State == "offline":
		case unit == Time:
			last = append(last, dialed{x.ID, x.Levels[i].ID})
		default:
			list = append(list, dialed{x.ID, x.Levels[i].ID})
		}
	}
	for _, l := range x.Lists {
		if len(l.Items) > 0 && x.State != "offline" {
			list = append(list, dialed{x.ID, "list:" + l.ID})
		}
	}
	list = append(list, last...)
	for _, y := range e.inside(x.ID) {
		if y.Kind == "number" && len(y.Levels) > 0 {
			list = append(list, dialed{y.ID, y.Levels[0].ID})
		}
	}
	for i, knob := range [...]int{big, left, right} {
		if i < len(list) {
			at[knob], own[knob] = list[i], true
		} else if len(list) > 0 {
			at[knob] = list[0]
		}
	}
	return
}

// figure zapisuje poziom bez zbędnych zer, najwyżej z dwoma miejscami po przecinku.
func figure(v float64) string {
	for prec := range 2 {
		if k := math.Pow10(prec); math.Abs(v*k-math.Round(v*k)) < 1e-6 {
			return lang.Number(v, prec)
		}
	}
	return lang.Number(v, 2)
}

// measure dopisuje jednostkę; przed literami stoi odstęp, np. „5 min”, a przed znakami nie, np. „21°”.
func measure(text, unit string) string {
	if r, _ := utf8.DecodeRuneInString(unit); unicode.IsLetter(r) {
		return text + " " + unit
	}
	return text + unit
}

// knobTile pokazuje, co zmienia pokrętło stojące w tej samej kolejności.
func (e *Engine) knobTile(x *Entity, what string) tile {
	if id, ok := strings.CutPrefix(what, "list:"); ok {
		l := x.list(id)
		return tile{look: render.Look{State: "info", Text: cmp.Or(l.playing().Name, lang.T("wybierz")), Label: cmp.Or(lang.T(listNames[id]), l.Label)}}
	}
	l := x.level(what)
	lo, hi, unit := l.bounds()
	v := l.Value
	if l.At > 0 {
		v += max(time.Since(time.UnixMilli(l.At)).Seconds(), 0)
	}
	if j := e.jobs[x.ID+"/"+what]; j != nil && j.max == hi && time.Now().Before(j.expires) {
		v = j.target
	}
	v = min(max(v, lo), hi)
	text := measure(figure(v), unit)
	if unit == Time {
		text = clock(v)
	}
	name := strings.ToLower(l.Label)
	if short := levelNames[what]; short != "" && utf8.RuneCountInString(name) > 10 {
		name = lang.T(short)
	}
	if x.Part != "" && utf8.RuneCountInString(name) > 12 { // długa nazwa ustawienia mieści się tylko w kilku wierszach
		return tile{look: render.Look{State: "info", Text: cmp.Or(x.Part, name), Label: text}}
	}
	return tile{look: render.Look{State: "info", Big: text, Label: name, Bar: &render.Bar{Fill: (v - lo) / (hi - lo)}}}
}

// controlTiles układa polecenia urządzenia; wymaga trzymania mu.
func (e *Engine) controlTiles(x *Entity) []tile {
	run := func(a config.Action) func() {
		return func() { go e.runFor(a, "", -2) }
	}
	if x.State == "offline" {
		l := render.Look{State: "offline", Text: x.Status, Label: cmp.Or(x.Part, x.Name)}
		if x.Status == "" {
			l.Icon = cmp.Or(x.Icon, "alert")
		}
		return append([]tile{{look: l}}, e.partTiles(x)...)
	}
	music := x.Kind == "speaker" || x.Kind == "player"
	extra := map[string]bool{"@panel": true, "refresh": true, "next": x.Kind == "choice",
		"on": x.can("toggle") || x.can("power"), "off": x.can("toggle") || x.can("power"), "play": x.can("toggle"), "pause": x.can("toggle") && !x.can("start"),
		"warmer": x.level("temp") != nil, "cooler": x.level("temp") != nil, "volup": x.level("volume") != nil, "voldown": x.level("volume") != nil,
		"fan:next": x.level("fan") != nil, "toggle": x.can("open") || x.can("open_cover") && !x.can("on") || x.can("start") && x.can("pause")}
	mode := ""
	for _, a := range x.Actions {
		if a.On && strings.HasPrefix(a.ID, "mode:") {
			mode = a.ID
		}
	}
	var out []tile
	if e.plain() && x.Kind == "number" && len(x.Levels) > 0 { // obok plusa i minusa widać, ile teraz jest
		out = append(out, e.knobTile(x, x.Levels[0].ID))
	}
	done := map[string]bool{}
	for _, s := range short {
		i := slices.IndexFunc(x.Actions, func(a Choice) bool { return a.ID == s.id })
		if i < 0 || extra[s.id] || strings.HasPrefix(s.id, "mode:") && s.id != "mode:next" && x.can("mode:next") { // tryby przełącza jeden kafelek
			continue
		}
		done[s.id] = true
		l := render.Look{State: "info", Icon: s.icon, Label: lang.T(s.label)}
		switch {
		case s.id == "mode:next" && mode != "": // widać, jaki tryb jest teraz
			m := slices.IndexFunc(short, func(y struct{ id, icon, label string }) bool { return y.id == mode })
			if m >= 0 {
				l.Icon, l.Label = short[m].icon, lang.T(short[m].label)
			}
		case s.label == "" && (music || x.Kind == "screen" && s.id == "toggle"):
			l.Icon, l.Label = "play", lang.T("Graj")
			if x.State == "on" || x.State == "info" {
				l.Icon, l.Label = "pause", lang.T("Pauza")
			}
			if x.Kind == "screen" { // telewizor nie mówi, czy film stoi
				l.Icon, l.Label = "play", lang.T("Graj, pauza")
			}
		case s.label == "" && x.State == "on":
			l.State, l.Label = "on", lang.T("Wyłącz")
		case s.label == "":
			l.Label = lang.T("Włącz")
		}
		if x.Actions[i].On {
			l.State = "on"
		}
		if s.id == "on" || s.id == "off" { // np. zamek ma tu „Zamknij” i „Otwórz”
			l.Label = x.Actions[i].Label
		}
		if x.Kind == "camera" && s.id == "toggle" {
			l.Label = map[bool]string{true: lang.T("Uśpij"), false: lang.T("Obudź")}[x.State == "on"]
		}
		if s.icon == "" {
			l.Text, l.Label = l.Label, ""
		}
		out = append(out, tile{look: l, do: run(config.Action{Entity: x.ID, Do: s.id})})
		if len(out) == 1 && x.level("brightness") != nil {
			for _, v := range [...]string{"100", "50", "10"} {
				out = append(out, tile{look: render.Look{State: "info", Big: v + "%"}, do: run(config.Action{Entity: x.ID, Do: "level:brightness", Value: v})})
			}
		}
	}
	if _, set := e.offs.get(x.ID); set || x.State == "on" && x.offDo() != "" {
		at := 1
		if music { // razem z następnym i poprzednim utworem
			at = 4
		}
		out = slices.Insert(out, min(len(out), at), e.offTile(x))
	}
	for _, a := range x.Actions { // własne polecenia modułu, np. źródła i aplikacje telewizora
		if _, _, _, turn := turned(a.ID); turn {
			if e.plain() { // gdy są pokrętła, robią to one
				out = append(out, e.turnTile(x, config.Action{Entity: x.ID, Do: a.ID}))
			}
			continue
		}
		if !done[a.ID] && !extra[a.ID] && !(strings.HasPrefix(a.ID, "mode:") && x.can("mode:next")) {
			l := named("", a.Label)
			if _, name, ok := strings.Cut(a.Label, ": "); ok {
				l.Text = name
			}
			if a.On {
				l.State = "on"
			}
			t := tile{look: l, do: run(config.Action{Entity: x.ID, Do: a.ID})}
			if up := e.control != nil && e.control.up != nil && strings.HasPrefix(a.ID, "="); up { // po wybraniu widać znowu całe urządzenie
				pick := t.do
				t.do = func() { pick(); e.closeControl() }
			}
			out = append(out, t)
		}
	}
	return append(out, e.partTiles(x)...)
}

// partTiles układa odczyty i ustawienia urządzenia; wymaga trzymania mu. Najpierw jest to, czego można użyć.
func (e *Engine) partTiles(x *Entity) (out []tile) {
	knobs, own := e.knobs(x)
	turned := func(d dialed) bool { // widać go już przy pokrętle
		for i := range knobs {
			if own[i] && knobs[i] == d && !e.plain() {
				return true
			}
		}
		return false
	}
	var use, idle, read []tile
	self := x.Kind == "value" && !x.Skip && x.State != "offline"
	if self { // sam też jest odczytem
		use = append(use, e.readTile(x, x))
	}
	for _, y := range e.inside(x.ID) {
		name := cmp.Or(y.Part, y.Name)
		run := func(do string) func() {
			return func() { go e.runFor(config.Action{Entity: y.ID, Do: do}, "", -2) }
		}
		switch {
		case y.Kind == "number" && len(y.Levels) > 0:
			if !turned(dialed{y.ID, y.Levels[0].ID}) {
				l := render.Look{State: "info", Big: cmp.Or(y.Big, y.Status), Label: name}
				if utf8.RuneCountInString(name) > 12 {
					l.Big, l.Text, l.Label = "", name, l.Big
				} else if utf8.RuneCountInString(l.Big) > 8 { // np. „Nieustawiony”
					l.Big, l.Text = "", l.Big
				}
				use = append(use, tile{look: l, do: func() { e.enter(&y) }})
			}
		case y.Kind == "choice" && y.can("next"):
			t := tile{look: render.Look{State: "info", Text: cmp.Or(y.Status, y.Big, y.Label), Label: name}, do: func() { e.enter(&y) }}
			if y.options() < 4 { // wszystkie widać po kolei
				t.do = run("next")
			}
			use = append(use, t)
		case y.can("toggle"):
			l := named(y.Icon, name)
			l.State = y.State
			use = append(use, tile{look: l, do: run("toggle")})
		case y.Kind == "button" && len(y.Actions) > 0:
			l := named(y.Icon, name)
			if l.State = y.State; y.State == "off" { // teraz nic by nie zrobił, ale naciśnięcie powie dlaczego
				idle = append(idle, tile{look: l, do: run(y.Actions[0].ID)})
			} else {
				out = append(out, tile{look: l, do: run(y.Actions[0].ID)})
			}
		case y.Big != "" || y.Status != "":
			read = append(read, e.readTile(&y, x))
		}
	}
	if self { // stan urządzenia stoi przed jego przyciskami
		out, use = append(use[:1:1], out...), use[1:]
	}
	return slices.Concat(out, use, idle, read)
}

// options to liczba możliwości do wyboru.
func (x *Entity) options() (n int) {
	for _, a := range x.Actions {
		if strings.HasPrefix(a.ID, "=") {
			n++
		}
	}
	return
}

// readTile pokazuje odczyt x urządzenia of. Naciśnięcie pokazuje cały opis, bo na klawiszu mógł się nie zmieścić.
func (e *Engine) readTile(x, of *Entity) tile {
	name := cmp.Or(x.Part, x.Label, x.Name)
	device := slices.ContainsFunc([]string{of.Name, of.Orig, x.Name, x.Orig}, func(s string) bool { return strings.HasPrefix(s, x.Label) })
	if !device { // czujniki podpisują się nazwą urządzenia, a tę już znamy
		name = x.Label
	}
	l := render.Look{State: x.State, Big: x.Big, Label: name}
	if c, ok := render.Color(x.Color); ok && (x.State == "on" || x.State == "info") {
		l.Bg, l.Fg = x.Color, render.Ink(c)
	}
	switch {
	case x.Big == "":
		l.Text, l.Label = cmp.Or(x.Status, x.Label), cmp.Or(x.Part, x.Name)
	case x.Wrap, utf8.RuneCountInString(name) > 10 && strings.Contains(name, " "): // np. tytuł wydarzenia
		l.Big, l.Text, l.Label = "", name, x.Big
	case utf8.RuneCountInString(x.Big) < 5 && x.Icon != "":
		l.Icon, l.Both = x.Icon, true
	}
	title := named(x.Icon, cmp.Or(x.Part, x.Name))
	return tile{look: l, do: func() {
		e.show(Looks{title, {State: "info", Text: cmp.Or(x.Status, x.Big)}})
	}}
}

// enter otwiera jedno z ustawień urządzenia; wymaga trzymania mu.
func (e *Engine) enter(x *Entity) {
	c := &control{entity: x.ID, up: e.control}
	if at := slices.IndexFunc(x.Actions, func(a Choice) bool { return a.On && strings.HasPrefix(a.ID, "=") }); at > 0 { // od razu widać to, co jest wybrane
		if tiles := e.controlTiles(x); len(tiles) > e.shape.Main()-1 {
			i := slices.IndexFunc(tiles, func(t tile) bool { return t.look.State == "on" })
			c.page = max(i, 0) / (e.shape.Main() - 2)
		}
	}
	e.control = c
}

// turnTile zmienia poziom albo pozycję na liście tak jak pokrętło.
func (e *Engine) turnTile(x *Entity, a config.Action) tile {
	l := render.Look{State: "info"}
	e.turnLook(&config.Key{Entity: x.ID, Press: &a}, &l)
	return tile{l, func() { go e.runFor(a, "", -2) }, true}
}

func (e *Engine) controlGrid() (out []tile, pages int) {
	c := e.control
	x, ok := e.entity(c.entity)
	if !ok || e.dead(&x) {
		out = make([]tile, e.shape.Main())
		out[0] = tile{look: render.Look{State: "offline", Icon: cmp.Or(x.Icon, "alert"), Label: x.Name}}
		out[e.shape.Back()] = tile{look: back(lang.T("Wstecz")), do: e.closeControl}
		return out, 1
	}
	knobs, own := e.knobs(&x)
	if e.plain() {
		own = [config.Knobs]bool{} // zamiast pokręteł są klawisze z plusem i minusem
	}
	out, c.page, pages = grid(e.shape, e.controlTiles(&x), own, c.page, e.closeControl)
	for i := range own {
		if own[i] && c.page == 0 {
			y, _ := e.entity(knobs[i].entity)
			out[i] = e.knobTile(&y, knobs[i].what)
			if c.hint == i+1 && time.Now().Before(c.hintTo) {
				out[i].look = render.Look{State: "on", Text: lang.T(knobHints[i])}
			}
			out[i].do = func() { e.hint(c, i) }
		}
	}
	return
}

// Nad pokrętłami nie ma ekraników, więc naciśnięty klawisz mówi, które z nich zmienia to, co pokazuje.
var knobHints = [config.Knobs]string{"Kręć lewym pokrętłem", "Kręć dużym pokrętłem", "Kręć prawym pokrętłem"}

const hintTime = 3 * time.Second

func (e *Engine) hint(c *control, i int) {
	c.hint, c.hintTo = i+1, time.Now().Add(hintTime)
	time.AfterFunc(hintTime, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.touch()
	})
}

// controlInput obsługuje panel na ekranie sterowania; wymaga trzymania mu.
func (e *Engine) controlInput(ev panel.Event) {
	c := e.control
	defer e.touch()
	tiles, pages := e.controlGrid()
	if ev.Kind == panel.Key && ev.Index >= len(tiles) {
		return
	}
	if ev.Kind == panel.Key && tiles[ev.Index].turn {
		tiles[ev.Index].do()
		return
	}
	if ev.Kind != panel.Turn && e.browse != nil && !e.browse.picked { // widać okładkę: naciśnięcie ją wybiera, a cofnięcie zamyka
		if ev.Kind == panel.Round || ev.Kind == panel.Key && ev.Index == e.shape.Back() {
			e.dropBrowse()
		} else {
			e.pick(e.browse)
		}
		e.overlay = nil
		return
	}
	if ev.Kind != panel.Turn && e.overlay != nil && time.Now().Before(e.overEnd) {
		e.overlay = nil
		return
	}
	switch {
	case ev.Kind == panel.Turn:
		c.hint = 0
		if x, ok := e.entity(c.entity); ok && !e.dead(&x) {
			if knobs, own := e.knobs(&x); knobs[ev.Index].what != "" {
				seen := c.page == 0 && (own[ev.Index] || knobs[ev.Index] == knobs[big])
				e.turn(ev.Index, config.Turn{Entity: knobs[ev.Index].entity, Level: knobs[ev.Index].what, Quiet: seen}, ev.Delta)
			}
		}
	case ev.Kind == panel.Swipe:
		c.page = wrap(c.page, ev.Delta, pages)
	case ev.Kind == panel.Round && ev.Index == right, ev.Kind == panel.Key && ev.Index == e.shape.Next() && pages > 1:
		c.page = wrap(c.page, 1, pages)
	case ev.Kind == panel.Round:
		e.closeControl()
	case ev.Kind == panel.Key && tiles[ev.Index].do != nil:
		tiles[ev.Index].do()
	}
}

// ---- wyłącznik czasowy ----

// offDo to polecenie, które gasi urządzenie; puste, gdy wyłączanie po czasie nie ma sensu.
func (x *Entity) offDo() string {
	switch x.Kind {
	case "vacuum", "camera", "cover":
		return ""
	}
	if !x.can("toggle") && !x.can("power") {
		return "" // zamek też ma „off”, ale to znaczy „otwórz”
	}
	for _, do := range [...]string{"off", "pause", "stop"} {
		if x.can(do) && !x.can("open") {
			return do
		}
	}
	if x.Kind == "player" {
		return "toggle"
	}
	return ""
}

// offs to odliczane wyłączenia. Wszystkie ekrany mają je wspólne, a gasi urządzenia główny.
type offs struct {
	mu sync.Mutex
	at map[string]time.Time
}

func (o *offs) any() bool { o.mu.Lock(); defer o.mu.Unlock(); return len(o.at) > 0 }

func (o *offs) get(id string) (time.Time, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	t, ok := o.at[id]
	return t, ok
}

// set z zerowym czasem odwołuje wyłączenie.
func (o *offs) set(id string, t time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if t.IsZero() {
		delete(o.at, id)
	} else {
		o.at[id] = t
	}
}

func (o *offs) all() map[string]time.Time { o.mu.Lock(); defer o.mu.Unlock(); return maps.Clone(o.at) }

func (e *Engine) offTile(x *Entity) tile {
	id, name := x.ID, x.Name
	if at, ok := e.offs.get(id); ok {
		n := int(time.Until(at).Minutes()) + 1
		return tile{look: render.Look{State: "on", Big: fmt.Sprintf("%d:%02d", n/60, n%60), Label: lang.T("do wyłącz.")}, do: func() { e.offs.set(id, time.Time{}) }}
	}
	return tile{look: render.Look{State: "info", Icon: "timer", Label: lang.T("Wyłącz za")}, do: func() {
		e.dial = newDial(lang.T("Wyłącz za"), "timer", e.offLast, func(n int) {
			e.offLast = n
			e.offs.set(id, time.Now().Add(time.Duration(n)*time.Second))
			log.Printf(lang.T("%s wyłączy się za %d s"), name, n)
		})
	}}
}

// offDue gasi to, czemu minął czas; wymaga trzymania mu.
func (e *Engine) offDue(now time.Time) {
	for id, at := range e.offs.all() {
		if now.Before(at) {
			continue
		}
		x, ok := e.entities[id]
		if (!ok || x.State == "offline") && now.Sub(at) < offWait {
			continue // chwilowy brak łączności albo ponowne uruchomienie modułu
		}
		e.offs.set(id, time.Time{})
		if x.State == "on" && x.offDo() != "" {
			go func() {
				if err := e.Do(config.Action{Entity: id, Do: x.offDo()}); err != nil {
					log.Printf(lang.T("wyłącznik czasowy, %s: %v"), x.Name, err)
				}
			}()
		}
	}
}
