package core

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// Ustawianie klawiszy bez przeglądarki. Najpierw naciska się klawisz na zwykłym widoku strony, a potem kolejne
// kafelki: moduł, urządzenie, polecenie albo wygląd. Każdy wybór zapisuje się od razu.

const (
	editHint = 700 * time.Millisecond // po tylu trzymania widać, że trzeba trzymać dalej
	editHold = 2 * time.Second        // przytrzymanie środkowego przycisku
	editIdle = 2 * time.Minute        // po takiej ciszy panel wraca do pracy
)

const (
	left  = 0 // lewe pokrętło i lewy przycisk
	big   = 1 // duże pokrętło i środkowy przycisk
	right = 2
)

// view to ekran ustawiania.
type view int

const (
	viewHome view = iota // strona z klawiszami
	viewMove             // ta sama strona, ale naciśnięcie wskazuje nowe miejsce
	viewKey              // menu zajętego klawisza
	viewDoing
	viewPress
	viewHold
	viewLook
	viewColor
	viewIcon
	viewRemove
	viewGroups
	viewDevices
	viewParts // urządzenie i jego odczyty
	viewPage  // dodawanie i usuwanie stron
	viewPageRemove
	viewReady // gotowe widoki do dodania jako strona
)

type editor struct {
	view  view
	saver bool      // zamiast strony widać klawisze wygaszacza
	title time.Time // do kiedy widać nazwę strony; po wejściu, aż ktoś czegoś dotknie
	key   int       // ustawiany klawisz
	page  int       // strona kafelków
	group string    // wybrany moduł
	of    string    // urządzenie, którego odczyty widać
	from  string    // strona, z której klawisz się przenosi
	bad   bool      // zapis się nie udał
	menu  bool      // ekran ma same klawisze, więc po każdej zmianie wraca plansza z nazwą strony
}

// colors to te same tła, które proponuje konfigurator w przeglądarce.
var colors = []struct{ bg, fg, name string }{{"", "", "Z motywu"}, {"#000000", "#EEF1F3", "Czarne"}, {"#FFB020", "#1A1300", "Bursztyn"}, {"#262C31", "#C3CCD2", "Grafit"},
	{"#1F5FD0", "#FFFFFF", "Niebieskie"}, {"#0E6B5C", "#FFFFFF", "Morskie"}, {"#A3211B", "#FFFFFF", "Czerwone"}, {"#EEF1F3", "#14181B", "Białe"}}

// startEdit włącza ustawianie; wymaga trzymania mu.
func (e *Engine) startEdit() {
	if e.takeover != nil || e.edit != nil || e.calib != nil {
		return
	}
	e.dropBrowse()
	e.wake()
	e.overlay, e.follow, e.dial, e.control, e.saver = nil, nil, nil, nil, false
	e.edit = &editor{title: time.Now().Add(editIdle), menu: e.shape.Rounds == 0 && !e.shape.Touch}
	e.touch()
}

func (e *Engine) stopEdit() {
	e.edit = nil
	e.touch()
}

func pageOf(l *config.Layout, id string) *config.Page {
	if id == config.SaverID {
		return l.Saver
	}
	for i := range l.Pages {
		if l.Pages[i].ID == id {
			return &l.Pages[i]
		}
	}
	return nil
}

// saveLayout zapisuje zmianę układu na karcie i od razu ją pokazuje; wymaga trzymania mu.
func (e *Engine) saveLayout(change func(*config.Layout) error) {
	err := e.update(func(p config.Part) error { return change(p.Layout) })
	if err == nil {
		err = change(&e.layout)
	}
	if err != nil {
		log.Printf(lang.T("zapis klawiszy: %v"), err)
		e.edit.bad, e.edit.title = true, time.Now().Add(overlayTime)
		return
	}
	e.layoutRev++
}

// setKey zapisuje ustawiany klawisz.
func (e *Engine) setKey(k *config.Key) {
	id, i := e.editPage().ID, e.edit.key
	e.saveLayout(func(l *config.Layout) error {
		pg := pageOf(l, id)
		if pg == nil {
			return errors.New(lang.T("tej strony już nie ma"))
		}
		pg.Keys[i] = k
		return nil
	})
}

