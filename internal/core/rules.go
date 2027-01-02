package core

import (
	"cmp"
	"log"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/render"
)

// Reguły: gdy z urządzeniem coś się stanie, panel o tym powie i wykona polecenia. Liczy się tylko zmiana, więc to,
// co zastało uruchomienie panelu albo modułu, niczego nie wywołuje.

const (
	settle    = 30 * time.Second // moduł po starcie dopiero dowiaduje się, jak jest naprawdę
	calmDown  = 10 * time.Minute // po takim czasie poza progiem reguła znów czeka, nawet gdy odczyt stoi tuż obok
	rulesTime = 10 * time.Minute // najwyżej rulesMax uruchomień jednej reguły w tym czasie
	rulesMax  = 10
)

// rule to reguła i to, co o niej wiadomo.
type rule struct {
	config.Rule
	value    float64
	known    bool // warunek był już sprawdzony
	armed    bool // warunek nie był spełniony, więc spełnienie coś znaczy
	met      bool
	since    time.Time // od kiedy met się nie zmienia
	fired    []time.Time
	err      string
	key      string // które to zdarzenie, gdy moduł je numeruje
	blinking bool   // to ta reguła zaczęła migać klawiszem
}

// RuleInfo to ostatnie uruchomienie reguły, dla konfiguratora.
type RuleInfo struct {
	At  int64  `json:"at,omitempty"`
	Err string `json:"err,omitempty"`
}

// setRules wczytuje reguły i zostawia stan tych, których warunek się nie zmienił; wymaga trzymania mu.
func (e *Engine) setRules(list []config.Rule, joined bool) {
	old := e.rules
	e.rules = nil
	if joined { // moduły i reguły działają na panelu głównym
		e.dropRings(func(*ring) bool { return true })
		return
	}
	e.dropRings(func(x *ring) bool { // zmieniona albo usunięta reguła milknie
		i := slices.IndexFunc(list, func(r config.Rule) bool { return r.ID == x.rule })
		was := slices.IndexFunc(old, func(r *rule) bool { return r.ID == x.rule })
		return x.rule != "" && (i < 0 || was < 0 || !reflect.DeepEqual(list[i], old[was].Rule))
	})
	for _, r := range list {
		x := &rule{Rule: r}
		for _, o := range old {
			if o.ID == r.ID {
				if o.When == r.When && o.Off == r.Off {
					*x = *o
				}
				x.Rule, x.fired, x.err = r, o.fired, o.err
			}
		}
		x.value, _ = config.Number(r.When.Value)
		e.rules = append(e.rules, x)
	}
}

// watch sprawdza reguły dotyczące modułu, a z pustą nazwą wszystkie; wymaga trzymania mu.
func (e *Engine) watch(module string) {
	now := time.Now()
	for _, r := range e.rules {
		of, _, _ := strings.Cut(r.When.Entity, ":")
		if r.Off || module != "" && of != module {
			continue
		}
		x, ok := e.entity(r.When.Entity)
		if !ok {
			x.State = "offline"
		}
		met, known := r.test(x, ok)
		if !known { // brak łączności niczego nie zmienia, ale czas trwania liczy się potem od nowa
			r.since, r.known = now, r.known && ok // urządzenie, którego nie było, zaczyna od nowa
			continue
		}
		if !r.known || met != r.met {
			r.since = now
		}
		if !r.known || now.Sub(e.born[of]) < settle {
			r.armed = !met
		}
		if met {
			if k := r.key; r.mark(x) && r.known && r.met && now.Sub(e.born[of]) >= settle && k != r.key {
				r.armed, r.since = true, now
			}
		}
		r.known, r.met = true, met
		if !met {
			if r.past(x, now) {
				e.stopRing(r.ID)
			}
			if r.blinking && r.past(x, now) { // miga dalej, jeśli zaczęła to inna reguła albo użytkownik
				r.blinking = false
				if e.blinks[r.When.Entity] && !slices.ContainsFunc(e.rules, func(y *rule) bool { return y.blinking && y.When.Entity == r.When.Entity }) {
					e.calm(r.When.Entity)
				}
			}
			r.armed = r.armed || r.past(x, now)
			continue
		}
		if r.armed && now.Sub(r.since) >= time.Duration(r.When.Minutes)*time.Minute {
			r.armed = false
			e.fire(r, x, now)
		}
	}
}

