package modules

import (
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"

	"github.com/matbar87/klikaros/internal/core"
)

// sim uruchamia moduł z przyspieszonym zegarem i podstawionym światem, żeby sprawdzać dni, przerwy i powroty bez czekania.
type sim struct {
	t      *testing.T
	vm     *goja.Runtime
	now    time.Time
	loc    *time.Location
	timers []*simTimer
	saved  map[string]string
	ents   []core.Entity
	status string
	alerts []string
	world  *goja.Object // tu testy wstawiają odpowiedzi sieci
	dir    string
}

type simTimer struct {
	at     time.Time
	every  time.Duration
	f      goja.Callable
	killed bool
}

func newSim(t *testing.T, dir, at string, settings obj) *sim {
	t.Helper()
	loc, _ := time.LoadLocation("Europe/Warsaw")
	now, err := time.ParseInLocation("2006-01-02 15:04", at, loc)
	if err != nil {
		t.Fatal(err)
	}
	s := &sim{t: t, now: now, loc: loc, saved: map[string]string{}, dir: dir}
	s.boot(settings)
	return s
}

// boot uruchamia moduł od nowa; zapisane dane zostają.
func (s *sim) boot(settings obj) {
	s.t.Helper()
	s.vm, s.timers, s.ents, s.status = goja.New(), nil, nil, ""
	vm := s.vm
	vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))
	vm.SetTimeSource(func() time.Time { return s.now })
	started := s.now
	b, err := os.ReadFile("../../modules/" + s.dir + "/module.json")
	if err != nil {
		s.t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		s.t.Fatal(err)
	}
	all := obj{}
	for _, f := range m.Settings {
		all[f.ID] = f.Default
	}
	for k, v := range settings {
		all[k] = v
	}
	add := func(repeat bool) func(goja.Callable, float64) int {
		return func(f goja.Callable, ms float64) int {
			d := max(time.Duration(ms)*time.Millisecond, time.Millisecond)
			x := &simTimer{at: s.now.Add(d), f: f}
			if repeat {
				x.every = d
			}
			s.timers = append(s.timers, x)
			return len(s.timers)
		}
	}
	zone := func(z string) *time.Location {
		if z == "" {
			return s.loc
		}
		l, err := time.LoadLocation(z)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return l
	}
	s.world = vm.NewObject()
	for k, v := range map[string]any{
		"settings": all, "lang": "pl", "world": s.world, "__words": func(s string) string { return s }, "__sys": func(s string) string { return s }, "__host": obj{},
		"setTimeout": add(false), "setInterval": add(true), "log": func(string) {},
		"clearTimeout": func(n int) {
			if n > 0 {
				s.timers[n-1].killed = true
			}
		},
		"entities": obj{"set": func(l []core.Entity) { s.ents = l }},
		"status":   func(t string, _ goja.Value) { s.status = t },
		"alert":    func(a core.Alert) { s.alerts = append(s.alerts, strings.TrimSpace(a.Big+" "+a.Text)) },
		"store": obj{
			"get": func(k string) any {
				var v any
				_ = json.Unmarshal([]byte(s.saved[k]), &v)
				return v
			},
			"set": func(k string, v goja.Value) {
				b, err := json.Marshal(v.Export())
				if err != nil {
					s.t.Fatal(err)
				}
				s.saved[k] = string(b)
			},
		},
		"time": obj{
			"mono": func() int64 { return s.now.Sub(started).Milliseconds() },
			"parts": func(ms int64, z string) map[string]int {
				t := time.UnixMilli(ms).In(zone(z))
				return map[string]int{"year": t.Year(), "month": int(t.Month()), "day": t.Day(), "hour": t.Hour(), "minute": t.Minute(), "second": t.Second(), "weekday": int(t.Weekday())}
			},
			"from": func(y, mo, d, h, mi, sec int, z string) int64 {
				return time.Date(y, time.Month(mo), d, h, mi, sec, 0, zone(z)).UnixMilli()
			},
		},
	} {
		if err := vm.Set(k, v); err != nil {
			s.t.Fatal(err)
		}
	}
	s.js(preludeJS)
	s.js(`var crypto = { random: n => new Uint8Array(n).map(() => Math.random() * 256) };
var http = async o => world.http(typeof o === 'string' ? { url: o } : o);
var net = { gateway: () => world.gate, alive: async ip => world.alive(ip), devices: async () => world.devices() };`)
	code, err := os.ReadFile(path.Join("../../modules", s.dir, "module.js"))
	if err != nil {
		s.t.Fatal(err)
	}
	s.js("(function () {" + string(code) + "\n})()")
}

