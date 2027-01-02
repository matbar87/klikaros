package config

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/matbar87/klikaros/internal/lang"
)

// Do jednego Raspberry Pi może być podłączonych kilka ekranów, a każdy ma własny układ. Panel AKP03E jest w ustawieniach
// od zawsze na samej górze i ma pusty identyfikator, a pozostałe są na liście Screens.

// Shape mówi, z czego składa się ekran. Klawisze liczą się wierszami, a po nich małe ekraniki z boku.
type Shape struct {
	Cols   int  `json:"cols"`
	Rows   int  `json:"rows"`
	Side   int  `json:"side"`   // małe ekraniki, których nie da się nacisnąć
	Rounds int  `json:"rounds"` // okrągłe przyciski
	Knobs  int  `json:"knobs"`
	Touch  bool `json:"touch"`
}

func (s Shape) Main() int { return s.Cols * s.Rows }
func (s Shape) Keys() int { return s.Main() + s.Side }

// Back i Next to klawisze w dolnych rogach.
func (s Shape) Back() int { return s.Main() - s.Cols }
func (s Shape) Next() int { return s.Main() - 1 }

// Near to klawisz w lewym górnym bloku 3 × 2, na którym mieści się każdy komunikat i okładka.
func (s Shape) Near(i int) int { return i/3*s.Cols + i%3 }

// Corner rozsuwa taki blok w pionie i do prawej, tak żeby jego dolne rogi były w rogach ekranu.
func (s Shape) Corner(i int) int {
	switch i {
	case 3, 4:
		return s.Back() + i - 3
	case 5:
		return s.Next()
	}
	return i
}

// Slot odwraca Corner; -1 to klawisz spoza bloku.
func (s Shape) Slot(key int) int {
	for i := range Keys {
		if s.Corner(i) == key {
			return i
		}
	}
	return -1
}

// Rodzaje ekranów.
const (
	AKP03  = "akp03"
	AKP153 = "akp153"
	GPIO   = "gpio" // ekran dotykowy na złączu GPIO; jego model wybiera użytkownik
)

// Main to ekran z samej góry ustawień.
var Main = Shape{Cols: 3, Rows: 2, Rounds: Rounds, Knobs: Knobs}

// Grids to podziały ekranu dotykowego na klawisze.
var Grids = []string{"4x3", "3x2", "5x3"}

// Models to ekrany na GPIO; wartość mówi, ile mają przycisków. Jak je obsłużyć, wie pakiet lcd.
var Models = map[string]int{"ws32b": 3, "ws35a": 0, "ws35b": 0, "ws35b2": 0, "ws35c": 0, "ws40a": 0, "ws40c": 0}

// Screen to dodatkowy ekran.
type Screen struct {
	ID       string      `json:"id"`
	Kind     string      `json:"kind"`
	Name     string      `json:"name"`
	Model    string      `json:"model,omitempty"`
	Own      *Display    `json:"own,omitempty"` // wgrany opis ekranu; zastępuje model z listy
	Grid     string      `json:"grid,omitempty"`
	Turn     int         `json:"turn,omitempty"`  // obrót ekranu na GPIO: 0, 90, 180 albo 270
	Touch    *[6]float64 `json:"touch,omitempty"` // z ustawiania dotyku
	Swap     bool        `json:"flip,omitempty"`  // zamień czerwony z niebieskim; „swap” sprzed wersji 2.8 poprawiało złą kolejność, której już nie ma
	Negative bool        `json:"negative,omitempty"`
	Seen     bool        `json:"seen,omitempty"` // użytkownik potwierdził, że coś na nim widać
	Was      *Screen     `json:"was,omitempty"`  // poprzedni, działający ekran; wróci, gdy nikt nie potwierdzi, że na nowym coś widać
	Logo     string      `json:"logo,omitempty"` // skrót własnego obrazu startowego na GPIO; "" = KlikarOS
	Locked   bool        `json:"locked,omitempty"`
	Panel    Panel       `json:"panel"`
	Layout   Layout      `json:"layout"` // bez scen, bo te są wspólne
}

