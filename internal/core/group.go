package core

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/matbar87/klikaros/internal/config"
)

// Każdy ekran ma własny Engine: strony, wygaszacz i blokadę. Pierwszy z nich jest główny: to jego znają moduły, a on
// przekazuje urządzenia i komunikaty pozostałym.

// rawList to urządzenia modułu w takiej postaci, w jakiej je podał.
type rawList struct {
	list []Entity
	rev  int
}

// Open dodaje ekran z ustawień i uruchamia go aż do Drop.
func (e *Engine) Open(id string) *Engine {
	x := open(e.Cfg, id)
	e.mu.Lock()
	defer e.mu.Unlock()
	x.parent, x.lastPlaying, x.subs, x.offs = e, e.lastPlaying, e.subs, e.offs
	// Moduły mogą podpiąć się później niż ekran, więc trzeba pytać główny.
	x.Picture = func(module, url string) string {
		if e.Picture == nil {
			return ""
		}
		return e.Picture(module, url)
	}
	x.Title = func(module string) string {
		if e.Title == nil {
			return ""
		}
		return e.Title(module)
	}
	x.Dismiss = func() {
		if e.Dismiss != nil {
			e.Dismiss()
		}
	}
	for m, p := range e.providers {
		x.providers[m] = p
		if r := e.raw[m]; r != nil {
			x.replace(m, r.list)
		}
	}
	x.takeover = e.takeover
	x.blinks = maps.Clone(e.blinks)
	ctx, stop := context.WithCancel(context.Background())
	x.stop = stop
	e.peers = append(e.peers, x)
	go x.Run(ctx)
	return x
}

// Drop kończy pracę ekranu otwartego przez Open.
func (e *Engine) Drop(id string) {
	e.mu.Lock()
	i := slices.IndexFunc(e.peers, func(x *Engine) bool { return x.ID == id })
	if i < 0 {
		e.mu.Unlock()
		return
	}
	x := e.peers[i]
	e.peers = slices.Delete(slices.Clone(e.peers), i, i+1)
	e.mu.Unlock()
	x.stop()
	x.Detach()
}

// Detach zamyka podłączone urządzenie, np. gdy zmienił się jego model.
func (e *Engine) Detach() {
	e.mu.Lock()
	d := e.dev
	e.mu.Unlock()
	if d != nil {
		d.Close()
	}
}

// Screen zwraca ekran o tym identyfikatorze, a pusty to główny.
func (e *Engine) Screen(id string) *Engine {
	if id == e.ID {
		return e
	}
	for _, x := range e.others() {
		if x.ID == id {
			return x
		}
	}
	return nil
}

// Screens to identyfikatory otwartych ekranów.
func (e *Engine) Screens() []string {
	out := []string{e.ID}
	for _, x := range e.others() {
		out = append(out, x.ID)
	}
	return out
}

// Brightness to jasność ustawiona dla tego ekranu na tę porę.
func (e *Engine) Brightness() int { e.mu.Lock(); defer e.mu.Unlock(); return e.light() }

// Refresh rysuje cały ekran od nowa.
func (e *Engine) Refresh() { e.mu.Lock(); defer e.mu.Unlock(); e.redraw() }

// others to pozostałe ekrany; zna je tylko główny.
func (e *Engine) others() []*Engine {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.peers)
}

// Visible mówi, czy jest ekran, na którym użytkownik na pewno coś widzi. Ekran na GPIO nie zgłasza, że jest podłączony,
// więc liczy się dopiero po potwierdzeniu.
func (e *Engine) Visible() bool {
	c := e.Cfg.Get()
	for _, x := range append(e.others(), e) {
		p, ok := c.Of(x.ID)
		if ok && x.View().Panel != "" && (p.Screen == nil || p.Screen.Kind != config.GPIO || p.Screen.Seen) {
			return true
		}
	}
	return false
}