func (s *sim) js(code string) goja.Value {
	s.t.Helper()
	v, err := s.vm.RunString(code)
	if err != nil {
		s.t.Fatal(err)
	}
	return v
}

// start rusza moduł, gdy świat jest już gotowy.
func (s *sim) start() *sim { s.t.Helper(); s.js("module.exports.start()"); s.run(0); return s }

// run przesuwa zegar i po drodze wywołuje to, na co moduł czekał.
func (s *sim) run(d time.Duration) {
	s.t.Helper()
	for end := s.now.Add(d); ; {
		var next *simTimer
		for _, x := range s.timers {
			if !x.killed && !x.at.After(end) && (next == nil || x.at.Before(next.at)) {
				next = x
			}
		}
		if next == nil {
			s.now = end
			return
		}
		s.now = next.at
		if next.every > 0 {
			next.at = next.at.Add(next.every)
		} else {
			next.killed = true
		}
		if _, err := next.f(goja.Undefined()); err != nil {
			s.t.Fatal(err)
		}
	}
}

// until ustawia zegar na podaną godzinę.
func (s *sim) until(at string) {
	s.t.Helper()
	t, err := time.ParseInLocation("2006-01-02 15:04", at, s.loc)
	if err != nil {
		s.t.Fatal(err)
	}
	s.run(t.Sub(s.now))
}

// ask woła funkcję modułu i zwraca jej wynik albo treść błędu.
func (s *sim) ask(name string, args ...any) string {
	s.t.Helper()
	b, _ := json.Marshal(args)
	s.js("var got = '?'; Promise.resolve().then(() => module.exports." + name + "(..." + string(b) + ")).then(v => { got = JSON.stringify(v) || ''; }, e => { got = String(e.message); });")
	for range 20 {
		if got := s.vm.Get("got").String(); got != "?" {
			return got
		}
		s.run(time.Second)
	}
	s.t.Fatalf("%s nie odpowiada", name)
	return ""
}

func (s *sim) ent(id string) core.Entity {
	for _, x := range s.ents {
		if x.ID == id {
			return x
		}
	}
	return core.Entity{}
}

func (s *sim) want(id, state, big, status string) {
	s.t.Helper()
	if x := s.ent(id); x.State != state || x.Big != big || x.Status != status {
		s.t.Errorf("%s: %q %q %q, oczekiwano %q %q %q", id, x.State, x.Big, x.Status, state, big, status)
	}
}

func (s *sim) event(id, when string) bool {
	for _, w := range s.ent(id).When {
		if w.ID == when {
			return w.On
		}
	}
	s.t.Errorf("%s nie ma zdarzenia %s", id, when)
	return false
}

func (s *sim) alerted(want string) {
	s.t.Helper()
	if got := strings.Join(s.alerts, "; "); got != want {
		s.t.Errorf("przypomnienia %q, oczekiwano %q", got, want)
	}
	s.alerts = nil
}

