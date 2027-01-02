package core

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// Widok to gotowa strona na cały panel: jeden obraz przez wszystkie klawisze, a na nim informacje i przyciski.
// Przynosi go moduł razem z urządzeniem (pole view) albo układa go silnik, np. dla każdego głośnika i klimatyzatora.
// Strona układu, która pokazuje widok, ma w View identyfikator urządzenia. Wszystko tutaj wymaga trzymania mu.

// Vista to widok jednego urządzenia, z podstronami.
type Vista struct {
	Name  string  `json:"name,omitempty"` // nazwa w galerii; bez niej nazwa urządzenia
	Idle  bool    `json:"idle,omitempty"` // teraz nie ma nic do pokazania, więc przy zmianie co jakiś czas wypada
	Pages []Scene `json:"pages"`
}

// Scene to jedna podstrona widoku. Klawisze leżą po trzy w dwóch rzędach.
type Scene struct {
	Name string      `json:"name,omitempty"`
	Back render.Back `json:"back"`
	Keys []Spot      `json:"keys"`
	Auto bool        `json:"auto,omitempty"` // przy zmianie co jakiś czas pokazuje się tak jak pierwsza
}

// Spot to klawisz widoku. Do to polecenie dla urządzenia widoku, chyba że Entity wskazuje inne.
type Spot struct {
	render.Item
	Entity string `json:"entity,omitempty"`
	Do     string `json:"do,omitempty"`
	Value  string `json:"value,omitempty"`
}

// Home to widok „Dziś”: godzina, pogoda, kalendarz i to, co gra.
const Home = "core:home"

const viewPick = "@view:" // polecenie klawisza: pokaż podstronę o tym numerze

// viewOf zwraca widok urządzenia albo nil.
func (e *Engine) viewOf(id string) *Vista {
	if id == Home {
		return e.today()
	}
	if id == playing {
		x, ok := e.playing()
		if !ok {
			if x, ok = e.entities[e.lastPlaying]; !ok {
				return &Vista{Idle: true, Pages: []Scene{{Back: render.Back{Kind: "cover"}, Keys: []Spot{{}, {Item: render.Item{Icon: "note", Low: lang.T("Cisza")}}}}}}
			}
		}
		id = e.target(x.ID)
	}
	x, ok := e.entity(id)
	if !ok {
		return nil
	}
	if x.View != nil && len(x.View.Pages) > 0 {
		v := *x.View
		v.Idle = v.Idle || x.State == "offline"
		return &v
	}
	switch x.Kind {
	case "speaker", "player", "screen":
		return e.playerView(&x)
	case "climate":
		return e.climateView(&x)
	}
	return nil
}

// viewed mówi, że urządzenie ma widok.
func viewed(x *Entity) bool {
	return x.View != nil && len(x.View.Pages) > 0 || slices.Contains([]string{"speaker", "player", "screen", "climate"}, x.Kind)
}

// gap to przerwa między klawiszami ekranu jako część klawisza.
func (e *Engine) gap() float64 {
	switch {
	case e.shape.Touch:
		return 0
	case e.shape.Cols == 3:
		return 0.38
	}
	return 0.3
}

