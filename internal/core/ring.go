package core

import (
	"log"
	"slices"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
)

// Sygnał na głośniku z reguły albo z modułu, np. minutnika. Może się powtarzać, aż ktoś zareaguje.

const ringTime = time.Hour // tak długo sygnał najwyżej się powtarza

// ring to sygnał, który się powtarza.
type ring struct {
	Alert
	rule       string // reguła, która go zaczęła, albo pusty, gdy zaczął go moduł
	from, next time.Time
}

// startRing zaczyna powtarzanie, jeśli komunikat go chce; wymaga trzymania mu.
func (e *Engine) startRing(a Alert, rule string, now time.Time) {
	if a.Again > 0 {
		e.rings = append(e.rings, &ring{a, rule, now, now.Add(time.Duration(a.Again) * time.Minute)})
	}
}

// stopRing kończy powtarzanie, gdy minął powód; wymaga trzymania mu.
func (e *Engine) stopRing(rule string) {
	e.dropRings(func(r *ring) bool { return r.rule == rule })
}

// dropRings usuwa wybrane sygnały, a po ostatnim daje znać pozostałym ekranom; wymaga trzymania mu.
func (e *Engine) dropRings(f func(*ring) bool) {
	n := len(e.rings)
	if e.rings = slices.DeleteFunc(e.rings, f); n > 0 && len(e.rings) == 0 {
		e.ringing = false
		e.touch()
		go e.rung()
	}
}

// rung mówi wszystkim ekranom i panelom, że sygnał się już nie powtarza. Komunikat na ekranie zostaje.
func (e *Engine) rung() {
	e.ringMu.Lock()
	defer e.ringMu.Unlock()
	e.mu.Lock()
	again := len(e.rings) > 0 // w międzyczasie zaczął się następny
	e.mu.Unlock()
	if again {
		return
	}
	for _, x := range append(e.others(), e) {
		x.mu.Lock()
		if x.ringing {
			x.ringing = false
			x.touch()
		}
		x.mu.Unlock()
	}
	if e.Relay != nil {
		e.Relay(&Alert{Stop: true})
	}
}

// unring kończy powtarzanie na życzenie modułu albo panelu głównego.
func (e *Engine) unring(a Alert) {
	if a.From == "" {
		e.rung()
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dropRings(func(r *ring) bool {
		return r.From == a.From && r.rule == "" && (a.Key == "" && a.Text == "" || r.Key == a.Key && r.Text == a.Text)
	})
}

// Unring kończy sygnały modułu, np. po zmianie jego ustawień. Gdy moduł tylko uruchamia się od nowa, sygnały grają dalej.
func (e *Engine) Unring(module string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dropRings(func(r *ring) bool { return r.From == module && module != "" })
}

// ringDue gra sygnały, na które nikt nie zareagował; wymaga trzymania mu.
func (e *Engine) ringDue(now time.Time) {
	e.dropRings(func(r *ring) bool { return now.Sub(r.from) > ringTime })
	for _, r := range e.rings {
		if now.Before(r.next) {
			continue
		}
		r.next = now.Add(time.Duration(r.Again) * time.Minute)
		if !r.Night && e.night() { // w nocy nie budzi też ekranu
			continue
		}
		go func(r *ring) {
			e.mu.Lock()
			on := slices.Contains(e.rings, r) // ktoś mógł właśnie zareagować
			e.mu.Unlock()
			if !on {
				return
			}
			e.announce(r.Alert)
			if err := e.chime(r.Alert); r.rule != "" {
				e.fault(r.rule, err)
			} else if err != nil {
				log.Printf(lang.T("sygnał: %v"), err)
			}
		}(r)
	}
}

// chime gra sygnał raz, o ile noc na to pozwala.
func (e *Engine) chime(a Alert) error {
	if !e.plays(a) {
		return nil
	}
	return e.all([]config.Action{{Entity: a.Sound, Do: "chime"}}, 1)
}

// plays mówi, czy komunikat ma sygnał, który wolno teraz zagrać.
func (e *Engine) plays(a Alert) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return a.Sound != "" && (a.Night || !e.night())
}