func (s *Screen) Shape() Shape {
	switch s.Kind {
	case AKP03:
		return Main
	case AKP153:
		return Shape{Cols: 5, Rows: 3, Side: 3}
	}
	sh := Shape{Cols: 4, Rows: 3, Touch: true, Rounds: Models[s.Model]}
	if s.Own != nil {
		sh.Rounds = len(s.Own.Pins.Buttons)
	}
	if c, r, ok := strings.Cut(s.Grid, "x"); ok {
		sh.Cols, _ = strconv.Atoi(c)
		sh.Rows, _ = strconv.Atoi(r)
	}
	if s.Turn%180 != 0 { // ekran stoi, więc klawiszy jest więcej w pionie
		sh.Cols, sh.Rows = 3, max(sh.Cols, 3) // komunikaty potrzebują trzech kolumn
	}
	return sh
}

// Choose zmienia model ekranu na GPIO: na ten z listy albo na wgrany opis. Działający ekran zapamiętuje w Was.
func (s *Screen) Choose(model string, own *Display) {
	if s.Seen && s.Was == nil {
		was := *s
		s.Was = &was
	}
	if own != nil {
		model = own.spare()
	}
	s.Model, s.Own, s.Touch, s.Seen = model, own, nil, false
	s.Swap, s.Negative = false, false
}

// Label to nazwa modelu do dziennika.
func (s *Screen) Label() string {
	if s.Own != nil {
		return s.Own.Name
	}
	return s.Model
}

// spare to model zapisywany obok wgranego opisu, żeby starsza wersja systemu, która opisów nie zna, przyjęła ustawienia.
// Taka wersja włączy jego wyjścia, więc nie mogą trafić na przyciski ani dotyk tego ekranu.
func (d *Display) spare() string {
	for _, n := range append([]int{d.Pins.Touch}, d.Pins.Buttons...) {
		if n == 24 || n == 25 { // DC i RESET modelu ws35a; ws32b ma je na 22 i 27
			return "ws32b"
		}
	}
	return "ws35a"
}

// Revert przywraca poprzedni ekran. Układ zostaje, chyba że tamten ekran ma inny kształt.
func (s *Screen) Revert() {
	w := s.Was
	if w == nil {
		return
	}
	now := s.Shape()
	s.Model, s.Own, s.Touch, s.Turn, s.Swap, s.Negative, s.Seen, s.Was = w.Model, w.Own, w.Touch, w.Turn, w.Swap, w.Negative, true, nil
	if s.Shape() != now {
		s.Grid, s.Layout = w.Grid, w.Layout
	}
}

func (s *Screen) validate() error {
	ok := s.ID != "" && (s.Kind == AKP03 || s.Kind == AKP153 || s.Kind == GPIO)
	if s.Kind == GPIO {
		_, known := Models[s.Model]
		grid := s.Grid == ""
		for _, g := range Grids {
			grid = grid || g == s.Grid
		}
		ok = ok && known && grid && s.Turn >= 0 && s.Turn < 360 && s.Turn%90 == 0
	}
	if !ok {
		return errors.New(lang.T("nie ma takiego ekranu"))
	}
	if s.Own != nil {
		if err := s.Own.Validate(); err != nil {
			return err
		}
	}
	if s.Was != nil {
		if s.Was.Was = nil; s.Was.validate() != nil {
			s.Was = nil
		}
	}
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" || len([]rune(s.Name)) > 40 {
		return errors.New(lang.T("ekran musi mieć nazwę, najwyżej 40 znaków"))
	}
	s.Layout.Scenes = nil
	return s.Layout.Check(s.Shape())
}

// Part to ustawienia jednego ekranu.
type Part struct {
	Layout *Layout
	Panel  *Panel
	Locked *bool
	Shape  Shape
	Name   string
	Screen *Screen // nil dla panelu AKP03E z góry ustawień
}

// Of zwraca ustawienia ekranu, a pusty identyfikator oznacza ten z samej góry.
func (c *Config) Of(id string) (Part, bool) {
	if id == "" {
		return Part{&c.Layout, &c.Panel, &c.Locked, Main, "AKP03E", nil}, true
	}
	for i := range c.Screens {
		if s := &c.Screens[i]; s.ID == id {
			return Part{&s.Layout, &s.Panel, &s.Locked, s.Shape(), s.Name, s}, true
		}
	}
	return Part{}, false
}