// moveTo zamienia klawisze miejscami, także między stronami.
func (e *Engine) moveTo(to int) {
	src, dst, i := e.edit.from, e.editPage().ID, e.edit.key
	e.saveLayout(func(l *config.Layout) error {
		a, b := pageOf(l, src), pageOf(l, dst)
		if a == nil || b == nil {
			return errors.New(lang.T("tej strony już nie ma"))
		}
		a.Keys[i], b.Keys[to] = b.Keys[to], a.Keys[i]
		return nil
	})
}

// editPage to ustawiana strona albo wygaszacz.
func (e *Engine) editPage() *config.Page {
	if e.edit.saver {
		return e.layout.Saver
	}
	return &e.layout.Pages[e.page]
}

func (e *Engine) editKey() *config.Key { return e.editPage().Keys[e.edit.key] }

func wrap(i, d, n int) int { return ((i+d)%n + n) % n }

// relayout sprawdza po zmianie ustawień, na przykład w przeglądarce, czy jest jeszcze co ustawiać; wymaga trzymania mu.
func (e *Engine) relayout(page string) {
	ed := e.edit
	switch {
	case ed == nil:
	case !ed.saver && e.layout.Pages[e.page].ID != page:
		e.edit = nil // tej strony już nie ma
	case ed.key >= len(e.editPage().Keys):
		e.edit = nil // ekran ma teraz mniej klawiszy
	case ed.view != viewHome && e.editKey() == nil && ed.view < viewGroups:
		ed.view = viewHome // klawisz usunięto w przeglądarce
	}
}

func (ed *editor) show(v view) {
	ed.view, ed.page = v, 0
	if ed.menu && (v == viewHome || v == viewMove) { // tylko stąd da się zmienić stronę i zakończyć
		ed.title = time.Now().Add(editIdle)
	}
}

// editBack cofa o jeden ekran.
func (e *Engine) editBack() {
	ed := e.edit
	switch ed.view {
	case viewHome:
		e.stopEdit()
	case viewKey, viewPage:
		ed.show(viewHome)
	case viewPageRemove, viewReady:
		ed.show(viewPage)
	case viewGroups:
		if e.editKey() == nil {
			ed.show(viewHome)
		} else {
			ed.show(viewKey)
		}
	case viewDevices:
		ed.show(viewGroups)
	case viewParts:
		ed.show(viewDevices)
	case viewPress, viewHold:
		ed.show(viewDoing)
	case viewColor, viewIcon:
		ed.show(viewLook)
	case viewMove: // wracamy do klawisza, także z innej strony
		if ed.saver = ed.from == config.SaverID; !ed.saver {
			for i, p := range e.layout.Pages {
				if p.ID == ed.from {
					e.page = i
				}
			}
		}
		if ed.show(viewKey); e.editKey() == nil {
			ed.show(viewHome)
		}
	default:
		ed.show(viewKey)
	}
}

// flip przechodzi na inną stronę klawiszy; wygaszacz jest za ostatnią.
func (e *Engine) flip(delta int) {
	ed := e.edit
	n, at := len(e.layout.Pages), e.page
	if ed.saver {
		at = n
	}
	at = wrap(at, delta, n+1)
	if ed.saver = at == n; !ed.saver {
		e.page = at // nie goTo, bo ono kończy ustawianie
	}
	if ed.title = time.Now().Add(overlayTime); e.shape.Touch {
		ed.title = time.Now().Add(4 * time.Second) // bez pokręteł nie da się jej przywołać
	}
}

// addPage dodaje pustą stronę na końcu albo podstronę bieżącej strony i od razu ją otwiera.
func (e *Engine) addPage(sub bool, view, title string) func() {
	return func() {
		id, shape, keys, name, n := config.NewID(), e.shape, len(e.layout.Pages[0].Keys), "", 1
		top, at := e.group(e.page)
		parent := e.layout.Pages[top].ID
		if sub {
			name, n = lang.T("Podstrona ")+fmt.Sprint(at-top), at-top
		} else {
			at, parent = len(e.layout.Pages), ""
			for _, p := range e.layout.Pages {
				if p.Parent == "" {
					n++
				}
			}
			name = cmp.Or(title, lang.T("Strona ")+fmt.Sprint(n))
		}
		e.savePages(func(l *config.Layout) error {
			if sub {
				t := pageOf(l, parent)
				if t == nil || t.Parent != "" {
					return errors.New(lang.T("tej strony już nie ma"))
				}
				// Na pierwszej stronie przyciski zostają przy zmianie stron, bo inaczej nie byłoby z niej wyjścia.
				if n == 1 && e.shape.Rounds > 0 && l.Pages[0].ID != parent && t.Rounds[left] == nil && t.Rounds[right] == nil {
					t.Rounds[left], t.Rounds[right] = turner("subprev"), turner("subnext")
				}
			}
			l.Pages = slices.Insert(slices.Clone(l.Pages), min(at, len(l.Pages)), config.Page{ID: id, Name: name, Parent: parent, View: view, Keys: make([]*config.Key, keys)})
			l.Ways(shape)
			return nil
		}, id)
	}
}