func TestTasks(t *testing.T) {
	set := obj{"tasks": "Leki | | 20:00\nŚmieci | pn, cz |\nLekcje | pn-pt | 17\nŹle | jutro |\nLeki | |"}
	s := newSim(t, "tasks", "2027-01-04 08:00", set).start() // poniedziałek
	s.want("all", "info", "0/3", "Zrobione 0 z 3")
	if s.status != "Popraw dni albo godzinę: Źle" {
		t.Error(s.status)
	}
	s.ask("action", "t.Leki", "toggle", "")
	s.want("t.Leki", "on", "", "Zrobione")
	s.want("all", "info", "1/3", "Zrobione 1 z 3")
	s.ask("action", "t.Leki", "toggle", "")
	s.want("t.Leki", "info", "", "Do zrobienia")
	s.ask("action", "t.Leki", "done", "")
	s.ask("action", "t.Leki", "done", "") // drugie „zrobione” niczego nie cofa
	s.ask("action", "all", "check", "t.Śmieci")
	s.ask("action", "all", "check", "t.Lekcje")
	s.want("all", "on", "", "Wszystko zrobione")
	if !s.event("all", "all") {
		t.Error("nie ma zdarzenia „wszystko zrobione”")
	}
	s.until("2027-01-04 23:00")
	s.alerted("") // zrobione nie przypomina
	s.until("2027-01-05 00:01")
	s.want("all", "info", "0/2", "Zrobione 0 z 2")
	s.want("t.Śmieci", "off", "", "Dziś nie wypada")
	s.until("2027-01-05 20:30")
	s.alerted("Lekcje; Leki")
	s.boot(set)
	s.start()
	s.run(10 * time.Minute)
	s.alerted("") // po ponownym uruchomieniu nie przypomina drugi raz
	s.ask("action", "t.Leki", "done", "")
	s.want("t.Leki", "on", "", "Zrobione, 2 z rzędu")
	s.ask("action", "t.Leki", "toggle", "")
	s.ask("action", "t.Leki", "toggle", "")
	s.want("t.Leki", "on", "", "Zrobione, 2 z rzędu")
	s.until("2027-01-07 12:00")
	s.want("t.Leki", "info", "", "Do zrobienia") // przerwa kończy serię
	s.ask("action", "t.Śmieci", "done", "")      // poniedziałek i czwartek to dwa razy z rzędu
	s.want("t.Śmieci", "on", "", "Zrobione, 2 z rzędu")
	s.until("2027-01-10 12:00")
	s.want("all", "info", "0/1", "Zrobione 0 z 1")
}

func TestCountdown(t *testing.T) {
	s := newSim(t, "countdown", "2027-02-20 10:00", obj{"before": "1", "dates": "Urodziny Kasi | 22.02.2017\nWakacje | 26.06\nPrzegląd auta | 1.02.2027\nRok przestępny | 29.02\nŹle | 31.04\nRocznica | 2000-03-01\nUrodziny babci | 14.03.1950\nPrzegląd | 29.02.2027"}).start()
	s.want("next", "info", "2 dni", "Za 2 dni, 22.02, 10. urodziny")
	s.want("d.Urodziny Kasi", "info", "2 dni", "Za 2 dni, 22.02, 10. urodziny")
	s.want("d.Wakacje", "info", "126 dni", "Za 126 dni, 26.06")
	s.want("d.Przegląd auta", "info", "po terminie", "19 dni po terminie, 1.02 2027")
	s.want("d.Rok przestępny", "info", "8 dni", "Za 8 dni, 28.02")
	s.want("d.Rocznica", "info", "9 dni", "Za 9 dni, 1.03, 27. rocznica")
	s.want("d.Urodziny babci", "info", "22 dni", "Za 22 dni, 14.03, 77. urodziny")
	s.want("d.Przegląd", "info", "8 dni", "Za 8 dni, 28.02")
	if s.status != "Nie rozumiem daty: Źle" {
		t.Error(s.status)
	}
	s.alerted("")
	s.until("2027-02-21 08:59")
	s.want("next", "on", "Jutro", "Jutro, 22.02, 10. urodziny")
	s.alerted("")
	s.until("2027-02-21 12:00")
	s.alerted("Jutro Urodziny Kasi")
	s.until("2027-02-22 12:00")
	s.want("next", "on", "Dziś", "Dziś, 22.02, 10. urodziny")
	if !s.event("next", "day") {
		t.Error("nie ma zdarzenia w dniu urodzin")
	}
	s.until("2027-02-23 00:01")
	s.want("d.Urodziny Kasi", "info", "364 dni", "Za 364 dni, 22.02 2028, 11. urodziny")
	s.alerted("")
}

