package core

import (
	"fmt"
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
		if s += l.Text + " " + l.Big + " " + l.Label + "\n"; l.View != nil {
			s += l.View.Item.Text + " " + l.View.Item.Big + "\n"
		}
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

// Powtarzany sygnał ucisza naciśnięcie czegokolwiek, koniec powodu albo godzina.
func TestRuleAgain(t *testing.T) {
	e, m, _ := setup(t, true)
	e.say(Entity{ID: "okno", Name: "Okno", State: "off"})
	r := config.Rule{ID: "a", When: config.When{Entity: "m:okno", Is: "on"}, Sound: "m:glosnik", Again: 2, Steps: step("swiec")}
	ruled(t, e, r)
	later := func(d time.Duration) { // nikt nie zareagował przez tyle czasu
		e.mu.Lock()
		e.ringDue(time.Now().Add(d))
		e.mu.Unlock()
	}
	noon := func(from, to int) {
		h := time.Now().In(e.Zone()).Hour()
		_ = e.Cfg.Update(func(c *config.Config) error { c.Panel.NightFrom, c.Panel.NightTo = (h+from)%24, (h+to)%24; return nil })
		e.Reload()
	}
	window := func(s string) { e.say(Entity{ID: "okno", Name: "Okno", State: s}) }
	both := func() {
		t.Helper()
		got := map[string]int{}
		until(t, "polecenie i sygnał", func() bool {
			for _, x := range m.take() {
				got[x]++
			}
			return len(got) == 2
		})
		if got["lampa swiec"] != 1 || got["glosnik chime"] != 1 {
			t.Errorf("polecenia %v", got)
		}
	}
	noon(2, 4)
	window("on")
	both()
	later(time.Minute)
	quiet(t, m)
	later(2*time.Minute + time.Second)
	expect(t, m, "glosnik chime")
	quiet(t, m) // polecenia się nie powtarzają
	noon(0, 2)
	later(5 * time.Minute)
	quiet(t, m)
	noon(2, 4)
	later(8 * time.Minute)
	expect(t, m, "glosnik chime")
	if !e.View().Ring {
		t.Error("nie powtarza")
	}
	e.press(panel.Round, 1, 0)
	until(t, "cisza po naciśnięciu", func() bool { return !e.View().Ring })
	m.take()
	later(20 * time.Minute)
	quiet(t, m)
	window("off")
	window("on")
	both()
	window("off")
	later(3 * time.Minute)
	quiet(t, m)
	window("on")
	both()
	later(61 * time.Minute)
	quiet(t, m)
	if e.View().Ring {
		t.Error("powtarza bez końca")
	}
}

// Sygnał kończy się też, gdy zniknie reguła albo moduł, a drugi ekran się o tym dowiaduje.
func TestRingEnds(t *testing.T) {
	e, m, _ := setup(t, true)
	s := config.Screen{ID: "b", Name: "B", Kind: config.AKP153, Panel: config.Default().Panel}
	s.Layout = config.NewLayout(s.Shape())
	if err := e.Cfg.Update(func(c *config.Config) error { c.Screens = []config.Screen{s}; return nil }); err != nil {
		t.Fatal(err)
	}
	x := e.Open("b")
	defer e.Drop("b")
	both := func(want bool) {
		t.Helper()
		until(t, fmt.Sprint("sygnał ", want), func() bool { return e.View().Ring == want && x.View().Ring == want })
	}
	a := Alert{From: "m", Text: "Herbata", Sound: "m:glosnik", Again: 1, Night: true}
	e.Alert(a)
	both(true)
	if e.Idle(0) {
		t.Error("automatyczna aktualizacja przerwałaby sygnał")
	}
	e.Alert(Alert{From: "m", Text: "Makaron", Stop: true})               // inny minutnik
	e.Alert(Alert{From: "m", Key: "drugi", Text: "Herbata", Stop: true}) // inny o tej samej nazwie
	time.Sleep(30 * time.Millisecond)
	both(true)
	e.Alert(Alert{From: "m", Text: "Herbata", Stop: true})
	both(false)
	for range 200 { // następny sygnał zaczyna się dokładnie wtedy, gdy kończy się poprzedni
		e.Alert(a)
		e.Alert(Alert{From: "m", Text: "Herbata", Stop: true})
		e.Alert(a)
	}
	time.Sleep(30 * time.Millisecond)
	both(true)
	e.Alert(Alert{From: "m", Text: "Herbata", Stop: true})
	both(false)
	e.Alert(a)
	both(true)
	e.SetProvider("m", nil) // moduł uruchamia się od nowa
	e.SetProvider("m", m)
	time.Sleep(30 * time.Millisecond)
	both(true)
	e.Unring("m") // ustawienia modułu się zmieniły
	both(false)
	e.say(Entity{ID: "okno", Name: "Okno", State: "off"})
	r := config.Rule{ID: "a", When: config.When{Entity: "m:okno", Is: "on"}, Sound: "m:glosnik", Again: 1, Night: true, Steps: step("swiec")}
	ruled(t, e, r)
	e.say(Entity{ID: "okno", Name: "Okno", State: "on"})
	both(true)
	e.Reload() // zapis czegoś innego go nie przerywa
	both(true)
	ruled(t, e)
	both(false)
}

// Nocna jasność panelu: pokrętło zmienia tę, którą widać, a godziny są wspólne dla ekranów.
func TestNightLight(t *testing.T) {
	e, _, _ := setup(t, true)
	h := time.Now().In(e.Zone()).Hour()
	set := func(from, to, dark int) {
		t.Helper()
		if err := e.Cfg.Update(func(c *config.Config) error {
			c.Panel.NightFrom, c.Panel.NightTo, c.Panel.Brightness, c.Panel.BrightDark = (h+from)%24, (h+to)%24, 70, dark
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		e.Reload()
	}
	set(0, 2, 0)
	if v := e.Brightness(); v != 70 {
		t.Errorf("bez ściemniania %d", v)
	}
	set(2, 4, 20)
	if v := e.Brightness(); v != 70 {
		t.Errorf("w dzień %d", v)
	}
	set(0, 2, 20)
	e.mu.Lock()
	x := e.entities["core:panel"]
	e.mu.Unlock()
	if v := e.Brightness(); v != 20 || x.Levels[0].Value != 20 {
		t.Errorf("w nocy %d, %+v", v, x.Levels)
	}
	if err := e.setLevel("core:panel", "brightness", 30); err != nil {
		t.Fatal(err)
	}
	if v := e.View(); v.Light != 70 || v.Dark != 30 || e.Brightness() != 30 {
		t.Errorf("po pokrętle: %d %d", v.Light, v.Dark)
	}
	e.ForgetBrightness(false) // przeglądarka zmienia dzienną, a nocna z pokrętła ma zostać
	e.Reload()
	if v := e.Brightness(); v != 30 {
		t.Errorf("nocna przepadła: %d", v)
	}
}

// Komunikat modułu z sygnałem, np. minutnika: wielki napis na wszystkich klawiszach i głośnik, aż ktoś zareaguje.
func TestAlertSound(t *testing.T) {
	e, m, _ := setup(t, true)
	h := time.Now().In(e.Zone()).Hour()
	if err := e.Cfg.Update(func(c *config.Config) error { c.Panel.NightFrom, c.Panel.NightTo = h, (h+2)%24; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	a := Alert{Icon: "timer", Big: "Koniec", Text: "Herbata", Full: true, Sound: "m:glosnik", Again: 1}
	e.Alert(a)
	quiet(t, m) // jest noc
	a.Night = true
	e.Alert(a)
	expect(t, m, "glosnik chime")
	e.mu.Lock()
	n := len(e.rings)
	e.ringDue(time.Now().Add(61 * time.Second))
	e.mu.Unlock()
	expect(t, m, "glosnik chime")
	v := e.View()
	got := ""
	for i := range v.Looks {
		if got += item(e, i).Cut.Text; item(e, i).Cut.Text == "" && i > 0 {
			t.Fatalf("klawisz %d bez liter", i)
		}
	}
	if got != "HERBATAKONIEC" || n != 1 || !v.Ring {
		t.Errorf("napis %q, sygnałów %d, %v", got, n, v.Ring)
	}
	e.press(panel.Key, 0, 0)
	until(t, "cisza", func() bool { return !e.View().Ring })
	a.Text, a.Sound = "Ciasto w piekarniku", ""
	e.Alert(a)
	if item(e, 1).Text != "Ciasto w" || item(e, 2).Text != "piekarniku" || item(e, 3).Cut.Text == "" {
		t.Errorf("długa nazwa: %+v %+v", item(e, 1), item(e, 2))
	}
}