func turner(do string) *config.Control {
	return &config.Control{Press: &config.Action{Entity: "core:nav", Do: do}}
}

func turns(c *config.Control, do string) bool {
	return c != nil && c.Press != nil && *c.Press == *turner(do).Press
}

// unturn oddaje lewy i prawy przycisk, które przełączały podstrony; inne ich ustawienia zostają.
func unturn(p *config.Page) {
	if !turns(p.Rounds[left], "subprev") || !turns(p.Rounds[right], "subnext") {
		return
	}
	for i, do := range map[int]string{left: "prev", right: "next"} {
		c := *p.Rounds[i]
		if c.Press = nil; c == (config.Control{}) {
			p.Rounds[i] = nil
			continue
		}
		c.Press = turner(do).Press
		p.Rounds[i] = &c
	}
}

// canRemove: jedna zwykła strona musi zostać.
func (e *Engine) canRemove() bool {
	from, to := e.group(e.page)
	return from != e.page || to-from < len(e.layout.Pages)
}

// removePage usuwa bieżącą stronę razem z podstronami.
func (e *Engine) removePage() {
	if !e.canRemove() {
		e.edit.show(viewHome)
		return
	}
	first := e.layout.Pages[0].ID
	id, top := e.layout.Pages[e.page].ID, e.layout.Pages[e.page].Parent
	next := top
	if from, to := e.group(e.page); top == "" {
		if next = e.layout.Pages[0].ID; from == 0 {
			next = e.layout.Pages[to].ID
		} else {
			before, _ := e.group(from - 1)
			next = e.layout.Pages[before].ID
		}
	}
	e.savePages(func(l *config.Layout) error {
		rest := slices.DeleteFunc(slices.Clone(l.Pages), func(p config.Page) bool { return p.ID == id || p.Parent == id })
		if len(rest) == 0 {
			return errors.New(lang.T("tej strony już nie ma"))
		}
		l.Pages = rest
		// Strona bez podstron nie może zostać z przyciskami, które je przełączają.
		if t := pageOf(l, top); t != nil && !slices.ContainsFunc(rest, func(p config.Page) bool { return p.Parent == top }) {
			unturn(t)
		}
		if l.Pages[0].ID != first { // z pierwszej strony musi być wyjście
			unturn(&l.Pages[0])
		}
		return nil
	}, next)
}

// savePages zapisuje zmianę stron i pokazuje stronę open.
func (e *Engine) savePages(change func(*config.Layout) error, open string) {
	at := e.layout.Pages[e.page].ID
	e.saveLayout(change)
	if !e.edit.bad {
		at, e.edit.saver = open, false
	}
	e.page = max(slices.IndexFunc(e.layout.Pages, func(p config.Page) bool { return p.ID == at }), 0)
	e.refreshCore()
	e.edit.show(viewHome)
	if !e.edit.bad {
		e.edit.title = time.Now().Add(editIdle)
	}
}

