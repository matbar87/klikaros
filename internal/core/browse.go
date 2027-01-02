package core

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

const (
	pickTime  = 1200 * time.Millisecond // po takiej przerwie w kręceniu włącza się wybrana pozycja
	pickedFor = 5 * time.Second         // tyle moduł ma na potwierdzenie, że gra coś nowego
	coverTime = 6 * time.Second
)

// card to okładka na czterech lewych klawiszach, a obok nazwa i wykonawca.
type card struct {
	entity string
	item   Item
	note   string // np. „3 z 20”
}

// browse to lista przeglądana pokrętłem.
type browse struct {
	knob         int
	entity, list string
	item         string
	at           int
	picked       bool
	was          Item // co grało w chwili wyboru
	moved        bool // poprzedni wybór mógł jeszcze nie dotrzeć, więc powrót do starego utworu też trzeba wysłać
	timer        *time.Timer
	until        time.Time
}

// follow czeka, aż moduł poda nowy utwór po poleceniu „następny” albo „poprzedni”.
type follow struct {
	entity string
	was    Item
	until  time.Time
}

// Touch rysuje panel na nowo, np. gdy pobrała się okładka.
func (e *Engine) Touch() {
	for _, x := range append(e.others(), e) {
		x.mu.Lock()
		x.touch()
		x.mu.Unlock()
	}
}

// picture zwraca nazwę pobranej okładki; wymaga trzymania mu.
func (e *Engine) picture(entity, url string) string {
	if e.Picture == nil || url == "" {
		return ""
	}
	if entity == playing {
		entity = e.lastPlaying
	}
	module, _, _ := strings.Cut(entity, ":")
	return e.Picture(module, url)
}

// showCard zasłania klawisze okładką; wymaga trzymania mu.
func (e *Engine) showCard(c card, d time.Duration) {
	e.show(Looks{})
	e.card, e.overEnd = &c, time.Now().Add(d)
	e.touch()
}

func (e *Engine) cardLooks(c card) []render.Look {
	x, _ := e.entity(c.entity)
	o := Looks{{State: "info", Icon: cmp.Or(x.Icon, "note"), Label: x.Name}, {}, {State: "info", Text: c.item.Name}, {}, {}, {State: "info", Text: c.item.Detail, Label: c.note}}
	if o[5].Text == "" {
		o[5] = render.Look{State: "info", Big: c.note}
	}
	if n := e.picture(c.entity, c.item.Art); n != "" {
		for part, key := range []int{0, 1, 3, 4} {
			o[key] = render.Look{State: "info", Icon: n, Part: part + 1}
		}
	}
	for i := range o {
		o[i].Theme, o[i].State = e.pcfg.Theme, cmp.Or(o[i].State, "empty")
	}
	return e.near(o)
}

// showCover pokazuje dużą okładkę tego, co gra.
func (e *Engine) showCover(entity string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	x, ok := e.entity(entity)
	if !ok || x.Card == nil {
		return errors.New(lang.T("nic teraz nie gra"))
	}
	e.showCard(card{entity: entity, item: *x.Card}, coverTime)
	return nil
}

// poster to okładka zamiast zwykłego wygaszacza: po naciśnięciu jej klawisza albo sama, jeśli tak jest ustawione.
// Wymaga trzymania mu.
func (e *Engine) poster() (card, bool) {
	id := e.cover
	if id == "" && e.pcfg.SaverCover && !e.noCover {
		id = playing
	}
	x, ok := e.entity(id)
	if !e.saver || !ok || x.State == "offline" || x.Card == nil {
		return card{}, false
	}
	return card{entity: id, item: *x.Card}, true
}

// posterInput obsługuje wygaszacz i mówi, czy to już wszystko; wymaga trzymania mu.
func (e *Engine) posterInput(ev panel.Event) bool {
	_, big := e.poster()
	defer e.touch()
	if ev.Kind == panel.Turn { // działa od razu, a okładka znika dopiero przy zmianie strony, w goTo
		if !big {
			e.saver, e.cover, e.noCover = false, "", false
		}
		return false
	}
	if b := e.browse; big && b != nil && !b.picked && ev.Kind == panel.Knob && ev.Index == b.knob {
		return false // zatwierdza to, co widać
	}
	if !e.zoom(ev) {
		e.saver, e.cover, e.noCover = false, "", false
	}
	return true
}

// zoom powiększa okładkę po naciśnięciu jej klawisza na wygaszaczu, a dużą zmniejsza po naciśnięciu czegokolwiek.
// Niczym nie steruje, więc działa też na zablokowanym panelu. Wymaga trzymania mu.
func (e *Engine) zoom(ev panel.Event) bool {
	if _, big := e.poster(); big {
		if !e.locked { // na zablokowanym panelu wybór mógł zacząć ktoś w przeglądarce
			e.dropBrowse()
		}
		e.overlay, e.cover, e.noCover = nil, "", true
		return true
	}
	if keys := e.layout.Saver.Keys; !e.spinning() && ev.Kind == panel.Key && ev.Index < len(keys) && keys[ev.Index] != nil {
		id := keys[ev.Index].Entity
		if x, ok := e.entity(id); ok && x.Kind == "cover" && x.State != "offline" && x.Card != nil {
			e.overlay, e.cover = nil, id
			return true
		}
	}
	return false
}

// posterTick zapomina o wyborze, gdy wygaszacz zniknął albo od minuty jest cicho; wymaga trzymania mu.
func (e *Engine) posterTick(now time.Time) {
	if e.cover == "" && !e.noCover {
		e.heard = now
		return
	}
	_, on := e.playing()
	if e.cover != "" && e.cover != playing { // tu liczy się tylko ten odtwarzacz
		on = e.entities[e.cover].State == "info"
	}
	if on {
		e.heard = now
	}
	if !e.saver || now.Sub(e.heard) > time.Minute {
		e.cover, e.noCover = "", false
		e.touch()
	}
}