func TestPresence(t *testing.T) {
	s := newSim(t, "presence", "2027-01-04 08:00", nil)
	world := `world.gate = '10.0.0.1'; world.up = { '10.0.0.1': '', '10.0.0.5': 'AA:BB:CC:00:00:05', '10.0.0.6': 'aa:bb:cc:00:00:06' };
world.alive = ip => ip in world.up ? { state: 'silent', mac: world.up[ip] } : { state: 'down', mac: '' };
world.sweeps = 0; world.devices = () => { world.sweeps++; return Object.keys(world.up).map(ip => ({ ip, mac: world.up[ip], name: '' })); };`
	s.js(world)
	s.start()
	s.want("any", "offline", "", "Dodaj pierwszą osobę")
	if got := s.ask("setup", "me", obj{"name": "Ala", "@ip": "100.64.0.9"}); !strings.HasPrefix(got, "Nie widzę tego telefonu") {
		t.Error(got)
	}
	s.ask("setup", "me", obj{"name": "Ala", "@ip": "10.0.0.5"})
	if got := s.ask("suggest", "device", ""); got != `[{"value":"aa:bb:cc:00:00:06","label":"10.0.0.6","note":"aa:bb:cc:00:00:06"}]` {
		t.Error(got)
	}
	if got := s.ask("setup", "add", obj{"name": "Ala", "device": "aa:bb:cc:00:00:06"}); !strings.HasPrefix(got, "Ktoś o takim") {
		t.Error(got)
	}
	s.ask("setup", "add", obj{"name": "Olek", "device": "aa:bb:cc:00:00:06"})
	s.want("any", "on", "2", "W domu: Ala, Olek")
	s.js("delete world.up['10.0.0.5']")
	s.run(10 * time.Minute)
	s.want("any", "on", "2", "W domu: Ala, Olek") // uśpiony telefon to jeszcze nie wyjście
	s.run(8 * time.Minute)
	if x := s.ent("p.Ala"); x.State != "off" || !strings.HasPrefix(x.Status, "Poza domem od 8:1") || !s.event("p.Ala", "left") || s.event("any", "empty") {
		t.Errorf("%+v", x)
	}
	s.js("world.up['10.0.0.77'] = 'aa:bb:cc:00:00:05'") // wraca z innym adresem
	s.run(4 * time.Minute)
	if s.ent("p.Ala").State != "on" {
		t.Errorf("powrót: %+v", s.ent("p.Ala"))
	}
	s.js("delete world.up['10.0.0.1']; delete world.up['10.0.0.77']; delete world.up['10.0.0.6']") // panel stracił sieć
	s.run(2 * time.Hour)
	s.want("any", "offline", "", "Brak połączenia z domową siecią")
	s.js("world.up['10.0.0.1'] = ''")
	s.run(5 * time.Minute)
	s.want("any", "on", "2", "W domu: Ala, Olek") // dopiero teraz wiadomo, że ich nie widać
	s.run(15 * time.Minute)
	s.want("any", "off", "", "Nikogo nie ma")
	if !s.event("any", "empty") {
		t.Error("nie ma zdarzenia „wszyscy wyszli”")
	}
	s.js("world.sweeps = 0")
	s.run(time.Hour)
	if n := s.js("world.sweeps").ToInteger(); n < 15 || n > 21 {
		t.Errorf("przeszukań sieci w godzinę: %d", n)
	}
	s.boot(nil)
	s.js(world + "delete world.up['10.0.0.5']; delete world.up['10.0.0.6']")
	s.start()
	s.run(time.Minute)
	s.want("any", "off", "", "Nikogo nie ma") // po restarcie pusty dom zostaje pusty
	s.ask("setup", "drop", obj{"name": "Ala"})
	if got := s.ask("suggest", "drop", ""); !strings.Contains(got, "Olek") || strings.Contains(got, "Ala") {
		t.Error(got)
	}
}

func TestInternet(t *testing.T) {
	s := newSim(t, "internet", "2027-01-04 12:00", obj{"alert": true})
	s.js(`world.ok = true; world.gate = '10.0.0.1'; world.router = 'up'; world.alive = () => ({ state: world.router });
world.http = async o => { if (!world.ok || world.half && o.url.includes('gstatic')) throw new Error('nie'); await sleep(30); return { status: 204, body: '' }; };`)
	s.start()
	s.run(time.Minute)
	s.want("net", "info", "30 ms", "Działa, odpowiedź po 30 ms")
	s.want("cuts", "info", "0", "Dziś bez przerw")
	s.js("world.half = true")
	s.run(3 * time.Minute)
	s.want("net", "info", "30 ms", "Działa, odpowiedź po 30 ms") // drugi serwer wystarczy
	s.js("world.ok = false")
	s.run(90 * time.Second)
	s.want("net", "info", "", "Router działa, ale internetu nie ma")
	if !s.event("net", "down") || s.event("net", "up") {
		t.Error("zdarzenia awarii")
	}
	s.alerted("Awaria Nie ma internetu")
	s.js("world.router = 'down'")
	s.run(10 * time.Minute)
	s.want("net", "info", "", "Router nie odpowiada")
	s.js("world.ok = true")
	s.run(time.Minute)
	if x := s.ent("cuts"); x.Big != "1" || !strings.HasPrefix(x.Status, "Przerwy: 1, razem 11 min, ostatnia 12:0") || !s.event("net", "up") {
		t.Errorf("%+v", x)
	}
	s.until("2027-01-05 08:00")
	s.want("cuts", "info", "0", "Dziś bez przerw")
	s.alerted("")
}