// editInput obsługuje panel podczas ustawiania; wymaga trzymania mu.
func (e *Engine) editInput(ev panel.Event) {
	ed := e.edit
	defer e.touch()
	now := time.Now()
	home := ed.view == viewHome || ed.view == viewMove
	shown := now.Before(ed.title)
	if ed.bad || home && shown && ev.Kind == panel.Key { // klawiszy jeszcze nie widać
		ed.title, ed.bad = time.Time{}, false
		if home && ev.Kind == panel.Key {
			switch slot := e.shape.Slot(ev.Index); {
			case slot == backKey:
				e.editBack()
			case slot == nextKey && e.shape.Rounds == 0: // bez okrągłych przycisków strony zmienia się stąd
				e.flip(1)
				ed.title = now.Add(editIdle)
			case slot == 0 && ed.view == viewHome:
				ed.show(viewPage)
			}
		}
		return
	}
	switch {
	case ev.Kind == panel.Round && ev.Index == left:
		e.editBack()
	case ev.Kind == panel.Round && ev.Index == big:
		e.stopEdit()
	case home && (ev.Kind == panel.Turn || ev.Kind == panel.Swipe):
		e.flip(ev.Delta)
	case home && ev.Kind == panel.Round:
		e.flip(1)
	case home && ev.Kind != panel.Key: // pokrętło chowa i przywołuje planszę z nazwą strony
		if ed.title = now.Add(editIdle); shown {
			ed.title = time.Time{}
		}
	case ed.view == viewMove:
		e.moveTo(ev.Index)
		ed.show(viewHome)
	case home:
		if ed.key = ev.Index; e.editKey() == nil {
			ed.show(viewGroups)
		} else {
			ed.show(viewKey)
		}
	default:
		tiles, pages := e.editGrid()
		switch {
		case ev.Kind == panel.Turn || ev.Kind == panel.Swipe:
			ed.page = min(max(ed.page+ev.Delta, 0), pages-1)
		case ev.Kind != panel.Key, ev.Index == e.shape.Next() && pages > 1:
			ed.page = wrap(ed.page, 1, pages)
		case ev.Index < len(tiles) && tiles[ev.Index].do != nil:
			tiles[ev.Index].do()
		}
	}
}

func (e *Engine) editGrid() (out []tile, pages int) {
	out, e.edit.page, pages = grid(e.shape, e.editTiles(), [config.Knobs]bool{}, e.edit.page, e.editBack)
	return
}

func sameAction(a, b *config.Action) bool { return a == b || a != nil && b != nil && *a == *b }

// change zapisuje zmienioną kopię klawisza i wraca o ekran.
func (e *Engine) change(f func(k *config.Key)) func() {
	return func() {
		old := e.editKey()
		if old == nil {
			e.edit.show(viewHome)
			return
		}
		k := altered(old, f)
		e.setKey(&k)
		e.editBack()
	}
}

func altered(old *config.Key, f func(k *config.Key)) config.Key {
	k := *old
	k.Looks = map[string]config.Override{}
	for s, o := range old.Looks {
		k.Looks[s] = o
	}
	f(&k)
	for s, o := range k.Looks {
		if o == (config.Override{}) {
			delete(k.Looks, s)
		}
	}
	return k
}