// followed pokazuje okładkę utworu, na który przełączyło pokrętło; wymaga trzymania mu.
func (e *Engine) followed(module string) {
	f := e.follow
	if f == nil || !strings.HasPrefix(f.entity, module+":") {
		return
	}
	x, ok := e.entity(f.entity)
	switch {
	case time.Now().After(f.until) || !ok:
		e.follow = nil
	case x.Card != nil && x.Card.Name+x.Card.Detail != f.was.Name+f.was.Detail:
		e.follow = nil
		e.showCard(card{entity: f.entity, item: *x.Card}, 2*overlayTime)
	}
}

// scroll przechodzi po liście i pokazuje okładkę pozycji; wymaga trzymania mu.
func (e *Engine) scroll(knob int, entity, list string, delta int) {
	x, ok := e.entity(entity)
	if !ok || x.State == "offline" {
		return
	}
	l := x.list(list)
	if l == nil || len(l.Items) == 0 {
		text := lang.T("Nie ma czego wybrać")
		if l != nil && l.Empty != "" {
			text = l.Empty
		}
		e.show(Looks{{State: "info", Icon: x.Icon, Label: x.Name}, {State: "info", Text: text}})
		e.touch()
		return
	}
	at, moved := l.At, false
	if b := e.browse; b != nil && b.entity == entity && b.list == list && time.Now().Before(b.until) && (!b.picked || l.playing() == b.was) {
		at, moved = b.where(l), b.picked || b.moved
	}
	e.dropBrowse()
	switch {
	case at >= 0:
		at += delta
	case delta < 0:
		at = len(l.Items) - 1
	default:
		at = 0
	}
	if n := len(l.Items); knob < 0 && list != "songs" { // klawisz „następny album” po ostatnim zaczyna od początku
		at = wrap(at, 0, n)
	}
	at = min(max(at, 0), len(l.Items)-1)
	b := &browse{knob: knob, entity: entity, list: list, item: l.Items[at].ID, at: at, moved: moved, until: time.Now().Add(time.Minute)}
	b.timer = time.AfterFunc(pickTime, func() { e.mu.Lock(); defer e.mu.Unlock(); e.pick(b) })
	e.browse = b
	e.showCard(card{entity: entity, item: l.Items[at], note: fmt.Sprintf("%d z %d", at+1, len(l.Items))}, pickTime+overlayTime)
}

func (l *List) playing() Item {
	if l.At < 0 || l.At >= len(l.Items) {
		return Item{}
	}
	return l.Items[l.At]
}

// where szuka pozycji po tym, jak lista mogła się zmienić.
func (b *browse) where(l *List) int {
	if b.at < len(l.Items) && l.Items[b.at].ID == b.item {
		return b.at
	}
	for i, x := range l.Items {
		if x.ID == b.item {
			return i
		}
	}
	return min(b.at, len(l.Items)-1)
}

func (e *Engine) dropBrowse() {
	if e.browse != nil {
		e.browse.timer.Stop()
		e.browse = nil
	}
}

// pick włącza pozycję, na której zatrzymało się pokrętło; wymaga trzymania mu.
func (e *Engine) pick(b *browse) {
	if e.browse != b || b.picked {
		return
	}
	b.timer.Stop()
	b.picked, b.until = true, time.Now().Add(pickedFor)
	x := e.entities[b.entity]
	l := x.list(b.list)
	if l == nil {
		return
	}
	if b.was = l.playing(); !b.moved && b.was.ID != "" && b.was.ID == b.item && len(l.Items) > 1 {
		return // wrócił do tego, co gra
	}
	go e.runFor(config.Action{Entity: b.entity, Do: "pick:" + b.list, Value: b.item}, "", -2)
}

// playing to wbudowane urządzenie, które pokazuje to, co właśnie gra, obojętnie w którym module.
const playing = "core:playing"

func coverActions() []Choice {
	return []Choice{{ID: "toggle", Label: lang.T("Odtwórz lub wstrzymaj")}, {ID: "@cover", Label: lang.T("Pokaż dużą okładkę")}, {ID: "next", Label: lang.T("Następny utwór")}, {ID: "prev", Label: lang.T("Poprzedni utwór")}, controlChoice()}
}

// playing szuka okładki tego, co gra; wymaga trzymania mu. Gdy gra kilka naraz, zostaje przy poprzedniej.
func (e *Engine) playing() (Entity, bool) {
	on := func(x Entity) bool { return x.Kind == "cover" && x.State == "info" && x.Card != nil }
	if x := e.entities[e.lastPlaying]; on(x) {
		return x, true
	}
	best := ""
	for id, x := range e.entities {
		if on(x) && (best == "" || id < best) {
			best = id
		}
	}
	if best == "" {
		return Entity{}, false
	}
	e.lastPlaying = best
	return e.entities[best], true
}

// saverLooks rysuje wygaszacz. Czego teraz nie wiadomo, tego nie widać: pogody bez ustawionej miejscowości i okładki w ciszy.
func (e *Engine) saverLooks() []render.Look {
	o := e.fill(nil)
	for i, k := range e.layout.Saver.Keys {
		if k == nil || i >= len(o) {
			continue
		}
		if x, ok := e.entity(k.Entity); ok && x.State != "offline" && (k.Entity != playing || x.Card != nil) {
			o[i] = e.resolve(k, "")
		}
	}
	return o
}
