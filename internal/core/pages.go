package core

import (
	"slices"

	"github.com/matbar87/klikaros/internal/config"
)

// Strona może mieć podstrony, które leżą w układzie zaraz za nią. Wszystko tutaj wymaga trzymania mu.

// group to numer strony i numer pierwszej strony za jej podstronami.
func (e *Engine) group(i int) (from, to int) {
	p := e.layout.Pages
	for from = i; from > 0 && p[from].Parent != ""; from-- {
	}
	for to = from + 1; to < len(p) && p[to].Parent != ""; to++ {
	}
	return
}

// turnPage przechodzi między stronami; podstrony omija.
func (e *Engine) turnPage(delta int) {
	id := e.layout.Pages[e.page].ID
	if n := e.subPages(e.page); n > 1 && e.plain() && e.shape.Rounds == 0 && !e.shape.Touch { // bez innych przycisków te same klawisze przechodzą po podstronach widoku
		if at := wrap(e.subAt[id], 0, n) + delta; at >= 0 && at < n {
			e.subAt[id], e.overlay = at, nil
			e.touch()
			return
		}
		delete(e.subAt, id)
	}
	var tops []int
	for i, p := range e.layout.Pages {
		if p.Parent == "" {
			tops = append(tops, i)
		}
	}
	from, _ := e.group(e.page)
	e.goTo(tops[wrap(slices.Index(tops, from), delta, len(tops))])
}

// turnSub przechodzi między stroną i jej podstronami.
func (e *Engine) turnSub(delta int) {
	if n := e.subPages(e.page); n > 1 { // najpierw podstrony widoku
		id := e.layout.Pages[e.page].ID
		if at := wrap(e.subAt[id], 0, n) + delta; at >= 0 && at < n {
			e.subAt[id], e.overlay = at, nil
			e.touch()
			return
		} else if from, to := e.group(e.page); to-from == 1 {
			e.subAt[id], e.overlay = wrap(at, 0, n), nil
			e.touch()
			return
		}
	}
	if from, to := e.group(e.page); to-from > 1 {
		e.goTo(from + wrap(e.page-from, delta, to-from))
	}
}

// goUp wraca z podstrony na jej stronę, a ze strony na pierwszą.
func (e *Engine) goUp() {
	from, _ := e.group(e.page)
	if from == e.page {
		from = 0
	}
	e.goTo(from)
}

// assigned to ustawienie przycisku albo pokrętła: z podstrony, z jej strony albo wspólne.
func (e *Engine) assigned(of func(*config.Page) *config.Control, global *config.Control) *config.Control {
	from, _ := e.group(e.page)
	for _, i := range []int{e.page, from} {
		if c := of(&e.layout.Pages[i]); c != nil {
			return c
		}
	}
	return global
}

// pageName to nazwa strony, a dla podstrony także nazwa strony nad nią.
func (e *Engine) pageName(i int) string {
	p := e.layout.Pages[i]
	if from, _ := e.group(i); from != i {
		return e.layout.Pages[from].Name + " › " + p.Name
	}
	return p.Name
}