// editTiles to kafelki bieżącego ekranu; wymaga trzymania mu.
func (e *Engine) editTiles() []tile {
	ed, k := e.edit, e.editKey()
	open := func(v view) func() { return func() { ed.show(v) } }
	if ed.view == viewGroups {
		return e.editGroups()
	}
	if ed.view == viewDevices || ed.view == viewParts {
		return e.editDevices()
	}
	if ed.view >= viewPage {
		return e.editPages()
	}
	if k == nil {
		return nil
	}
	x, _ := e.entity(k.Entity)
	now := e.resolve(k, "")
	switch ed.view {
	case viewKey:
		now.Label, now.Text = lang.T("Zmień"), ""
		out := []tile{{look: now, do: open(viewGroups)}}
		if !ed.saver { // wygaszacz tylko pokazuje
			out = append(out, tile{look: render.Look{State: "info", Icon: "send", Label: lang.T("Działanie")}, do: open(viewDoing)})
		}
		return append(out, tile{look: render.Look{State: "info", Icon: "sun", Label: lang.T("Wygląd")}, do: open(viewLook)},
			tile{look: render.Look{State: "info", Icon: "gate", Label: lang.T("Przenieś")}, do: func() { ed.from = e.editPage().ID; ed.show(viewMove) }},
			tile{look: render.Look{State: "info", Icon: "trash", Label: lang.T("Usuń")}, do: open(viewRemove)})
	case viewDoing:
		return []tile{{look: render.Look{State: "info", Text: e.actionName(k, k.Press, e.pressName(k)), Label: lang.T("Naciśnięcie")}, do: open(viewPress)},
			{look: render.Look{State: "info", Text: e.actionName(k, k.Hold, e.heldName(k)), Label: lang.T("Trzymanie")}, do: open(viewHold)}}
	case viewPress:
		return e.editActions(k, k.Press, e.pressName(k), func(k *config.Key, a *config.Action) { k.Press = a })
	case viewHold:
		return e.editActions(k, k.Hold, e.heldName(k), func(k *config.Key, a *config.Action) { k.Hold = a })
	case viewLook:
		now.Label, now.Text = lang.T("Kolor tła"), ""
		return []tile{{look: now, do: open(viewColor)}, {look: render.Look{State: "info", Icon: cmp.Or(now.Icon, x.Icon, "puzzle"), Label: lang.T("Ikona")}, do: open(viewIcon)}}
	case viewColor:
		var out []tile
		for _, c := range colors {
			set := func(k *config.Key) {
				for _, s := range e.editStates(k)[:2] {
					o := k.Looks[s]
					o.Bg, o.Fg = c.bg, c.fg
					k.Looks[s] = o
				}
			}
			y := altered(k, set)
			l := e.resolve(&y, e.editState(k))
			l.Label, l.Frame = lang.T(c.name), k.Looks[e.editState(k)].Bg == c.bg
			out = append(out, tile{look: l, do: e.change(set)})
		}
		return out
	case viewIcon:
		var out []tile
		is := k.Looks[e.editState(k)].Icon
		for _, n := range editIcons() {
			l := render.Look{State: "info", Icon: cmp.Or(n, x.Icon), Frame: n == is}
			if n == "" {
				if l.Label = lang.T("Domyślna"); l.Icon == "" {
					l.Label, l.Text = "", lang.T("bez ikony")
				}
			}
			out = append(out, tile{look: l, do: e.change(func(k *config.Key) {
				for _, s := range e.editStates(k) {
					o := k.Looks[s]
					o.Icon, o.Big, o.Full = n, "", false
					k.Looks[s] = o
				}
			})})
		}
		return out
	case viewRemove:
		return []tile{{look: now}, {look: render.Look{State: "info", Text: lang.T("Usunąć ten klawisz?")}}, {},
			{look: render.Look{State: "info", Icon: "trash", Label: lang.T("Usuń"), Bg: "#A3211B", Fg: "#FFFFFF"}, do: func() { e.setKey(nil); ed.show(viewHome) }}}
	}
	return nil
}

// editPages to kafelki do dodawania i usuwania stron.
func (e *Engine) editPages() []tile {
	ed := e.edit
	if ed.view == viewPageRemove && !ed.saver {
		ask := lang.T("Usunąć tę stronę?")
		if from, to := e.group(e.page); from == e.page && to-from > 1 {
			ask = lang.T("Usunąć z podstronami?")
		}
		return []tile{{look: render.Look{State: "info", Text: e.pageName(e.page)}}, {look: render.Look{State: "info", Text: ask}}, {},
			{look: render.Look{State: "info", Icon: "trash", Label: lang.T("Usuń"), Bg: "#A3211B", Fg: "#FFFFFF"}, do: e.removePage}}
	}
	if ed.view == viewReady {
		var out []tile
		for _, v := range e.views() {
			icon := map[string]string{Home: "home", playing: "note"}[v.ID]
			out = append(out, tile{look: named(cmp.Or(icon, e.entities[v.ID].Icon), v.Name), do: e.addPage(false, v.ID, v.Name)})
		}
		return out
	}
	out := []tile{{look: render.Look{State: "info", Text: lang.T("Dodaj stronę")}, do: e.addPage(false, "", "")}, {look: render.Look{State: "info", Text: lang.T("Dodaj gotowy widok")}, do: func() { ed.show(viewReady) }}}
	if ed.saver {
		return out
	}
	out = append(out, tile{look: render.Look{State: "info", Text: lang.T("Dodaj podstronę")}, do: e.addPage(true, "", "")})
	if e.canRemove() {
		out = append(out, tile{look: render.Look{State: "info", Icon: "trash", Label: lang.T("Usuń stronę")}, do: func() { ed.show(viewPageRemove) }})
	}
	return out
}

// groupOf to moduł albo rodzaj wbudowanego urządzenia.
func (e *Engine) groupOf(x *Entity) string {
	module, _, _ := strings.Cut(x.ID, ":")
	switch {
	case x.Kind == "page":
		return lang.T("Strony")
	case x.Kind == "scene":
		return lang.T("Sceny")
	case module == "core":
		return "Panel"
	case e.Title != nil:
		return cmp.Or(e.Title(module), module)
	}
	return module
}