// Validate sprawdza całe ustawienia przed zapisem.
func (c *Config) Validate() error {
	if err := c.Layout.Check(Main); err != nil {
		return err
	}
	if err := CheckRules(c.Rules); err != nil {
		return err
	}
	if len(c.Screens) > 8 {
		return errors.New(lang.T("za dużo ekranów"))
	}
	seen, gpio := map[string]bool{}, false
	for i := range c.Screens {
		s := &c.Screens[i]
		s.Panel.NightFrom, s.Panel.NightTo = c.Panel.NightFrom, c.Panel.NightTo
		if err := s.validate(); err != nil {
			return err
		}
		if seen[s.ID] {
			return fmt.Errorf(lang.T("ekran %q występuje dwa razy"), s.Name)
		}
		if s.Kind == GPIO && gpio {
			return errors.New(lang.T("na złączu GPIO mieści się jeden ekran"))
		}
		seen[s.ID], gpio = true, gpio || s.Kind == GPIO
	}
	return nil
}

// Used mówi, że na którejś stronie coś już jest.
func (l *Layout) Used() bool {
	for _, p := range l.Pages {
		if p.View != "" {
			return true
		}
		for _, k := range p.Keys {
			if k != nil {
				return true
			}
		}
	}
	return false
}

// NewLayout to układ dla świeżo podłączonego ekranu.
func NewLayout(s Shape) Layout {
	l := Default().Layout
	l.Pages[0].Keys = make([]*Key, s.Keys())
	if s.Rounds == 0 {
		l.Rounds = [Rounds]*Control{}
	}
	if s.Knobs == 0 {
		l.Knobs = [Knobs]*Control{}
	}
	l.Saver = DefaultSaver().moved(Main, s)
	if s.Side > 0 {
		l.Pages[0].aside(s)
	}
	return l
}

// aside kładzie na małych ekranikach godzinę, datę i pogodę.
func (p *Page) aside(s Shape) {
	none := ""
	for i, k := range []*Key{{Entity: "core:clock", Name: lang.T("Zegar"), Icon: "clock"}, {Entity: "core:date", Name: lang.T("Data"), Icon: "calendar"}, {Entity: "weather:sky", Name: lang.T("Niebo teraz"), Icon: "cloud", Label: &none}} {
		if i < s.Side {
			p.Keys[s.Main()+i] = k
		}
	}
}

// moved przenosi wygaszacz na ekran o innym kształcie. Blok 3 × 2 zostaje blokiem, a reszta trafia na wolne miejsca po kolei.
func (p *Page) moved(from, to Shape) *Page {
	out := *p
	out.Keys = make([]*Key, to.Keys())
	block := map[int]int{}
	for i := range Keys {
		block[from.Near(i)] = to.Near(i)
	}
	taken := map[int]bool{}
	for _, at := range block {
		taken[at] = true
	}
	free := 0
	for i, k := range p.Keys {
		if i >= from.Main() {
			if n := i - from.Main(); n < to.Side {
				out.Keys[to.Main()+n] = k
			}
			continue
		}
		at, ok := block[i]
		if !ok {
			for taken[free] {
				free++
			}
			at = free
			free++
		}
		if at < to.Main() {
			out.Keys[at] = k
		}
	}
	return &out
}

// Ways dokłada klawisze zmiany stron tam, skąd nie ma przejścia dalej, gdy ekran ma same klawisze. Zajętych nie rusza.
func (l *Layout) Ways(s Shape) {
	if s.Rounds > 0 || s.Knobs > 0 || s.Touch {
		return
	}
	subs, tops := map[string]bool{}, 0
	for _, p := range l.Pages {
		if subs[p.Parent] = true; p.Parent == "" {
			tops++
		}
	}
	for n := range l.Pages {
		p := &l.Pages[n]
		has := func(do string) bool {
			return slices.ContainsFunc(p.Keys, func(k *Key) bool {
				return k != nil && k.Press != nil && k.Press.Entity == "core:nav" && k.Press.Do == do
			})
		}
		add := func(at int, icon, do string) {
			if has(do) {
				return
			}
			for i := s.Main() - 1; p.Keys[at] != nil; i-- {
				if i < 0 {
					return // nie ma miejsca
				}
				if p.Keys[i] == nil {
					at = i
				}
			}
			p.Keys[at] = &Key{Entity: "core:nav", Name: lang.T("Zmiana strony"), Icon: icon, Press: &Action{Entity: "core:nav", Do: do}}
		}
		switch {
		case p.Parent != "":
			add(s.Back(), "prev", "up")
			add(s.Next(), "next", "subnext")
			continue
		case tops > 1 && !has("prev") && !has("next"):
			add(s.Back(), "prev", "prev")
			add(s.Next(), "next", "next")
		}
		if subs[p.ID] {
			add(s.Next(), "playlist", "subnext")
		}
	}
}