// test mówi, czy warunek jest teraz spełniony i czy w ogóle to wiadomo.
func (r *rule) test(x Entity, there bool) (met, known bool) {
	gone := x.State == "offline"
	if r.When.Is == "offline" {
		return gone, there
	}
	if gone {
		return false, false
	}
	switch is := r.When.Is; is {
	case "on":
		return x.State == "on", true
	case "off":
		return x.State == "off", true
	case "above", "below":
		v, ok := reading(x)
		return ok && (is == "above" && v > r.value || is == "below" && v < r.value), ok
	case "text":
		return strings.Contains(strings.ToLower(strings.Join([]string{x.Big, x.Label, x.Status}, "\n")), strings.ToLower(r.When.Value)), true
	default:
		for _, w := range x.When {
			if "@"+w.ID == is {
				return w.On, true
			}
		}
	}
	return false, false
}

// mark zapamiętuje numer trwającego zdarzenia.
func (r *rule) mark(x Entity) bool {
	for _, w := range x.When {
		if "@"+w.ID == r.When.Is {
			r.key = w.Key
			return true
		}
	}
	return false
}

// past mówi, że warunek naprawdę przestał być spełniony, a odczyt nie waha się wokół progu.
func (r *rule) past(x Entity, now time.Time) bool {
	gap := max(r.value, -r.value) * 0.03
	v, _ := reading(x)
	switch r.When.Is {
	case "above":
		return v < r.value-gap || now.Sub(r.since) > calmDown
	case "below":
		return v > r.value+gap || now.Sub(r.since) > calmDown
	}
	return true
}

var numberRE = regexp.MustCompile(`^[^\d:-]*(-?\d+(?:[.,]\d+)?)[^\d:]*$`)

// reading to liczba pokazana na klawiszu, np. 21,5 z „21,5°”. Godziny i zakresy liczbami nie są.
func reading(x Entity) (float64, bool) {
	s := strings.NewReplacer("−", "-", "\u00a0", "", "\u202f", "", " ", "").Replace(x.Big)
	m := numberRE.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	v, err := config.Number(m[1])
	return v, err == nil
}

// fire uruchamia regułę; wymaga trzymania mu.
func (e *Engine) fire(r *rule, x Entity, now time.Time) {
	r.fired = slices.DeleteFunc(r.fired, func(t time.Time) bool { return now.Sub(t) > rulesTime })
	if len(r.fired) >= rulesMax { // np. dwie reguły, które włączają i wyłączają to samo
		if s := lang.T("uruchamiała się zbyt często, więc na chwilę została wstrzymana"); r.err != s {
			r.err = s
			log.Printf(lang.T("reguła %s: %s"), cmp.Or(r.Name, x.Name), s)
		}
		return
	}
	r.fired, r.err, r.blinking = append(r.fired, now), "", r.Blink
	e.stopRing(r.ID)
	if a := r.alert(x); a.Sound != "" {
		e.startRing(a, r.ID, now)
	}
	do := r.Rule
	go func() { e.fault(do.ID, e.RunRule(do)) }()
}

// fault zapamiętuje, co się nie udało regule.
func (e *Engine) fault(id string, err error) {
	if err == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, y := range e.rules {
		if y.ID == id {
			y.err = err.Error()
		}
	}
	e.touch()
}

// alert to komunikat reguły dotyczącej urządzenia x.
func (r *rule) alert(x Entity) Alert {
	a := Alert{Icon: x.Icon, Sound: r.Sound, Again: r.Again, Night: r.Night}
	if r.Alert {
		a.Big, a.Text = x.Big, cmp.Or(r.Text, r.Name, x.Name)
	}
	if r.Blink {
		a.Blink = r.When.Entity
	}
	return a
}

// RunRule robi to, co reguła każe, bez sprawdzania warunku.
func (e *Engine) RunRule(r config.Rule) error {
	e.mu.Lock()
	x, _ := e.entity(r.When.Entity)
	e.mu.Unlock()
	log.Printf(lang.T("reguła %s: %s"), cmp.Or(r.Name, x.Name), lang.T("uruchomiona"))
	a := (&rule{Rule: r}).alert(x)
	e.announce(a)
	steps := slices.Clone(r.Steps)
	if e.plays(a) {
		steps = append(steps, config.Action{Entity: r.Sound, Do: "chime"})
	}
	err := e.all(steps, 1)
	if err != nil {
		log.Printf(lang.T("reguła %s: %v"), cmp.Or(r.Name, x.Name), err)
	}
	return err
}