// editGroups to pierwszy krok wyboru urządzenia: moduły po nazwie, a zegar, strony i sceny na końcu.
func (e *Engine) editGroups() []tile {
	icons, built := map[string]string{}, []string{"Panel", lang.T("Strony"), lang.T("Sceny")}
	for _, x := range e.sorted() {
		if g := e.groupOf(&x); icons[g] == "" {
			icons[g] = cmp.Or(x.Icon, "puzzle")
		}
	}
	icons["Panel"] = "clock"
	var names []string
	for g := range icons {
		names = append(names, g)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(slices.Index(built, a), slices.Index(built, b)), strings.Compare(a, b))
	})
	now := ""
	if k := e.editKey(); k != nil {
		if x, ok := e.entities[k.Entity]; ok {
			now = e.groupOf(&x)
		}
	}
	var out []tile
	for _, g := range names {
		if e.edit.saver && (g == lang.T("Strony") || g == lang.T("Sceny")) {
			continue
		}
		l := named(icons[g], g)
		l.Frame = g == now
		out = append(out, tile{look: l, do: func() { e.edit.group = g; e.edit.show(viewDevices) }})
	}
	return out
}

// sorted to urządzenia, które można położyć na klawiszu, po nazwie.
func (e *Engine) sorted() []Entity {
	var out []Entity
	for id := range e.entities {
		if id != "core:panel" && (id != "core:nav" || e.shape.Rounds == 0 && !e.shape.Touch) {
			x, _ := e.entity(id)
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b Entity) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return out
}

func (e *Engine) editDevices() []tile {
	var out []tile
	k, all, parts := e.editKey(), e.sorted(), map[string]bool{}
	of := func(x *Entity) string { // puste, gdy urządzenia, do którego należy, już nie ma
		if _, ok := e.entities[x.Of]; ok {
			return x.Of
		}
		return ""
	}
	now := ""
	if k != nil {
		x := e.entities[k.Entity]
		now = of(&x)
	}
	for _, x := range all {
		parts[of(&x)] = true
	}
	inside := e.edit.view == viewParts
	for _, x := range all {
		if e.groupOf(&x) != e.edit.group || inside && x.ID != e.edit.of && of(&x) != e.edit.of || !inside && of(&x) != "" {
			continue
		}
		name := x.Name
		if inside && x.ID != e.edit.of {
			name = cmp.Or(x.Part, x.Name)
		}
		more := !inside && parts[x.ID]
		if more {
			name += " ›"
		}
		l := named(x.Icon, name)
		same := k != nil && k.Entity == x.ID
		l.Frame = same || !inside && now == x.ID
		if more { // najpierw pokazuje, co to urządzenie podaje
			out = append(out, tile{look: l, do: func() { e.edit.of = x.ID; e.edit.show(viewParts) }})
			continue
		}
		t := tile{look: l, do: func() {
			if same {
				e.edit.show(viewKey)
				return
			}
			n := &config.Key{Entity: x.ID, Name: cmp.Or(x.Orig, x.Name), Icon: x.Icon}
			if !e.edit.saver {
				n.Press = x.own()
			}
			e.setKey(n)
			if k == nil { // nowy klawisz jest gotowy
				e.edit.show(viewHome)
			} else {
				e.edit.show(viewKey)
			}
		}}
		if inside && x.ID == e.edit.of { // całe urządzenie jest pierwsze
			out = append([]tile{t}, out...)
		} else {
			out = append(out, t)
		}
	}
	return out
}

// heldName mówi, co robi przytrzymanie, gdy nic mu nie przypisano.
func (e *Engine) heldName(k *config.Key) string {
	if a := e.held(k); a != nil {
		if a.Do == controlDo {
			return lang.T("Ekran sterowania")
		}
		return lang.T("Ustaw inny czas")
	}
	return lang.T("Nic")
}

func (e *Engine) actionName(k *config.Key, a *config.Action, none string) string {
	if a == nil {
		return none
	}
	if a.Entity == k.Entity {
		for _, c := range e.entities[k.Entity].Actions {
			if c.ID == a.Do {
				return c.Label
			}
		}
	}
	return lang.T("Inne polecenie")
}

// editActions to polecenia do wyboru: żadne, polecenia urządzenia i dotychczasowe, jeśli jest inne.
func (e *Engine) editActions(k *config.Key, now *config.Action, none string, set func(*config.Key, *config.Action)) []tile {
	add := func(a *config.Action, name string) tile {
		return tile{look: render.Look{State: "info", Text: name, Frame: sameAction(a, now)}, do: e.change(func(k *config.Key) { set(k, a) })}
	}
	out, known := []tile{add(nil, none)}, now == nil
	for _, c := range e.entities[k.Entity].Actions {
		a := &config.Action{Entity: k.Entity, Do: c.ID}
		known = known || sameAction(a, now)
		out = append(out, add(a, c.Label))
	}
	if !known {
		out = append(out, add(now, e.actionName(k, now, "")))
	}
	return out
}

func editIcons() []string {
	var out []string
	for n := range render.Icons {
		out = append(out, n)
	}
	slices.Sort(out)
	return append([]string{""}, append(render.Custom.List(), out...)...)
}

// editState to stan, w którym widać własne tło: włączony albo zwykły.
func (e *Engine) editState(k *config.Key) string {
	x, _ := e.entity(k.Entity)
	switch {
	case x.State == "nav":
		return "nav"
	case x.State == "info" || x.Kind == "cover":
		return "info"
	}
	return "on"
}

// editStates to stany, w których widać wybraną ikonę; tło tylko w dwóch pierwszych, bo reszta ma być przygaszona.
func (e *Engine) editStates(k *config.Key) []string {
	if e.editState(k) == "nav" {
		return []string{"nav", "nav", "offline"}
	}
	return []string{"on", "info", "off", "offline"}
}

// editTitle mówi, która to strona i co robią okrągłe przyciski, które są pod dolnymi klawiszami.
func (e *Engine) editTitle() Looks {
	n, at := len(e.layout.Pages)+1, e.page+1
	name := e.pageName(e.page)
	if e.edit.saver {
		at, name = n, lang.T("Wygaszacz")
	}
	what := lang.T("naciśnij klawisz")
	if e.edit.view == viewMove {
		what = lang.T("naciśnij nowe miejsce")
	}
	how := lang.T("kręć: inna strona")
	switch {
	case e.shape.Touch:
		how = lang.T("przesuń: inna strona")
	case e.plain():
		how = lang.T("naciśnij obok: inna strona")
	}
	first := render.Look{State: "nav", Icon: "plus", Label: lang.T("Strony")}
	if e.edit.view == viewMove {
		first.Icon, first.Label = "key", lang.T("Ustawianie")
	}
	return Looks{first, {State: "info", Text: name, Label: fmt.Sprintf("%d z %d", at, n)}, {State: "info", Text: what},
		back(lang.T("Zakończ")), {State: "info", Text: how}, {State: "nav", Icon: "next", Label: lang.T("Strona")}}
}

func (e *Engine) editLooks(now time.Time) []render.Look {
	ed := e.edit
	var o Looks
	switch home := ed.view == viewHome || ed.view == viewMove; {
	case ed.bad:
		o = Looks{{State: "offline", Icon: "alert", Label: lang.T("Błąd")}, {State: "info", Text: lang.T("nie udało się zapisać")}}
	case home && now.Before(ed.title):
		if o = e.editTitle(); ed.view == viewMove {
			o[backKey].Label = lang.T("Wstecz")
		}
	case home:
		pg := e.editPage()
		out := e.fill(nil)
		var view []render.Look // wolny klawisz należy do widoku
		if pg.View != "" {
			view = e.viewLooks(e.page, now)
		}
		for i, k := range pg.Keys {
			if i >= len(out) {
				break
			}
			if out[i] = e.resolve(k, ""); k == nil {
				if out[i] = (render.Look{State: "empty", Big: "+", Theme: e.pcfg.Theme}); i < len(view) && view[i].View != nil {
					out[i] = view[i]
				}
			}
			// Ramki odróżniają ustawianie od zwykłej strony, a przy przenoszeniu wskazują klawisz, który się rusza.
			out[i].Frame = ed.view == viewHome || i == ed.key && pg.ID == ed.from
		}
		return out
	default:
		tiles, _ := e.editGrid()
		return e.gridLooks(tiles)
	}
	for i := range o {
		o[i].State = cmp.Or(o[i].State, "empty")
		o[i].Theme = e.pcfg.Theme
	}
	return e.corner(o)
}