// turners kładzie w dolnych rogach klawisze zmiany stron, a to, co tam było, przesuwa na wolne miejsca.
func (p *Page) turners(s Shape) {
	for at, do := range map[int]string{s.Back(): "prev", s.Next(): "next"} {
		k := &Key{Entity: "core:nav", Name: lang.T("Zmiana strony"), Icon: do, Press: &Action{Entity: "core:nav", Do: do}}
		if was := p.Keys[at]; was != nil {
			free := -1
			for i := range s.Main() {
				if p.Keys[i] == nil && i != s.Back() && i != s.Next() {
					free = i
					break
				}
			}
			if free < 0 {
				continue
			}
			p.Keys[free] = was
		}
		p.Keys[at] = k
	}
}

// Adapt układa strony na ekranie o innym kształcie. Co się nie mieści, trafia na podstrony.
func (l Layout) Adapt(from, to Shape) Layout {
	out := NewLayout(to)
	out.Pages, out.Scenes = nil, nil
	if from.Rounds > 0 && to.Rounds > 0 {
		out.Rounds = l.Rounds
	}
	if from.Knobs > 0 && to.Knobs > 0 {
		out.Knobs = l.Knobs
	}
	if l.Saver != nil {
		if from == to {
			out.Saver = l.Saver
		} else {
			out.Saver = l.Saver.moved(from, to)
		}
	}
	for n, p := range l.Pages {
		if from == to {
			out.Pages = append(out.Pages, p)
			continue
		}
		page := p
		page.Keys = make([]*Key, to.Keys())
		if to.Rounds == 0 {
			page.Rounds = [Rounds]*Control{}
		}
		if to.Knobs == 0 {
			page.Knobs = [Knobs]*Control{}
		}
		at := func(i int) *Key {
			if i < len(p.Keys) {
				return p.Keys[i]
			}
			return nil
		}
		for i := range min(from.Side, to.Side) {
			page.Keys[to.Main()+i] = at(from.Main() + i)
		}
		if n == 0 && from.Side == 0 && to.Side > 0 {
			page.aside(to)
		}
		fits := true
		for i := range from.Main() {
			fits = fits && (at(i) == nil || i%from.Cols < to.Cols && i/from.Cols < to.Rows)
		}
		if fits { // wszystko zostaje na swoich miejscach
			for i := range from.Main() {
				if k := at(i); k != nil {
					page.Keys[i/from.Cols*to.Cols+i%from.Cols] = k
				}
			}
			out.Pages = append(out.Pages, page)
			continue
		}
		var list []*Key
		for i := range from.Main() {
			if k := at(i); k != nil {
				list = append(list, k)
			}
		}
		for part := 1; ; part++ {
			list = list[copy(page.Keys[:to.Main()], list):]
			out.Pages = append(out.Pages, page)
			if len(list) == 0 {
				break
			}
			page = Page{ID: NewID(), Name: fmt.Sprintf("%s %d", p.Name, part+1), Parent: p.ID, Keys: make([]*Key, to.Keys())}
			if p.Parent != "" {
				page.Parent = p.Parent
			}
		}
	}
	if to.Rounds == 0 && to.Knobs == 0 && !to.Touch && from.Main() < to.Main() && len(out.Pages) > 1 {
		for i := range out.Pages { // tu strony zmienia się tylko klawiszami
			out.Pages[i].turners(to)
		}
	}
	return out
}
