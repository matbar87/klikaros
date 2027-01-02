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

func (e *Engine) dropRings(f func(*ring) bool) {
	n := len(e.rings)
	if e.rings = slices.DeleteFunc(e.rings, f); n > 0 && len(e.rings) == 0 {
		e.ringing = false // na pozostałych ekranach pierwsze naciśnięcie nic już nie zmieni
		e.touch()
	}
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
		go func(a Alert, rule string) {
			e.announce(a)
			if err := e.chime(a); rule != "" {
				e.fault(rule, err)
			} else if err != nil {
				log.Printf(lang.T("sygnał: %v"), err)
			}
		}(r.Alert, r.rule)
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