// sheet układa podstronę widoku na klawiszach ekranu. Na większym ekranie obok pierwszej podstrony mieszczą się następne.
// Klawisze zajęte przez użytkownika omija. Zwraca też liczbę podstron na tym ekranie.
func (e *Engine) sheet(id string, v *Vista, sub int, own []*config.Key) (looks []render.Look, acts []*config.Action, pages int) {
	main := e.shape.Main()
	looks, acts = make([]render.Look, e.shape.Keys()), make([]*config.Action, e.shape.Keys())
	taken := func(i int) bool { return i < len(own) && own[i] != nil }
	back := v.Pages[0].Back
	module, _, _ := strings.Cut(id, ":")
	owner := module // moduł, który pobiera okładki; widoki panelu pokazują to, co gra gdzie indziej
	if module == "core" {
		x, ok := e.playing()
		if !ok {
			x.ID = e.lastPlaying
		}
		owner, _, _ = strings.Cut(x.ID, ":")
	}
	lay := func(i int, k Spot) {
		k.Art = e.pictureOf(owner, k.Art)
		looks[i] = render.Look{State: "info", View: &render.Spot{At: i, Item: k.Item}}
		if k.Do == "" {
			return
		}
		a := config.Action{Entity: id, Do: k.Do, Value: k.Value}
		if k.Entity != "" {
			if a.Entity = k.Entity; !strings.Contains(a.Entity, ":") {
				a.Entity = module + ":" + a.Entity
			}
		}
		acts[i] = &a
	}
	if main <= config.Keys {
		pages = len(v.Pages)
		p := &v.Pages[wrap(sub, 0, pages)]
		back = p.Back
		for i := range main {
			k := Spot{}
			if i < len(p.Keys) {
				k = p.Keys[i]
			}
			lay(i, k)
		}
	} else {
		block := map[int]bool{}
		for i := range config.Keys {
			at := e.shape.Near(i)
			if block[at] = true; i < len(v.Pages[0].Keys) {
				lay(at, v.Pages[0].Keys[i])
			} else {
				lay(at, Spot{})
			}
		}
		var free []int
		for i := range main {
			if block[i] {
				continue
			} else if taken(i) {
				lay(i, Spot{})
			} else {
				free = append(free, i)
			}
		}
		var rest []Spot
		for _, p := range v.Pages[1:] {
			for _, k := range p.Keys {
				if k != (Spot{}) && !strings.HasPrefix(k.Do, viewPick) {
					rest = append(rest, k)
				}
			}
		}
		pages = 1
		if len(free) > 0 {
			pages = max((len(rest)+len(free)-1)/len(free), 1)
			rest = rest[wrap(sub, 0, pages)*len(free):]
		}
		for n, i := range free {
			if n < len(rest) {
				lay(i, rest[n])
			} else {
				lay(i, Spot{})
			}
		}
	}
	back.Art = e.pictureOf(owner, back.Art)
	back.Cols, back.Rows, back.Gap = e.shape.Cols, e.shape.Rows, e.gap()
	for i := range main {
		looks[i].View.Back = back
	}
	for i := main; i < len(looks); i++ {
		looks[i].State = "empty"
	}
	return
}

// pictureOf zwraca pobraną okładkę; nazwa pobranej wcześniej zostaje bez zmian.
func (e *Engine) pictureOf(module, art string) string {
	if art == "" || e.Picture == nil {
		return ""
	}
	return e.Picture(module, art)
}

// viewing mówi, którą stronę z widokiem teraz widać, także na wygaszaczu.
func (e *Engine) viewing() (page int, v *Vista) {
	page = e.page
	if e.saver {
		if !e.spinning() {
			return -1, nil
		}
		page = e.spin.page
	}
	if p := e.layout.Pages[page]; p.View != "" {
		return page, e.viewOf(p.View)
	}
	return -1, nil
}

// viewLooks rysuje stronę z widokiem; na klawiszach, które użytkownik zajął, leży to, co on wybrał.
func (e *Engine) viewLooks(page int, now time.Time) []render.Look {
	p := &e.layout.Pages[page]
	v := e.viewOf(p.View)
	if v == nil { // moduł jeszcze nie działa albo go odinstalowano
		module, _, _ := strings.Cut(p.View, ":")
		if e.Title != nil {
			module = cmp.Or(e.Title(module), module)
		}
		v = &Vista{Pages: []Scene{{Back: render.Back{Kind: "tint", Color: "#3A4650"}, Keys: []Spot{{Item: render.Item{Icon: "alert"}}, {Item: render.Item{Text: p.Name}}, {Item: render.Item{Text: lang.T("Czekam na moduł"), Low: module}}}}}}
	}
	out, _, _ := e.sheet(p.View, v, e.sub(p), p.Keys)
	for i, k := range p.Keys {
		if k == nil && i >= e.shape.Main() && i < len(e.layout.Pages[0].Keys) { // pusty mały ekranik pokazuje to samo co na pierwszej stronie
			k = e.layout.Pages[0].Keys[i]
		}
		if i < len(out) && k != nil {
			out[i] = e.resolve(e.swap(k, i), "")
		}
		if i < len(out) && !e.saver && now.Before(e.failed[i]) {
			out[i] = render.Look{State: "offline", Icon: "alert", Label: lang.T("Błąd"), Theme: e.pcfg.Theme}
		}
	}
	return out
}