func TestWarnings(t *testing.T) {
	s := newSim(t, "warnings", "2027-01-04 12:00", obj{"county": "powiat krakowski, małopolskie"})
	s.js(`world.list = [
{ id: 'a', nazwa_zdarzenia: 'Silny wiatr', stopien: '1', obowiazuje_od: '2027-01-04 10:00:00', obowiazuje_do: '2027-01-04 20:00:00', teryt: ['1206', '1261'] },
{ id: 'b', nazwa_zdarzenia: 'Marznące opady', stopien: '2', obowiazuje_od: '2027-01-05 02:00:00', obowiazuje_do: '2027-01-05 09:00:00', teryt: ['1206'] },
{ id: 'c', nazwa_zdarzenia: 'Burze z gradem', stopien: '3', obowiazuje_od: '2027-01-04 10:00:00', obowiazuje_do: '2027-01-04 20:00:00', teryt: ['0201', 201] }];
world.http = o => o.url.includes('geocoding') ? { status: 200, body: JSON.stringify({ results: [{ name: 'Skawina', country_code: 'PL', admin1: 'Małopolskie', admin2: 'Powiat krakowski' }, { name: 'Kraków', country_code: 'PL', admin1: 'Małopolskie', admin2: 'Kraków' }] }) } : world.code ? { status: world.code, body: '' } : { status: 200, body: JSON.stringify(world.list) };`)
	if got := s.ask("suggest", "county", "krak"); got != `[{"value":"powiat krakowski, małopolskie"},{"value":"Kraków","label":"Kraków","note":"Kraków"}]` && !strings.Contains(got, `{"value":"Kraków"}`) {
		t.Error(got)
	}
	s.start()
	s.want("now", "on", "od wt. 2:00", "Marznące opady, 2. stopień, od wt. 2:00, do wt. 9:00; Silny wiatr, 1. stopień, do 20:00")
	if x := s.ent("now"); x.Color != "#EF7D00" || x.Icon != "snow" || !s.event("now", "two") || s.event("now", "three") {
		t.Errorf("%+v", x)
	}
	s.alerted("2. stopień Marznące opady od wt. 2:00")
	news := func() string { return s.ent("now").When[0].Key }
	was := news()
	s.js("world.list.push({ id: 'd', nazwa_zdarzenia: 'Roztopy', stopien: '1', obowiazuje_od: '2027-01-04 10:00:00', obowiazuje_do: '2027-01-04 20:00:00', teryt: ['1206'] })")
	s.run(11 * time.Minute)
	if now := news(); now == was {
		t.Error("drugie ostrzeżenie bez nowego zdarzenia")
	} else {
		was = now
	}
	if s.run(time.Hour); news() != was {
		t.Error("te same ostrzeżenia jako nowe")
	}
	s.until("2027-01-05 08:00")
	s.want("now", "on", "do 9:00", "Marznące opady, 2. stopień, do 9:00")
	s.js("world.list = { status: false, message: 'Brak ostrzeżeń' }")
	s.run(15 * time.Minute)
	s.want("now", "off", "", "Brak ostrzeżeń")
	s.js("world.code = 503")
	s.run(time.Hour)
	s.want("now", "off", "", "Brak ostrzeżeń")
	s.run(4 * time.Hour)
	s.want("now", "offline", "", "IMGW odpowiada błędem 503") // stare dane nie udają świeżych
	s.alerted("")
	s = newSim(t, "warnings", "2027-01-04 12:00", obj{"county": "powiat krakowski, małopolskie"})
	s.js("world.http = () => ({ status: 200, body: '[]' })")
	s.start()
	s.want("now", "off", "", "Brak ostrzeżeń")
}