// Rules podaje ostatnie uruchomienia reguł.
func (e *Engine) Rules() map[string]RuleInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]RuleInfo{}
	for _, r := range e.rules {
		i := RuleInfo{Err: r.err}
		if n := len(r.fired); n > 0 {
			i.At = r.fired[n-1].UnixMilli()
		}
		out[r.ID] = i
	}
	return out
}

// ---- migające klawisze ----

// startBlink zaczyna migać klawiszem urządzenia na wszystkich ekranach.
func (e *Engine) startBlink(entity string) {
	for _, x := range append(e.others(), e) {
		x.mu.Lock()
		x.blinks[entity] = true
		x.touch()
		x.mu.Unlock()
	}
}

// Calm kończy miganie klawisza na wszystkich ekranach tego panelu.
func (e *Engine) Calm(entity string) {
	for _, x := range append(e.others(), e) {
		x.mu.Lock()
		if x.blinks[entity] {
			delete(x.blinks, entity)
			x.touch()
		}
		x.mu.Unlock()
	}
}

// calm kończy miganie tu i na wszystkich pozostałych panelach; wymaga trzymania mu.
func (e *Engine) calm(entity string) {
	top := e
	if e.parent != nil {
		top = e.parent
	}
	delete(e.blinks, entity)
	e.touch()
	go func() {
		top.Calm(entity)
		if top.Seen != nil {
			top.Seen(entity)
		}
	}()
}

// alertSeen: kto zamknął komunikat, ten już wie, więc klawisz nie musi migać; wymaga trzymania mu.
func (e *Engine) alertSeen() {
	if e.alertOf != "" && e.blinks[e.alertOf] {
		e.calm(e.alertOf)
	}
	e.alertOf = ""
}

// pageBlinks mówi, które klawisze bieżącej strony migają; wymaga trzymania mu.
func (e *Engine) pageBlinks() map[int]string {
	out := map[int]string{}
	if len(e.blinks) == 0 {
		return out
	}
	for i := range e.shape.Keys() {
		if k := e.keyAt(i); k != nil && e.blinks[k.Entity] {
			out[i] = k.Entity
		}
	}
	return out
}

// saverBlinks robi to samo na wygaszaczu. Urządzenie, którego tam nie ma, zajmuje na ten czas pierwsze miejsce.
func (e *Engine) saverBlinks() map[int]string {
	out := map[int]string{}
	if len(e.blinks) == 0 {
		return out
	}
	if _, big := e.poster(); !big {
		for i, k := range e.layout.Saver.Keys {
			if k != nil && i < e.shape.Keys() && e.blinks[k.Entity] {
				out[i] = k.Entity
			}
		}
	}
	if len(out) == 0 {
		ids := []string{}
		for id := range e.blinks {
			ids = append(ids, id)
		}
		out[0] = slices.Min(ids)
	}
	return out
}

// blink rysuje migające klawisze: sekundę zwykły wygląd, sekundę bursztynowy; wymaga trzymania mu.
func (e *Engine) blink(l []render.Look, now time.Time, at map[int]string) {
	for i, id := range at {
		if e.saver {
			x, ok := e.entity(id)
			if !ok {
				continue
			}
			l[i] = e.resolve(&config.Key{Entity: id, Name: x.Name, Icon: x.Icon}, "")
		}
		if now.Second()%2 == 0 {
			l[i].Bg, l[i].Fg, l[i].Tint = "#FFB020", "#1A1300", ""
			if l[i].Full { // obrazek zasłoniłby bursztynowe tło
				l[i].Icon, l[i].Full, l[i].Mark = cmp.Or(e.entities[id].Icon, "bell"), false, false
			}
		}
	}
}

// noticed uspokaja migający klawisz pod tym numerem; wymaga trzymania mu.
func (e *Engine) noticed(i int) bool {
	if len(e.blinks) == 0 || e.asleep || e.edit != nil || e.calib != nil || e.dial != nil || e.control != nil || e.unlocking != nil || e.overlay != nil {
		return false
	}
	at := e.pageBlinks()
	if e.saver {
		at = e.saverBlinks()
	}
	id := at[i]
	if id != "" {
		e.calm(id)
	}
	return id != ""
}