func (e *Engine) sub(p *config.Page) int { return e.subAt[p.ID] }

// viewAct to polecenie klawisza widoku na stronie.
func (e *Engine) viewAct(page, key int) *config.Action {
	p := &e.layout.Pages[page]
	if v := e.viewOf(p.View); v != nil {
		if _, acts, _ := e.sheet(p.View, v, e.sub(p), p.Keys); key < len(acts) {
			return acts[key]
		}
	}
	return nil
}

// runView wykonuje polecenie klawisza widoku.
func (e *Engine) runView(a config.Action, page, key int) {
	id := e.layout.Pages[page].ID
	if n, ok := strings.CutPrefix(a.Do, viewPick); ok {
		e.subAt[id], _ = strconv.Atoi(n)
		e.touch()
		return
	}
	if e.saver { // wygaszacz zostaje, więc błąd pokazują górne klawisze
		key = -2
		id = ""
	}
	go e.runFor(a, id, key)
}

// flipView przechodzi po widokach i ich podstronach, jakby leżały jedna za drugą. Zwraca false, gdy nie ma dokąd.
func (e *Engine) flipView(delta int) bool {
	now, _ := e.viewing()
	type stop struct{ page, sub int }
	var all []stop
	at := 0
	for i := range e.layout.Pages {
		p := &e.layout.Pages[i]
		if p.View == "" {
			continue
		}
		n := 1
		if v := e.viewOf(p.View); v != nil {
			_, _, n = e.sheet(p.View, v, 0, p.Keys)
		}
		for s := range n {
			if i == now && s == wrap(e.sub(p), 0, n) {
				at = len(all)
			}
			all = append(all, stop{i, s})
		}
	}
	if len(all) < 2 || now < 0 {
		return false
	}
	to := all[wrap(at, delta, len(all))]
	e.subAt[e.layout.Pages[to.page].ID] = to.sub
	if e.saver {
		e.spin.page = to.page
		e.touch()
	} else if to.page != e.page {
		e.goTo(to.page)
	} else {
		e.overlay = nil
		e.touch()
	}
	return true
}

// subPages to liczba podstron widoku na stronie i.
func (e *Engine) subPages(i int) int {
	p := &e.layout.Pages[i]
	if p.View == "" {
		return 1
	}
	if v := e.viewOf(p.View); v != nil {
		_, _, n := e.sheet(p.View, v, 0, p.Keys)
		return n
	}
	return 1
}