func TestCurrency(t *testing.T) {
	s := newSim(t, "currency", "2027-01-04 12:00", obj{"codes": "eur\nJPY\nXXX"})
	s.js(`world.http = o => world.code ? { status: world.code, body: '' } : { status: 200, body: JSON.stringify([
{ effectiveDate: '2026-12-31', rates: [{ currency: 'euro', code: 'EUR', mid: 4.2 }, { currency: 'jen (Japonia)', code: 'JPY', mid: 0.0251 }] },
{ effectiveDate: '2027-01-04', rates: [{ currency: 'euro', code: 'EUR', mid: 4.2521 }, { currency: 'jen (Japonia)', code: 'JPY', mid: 0.0251 }] }]) };`)
	s.start()
	s.want("EUR", "info", "4,25", "1 EUR = 4,2521 zł, wzrost o 1,24%")
	s.want("JPY", "info", "2,51", "100 JPY = 2,5100 zł, bez zmian")
	s.want("XXX", "offline", "", "NBP nie podaje kursu tej waluty")
	if s.ent("JPY").Label != "100 JPY" || s.status != "NBP nie podaje kursu: XXX" {
		t.Error(s.ent("JPY").Label, s.status)
	}
	if got := s.ask("suggest", "codes.0", "jen"); got != `[{"value":"JPY","note":"jen (Japonia)"}]` {
		t.Error(got)
	}
	s.boot(obj{"codes": "EUR"})
	s.js("world.http = () => ({ status: 500, body: '' })")
	s.start()
	s.want("EUR", "info", "4,25", "1 EUR = 4,2521 zł, wzrost o 1,24%") // ostatni znany kurs widać od razu
}