// SetProvider rejestruje moduł; nil usuwa go razem z jego urządzeniami.
func (e *Engine) SetProvider(module string, p Provider) {
	set := func(x *Engine) {
		if p == nil {
			delete(x.providers, module)
			x.replace(module, nil)
		} else {
			x.providers[module], x.born[module] = p, time.Now()
		}
	}
	e.mu.Lock()
	set(e)
	e.dropRings(func(r *ring) bool { return r.From == module && module != "" }) // np. po zmianie ustawień modułu
	if p == nil {
		e.keep(module, nil)
	}
	peers := e.peers
	e.mu.Unlock()
	for _, x := range peers {
		x.mu.Lock()
		set(x)
		x.mu.Unlock()
	}
}

// SetEntities zastępuje listę urządzeń modułu.
func (e *Engine) SetEntities(module string, list []Entity) {
	e.mu.Lock()
	known := e.providers[module] != nil
	if known {
		e.keep(module, list)
		e.replace(module, list)
	}
	peers := e.peers // lista nie zmienia się w miejscu
	e.mu.Unlock()
	for _, x := range peers {
		x.mu.Lock()
		if known && x.providers[module] != nil {
			x.replace(module, list)
		}
		x.mu.Unlock()
	}
}

// keep zapamiętuje urządzenia modułu dla ekranów i paneli, które dołączą później; wymaga trzymania mu.
func (e *Engine) keep(module string, list []Entity) {
	r := e.raw[module]
	if r == nil {
		r = &rawList{}
		e.raw[module] = r
	}
	if !reflect.DeepEqual(r.list, list) {
		r.list = list
		r.rev++
	}
}

// Changed zwraca urządzenia modułów, które zmieniły się od numerów w seen, i zapisuje tam nowe numery.
func (e *Engine) Changed(seen map[string]int) map[string][]Entity {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string][]Entity{}
	for m, r := range e.raw {
		if seen[m] != r.rev {
			seen[m] = r.rev
			out[m] = slices.Clone(r.list)
			for i := range out[m] { // pozostałe panele dostają nazwy nadane tutaj
				if n := e.names[m+":"+r.list[i].ID]; n != "" {
					out[m][i].Name, out[m][i].Label = n, ""
				}
			}
		}
	}
	return out
}

// Silence robi to samo co reakcja na panelu: zdejmuje komunikat i ucisza powtarzany sygnał.
func (e *Engine) Silence() { e.hush() }

// hush zdejmuje przypomnienie z pozostałych ekranów i paneli, gdy ktoś zamknął je na jednym.
func (e *Engine) hush() {
	top := e
	if e.parent != nil {
		top = e.parent
	}
	top.Hush()
	if top.Relay != nil {
		top.Relay(nil)
	}
}

// Hush zdejmuje przypomnienie ze wszystkich ekranów tego panelu i kończy powtarzanie sygnału.
func (e *Engine) Hush() {
	top := e
	for _, x := range append(top.others(), top) {
		x.mu.Lock()
		if x.ringing {
			x.touch()
		}
		x.ringing, x.rings = false, nil
		if x.alert != nil {
			x.alert = nil
			x.touch()
		}
		x.mu.Unlock()
	}
}

// Provider zwraca moduł, a nil, gdy nie działa.
func (e *Engine) Provider(module string) Provider {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.providers[module]
}

// Attached mówi, czy jest podłączony jakikolwiek ekran.
func (e *Engine) Attached() bool {
	for _, x := range append(e.others(), e) {
		if x.View().Panel != "" {
			return true
		}
	}
	return false
}

// Alive wraca dopiero, gdy odpowiedzą wszystkie ekrany, więc zawieszony zatrzyma to wywołanie.
func (e *Engine) Alive() {
	for _, x := range append(e.others(), e) {
		x.View()
	}
}

// USB zwraca nazwę podłączonego panelu USB. W odróżnieniu od ekranu na GPIO taki panel naprawdę się zgłosił.
func (e *Engine) USB() string {
	c := e.Cfg.Get()
	for _, x := range append([]*Engine{e}, e.others()...) {
		if p, ok := c.Of(x.ID); ok && (p.Screen == nil || p.Screen.Kind != config.GPIO) {
			if n := x.View().Panel; n != "" {
				return n
			}
		}
	}
	return ""
}