// viewKnob mówi, co na widoku robi pokrętło, któremu użytkownik nic na tej stronie nie przypisał:
// duże przechodzi dalej, lewe zmienia najważniejszy poziom, a prawe utwór albo drugi poziom.
func (e *Engine) viewKnob(page, knob int) *config.Control {
	p := &e.layout.Pages[page]
	if from, _ := e.group(page); p.Knobs[knob] != nil || e.layout.Pages[from].Knobs[knob] != nil {
		return nil
	}
	if knob == big {
		return &config.Control{Turn: &config.Turn{Level: "@view"}}
	}
	id := p.View
	if id == playing || id == Home {
		if id = e.target(playing); id == "" {
			return nil
		}
	}
	x, ok := e.entity(id)
	if !ok || x.State == "offline" {
		return nil
	}
	var levels []string
	for i := range x.Levels {
		if lo, hi, unit := x.Levels[i].bounds(); unit != Time && hi > lo {
			levels = append(levels, x.Levels[i].ID)
		}
	}
	act := func(do string) *config.Action { return &config.Action{Entity: id, Do: do} }
	c := &config.Control{}
	switch {
	case knob == left && len(levels) > 0:
		c.Turn = &config.Turn{Entity: id, Level: levels[0], Step: 2}
		if x.can("mute") {
			c.Press = act("mute")
		} else if x.can("toggle") {
			c.Press = act("toggle")
		}
	case knob == right && x.can("next") && x.can("prev"):
		c.Turn = &config.Turn{Level: "@do", Left: act("prev"), Right: act("next"), Quiet: true}
		if x.can("toggle") {
			c.Press = act("toggle")
		}
	case knob == right && len(levels) > 1:
		c.Turn = &config.Turn{Entity: id, Level: levels[1], Step: 2}
	default:
		return nil
	}
	return c
}

// spin to widok, który pokazuje wygaszacz, i czas ostatniej zmiany.
type spin struct {
	page int
	at   time.Time
	hold time.Time // do kiedy nic się samo nie zmienia
	none bool      // na żadnym widoku nic się nie dzieje
}

// spins to strony, które zmieniają się same. Te, na których nic się nie dzieje, wypadają.
func (e *Engine) spins() (out []int) {
	for i := range e.layout.Pages {
		if p := &e.layout.Pages[i]; p.View != "" && !p.Still {
			if v := e.viewOf(p.View); v != nil && !v.Idle {
				out = append(out, i)
			}
		}
	}
	return
}

// spinning mówi, że wygaszacz pokazuje widoki.
func (e *Engine) spinning() bool {
	if !e.saver || !e.pcfg.SaverViews || e.spin.none || e.spin.page >= len(e.layout.Pages) {
		return false
	}
	if _, cover := e.poster(); cover {
		return false
	}
	return e.layout.Pages[e.spin.page].View != ""
}

// spinTick zmienia widok, gdy przyszła pora. Dotknięcie panelu odkłada to na ViewWait sekund.
func (e *Engine) spinTick(now time.Time) {
	saver := e.saver && e.pcfg.SaverViews
	auto := !e.saver && e.pcfg.ViewAuto && e.layout.Pages[e.page].View != "" && !e.layout.Pages[e.page].Still
	if !saver && !auto || e.asleep || e.control != nil || e.dial != nil || e.edit != nil || e.calib != nil || e.takeover != nil || e.alert != nil || e.overlay != nil || e.unlocking != nil {
		if !saver {
			e.spin.at = now
		}
		return
	}
	list := e.spins()
	if none := saver && len(list) == 0; none != e.spin.none { // wracają klawisze wygaszacza
		e.spin.none = none
		e.touch()
	}
	if len(list) == 0 {
		return
	}
	at := &e.spin.page
	if auto {
		at = &e.page
	}
	here := slices.Index(list, *at)
	every, wait := e.pcfg.Turning()
	if saver && here < 0 && (e.spin.page >= len(e.layout.Pages) || e.layout.Pages[e.spin.page].View == "" || now.After(e.spin.hold)) { // pierwszy widok albo ten, na którym właśnie nic się nie dzieje
		e.open1(list[0], now, auto)
		return
	}
	if every <= 0 || now.Before(e.spin.hold) || now.Sub(e.spin.at) < every || auto && now.Sub(e.lastInput) < wait {
		return
	}
	// Najpierw podstrony, które moduł chce pokazywać, potem następny widok.
	p := &e.layout.Pages[*at]
	if v := e.viewOf(p.View); v != nil && here >= 0 {
		_, _, n := e.sheet(p.View, v, 0, p.Keys)
		wide := e.shape.Main() > config.Keys                          // podstrony powstają tu z tego, co się nie zmieściło, więc idą wszystkie albo żadna
		some := slices.ContainsFunc(v.Pages[1:], func(s Scene) bool { // same przyciski, np. ulubione, czekają, aż ktoś po nie sięgnie
			return s.Auto || wide && slices.ContainsFunc(s.Keys, func(k Spot) bool { return k != (Spot{}) && !k.Press })
		})
		for s := e.sub(p) + 1; s < n && some; s++ {
			if wide || v.Pages[s].Auto {
				e.subAt[p.ID], e.spin.at = s, now
				e.touch()
				return
			}
		}
	}
	e.open1(list[wrap(here, 1, len(list))], now, auto)
}