func TestShopping(t *testing.T) {
	s := newSim(t, "shopping", "2027-01-04 12:00", obj{"items": "Mleko\nChleb\nmleko"}).start()
	s.ask("action", "g.Mleko", "toggle", "")
	s.ask("action", "list", "add", "  Papier   toaletowy ")
	s.ask("action", "list", "add", "MLEKO") // drugi raz się nie dopisze
	s.want("list", "info", "2", "Mleko, Papier toaletowy")
	s.want("g.Mleko", "on", "", "Na liście")
	s.boot(obj{"items": "Mleko"})
	s.start()
	s.want("list", "info", "2", "Mleko, Papier toaletowy")
	s.ask("action", "list", "check", s.ent("list").Checks[0].ID)
	s.want("list", "info", "1", "Papier toaletowy")
	s.want("g.Mleko", "off", "", "Nie ma na liście")
	s.ask("action", "g.Mleko", "toggle", "") // kupione znowu jest potrzebne
	if c := s.ent("list").Checks; len(c) != 2 || c[1].Name != "Mleko" || c[1].Done {
		t.Errorf("%+v", c)
	}
	s.ask("action", "list", "check", s.ent("list").Checks[0].ID)
	s.ask("action", "list", "clear", "")
	if c := s.ent("list").Checks; len(c) != 1 || c[0].Name != "Mleko" {
		t.Errorf("%+v", c)
	}
	if got := s.ask("action", "list", "add", " "); got != "Wpisz nazwę produktu" {
		t.Error(got)
	}

	// Ta sama lista z Todoist: projekt powstaje sam, a zmiany idą w obie strony.
	s.boot(obj{"items": "Mleko\nChleb", "token": "klucz"})
	s.js(`world.tasks = []; world.projects = [{ id: 'in', name: 'Inbox' }]; world.calls = []; let n = 0;
world.http = async o => {
  await sleep(200);
  const p = o.url.replace('https://api.todoist.com/api/v1/', '').split('?')[0], b = o.body ? JSON.parse(o.body) : {}, ok = v => ({ status: 200, body: JSON.stringify(v) });
  if (o.headers.Authorization !== 'Bearer klucz' || world.deny) return { status: 401, body: '' };
  if (o.method === 'POST') world.calls.push(p);
  if (p === 'projects' && o.method === 'GET') return ok({ results: world.projects, next_cursor: null });
  if (p === 'projects') { world.projects.push({ id: 'p1', name: b.name }); return ok({ id: 'p1' }); }
  if (p === 'tasks' && o.method === 'GET') return ok({ results: world.tasks.filter(t => t.project_id === 'p1'), next_cursor: null });
  if (p === 'tasks') { const t = { id: 't' + ++n, content: b.content, project_id: b.project_id }; world.tasks.push(t); return ok(t); }
  const m = /^tasks\/(.*)\/close$/.exec(p); world.tasks = world.tasks.filter(t => t.id !== m[1]); return { status: 204, body: '' };
};`)
	s.start()
	s.run(5 * time.Second)
	tasks := func() string { return s.js("world.tasks.map(t => t.content).join()").String() }
	if tasks() != "Mleko" || s.js("world.projects[1].name").String() != "Zakupy" {
		t.Errorf("po połączeniu: %s", tasks())
	}
	s.js("world.tasks.push({ id: 'x', content: 'Ser', project_id: 'p1' }, { id: 'y', content: 'Inne', project_id: 'in' })")
	s.run(time.Minute + 5*time.Second)
	s.want("list", "info", "2", "Mleko, Ser")
	s.ask("action", "g.Mleko", "toggle", "")
	s.ask("action", "g.Chleb", "toggle", "")
	s.run(5 * time.Second)
	if tasks() != "Ser,Inne,Chleb" {
		t.Errorf("po zmianach: %s", tasks())
	}
	s.want("list", "info", "2", "Ser, Chleb")
	// Szybka pomyłka nie zostawia zadania na serwerze, a cofnięta bez internetu nie robi drugiego.
	s.ask("action", "g.Mleko", "toggle", "")
	s.run(50 * time.Millisecond)
	s.ask("action", "g.Mleko", "toggle", "")
	s.run(time.Minute + 5*time.Second)
	if s.want("list", "info", "2", "Ser, Chleb"); tasks() != "Ser,Inne,Chleb" {
		t.Errorf("po pomyłce: %s", tasks())
	}
	s.js("world.http0 = world.http; world.http = () => { throw new Error('brak sieci'); }")
	s.ask("action", "g.Chleb", "toggle", "")
	s.run(time.Second)
	s.ask("action", "g.Chleb", "toggle", "")
	s.js("world.http = world.http0")
	s.run(3 * time.Minute)
	if s.want("list", "info", "2", "Ser, Chleb"); tasks() != "Ser,Inne,Chleb" {
		t.Errorf("po przerwie: %s", tasks())
	}
	s.js("world.calls = []")
	s.run(10 * time.Minute)
	if s.js("world.calls.length").ToInteger() != 0 {
		t.Error("bez zmian nic nie powinno iść na serwer")
	}
	s.js("world.deny = true")
	s.run(2 * time.Minute)
	if s.status != "Todoist nie przyjął klucza" {
		t.Error(s.status)
	}
	s.want("list", "info", "2", "Ser, Chleb")

	// Bez klucza lista zostaje, a kupione da się usunąć.
	s.boot(obj{"items": "Mleko\nChleb"})
	s.start()
	s.ask("action", "list", "check", s.ent("list").Checks[0].ID)
	s.ask("action", "list", "clear", "")
	if c := s.ent("list").Checks; len(c) != 1 || c[0].Name != "Chleb" {
		t.Errorf("po usunięciu klucza: %+v", c)
	}
}

// Wywozy dzień po dniu to osobne zdarzenia, zgłaszane wieczorem i rano.
func TestWasteEvents(t *testing.T) {
	s := newSim(t, "waste", "2027-01-03 12:00", obj{"plan": "Papier | poniedziałek\nSzkło | wtorek", "hour": "19"}).start()
	key := func() string {
		for _, w := range s.ent("next").When {
			if w.ID == "eve" {
				return w.Key
			}
		}
		return ""
	}
	if s.event("next", "eve") || s.event("next", "day") {
		t.Error("za wcześnie")
	}
	s.until("2027-01-03 19:01")
	first := key()
	if !s.event("next", "eve") || !s.event("k.Papier", "eve") || s.event("k.Szkło", "eve") {
		t.Error("wieczór przed papierem")
	}
	s.until("2027-01-04 06:30")
	if s.event("next", "day") || s.event("next", "eve") {
		t.Error("noc")
	}
	s.until("2027-01-04 19:01")
	if !s.event("next", "day") || !s.event("next", "eve") || !s.event("k.Szkło", "eve") || key() == first {
		t.Error("wieczór przed szkłem")
	}
	s.until("2027-01-05 08:00")
	if !s.event("next", "day") || s.event("next", "eve") {
		t.Error("ranek ze szkłem")
	}
}
