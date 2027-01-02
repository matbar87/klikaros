package core

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// ruled ustawia reguły i udaje, że moduł m działa już dawno.
func ruled(t *testing.T, e *Engine, rules ...config.Rule) {
	t.Helper()
	if err := e.Cfg.Update(func(c *config.Config) error { c.Rules = rules; return config.CheckRules(c.Rules) }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	e.age(time.Hour)
	e.beat()
}

func (e *Engine) age(d time.Duration) { e.mu.Lock(); e.born["m"] = time.Now().Add(-d); e.mu.Unlock() }
func (e *Engine) beat()               { e.mu.Lock(); e.watch(""); e.mu.Unlock() }

// back cofa początek obecnego stanu warunków.
func (e *Engine) back(d time.Duration) {
	e.mu.Lock()
	for _, r := range e.rules {
		r.since = r.since.Add(-d)
	}
	e.mu.Unlock()
	e.beat()
}

func (e *Engine) say(x ...Entity) { e.SetEntities("m", x) }

func quiet(t *testing.T, m *module) {
	t.Helper()
	time.Sleep(40 * time.Millisecond)
	if got := m.take(); len(got) > 0 {
		t.Errorf("niepotrzebne polecenia: %q", got)
	}
}

func step(do string) []config.Action { return []config.Action{{Entity: "m:lampa", Do: do}} }

func TestRuleChange(t *testing.T) {
	e, m, _ := setup(t, true)
	door := func(s string) Entity { return Entity{ID: "drzwi", Name: "Drzwi", State: s} }
	e.say(door("on"))
	ruled(t, e, config.Rule{ID: "a", When: config.When{Entity: "m:drzwi", Is: "on"}, Steps: step("otwarte")},
		config.Rule{ID: "b", Off: true, When: config.When{Entity: "m:drzwi", Is: "off"}, Steps: step("wylaczona")},
		config.Rule{ID: "c", When: config.When{Entity: "m:drzwi", Is: "offline"}, Steps: step("zniknely")})
	quiet(t, m) // stan zastany przy starcie nic nie znaczy
	e.say(door("off"))
	quiet(t, m)
	e.say(door("on"))
	expect(t, m, "lampa otwarte")
	e.say(door("on"))
	quiet(t, m)
	e.say(door("offline"))
	expect(t, m, "lampa zniknely")
	e.say(door("on")) // powrót łączności z tym samym stanem to nie zmiana
	quiet(t, m)
	e.say(door("off"))
	e.say(door("offline"))
	expect(t, m, "lampa zniknely")
	e.say(door("on")) // ale zmiana w czasie przerwy już tak
	expect(t, m, "lampa otwarte")
	if i := e.Rules()["a"]; i.At == 0 || i.Err != "" || e.Rules()["b"].At != 0 {
		t.Errorf("%+v", e.Rules())
	}

	// Moduł dopiero wystartował: to, co zgłasza na początku, jest tylko punktem wyjścia.
	e.say(door("off"))
	e.age(time.Second)
	e.say(door("on"))
	quiet(t, m)
	e.age(time.Hour)
	e.say(door("off"))
	e.say(door("on"))
	expect(t, m, "lampa otwarte")
}

func TestRuleNumber(t *testing.T) {
	e, m, _ := setup(t, true)
	temp := func(s string) Entity { return Entity{ID: "temp", Name: "Teo", State: "info", Big: s} }
	e.say(temp("21,5°"))
	ruled(t, e, config.Rule{ID: "a", When: config.When{Entity: "m:temp", Is: "below", Value: "19,5"}, Steps: step("zimno")},
		config.Rule{ID: "b", When: config.When{Entity: "m:temp", Is: "above", Value: "25", Minutes: 10}, Steps: step("goraco")})
	e.say(temp("19,4°"))
	expect(t, m, "lampa zimno")
	for _, s := range []string{"19,6°", "19,4°", "19,5°", "19,3°"} { // wahanie wokół progu
		e.say(temp(s))
	}
	quiet(t, m)
	e.say(temp("20,5°"))
	e.say(temp("−3°"))
	expect(t, m, "lampa zimno")
	e.say(temp("19,6°"))
	e.back(calmDown + time.Minute) // długo tuż nad progiem
	e.say(temp("19,4°"))
	expect(t, m, "lampa zimno")
	e.say(temp("26°"))
	e.back(9 * time.Minute)
	quiet(t, m)
	e.say(temp("24°")) // za krótko
	e.say(temp("26°"))
	e.back(9 * time.Minute)
	quiet(t, m)
	e.back(time.Minute)
	expect(t, m, "lampa goraco")
	e.back(time.Hour)
	quiet(t, m)
	e.say(temp("–")) // brak odczytu niczego nie zmienia
	e.say(temp("26°"))
	e.back(time.Hour)
	quiet(t, m)
	for s, want := range map[string]float64{"21,5°": 21.5, "−4°": -4, "1 013 hPa": 1013, "45%": 45, "230 V": 230, "4,25": 4.25} {
		if v, ok := reading(Entity{Big: s}); !ok || v != want {
			t.Errorf("%s: %v %v", s, v, ok)
		}
	}
	for _, s := range []string{"", "12:30", "2/3", "21–23", "Jutro"} {
		if v, ok := reading(Entity{Big: s}); ok {
			t.Errorf("%s to nie liczba, a wyszło %v", s, v)
		}
	}
}

func TestRuleEvents(t *testing.T) {
	e, m, _ := setup(t, true)
	wash := func(done bool, status string) Entity {
		return Entity{ID: "pralka", Name: "Pralka", Icon: "washer", State: "info", Status: status, When: []When{{ID: "done", Label: "Skończy", On: done}}}
	}
	e.say(wash(false, "Pierze"))
	ruled(t, e, config.Rule{ID: "a", When: config.When{Entity: "m:pralka", Is: "@done"}, Blink: true, Alert: true, Text: "Pranie gotowe", Sound: "m:glosnik", Night: true, Steps: []config.Action{}},
		config.Rule{ID: "b", When: config.When{Entity: "m:pralka", Is: "text", Value: "wiruje"}, Steps: step("wir")},
		config.Rule{ID: "c", When: config.When{Entity: "m:pralka", Is: "@nieznane"}, Steps: step("zle")})
	e.say(wash(false, "Wiruje 800"))
	expect(t, m, "lampa wir")
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[0].Keys[2] = &config.Key{Entity: "m:pralka", Press: &config.Action{Entity: "m:pralka", Do: "refresh"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	e.say(wash(true, "Gotowe"))
	expect(t, m, "glosnik chime")
	until(t, "komunikat", func() bool { return strings.Contains(looks(e), "Pranie") })
	e.press(panel.Key, 0, 0) // zamyka komunikat, a skoro ktoś go widział, klawisz nie miga
	until(t, "koniec migania", func() bool { e.mu.Lock(); defer e.mu.Unlock(); return len(e.blinks) == 0 && e.alert == nil })
	quiet(t, m)

	// Samo miganie: klawisz jest na zmianę zwykły i bursztynowy, a naciśnięcie tylko go uspokaja.
	r := e.Cfg.Get().Rules
	r[0].Alert, r[0].Sound = false, ""
	ruled(t, e, r...)
	e.say(wash(false, "Pierze"))
	e.say(wash(true, "Gotowe"))
	until(t, "miganie", func() bool { return e.View().Looks[2].Bg == "#FFB020" })
	until(t, "zwykły wygląd", func() bool { return e.View().Looks[2].Bg != "#FFB020" })
	e.press(panel.Key, 2, 0)
	quiet(t, m)
	e.press(panel.Key, 2, 0)
	expect(t, m, "pralka refresh")

	// Na wygaszaczu miga klawisz tego urządzenia, nawet gdy na co dzień go tam nie ma.
	e.say(wash(false, "Pierze"))
	e.say(wash(true, "Gotowe"))
	e.mu.Lock()
	e.saver = true
	e.touch()
	e.mu.Unlock()
	until(t, "miganie na wygaszaczu", func() bool { return e.View().Looks[0].Bg == "#FFB020" && e.View().Looks[0].Icon == "washer" })
	e.press(panel.Key, 0, 0)
	until(t, "spokój na wygaszaczu", func() bool { e.mu.Lock(); defer e.mu.Unlock(); return len(e.blinks) == 0 })
	quiet(t, m)

	// Gdy zdarzenie się skończy, np. ktoś wyjmie pranie, klawisz sam przestaje migać.
	e.say(wash(false, "Pierze"))
	e.say(wash(true, "Gotowe"))
	until(t, "miganie", func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.blinks["m:pralka"] })
	e.say(wash(false, "Wyłączona"))
	until(t, "spokój po wyjęciu", func() bool { e.mu.Lock(); defer e.mu.Unlock(); return len(e.blinks) == 0 })
}

func looks(e *Engine) string {
	s := ""
	for _, l := range e.View().Looks {
		s += l.Text + " " + l.Big + " " + l.Label + "\n"
	}
	return s
}

func TestRuleLoop(t *testing.T) {
	e, m, _ := setup(t, true)
	x := Entity{ID: "x", State: "off"}
	e.say(x)
	ruled(t, e, config.Rule{ID: "a", When: config.When{Entity: "m:x", Is: "on"}, Steps: step("raz")})
	for range 30 {
		x.State = "on"
		e.say(x)
		x.State = "off"
		e.say(x)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(m.take()); n != rulesMax {
		t.Errorf("uruchomień: %d", n)
	}
	if i := e.Rules()["a"]; !strings.Contains(i.Err, "zbyt często") {
		t.Errorf("%+v", i)
	}
	// Nieudane polecenie zostaje opisane przy regule.
	ruled(t, e, config.Rule{ID: "b", When: config.When{Entity: "m:x", Is: "on"}, Steps: step("zle")})
	x.State = "on"
	e.say(x)
	until(t, "błąd reguły", func() bool { return strings.Contains(e.Rules()["b"].Err, "nie da się") })
	// Panel dołączony do innego reguł nie uruchamia.
	if err := e.Cfg.Update(func(c *config.Config) error { c.Home.Main = &config.Link{}; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	if len(e.Rules()) != 0 {
		t.Error("reguły należą do panelu głównego")
	}
}

// Lista do odhaczania: jej klawisz pokazuje pozycje, a przytrzymana pozycja otwiera całą listę.
func TestChecklist(t *testing.T) {
	e, m, _ := setup(t, true)
	item := func(id, name, state string) Entity {
		return Entity{ID: id, Of: "all", Part: name, Name: name, Kind: "check", Icon: "pill", State: state, Actions: []Choice{{ID: "toggle"}, {ID: "done"}}}
	}
	e.say(Entity{ID: "all", Name: "Zadania", Kind: "checklist", State: "info", Big: "1/2", Actions: []Choice{{ID: "clear"}}, Checks: []Check{{"a", "Leki", false}}}, item("a", "Leki", "info"), item("b", "Pies", "on"))
	e.mu.Lock()
	x := e.entities["m:all"]
	e.mu.Unlock()
	if a := x.own(); a == nil || a.Do != "@panel" {
		t.Fatalf("naciśnięcie listy: %+v", a)
	}
	for _, id := range []string{"m:all", "m:a"} {
		if err := e.Do(config.Action{Entity: id, Do: "@panel"}); err != nil {
			t.Fatal(err)
		}
		l := e.View().Looks
		i := slices.IndexFunc(l, func(k render.Look) bool { return k.Label == "Leki" })
		if i < 0 || !strings.Contains(looks(e), "Pies") {
			t.Fatalf("%s: %s", id, looks(e))
		}
		e.press(panel.Key, i, 0)
		expect(t, m, "a toggle")
		e.press(panel.Key, 3, 0)
	}
	e.say(Entity{ID: "all", Name: "Zakupy", Kind: "checklist", State: "info", Actions: []Choice{{ID: "clear"}}})
	e.mu.Lock()
	x = e.entities["m:all"]
	e.mu.Unlock()
	if a := x.own(); a != nil {
		t.Errorf("pusta lista ma przy naciśnięciu %+v", a)
	}
}

// Dwie reguły pilnują tej samej pralki: niespełniona nie gasi migania, które zaczęła druga.
func TestRuleBlinks(t *testing.T) {
	e, _, _ := setup(t, true)
	wash := func(done, bad bool) Entity {
		return Entity{ID: "pralka", Name: "Pralka", State: "info", When: []When{{ID: "done", On: done}, {ID: "bad", On: bad}}}
	}
	on := func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.blinks["m:pralka"] }
	e.say(wash(false, false))
	ruled(t, e, config.Rule{ID: "a", When: config.When{Entity: "m:pralka", Is: "@done"}, Blink: true}, config.Rule{ID: "b", When: config.When{Entity: "m:pralka", Is: "@bad"}, Blink: true})
	e.say(wash(true, false))
	until(t, "miganie", on)
	e.beat()
	e.beat()
	if !on() {
		t.Error("druga reguła zgasiła miganie")
	}
	e.say(wash(true, true))
	time.Sleep(20 * time.Millisecond)
	e.say(wash(false, true))
	if time.Sleep(20 * time.Millisecond); !on() {
		t.Error("błąd nadal trwa, więc klawisz ma migać")
	}
	e.say(wash(false, false))
	until(t, "spokój", func() bool { return !on() })
	// Urządzenie usunięte i dodane od nowa to nowy stan zastany, a nie zdarzenie.
	e.say()
	e.say(wash(true, false))
	if time.Sleep(20 * time.Millisecond); on() {
		t.Error("nowe urządzenie uruchomiło regułę")
	}
}

// Klawisz playlisty pokazuje jej okładkę, a lista urządzeń nie pobiera wszystkich naraz.
func TestKeyArt(t *testing.T) {
	e, _, _ := setup(t, true)
	asked := 0
	e.Picture = func(_, url string) string { asked++; return "a:" + url }
	e.say(Entity{ID: "pl", Name: "Do gotowania", Kind: "button", Icon: "playlist", State: "info", Art: "okladka"})
	if e.Entities(); asked != 0 {
		t.Error("lista urządzeń pobiera okładki")
	}
	k := &config.Key{Entity: "m:pl"}
	if l := e.Resolve(k, ""); l.Icon != "a:okladka" || !l.Full || l.Label != "Do gotowania" {
		t.Errorf("%+v", l)
	}
	k.Looks = map[string]config.Override{"info": {Icon: "note"}}
	if l := e.Resolve(k, ""); l.Icon != "note" || l.Full {
		t.Errorf("własna ikona: %+v", l)
	}
}

// Następne zdarzenie, zanim poprzednie minie, np. wywóz dzień po dniu.
func TestRuleKey(t *testing.T) {
	e, m, _ := setup(t, true)
	day := func(on bool, key string) Entity {
		return Entity{ID: "wywoz", Name: "Wywóz", State: "info", When: []When{{ID: "day", On: on, Key: key}}}
	}
	e.say(day(true, "1"))
	ruled(t, e, config.Rule{ID: "a", When: config.When{Entity: "m:wywoz", Is: "@day"}, Steps: step("wystaw")})
	quiet(t, m)
	e.say(day(true, "2"))
	expect(t, m, "lampa wystaw")
	e.say(day(true, "2"))
	e.say(day(false, "3"))
	quiet(t, m)
	e.say(day(true, "3"))
	expect(t, m, "lampa wystaw")
}

// Miganie widać także na klawiszu z okładką, a grająca playlista ma bursztynowy pasek.
func TestArtStates(t *testing.T) {
	e, _, _ := setup(t, true)
	e.Picture = func(_, url string) string { return "a:" + url }
	pl := Entity{ID: "pl", Name: "Lista", Kind: "button", Icon: "playlist", State: "on", Art: "x"}
	e.say(pl)
	if l := e.Resolve(&config.Key{Entity: "m:pl"}, ""); !l.Full || !l.Mark {
		t.Errorf("gra: %+v", l)
	}
	pl.State = "info"
	e.say(pl)
	l := []render.Look{e.Resolve(&config.Key{Entity: "m:pl"}, "")}
	if !l[0].Full || l[0].Mark {
		t.Errorf("nie gra: %+v", l)
	}
	e.mu.Lock()
	e.blink(l, time.Unix(2, 0), map[int]string{0: "m:pl"})
	e.mu.Unlock()
	if l[0].Full || l[0].Icon != "playlist" || l[0].Bg != "#FFB020" {
		t.Errorf("miga: %+v", l)
	}
}