// open1 przechodzi na pierwszą podstronę widoku.
func (e *Engine) open1(page int, now time.Time, auto bool) {
	e.spin.at = now
	id := e.layout.Pages[page].ID
	if e.subAt[id] == 0 && (auto && e.page == page || !auto && e.spin.page == page) {
		return
	}
	delete(e.subAt, id)
	if auto {
		e.goTo(page)
		return
	}
	e.spin.page = page
	e.touch()
}

// spinInput obsługuje wygaszacz z widokami. Przyciski i pokrętła widoku działają od razu i wstrzymują zmienianie,
// a naciśnięcie czegokolwiek innego wraca do zwykłych stron. Zwraca true, gdy to już wszystko.
func (e *Engine) spinInput(ev panel.Event) bool {
	page := e.spin.page
	stay := func() bool {
		_, wait := e.pcfg.Turning()
		e.spin.hold = time.Now().Add(wait)
		e.touch()
		return true
	}
	switch ev.Kind {
	case panel.Key:
		p := &e.layout.Pages[page]
		if ev.Index < len(p.Keys) && p.Keys[ev.Index] != nil {
			if k := p.Keys[ev.Index]; k.Press != nil {
				stay()
				if k.Press.Entity == "core:nav" || strings.HasPrefix(k.Press.Entity, "core:page.") { // wybrana strona ma być widoczna
					e.saver, e.page = false, page
				}
				go e.runFor(*k.Press, "", -2)
				return true
			}
		} else if a := e.viewAct(page, ev.Index); a != nil {
			e.runView(*a, page, ev.Index)
			return stay()
		}
	case panel.Turn, panel.Swipe:
		if ev.Delta == 0 {
			return true
		}
		if ev.Kind == panel.Swipe || ev.Index == big {
			if e.flipView(ev.Delta) {
				return stay()
			}
		} else if c := e.viewKnob(page, ev.Index); c != nil && c.Turn != nil {
			e.turn(ev.Index, *c.Turn, ev.Delta)
			return stay()
		}
		e.saver = false
		e.touch()
		return false // zwykłe pokrętło działa od razu
	case panel.Knob:
		if c := e.viewKnob(page, ev.Index); c != nil && c.Press != nil {
			go e.runFor(*c.Press, "", -2)
			return stay()
		}
	}
	e.saver, e.cover, e.noCover = false, "", false
	e.touch()
	return true
}

// ViewInfo to widok w galerii konfiguratora.
type ViewInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Pages int    `json:"pages"`
	Idle  bool   `json:"idle,omitempty"`
}

// Views zwraca widoki, które można dodać do układu.
func (e *Engine) Views() []ViewInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.views()
}

func (e *Engine) views() []ViewInfo {
	out := []ViewInfo{{ID: Home, Name: lang.T("Dziś")}, {ID: playing, Name: lang.T("Co teraz gra")}}
	for id, x := range e.entities {
		if viewed(&x) {
			x, _ = e.entity(id)
			name := x.Name
			if x.View != nil && x.Orig == "" {
				name = cmp.Or(x.View.Name, name)
			}
			out = append(out, ViewInfo{ID: id, Name: name})
		}
	}
	slices.SortFunc(out[2:], func(a, b ViewInfo) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	for i := range out {
		if v := e.viewOf(out[i].ID); v != nil {
			_, _, out[i].Pages = e.sheet(out[i].ID, v, 0, nil)
			out[i].Idle = v.Idle
		}
	}
	return out
}

// ViewLooks rysuje widok do galerii.
func (e *Engine) ViewLooks(id string, sub int) ([]render.Look, config.Shape, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.viewOf(id)
	if v == nil {
		return nil, e.shape, false
	}
	out, _, n := e.sheet(id, v, 0, nil)
	if sub > 0 && sub < n {
		out, _, _ = e.sheet(id, v, sub, nil)
	}
	return out, e.shape, true
}

// Gotowe widoki

func info(x render.Item) Spot { return Spot{Item: x} }

func button(icon, low, do string) Spot {
	return Spot{Item: render.Item{Icon: icon, Low: low, Press: true}, Do: do}
}

// playerView to widok odtwarzacza: sterowanie, duża okładka i ulubione.
func (e *Engine) playerView(x *Entity) *Vista {
	on := x.State == "on"
	title, who, art := "", "", ""
	if x.Card != nil {
		title, who, art = x.Card.Name, x.Card.Detail, x.Card.Art
	}
	switch {
	case title == "" && on:
		title = cmp.Or(x.Status, x.Label)
	case title == "":
		title = lang.T("Cisza")
	}
	if x.State == "offline" {
		title = lang.T("Brak połączenia")
	}
	sleeps := !on && x.can("power") // telewizor trzeba najpierw włączyć
	if sleeps && x.State != "offline" {
		title = cmp.Or(x.Status, lang.T("Wyłączony")) // także „Włącza się”
	}
	play := Spot{Item: render.Item{Icon: "play", Press: true, On: on}, Do: "toggle"}
	if on {
		play.Icon = "pause"
	}
	if sleeps {
		play = button("power", "", "power")
	}
	if l := x.level("position"); l != nil && l.Max > 0 && !sleeps {
		v := l.Value
		if l.At > 0 {
			v += max(time.Since(time.UnixMilli(l.At)).Seconds(), 0)
		}
		play.Ring = max(float64(int(min(v/l.Max, 1)*24))/24, 0.01) // rysuje się na nowo tylko 24 razy na utwór
	}
	first := info(render.Item{Icon: cmp.Or(x.Icon, "note"), Low: x.Name})
	if first.Icon == "play" || first.Icon == "pause" {
		first.Icon = "note"
	}
	if art != "" {
		first = info(render.Item{Art: art})
	}
	whom := info(render.Item{Text: who, Low: x.Name})
	if who == "" {
		whom = info(render.Item{Icon: "speaker", Low: x.Name})
		if on && x.can("power") {
			whom = Spot{Item: render.Item{Icon: "power", Press: true, On: true}, Do: "power"}
		}
	}
	back1, skip := button("back", "", "prev"), button("skip", "", "next")
	switch {
	case sleeps:
		back1, skip = Spot{}, Spot{}
	case x.can("prev") && x.can("next"):
	case x.level("volume") != nil:
		back1, skip = button("minus", "", "@down:volume"), button("plus", "", "@up:volume")
	default:
		back1, skip = Spot{}, Spot{}
	}
	back := render.Back{Kind: "cover", Art: art}
	back3 := back
	v := &Vista{Idle: !on, Pages: []Scene{{Back: back, Keys: []Spot{first, info(render.Item{Text: title}), whom, back1, play, skip}}}}
	if art != "" {
		back.Big = true
		v.Pages = append(v.Pages, Scene{Name: lang.T("Okładka"), Back: back, Keys: []Spot{{}, {}, info(render.Item{Text: title, Low: who}), {}, {}, play}})
	}
	// Ulubione, playlisty i stacje tego samego modułu.
	module, id, _ := strings.Cut(x.ID, ":")
	var favs []Spot
	for _, y := range e.sorted() {
		if m, _, _ := strings.Cut(y.ID, ":"); m != module || y.Kind != "button" || len(favs) == 2*config.Keys {
			continue
		}
		for _, a := range y.Actions {
			if a.ID == "play" && (y.Art != "" || y.Icon == "playlist") || a.ID == "play:"+id || a.ID == "on:"+strings.TrimPrefix(id, "p.") {
				favs = append(favs, Spot{Item: render.Item{Art: y.Art, Icon: cmp.Or(y.Icon, "playlist"), Low: y.Name, Press: true, On: y.State == "on"}, Entity: y.ID, Do: a.ID})
				break
			}
		}
	}
	for len(favs) > 0 {
		n := min(len(favs), config.Keys)
		v.Pages = append(v.Pages, Scene{Name: lang.T("Ulubione"), Back: back3, Keys: favs[:n]})
		favs = favs[n:]
	}
	return v
}

var modes = []struct{ id, icon, color, label string }{
	{"mode:cool", "snow", "#1683C4", "Chłodzenie"}, {"mode:heat", "heater", "#D0561B", "Grzanie"}, {"mode:dry", "drop", "#178A86", "Osuszanie"},
	{"mode:fan", "wind", "#4A7A96", "Nawiew"}, {"mode:auto", "ac", "#3F7F62", "Auto"},
}

// climateView to widok klimatyzatora albo termostatu: temperatury, tryb i przyciski cieplej, chłodniej.
func (e *Engine) climateView(x *Entity) *Vista {
	on := x.State == "on"
	room := ""
	if y, ok := e.entity(x.ID + ".room"); ok && y.State != "offline" {
		room = y.Big
	}
	for _, y := range e.inside(x.ID) {
		if room == "" && y.Icon == "thermometer" && strings.HasSuffix(y.Big, "°") {
			room = y.Big
		}
	}
	first := info(render.Item{Icon: cmp.Or(x.Icon, "ac"), Low: x.Name})
	if room != "" {
		first = info(render.Item{Top: lang.T("W pokoju"), Big: room, Low: x.Name})
	}
	set := info(render.Item{Top: lang.T("Ustawione"), Big: cmp.Or(x.Big, "–")})
	if l := x.level("temp"); l != nil {
		lo, hi, unit := l.bounds()
		t := l.Value
		if j := e.jobs[x.ID+"/temp"]; j != nil && j.max == hi && time.Now().Before(j.expires) {
			t = j.target
		}
		set.Big = measure(figure(min(max(t, lo), hi)), unit)
	}
	back := render.Back{Kind: "tint", Color: "#3B4A57"}
	mode := info(render.Item{Icon: "ac", Low: lang.T("Włączony")})
	if x.can("mode:next") {
		mode.Press, mode.Do = true, "mode:next"
	}
	for _, m := range modes {
		if i := slices.IndexFunc(x.Actions, func(a Choice) bool { return a.ID == m.id && a.On }); i >= 0 {
			mode.Icon, mode.Low = m.icon, lang.T(m.label)
			if on {
				back.Color = m.color
			}
		}
	}
	if on && back.Color == "#3B4A57" {
		back.Color = "#D0561B" // sam termostat grzeje
	}
	if !on {
		mode.Low = lang.T("Wyłączony")
	}
	if x.State == "offline" {
		mode = info(render.Item{Icon: "alert", Low: lang.T("Brak sieci")})
	}
	pick := func(own, turn string) string {
		if x.can(own) {
			return own
		}
		return turn
	}
	power := Spot{Item: render.Item{Icon: "power", Press: true, On: on}, Do: "toggle"}
	v := &Vista{Idle: !on, Pages: []Scene{{Back: back, Keys: []Spot{first, set, mode, button("minus", "", pick("cooler", "@down:temp")), power, button("plus", "", pick("warmer", "@up:temp"))}}}}
	var more []Spot
	for _, s := range short {
		if slices.Contains([]string{"quiet", "turbo", "eco", "sleep", "swing", "light"}, s.id) && x.can(s.id) {
			k := button(s.icon, lang.T(s.label), s.id)
			k.On = slices.ContainsFunc(x.Actions, func(a Choice) bool { return a.ID == s.id && a.On })
			more = append(more, k)
		}
	}
	if len(more) > 0 {
		v.Pages = append(v.Pages, Scene{Name: lang.T("Funkcje"), Back: back, Keys: more})
	}
	return v
}

// daylight to pora dnia z godziny, gdy pogoda nie mówi dokładniej.
func daylight(hour int) float64 {
	switch {
	case hour >= 8 && hour < 17:
		return 2
	case hour >= 6 && hour < 20:
		return 1
	}
	return 0
}

// today to widok „Dziś”. Czego nie ma w domu, tego nie pokazuje.
func (e *Engine) today() *Vista {
	now := time.Now().In(e.loc)
	back := render.Back{Kind: "sky", Sky: "clear", Hour: daylight(now.Hour())}
	days := []string{lang.T("niedziela"), lang.T("poniedz."), lang.T("wtorek"), lang.T("środa"), lang.T("czwartek"), lang.T("piątek"), lang.T("sobota")}
	months := []string{lang.T("stycznia"), lang.T("lutego"), lang.T("marca"), lang.T("kwietnia"), lang.T("maja"), lang.T("czerwca"), lang.T("lipca"), lang.T("sierpnia"), lang.T("września"), lang.T("października"), lang.T("listopada"), lang.T("grudnia")}
	keys := []Spot{info(render.Item{Big: now.Format("15")}), info(render.Item{Big: now.Format("04")}), info(render.Item{Top: days[now.Weekday()], Big: strconv.Itoa(now.Day()), Low: months[now.Month()-1]})}
	if x, ok := e.entity("weather:now"); ok && x.State != "offline" {
		k := info(render.Item{Icon: x.Icon, Big: x.Big, Low: lang.T("na dworze")})
		if x.View != nil && len(x.View.Pages) > 0 {
			if b := x.View.Pages[0].Back; b.Kind == "sky" {
				back.Hour, back.Line, k.Night = b.Hour, b.Line, b.Hour == 0
			}
		}
		keys = append(keys, k)
	}
	// Treść jest w Label, a entity czyści ją, gdy urządzenie ma nazwę od użytkownika.
	if x, ok := e.entities["calendar:next"]; ok && x.State != "offline" && x.Label != "" {
		keys = append(keys, info(render.Item{Top: x.Big, Text: x.Label}))
	}
	if x, ok := e.entities["waste:next"]; ok && x.State == "on" {
		keys = append(keys, info(render.Item{Top: x.Big, Icon: "trash", Low: x.Label}))
	}
	if x, ok := e.playing(); ok {
		keys = append(keys, Spot{Item: render.Item{Art: x.Card.Art, Icon: "note", Low: x.Card.Name}, Entity: playing, Do: "toggle"})
	}
	lamps := 0
	for _, x := range e.entities {
		if x.Kind == "light" && x.State == "on" {
			lamps++
		}
	}
	if lamps > 0 {
		keys = append(keys, Spot{Item: render.Item{Top: lang.T("Światła"), Icon: "lamp", Low: lang.T("zgaś") + " " + strconv.Itoa(lamps), Press: true}, Entity: "core:lights", Do: "run"})
	}
	for _, id := range []string{"air:index", "weather:rain", "weather:wind"} {
		if x, ok := e.entity(id); ok && x.State != "offline" {
			keys = append(keys, info(render.Item{Icon: map[string]string{"air:index": "leaf", "weather:rain": "drop", "weather:wind": "wind"}[id], Big: x.Big, Low: x.Label}))
		}
	}
	return &Vista{Pages: []Scene{{Back: back, Keys: keys[:min(len(keys), config.Keys)]}}}
}
