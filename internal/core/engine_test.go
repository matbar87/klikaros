package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// module zapisuje polecenia, które dostał.
type module struct {
	mu    sync.Mutex
	calls []string
	slow  time.Duration
	fail  bool
}

func (m *module) add(s string) { m.mu.Lock(); m.calls = append(m.calls, s); m.mu.Unlock() }
func (m *module) set(f bool)   { m.mu.Lock(); m.fail = f; m.mu.Unlock() }
func (m *module) take() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.calls
	m.calls = nil
	return c
}
func (m *module) Action(_ context.Context, id, a, v string) error {
	m.add(id + " " + a + v)
	if a == "zle" {
		return errors.New("nie da się")
	}
	return nil
}
func (m *module) Level(_ context.Context, id, l string, v float64) error {
	time.Sleep(m.slow)
	m.add(fmt.Sprint(id, " ", l, "=", v))
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("nie da się")
	}
	return nil
}

// usb udaje panel: Read czeka do zamknięcia, zapisy tylko zliczamy.
type usb struct {
	mu   sync.Mutex
	out  bytes.Buffer
	stop chan struct{}
	once sync.Once
}

func (u *usb) Read([]byte) (int, error)    { <-u.stop; return 0, io.EOF }
func (u *usb) Write(b []byte) (int, error) { u.mu.Lock(); defer u.mu.Unlock(); return u.out.Write(b) }
func (u *usb) Close() error                { u.once.Do(func() { close(u.stop) }); return nil }
func (u *usb) count(cmd string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return bytes.Count(u.out.Bytes(), []byte("CRT\x00\x00"+cmd))
}

func setup(t *testing.T, release bool) (*Engine, *module, *usb) {
	t.Helper()
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	act := func(e, d string) *config.Action { return &config.Action{Entity: e, Do: d} }
	if err := cfg.Update(func(c *config.Config) error {
		c.Pages[0].Keys = []*config.Key{
			{Entity: "m:lampa", Press: act("m:lampa", "toggle"), Hold: act("m:lampa", "hold")},
			{Entity: "m:lampa", Press: act("m:lampa", "zle")},
			{Entity: "m:brak", Name: "Stara", Icon: "plug"},
		}
		c.Pages[0].Knobs[0] = &config.Control{Turn: &config.Turn{Entity: "m:klima", Level: "temp", Step: 1}}
		c.Pages[0].Knobs[1] = &config.Control{Turn: &config.Turn{Entity: "m:lampa", Level: "jasnosc", Step: 10}}
		c.Pages = append(c.Pages, config.Page{ID: "dwa", Name: "Dwa"}, config.Page{ID: "trzy", Name: "Trzy"})
		c.Scenes = []config.Scene{{ID: "s", Name: "Film", Steps: []config.Action{*act("m:lampa", "off"), {Entity: "m:klima", Do: "level:temp", Value: "50"}}},
			{ID: "petla", Name: "Pętla", Steps: []config.Action{*act("core:scene.petla", "run")}}}
		c.Names = map[string]string{"m:klima": "Salon"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e, m := New(cfg), &module{}
	e.SetProvider("m", m)
	e.SetEntities("m", []Entity{
		{ID: "lampa", Name: "Lampa", Kind: "light", State: "on", Big: "40%", Levels: []Level{{ID: "jasnosc", Label: "Jasność", Value: 40}}},
		{ID: "klima", Name: "Klimatyzacja", State: "on", Levels: []Level{{ID: "temp", Label: "Temperatura", Value: 22, Min: 16, Max: 30, Unit: "°"}}}})
	ctx, cancel := context.WithCancel(context.Background())
	u := &usb{stop: make(chan struct{})}
	go e.Run(ctx)
	go e.Attach(panel.New(u, panel.Revision{Name: "test", SendsRelease: release, Format: panel.ImageFormat{Size: 32}}))
	t.Cleanup(func() { cancel(); u.Close() })
	until(t, "panel", func() bool { return e.View().Panel != "" && u.count("STP") > 0 })
	return e, m, u
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("nie doczekałem się: %s", what)
}

func (e *Engine) press(k panel.Kind, i int, d time.Duration) {
	e.Input(panel.Event{Kind: k, Index: i, Down: true})
	time.Sleep(d)
	e.Input(panel.Event{Kind: k, Index: i})
}

func expect(t *testing.T, m *module, want string) {
	t.Helper()
	var got []string
	until(t, want, func() bool { got = append(got, m.take()...); return len(got) > 0 })
	time.Sleep(30 * time.Millisecond)
	if got = append(got, m.take()...); len(got) != 1 || got[0] != want {
		t.Errorf("polecenia %q, oczekiwano %q", got, want)
	}
}

func TestPress(t *testing.T) {
	e, m, _ := setup(t, true)
	e.press(panel.Key, 0, 20*time.Millisecond)
	expect(t, m, "lampa toggle")
	e.press(panel.Key, 0, holdTime+100*time.Millisecond)
	expect(t, m, "lampa hold")
	e.press(panel.Key, 1, 0)
	expect(t, m, "lampa zle")
	until(t, "błąd na klawiszu", func() bool { return e.View().Looks[1].Label == "Błąd" })
	if l := e.View().Looks; l[0].Big != "40%" || l[2].State != "offline" || l[2].Label != "Stara" || l[3].State != "empty" {
		t.Errorf("klawisze: %+v", l)
	}
	e.press(panel.Key, 5, 0) // pusty klawisz

	for _, w := range []struct {
		i    int
		page string
	}{{2, "dwa"}, {2, "trzy"}, {2, "dom"}, {0, "trzy"}, {1, "dom"}} {
		e.press(panel.Round, w.i, 0)
		until(t, w.page, func() bool { return e.View().Page == w.page })
	}
}

// Starsza rewizja nie zgłasza puszczenia, więc naciśnięcie działa od razu.
func TestPressWithoutRelease(t *testing.T) {
	e, m, _ := setup(t, false)
	e.Input(panel.Event{Kind: panel.Key, Index: 0, Down: true})
	expect(t, m, "lampa toggle")
}

func TestKnobs(t *testing.T) {
	e, m, _ := setup(t, true)
	turn := func(i, d int) { e.Input(panel.Event{Kind: panel.Turn, Index: i, Delta: d}) }
	turn(0, 1)
	expect(t, m, "klima temp=23") // krok to co najmniej jeden stopień
	if l := e.View().Looks; l[0].Label != "Salon" || l[1].Big != "23°" || l[3].Bar == nil || l[3].Bar.Fill != 1 || l[4].Bar.Fill != 0.5 {
		t.Errorf("podgląd poziomu: %+v %+v %+v", l[0], l[1], l[3].Bar)
	}
	for range 20 {
		turn(0, 1)
	}
	until(t, "góra zakresu", func() bool { c := m.take(); return len(c) > 0 && c[len(c)-1] == "klima temp=30" })

	// Szybkie kręcenie nie może zalać wolnego urządzenia: liczy się ostatnia wartość.
	m.slow = 50 * time.Millisecond
	for range 5 {
		turn(1, 1)
		time.Sleep(5 * time.Millisecond)
	}
	var all []string
	until(t, "koniec kręcenia", func() bool {
		all = append(all, m.take()...)
		return len(all) > 0 && all[len(all)-1] == "lampa jasnosc=90"
	})
	if len(all) > 3 {
		t.Errorf("za dużo poleceń: %q", all)
	}
}

func TestScenes(t *testing.T) {
	e, m, _ := setup(t, true)
	if err := e.Do(config.Action{Entity: "core:scene.s", Do: "run"}); err != nil {
		t.Fatal(err)
	}
	if c := m.take(); len(c) != 2 || c[0] == c[1] || c[0] != "klima temp=30" && c[1] != "klima temp=30" {
		t.Errorf("scena: %q", c)
	}
	if e.Do(config.Action{Entity: "core:scene.petla", Do: "run"}) == nil {
		t.Error("scena wywołuje sama siebie bez końca")
	}
	if err := e.Do(config.Action{Entity: "core:lights", Do: "run"}); err != nil || fmt.Sprint(m.take()) != "[lampa off]" {
		t.Error("gaszenie świateł")
	}
	if e.Do(config.Action{Entity: "inny:x", Do: "on"}) == nil {
		t.Error("nieznany moduł")
	}
}

func TestSleep(t *testing.T) {
	e, m, u := setup(t, true)
	if err := e.Do(config.Action{Entity: "core:panel", Do: "sleep"}); err != nil {
		t.Fatal(err)
	}
	until(t, "wygaszenie", func() bool { return e.View().Asleep })
	time.Sleep(50 * time.Millisecond)
	n := u.count("LIG")
	if err := e.Do(config.Action{Entity: "core:panel", Do: "level:brightness", Value: "80"}); err != nil {
		t.Fatal(err)
	}
	if u.count("LIG") != n {
		t.Error("zmiana jasności rozświetliła uśpiony panel")
	}
	e.press(panel.Key, 0, 10*time.Millisecond) // pierwsze naciśnięcie tylko budzi
	until(t, "obudzenie", func() bool { return !e.View().Asleep })
	time.Sleep(50 * time.Millisecond)
	if c := m.take(); len(c) != 0 {
		t.Errorf("budzenie wykonało %q", c)
	}
	e.press(panel.Key, 0, 10*time.Millisecond)
	expect(t, m, "lampa toggle")

	// Przypomnienie budzi panel i znika po naciśnięciu, które nic poza tym nie robi.
	e.sleep()
	e.Alert(Alert{Icon: "timer", Big: "0:00", Text: "Makaron gotowy"})
	if v := e.View(); v.Asleep || item(e, 1).Big != "Makaron" || item(e, 2).Big != "gotowy" || item(e, 4).Big != "0:00" || !item(e, 0).Badge {
		t.Errorf("przypomnienie: %+v", v)
	}
	e.Alert(Alert{Icon: "trash", Big: "Jutro", Text: "Wystaw: Papier i plastik"}) // dłuższy tekst zajmuje dolny rząd
	if v := e.View(); item(e, 1).Cut.Text+item(e, 2).Cut.Text != "JUTRO" || item(e, 3).Big != "Wystaw:" || item(e, 4).Text != "Papier i" {
		t.Errorf("długie przypomnienie: %+v", v)
	}
	e.press(panel.Key, 0, 10*time.Millisecond)
	if v := e.View(); v.Looks[0].Big != "40%" || len(m.take()) != 0 {
		t.Error("przypomnienie nie zniknęło albo naciśnięcie zadziałało")
	}
}

// Kod dostępu z panelu nie może trafić do przeglądarki, a przyciski w tym czasie nie działają.
func TestTakeover(t *testing.T) {
	e, m, _ := setup(t, true)
	e.Takeover(&Looks{{Big: "1"}, {Big: "2"}})
	if v := e.View(); !v.Takeover || slices.ContainsFunc(v.Looks, func(l render.Look) bool { return l != render.Look{} }) {
		t.Errorf("%+v", v)
	}
	e.press(panel.Key, 0, 0)
	time.Sleep(30 * time.Millisecond)
	if len(m.take()) != 0 {
		t.Error("klawisz zadziałał pod komunikatem")
	}
	e.Takeover(nil)
	if e.View().Looks[0].Big != "40%" {
		t.Error("strona nie wróciła")
	}
}

// Rysujemy tylko to, co się zmieniło, i nadążamy po odłączeniu panelu.
func TestDraw(t *testing.T) {
	e, _, u := setup(t, true)
	time.Sleep(350 * time.Millisecond)
	n := u.count("BAT")
	e.SetEntities("m", []Entity{{ID: "lampa", Name: "Lampa", Kind: "light", State: "off"}})
	until(t, "nowy stan", func() bool { return u.count("BAT") >= n+2 })
	time.Sleep(100 * time.Millisecond)
	if d := u.count("BAT") - n; d != 2 {
		t.Errorf("wysłano %d obrazków zamiast 2", d)
	}
	u.Close()
	until(t, "odłączenie", func() bool { return e.View().Panel == "" })
}

// Pokrętło może przewijać utwór, a obrót w lewo i w prawo może wykonywać dwa różne polecenia.
func TestKnobMusic(t *testing.T) {
	e, m, _ := setup(t, true)
	act := func(d string) *config.Action { return &config.Action{Entity: "m:radio", Do: d} }
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[0].Knobs = [3]*config.Control{
			{Turn: &config.Turn{Level: "@do", Left: act("prev"), Right: act("next")}, Press: act("toggle"), Hold: act("mute")},
			{Turn: &config.Turn{Entity: "m:radio", Level: "position"}, Press: act("zle")},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	track := func(length float64, at time.Time) {
		e.SetEntities("m", []Entity{{ID: "radio", Name: "Radio", State: "on", Icon: "speaker", Actions: []Choice{{ID: "next", Label: "Następny utwór"}},
			Levels: []Level{{ID: "position", Label: "Przewijanie", Unit: Time, Value: 50, Max: length, At: at.UnixMilli()}}}})
	}
	track(200, time.Now().Add(-10*time.Second))
	turn := func(i, d int) { e.Input(panel.Event{Kind: panel.Turn, Index: i, Delta: d}) }

	for range 4 { // jeden ruch dłonią to kilka ząbków, ale jeden utwór
		turn(0, 1)
	}
	expect(t, m, "radio next")
	if l := e.View().Looks; l[0].Label != "Radio" || l[1].Icon != "skip" {
		t.Errorf("podgląd: %+v", l)
	}
	turn(0, -1) // zmiana kierunku działa od razu
	expect(t, m, "radio prev")
	for range 6 { // powolny, ale jeden ruch
		time.Sleep(stepTime / 3)
		turn(0, -1)
	}
	turn(0, 0)
	if c := m.take(); len(c) != 0 {
		t.Errorf("jeden ruch, wiele utworów: %q", c)
	}
	e.press(panel.Knob, 0, 0)
	expect(t, m, "radio toggle")
	e.press(panel.Knob, 0, holdTime+50*time.Millisecond)
	expect(t, m, "radio mute")

	// Od odczytu minęło 10 s, a utwór gra dalej. Trzy ząbki po 10 s to jedno przewinięcie.
	track(200, time.Now().Add(-9700*time.Millisecond))
	for range 3 {
		turn(1, 1)
		time.Sleep(20 * time.Millisecond)
	}
	if l := e.View().Looks; l[1].Big != "1:30" {
		t.Errorf("czas: %+v", l[1])
	}
	var got []string
	until(t, "przewinięcie", func() bool { got = append(got, m.take()...); return len(got) > 0 })
	time.Sleep(400 * time.Millisecond)
	if got = append(got, m.take()...); len(got) != 1 || !strings.HasPrefix(got[0], "radio position=90") {
		t.Errorf("przewijanie: %q", got)
	}

	// Po zmianie utworu przewijanie zaczyna od miejsca w nowym utworze, a nie w poprzednim.
	turn(1, 1)
	next := func() {
		if err := e.Do(config.Action{Entity: "m:inny", Do: "next"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(700 * time.Millisecond)
	}
	next()
	if c := m.take(); len(c) != 1 || c[0] != "inny next" {
		t.Errorf("przewijanie trafiło w nowy utwór: %q", c)
	}
	track(200, time.Now())
	turn(1, 1)
	if l := e.View().Looks; l[1].Big != "1:00" {
		t.Errorf("nowy utwór: %+v", l[1])
	}
	m.set(true)
	until(t, "odmowa przewinięcia", func() bool { return e.View().Looks[0].Label == "Błąd" })
	m.set(false)
	m.take()

	// Radio nie ma długości, więc obrót nic nie robi. Samo upływanie czasu nie budzi przeglądarki.
	v := e.View().Version
	track(200, time.Now())
	if e.View().Version != v {
		t.Error("upływ czasu uznany za zmianę stanu")
	}
	track(0, time.Now())
	time.Sleep(3100 * time.Millisecond)
	turn(1, 1)
	time.Sleep(700 * time.Millisecond)
	if c := m.take(); len(c) != 0 {
		t.Errorf("przewijanie radia: %q", c)
	}
	e.press(panel.Knob, 1, 0)
	until(t, "błąd pokrętła", func() bool { return e.View().Looks[0].Label == "Błąd" })
}

// Zmiana strony ani komunikat na panelu nie mogą zamienić krótkiego naciśnięcia w przytrzymanie.
func TestHoldInterrupted(t *testing.T) {
	e, m, _ := setup(t, true)
	key := panel.Event{Kind: panel.Key, Index: 0, Down: true}
	up := panel.Event{Kind: panel.Key, Index: 0}
	e.Input(key)
	e.press(panel.Round, 2, 0)
	until(t, "druga strona", func() bool { return e.View().Page == "dwa" })
	e.Input(up)
	time.Sleep(holdTime + 50*time.Millisecond)
	expect(t, m, "lampa toggle")

	e.press(panel.Round, 1, 0)
	until(t, "pierwsza strona", func() bool { return e.View().Page == "dom" })
	gone := make(chan bool, 5)
	e.Dismiss = func() { gone <- true }
	e.Input(key)
	e.Takeover(&Looks{{Big: "1"}})
	e.Input(up)
	time.Sleep(holdTime + 50*time.Millisecond)
	if c := m.take(); len(c) != 0 || len(gone) != 0 {
		t.Errorf("pod komunikatem: %q", c)
	}
	e.press(panel.Knob, 0, 0)
	<-gone
	e.Takeover(nil)

	// Błąd polecenia z poprzedniej strony nie może trafić na inny klawisz.
	e.runFor(config.Action{Entity: "m:lampa", Do: "zle"}, "dwa", 0)
	if l := e.View().Looks[0]; l.Label == "Błąd" {
		t.Error("błąd na klawiszu z innej strony")
	}
}

// slow to moduł, który potrzebuje chwili na przyjęcie poziomu.
type slow struct {
	module
	mu  sync.Mutex
	log []string
}

func (s *slow) add(x string) { s.mu.Lock(); s.log = append(s.log, x); s.mu.Unlock() }
func (s *slow) Action(_ context.Context, id, a, _ string) error {
	s.add(id + " " + a)
	return nil
}
func (s *slow) Level(_ context.Context, id, l string, v float64) error {
	time.Sleep(60 * time.Millisecond)
	s.add(fmt.Sprintf("%s %s=%v", id, l, v))
	return nil
}

// Naciśnięcie pokrętła zaraz po obrocie czeka na ustawiony czas, a minutnik pokazuje się na klawiszach.
func TestKnobTimer(t *testing.T) {
	e, _, _ := setup(t, true)
	s := &slow{}
	e.SetProvider("t", s)
	e.SetEntities("t", []Entity{{ID: "own", Name: "Minutnik", Kind: "timer", Icon: "timer", State: "info", Big: "5:00", Label: "Sekundy", Levels: []Level{{ID: "set", Label: "Minuty", Value: 5, Max: 180, Unit: " min", Step: 1}}}})
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Layout.Pages[0].Knobs[2] = &config.Control{Turn: &config.Turn{Entity: "t:own", Level: "set", Step: 10}, Press: &config.Action{Entity: "t:own", Do: "step"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	for range 3 {
		e.Input(panel.Event{Kind: panel.Turn, Index: 2, Delta: 1})
	}
	if l := e.View().Looks[1]; l.Big != "8 min" {
		t.Errorf("obrót: %+v", l)
	}
	e.press(panel.Knob, 2, 0)
	until(t, "naciśnięcie", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return slices.Contains(s.log, "own step") })
	s.mu.Lock()
	if n := len(s.log); s.log[n-1] != "own step" || s.log[n-2] != "own set=8" {
		t.Errorf("kolejność: %q", s.log)
	}
	s.mu.Unlock()
	until(t, "minutnik na klawiszach", func() bool { l := e.View().Looks; return l[0].Label == "Minutnik" && l[1].Label == "Sekundy" })
	// Naciśnięcie zmienia znaczenie poziomu, więc następny obrót liczy od wartości z modułu, a nie od poprzedniego celu.
	e.Input(panel.Event{Kind: panel.Turn, Index: 2, Delta: 1})
	if l := e.View().Looks[1]; l.Big != "6 min" {
		t.Errorf("obrót po naciśnięciu: %+v", l)
	}
	// Własna nazwa nie ukrywa tego, co się teraz ustawia.
	if err := e.Cfg.Update(func(c *config.Config) error { c.Names = map[string]string{"t:own": "Kuchnia"}; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	e.press(panel.Knob, 2, 0)
	until(t, "nazwa i pole", func() bool { l := e.View().Looks; return l[0].Label == "Kuchnia" && l[1].Label == "Sekundy" })
}

// Po zmianie rozmiaru obrazków panel jest czyszczony i rysowany od nowa w nowej wielkości.
func TestImageSize(t *testing.T) {
	e, _, u := setup(t, true)
	time.Sleep(50 * time.Millisecond)
	clears := u.count("CLE")
	sizes := func() int { // ile obrazków JPEG ma wymiar 76 × 76
		u.mu.Lock()
		defer u.mu.Unlock()
		return bytes.Count(u.out.Bytes(), []byte{0xFF, 0xC0, 0, 17, 8, 0, 76, 0, 76})
	}
	if sizes() != 0 {
		t.Fatal("76 px przed zmianą")
	}
	if err := e.Cfg.Update(func(c *config.Config) error { c.Panel.ImageSize = 76; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	until(t, "sześć nowych obrazków", func() bool { return sizes() == 6 })
	if n := u.count("CLE"); n != clears+1 {
		t.Errorf("czyszczenie: %d, było %d", n, clears)
	}
}

// edytor sprawdza ustawianie klawiszy samymi pokrętłami i przyciskami.
func TestEditOnPanel(t *testing.T) {
	e, m, _ := setup(t, true)
	e.Title = func(string) string { return "Moduł M" }
	list := []Entity{
		{ID: "lampa", Name: "Lampa", Kind: "light", State: "on", Icon: "lamp", Actions: []Choice{{ID: "toggle", Label: "Przełącz"}, {ID: "off", Label: "Wyłącz"}}},
		{ID: "okl", Name: "Okładka", Kind: "cover", State: "off", Icon: "note", Actions: []Choice{{ID: "toggle", Label: "Graj"}}}}
	for i := range 7 {
		list = append(list, Entity{ID: fmt.Sprint("r", i), Name: fmt.Sprint("Radio ", i), State: "off", Icon: "radio", Actions: []Choice{{ID: "play", Label: "Graj"}, {ID: "stop", Label: "Zatrzymaj"}}})
	}
	e.SetEntities("m", list)
	turn := func(d int) { e.Input(panel.Event{Kind: panel.Turn, Index: big, Delta: d}) }
	keys := func(p int) []*config.Key { return e.Cfg.Get().Pages[p].Keys }
	// tap naciska kafelek z podanym napisem, tak jak człowiek.
	tap := func(name string) {
		t.Helper()
		for i, l := range e.View().Looks {
			if l.Label == name || l.Text == name {
				e.press(panel.Key, i, 0)
				return
			}
		}
		t.Fatalf("nie widać kafelka %q: %+v", name, e.View().Looks)
	}

	hint := func() bool { return e.View().Looks[1].Text == "trzymaj dalej" }
	e.Input(panel.Event{Kind: panel.Round, Index: 1, Down: true})
	until(t, "podpowiedź o trzymaniu", hint)
	e.Input(panel.Event{Kind: panel.Round, Index: 1})
	if hint() || e.View().Editing {
		t.Error("podpowiedź została po puszczeniu")
	}
	e.Input(panel.Event{Kind: panel.Round, Index: 1, Down: true})
	until(t, "ustawianie", func() bool { return e.View().Editing })
	e.Input(panel.Event{Kind: panel.Round, Index: 1})
	if l := e.View().Looks; l[1].Text != "Dom" || l[1].Label != "1 z 4" || l[3].Label != "Zakończ" {
		t.Errorf("opis: %+v", l)
	}
	e.press(panel.Key, 1, 0) // chowa opis, a nie otwiera klawisza, którego nie widać
	if l := e.View().Looks; !l[0].Frame || l[3].Big != "+" {
		t.Errorf("widok strony: %+v", l)
	}
	e.press(panel.Key, 3, 0) // wolny klawisz: moduł, urządzenie, gotowe
	tap("Moduł M")
	if l := e.View().Looks; l[5].Label != "1 z 3" || l[3].Label != "Wstecz" {
		t.Errorf("urządzenia: %+v", l)
	}
	turn(1)
	tap("Radio 3")
	k := keys(0)[3]
	if k == nil || k.Entity != "m:r3" || k.Press == nil || k.Press.Do != "play" || e.View().Layout != 1 {
		t.Fatalf("nowy klawisz: %+v", k)
	}
	if l := e.View().Looks; l[4].Big != "+" {
		t.Errorf("po wyborze powinna być strona: %+v", l)
	}

	e.press(panel.Key, 3, 0) // zajęty: menu
	tap("Działanie")
	tap("Naciśnięcie")
	tap("Zatrzymaj")
	tap("Trzymanie")
	tap("Graj")
	e.press(panel.Round, left, 0) // z działania do menu
	tap("Wygląd")
	tap("Kolor tła")
	tap("Bursztyn")
	if k := keys(0)[3]; k.Press.Do != "stop" || k.Hold == nil || k.Hold.Do != "play" || k.Looks["on"].Bg != "#FFB020" || k.Looks["off"].Bg != "" {
		t.Errorf("zmieniony klawisz: %+v", k)
	}
	tap("Ikona")
	for range 200 {
		turn(1)
	}
	e.press(panel.Key, 0, 0)
	if k := keys(0)[3]; k.Looks["off"].Icon == "" || k.Looks["on"].Bg != "#FFB020" {
		t.Errorf("ikona: %+v", k)
	}
	tap("Wstecz")
	tap("Zmień")
	tap("Moduł M")
	tap("Okładka")
	tap("Wygląd")
	tap("Kolor tła")
	tap("Bursztyn") // w ciszy, ale musi być widać także, gdy coś gra
	if k := keys(0)[3]; k.Entity != "m:okl" || k.Looks["info"].Bg != "#FFB020" {
		t.Errorf("okładka: %+v", k)
	}
	tap("Wstecz")

	tap("Przenieś") // na inną stronę, z zamianą
	turn(1)
	if l := e.View().Looks; l[1].Text != "Dwa" || l[3].Label != "Wstecz" {
		t.Errorf("strona przy przenoszeniu: %+v", l)
	}
	e.press(panel.Key, 0, 0)
	e.press(panel.Key, 5, 0)
	if a, b := keys(0)[3], keys(1)[5]; a != nil || b == nil || b.Entity != "m:okl" {
		t.Errorf("przeniesienie: %+v %+v", a, b)
	}
	e.press(panel.Key, 5, 0)
	tap("Usuń")
	tap("Wstecz")
	if keys(1)[5] == nil {
		t.Error("cofnięcie usunęło klawisz")
	}
	tap("Usuń")
	tap("Usuń")
	if keys(1)[5] != nil {
		t.Error("klawisz nie został usunięty")
	}

	for range 2 { // wygaszacz jest za ostatnią stroną i nie ma poleceń
		turn(1)
	}
	e.press(panel.Key, 1, 0)
	e.press(panel.Key, 0, 0)
	if l := e.View().Looks; slices.ContainsFunc(l[:], func(l render.Look) bool { return l.Label == "Działanie" }) {
		t.Error("wygaszacz nie wykonuje poleceń")
	}
	tap("Zmień")
	tap("Moduł M")
	tap("Lampa")
	if k := e.Cfg.Get().Saver.Keys[0]; k.Entity != "m:lampa" || k.Press != nil {
		t.Errorf("wygaszacz: %+v", k)
	}
	e.press(panel.Round, big, 0) // środkowy kończy z każdego miejsca
	if e.View().Editing || len(m.take()) != 0 {
		t.Error("ustawianie wykonało polecenie albo się nie skończyło")
	}
}

// Strony i podstrony dodaje się i usuwa z planszy z nazwą strony.
func TestEditPages(t *testing.T) {
	e, _, _ := setup(t, true)
	pages := func() (out string) {
		for _, p := range e.Cfg.Get().Pages {
			out += p.Name
			if p.Parent != "" {
				out += "^"
			}
			if p.Rounds[left] != nil {
				out += "*"
			}
			out += ","
		}
		return
	}
	tap := func(name string) {
		t.Helper()
		for i, l := range e.View().Looks {
			if l.Label == name || l.Text == name {
				e.press(panel.Key, i, 0)
				return
			}
		}
		t.Fatalf("nie widać kafelka %q: %+v", name, e.View().Looks)
	}
	check := func(name, want string) {
		t.Helper()
		if l := e.View().Looks; l[1].Text != name || l[0].Label != "Strony" {
			t.Errorf("plansza: %+v, powinno być %s", l, name)
		}
		if got := pages(); got != want {
			t.Errorf("strony: %s, powinno być %s", got, want)
		}
	}
	old := pages()
	if old != "Dom,Dwa,Trzy," {
		t.Fatal(old)
	}
	if err := e.Do(config.Action{Entity: "core:panel", Do: "setup"}); err != nil {
		t.Fatal(err)
	}
	tap("Strony")
	tap("Dodaj stronę")
	check("Strona 4", old+"Strona 4,")
	tap("Strony")
	tap("Dodaj podstronę")
	check("Strona 4 › Podstrona 1", old+"Strona 4*,Podstrona 1^,")
	tap("Strony")
	tap("Dodaj podstronę") // z podstrony dodaje kolejną obok niej
	check("Strona 4 › Podstrona 2", old+"Strona 4*,Podstrona 1^,Podstrona 2^,")
	e.press(panel.Key, 1, 0) // chowa planszę
	if l := e.View().Looks; l[0].Big != "+" {
		t.Errorf("pusta podstrona: %+v", l)
	}
	e.press(panel.Knob, big, 0) // i przywołuje
	tap("Strony")
	tap("Usuń stronę")
	tap("Wstecz")
	tap("Usuń stronę")
	tap("Usuń")
	check("Strona 4", old+"Strona 4*,Podstrona 1^,")
	tap("Strony")
	tap("Usuń stronę")
	if l := e.View().Looks; l[1].Text != "Usunąć z podstronami?" {
		t.Errorf("pytanie: %+v", l)
	}
	tap("Usuń")
	check("Trzy", old)
	e.Input(panel.Event{Kind: panel.Turn, Index: big, Delta: 1}) // wygaszacz
	tap("Strony")
	tap("Dodaj stronę")
	check("Strona 4", old+"Strona 4,")
	for range 3 { // ostatniej strony usunąć się nie da
		tap("Strony")
		tap("Usuń stronę")
		tap("Usuń")
	}
	tap("Strony")
	if l := e.View().Looks; pages() != "Dom," || slices.ContainsFunc(l[:], func(l render.Look) bool { return l.Label == "Usuń stronę" }) {
		t.Errorf("ostatnia strona: %s %+v", pages(), l)
	}
	set := func(f func(*config.Config)) {
		if err := e.Cfg.Update(func(c *config.Config) error { f(c); return nil }); err != nil {
			t.Fatal(err)
		}
		e.Reload()
	}
	tap("Dodaj podstronę") // pierwsza strona zachowuje swoje przyciski
	check("Dom › Podstrona 1", "Dom,Podstrona 1^,")
	tap("Strony")
	tap("Usuń stronę")
	tap("Usuń")
	check("Dom", "Dom,")

	// Po usunięciu pierwszej strony następna musi mieć wyjście, a przytrzymanie przycisku zostaje.
	tap("Strony")
	tap("Dodaj stronę")
	tap("Strony")
	tap("Dodaj podstronę")
	check("Strona 2 › Podstrona 1", "Dom,Strona 2*,Podstrona 1^,")
	set(func(c *config.Config) {
		c.Pages[1].Rounds[left].Hold = &config.Action{Entity: "core:lights", Do: "run"}
	})
	for e.View().Looks[1].Text != "Dom" {
		e.Input(panel.Event{Kind: panel.Turn, Index: big, Delta: 1})
	}
	tap("Strony")
	tap("Usuń stronę")
	tap("Usuń")
	if r := e.Cfg.Get().Pages[0].Rounds; r[right] != nil || r[left] == nil || r[left].Hold == nil || r[left].Press.Do != "prev" {
		t.Errorf("przyciski pierwszej strony: %+v", r)
	}
}

func TestEditSurvivesChanges(t *testing.T) {
	e, _, _ := setup(t, true)
	lamp := Entity{ID: "lampa", Name: "Lampa", State: "on", Icon: "lamp", Actions: []Choice{{ID: "toggle", Label: "Przełącz"}, {ID: "off", Label: "Wyłącz"}}}
	start := func() {
		t.Helper()
		e.mu.Lock()
		e.asleep, e.lastInput = true, time.Now().Add(-time.Hour) // z przeglądarki, gdy panel śpi
		e.mu.Unlock()
		if err := e.Do(config.Action{Entity: "core:panel", Do: "setup"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(400 * time.Millisecond)
		if v := e.View(); !v.Editing || v.Asleep {
			t.Fatalf("ustawianie się nie utrzymało: %+v", v)
		}
		e.press(panel.Key, 1, 0) // chowa opis
	}
	set := func(f func(*config.Config)) {
		t.Helper()
		if err := e.Cfg.Update(func(c *config.Config) error { f(c); return nil }); err != nil {
			t.Fatal(err)
		}
		e.Reload()
	}
	e.SetEntities("m", []Entity{lamp})
	// Urządzenie znika na każdym z ekranów.
	for v := viewHome; v <= viewDevices; v++ {
		start()
		e.press(panel.Key, 0, 0)
		e.mu.Lock()
		e.edit.show(v)
		e.edit.group, e.edit.from, e.edit.page = "m", "dom", 1
		e.mu.Unlock()
		e.SetEntities("m", nil)
		_ = e.View()
		e.press(panel.Key, 5, 0)
		e.press(panel.Key, 0, 0)
		_ = e.View()
		e.SetEntities("m", []Entity{lamp})
		set(func(c *config.Config) {
			c.Pages[0].Keys = []*config.Key{{Entity: "m:lampa"}, {Entity: "m:lampa"}}
		})
		if err := e.Do(config.Action{Entity: "core:page.dwa", Do: "open"}); err != nil {
			t.Fatal(err)
		}
		if e.View().Editing {
			t.Error("zmiana strony nie zakończyła ustawiania")
		}
		_ = e.Do(config.Action{Entity: "core:page.dom", Do: "open"})
	}
	start()
	e.press(panel.Key, 1, 0)
	set(func(c *config.Config) { c.Pages[0].Keys[1] = nil }) // usunięty w przeglądarce
	if l := e.View().Looks; l[1].Big != "+" {
		t.Errorf("menu usuniętego klawisza: %+v", l)
	}
	set(func(c *config.Config) { c.Pages = c.Pages[1:] })
	if e.View().Editing {
		t.Error("ustawianie strony, której nie ma")
	}
}

func TestSubpages(t *testing.T) {
	e, _, _ := setup(t, true)
	nav := func(do string) *config.Control {
		return &config.Control{Press: &config.Action{Entity: "core:nav", Do: do}}
	}
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages = []config.Page{{ID: "a", Name: "Dom"}, {ID: "m2", Name: "Radio", Parent: "m"}, {ID: "m", Name: "Muzyka"}, {ID: "z", Name: "Ogród"}, {ID: "m3", Name: "Filmy", Parent: "m"}, {ID: "x", Name: "Sierota", Parent: "brak"}, {ID: "y", Name: "Za głęboko", Parent: "m3"}}
		c.Rounds = [config.Rounds]*config.Control{nav("prev"), nav("home"), nav("next")}
		c.Pages[2].Rounds = [config.Rounds]*config.Control{nav("subprev"), nil, nav("subnext")}
		c.Pages[4].Rounds[0] = nav("up")
		c.Pages[2].Knobs[0] = &config.Control{Turn: &config.Turn{Entity: "core:nav", Level: "@sub"}}
		c.Knobs[0] = &config.Control{Turn: &config.Turn{Entity: "core:nav", Level: "@page"}}
		return c.Layout.Check(config.Main)
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	var got []string
	for _, p := range e.Cfg.Get().Pages {
		got = append(got, p.ID+"/"+p.Parent)
	}
	if want := []string{"a/", "m/", "m2/m", "m3/m", "z/", "x/", "y/"}; !slices.Equal(got, want) {
		t.Fatalf("kolejność stron: %q", got)
	}
	at := func(want string) {
		t.Helper()
		time.Sleep(20 * time.Millisecond)
		if v := e.View().Page; v != want {
			t.Errorf("strona %q zamiast %q", v, want)
		}
	}
	e.Do(config.Action{Entity: "core:page.a", Do: "open"})
	for _, step := range []struct {
		round int
		want  string
	}{{2, "m"}, {2, "m2"}, {2, "m3"}, {2, "m"}, {0, "m3"}, {0, "m"}, {0, "m3"}, {1, "a"}, {0, "y"}, {2, "a"}, {2, "m"}, {2, "m2"}, {1, "a"}} {
		e.press(panel.Round, step.round, 0)
		at(step.want)
	}
	turn := func(d int) { e.Input(panel.Event{Kind: panel.Turn, Delta: d}) }
	turn(1)
	at("m")
	turn(1)
	at("m2") // tu pokrętło jest z ustawień strony Muzyka
	turn(-2)
	at("m3")
	e.Do(config.Action{Entity: "core:nav", Do: "next"}) // z podstrony na stronę za całą grupą
	at("z")
	e.Do(config.Action{Entity: "core:nav", Do: "subnext"}) // bez podstron nic się nie dzieje
	at("z")
	e.Do(config.Action{Entity: "core:page.m2", Do: "open"})
	at("m2")
	if x, _ := e.entity("core:page.m2"); x.Name != "Radio" || x.Detail != "Muzyka › Radio" {
		t.Errorf("podstrona na liście: %+v", x)
	}
	e.Do(config.Action{Entity: "core:nav", Do: "up"})
	at("m")
	e.Do(config.Action{Entity: "core:nav", Do: "up"})
	at("a")
}

// Co robi obrót, może też robić klawisz.
// Termostat zmienia się co pół stopnia, a poprawka temperatury co dwie dziesiąte.
func TestFineSteps(t *testing.T) {
	e, m, _ := setup(t, true)
	e.SetEntities("m", []Entity{{ID: "grzejnik", Name: "Grzejnik", Kind: "climate", State: "on", Icon: "heater", Levels: []Level{{ID: "temp", Label: "Temperatura", Value: 21, Min: 5, Max: 30, Unit: "°", Step: 0.5}, {ID: "set", Label: "Poprawka", Value: 0, Min: -1, Max: 1, Unit: "°", Step: 0.2}}}})
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[0].Knobs[0] = &config.Control{Turn: &config.Turn{Entity: "m:grzejnik", Level: "temp"}}
		c.Pages[0].Knobs[1] = &config.Control{Turn: &config.Turn{Entity: "m:grzejnik", Level: "set"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	e.turn(0, *e.Cfg.Get().Pages[0].Knobs[0].Turn, -1)
	expect(t, m, "grzejnik temp=20.5")
	if l := e.View().Looks; l[1].Big != "20,5°" {
		t.Errorf("napis: %+v", l[1])
	}
	e.turn(0, *e.Cfg.Get().Pages[0].Knobs[0].Turn, -1)
	expect(t, m, "grzejnik temp=20")
	e.turn(1, *e.Cfg.Get().Pages[0].Knobs[1].Turn, 1)
	expect(t, m, "grzejnik set=0.2")
	e.turn(1, *e.Cfg.Get().Pages[0].Knobs[1].Turn, 2)
	expect(t, m, "grzejnik set=0.6")
}

func TestTurnKeys(t *testing.T) {
	e, m, _ := setup(t, true)
	set := func(max float64) {
		e.SetEntities("m", []Entity{
			{ID: "gra", Name: "Gra", Kind: "speaker", State: "on", Icon: "speaker", Actions: []Choice{{ID: "toggle", Label: "Graj"}, {ID: "next", Label: "Następny"}},
				Levels: []Level{{ID: "volume", Label: "Głośność", Value: 40}, {ID: "position", Label: "Przewijanie", Unit: Time, Value: 60, Max: max}},
				Lists:  []List{{ID: "songs", Label: "Utwór", Items: []Item{{ID: "u"}}}, {ID: "albums", Label: "Album", At: 1, Items: []Item{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}, {ID: "c", Name: "C"}}}, {ID: "playlists", Label: "Playlista", At: -1, Empty: "Dodaj playlisty"}}},
			{ID: "gra.cover", Name: "Okładka", Kind: "cover", State: "info", Card: &Item{Name: "Utwór"}, Actions: []Choice{{ID: "toggle", Label: "Graj"}}},
			{ID: "klima", Name: "Klima", State: "off", Icon: "ac", Actions: []Choice{{ID: "warmer", Label: "Cieplej"}}, Levels: []Level{{ID: "temp", Label: "Temperatura", Value: 22, Min: 16, Max: 30, Unit: "°"}, {ID: "fan", Label: "Nawiew", Value: 40}}},
			{ID: "minutnik", Name: "Minutnik", Kind: "timer", State: "off", Levels: []Level{{ID: "set", Label: "Minuty", Step: 1, Max: 180}}},
		})
	}
	set(200)
	ids := func(id string) (out []string) {
		for _, x := range e.Entities() {
			if x.ID == id {
				for _, a := range x.Actions {
					out = append(out, a.ID)
				}
			}
		}
		return
	}
	music := []string{"@up:volume", "@down:volume", "@up:position", "@down:position", "@next:albums", "@prev:albums", "@next:playlists", "@prev:playlists"}
	for id, want := range map[string][]string{
		"m:gra": append([]string{"toggle", "next", "@panel"}, music...), "m:gra.cover": append([]string{"toggle"}, music...), "m:klima": {"warmer", "@panel", "@up:fan", "@down:fan"}, "m:minutnik": nil,
		"core:panel": {"sleep", "saver", "setup", "@up:brightness", "@down:brightness"}, "core:playing": append([]string{"toggle", "@cover", "next", "prev", "@panel"}, music...)} {
		if got := ids(id); !slices.Equal(got, want) {
			t.Errorf("polecenia %s: %q", id, got)
		}
	}
	key := func(entity, do, value string) *config.Key {
		return &config.Key{Entity: entity, Press: &config.Action{Entity: entity, Do: do, Value: value}}
	}
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[0].Keys = []*config.Key{key("m:gra", "@up:volume", ""), key("m:gra", "@down:volume", "10"), key("m:gra.cover", "@up:position", ""), key("m:gra", "@next:albums", ""), key("m:klima", "@down:fan", ""), key("core:playing", "@prev:playlists", "")}
		c.Pages[0].Rounds[0] = &config.Control{Press: &config.Action{Entity: "m:gra", Do: "@up:volume"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	look := func(i int, icon, label string) {
		t.Helper()
		if l := e.View().Looks[i]; l.Icon != icon || l.Label != label || l.State != "info" || l.Big != "" || l.Text != "" || l.Full {
			t.Errorf("klawisz %d: %+v", i+1, l)
		}
	}
	look(0, "volume-up", "40%")
	look(1, "volume-down", "40%")
	look(2, "forward", "+15 s")
	look(3, "album-next", "Album")
	look(4, "minus", "Nawiew")
	look(5, "list-prev", "Playlista")
	e.press(panel.Key, 0, 0)
	expect(t, m, "gra volume=45")
	look(0, "volume-up", "45%") // od razu nowy poziom, a pozostałych klawiszy nic nie zasłania
	look(4, "minus", "Nawiew")
	e.press(panel.Key, 0, 0)
	expect(t, m, "gra volume=50")
	e.press(panel.Key, 1, 0)
	expect(t, m, "gra volume=40")
	e.press(panel.Key, 4, 0)
	expect(t, m, "klima fan=30")
	if l := e.View().Looks; l[1].Big != "30%" || l[1].Label != "nawiew" { // tego poziomu na klawiszu nie widać
		t.Errorf("poziom po naciśnięciu: %+v", l)
	}
	e.press(panel.Round, 0, 0)
	expect(t, m, "gra volume=45")
	if l := e.View().Looks; l[1].Big != "45%" {
		t.Errorf("poziom po przycisku: %+v", l)
	}
	e.press(panel.Key, 2, 0)
	expect(t, m, "gra position=75")
	e.press(panel.Key, 3, 0)
	e.press(panel.Key, 3, 0) // po ostatnim jest pierwszy
	time.Sleep(50 * time.Millisecond)
	if l := e.View().Looks; l[2].Text != "A" || l[5].Big != "1 z 3" {
		t.Errorf("podgląd albumu: %+v", l)
	}
	expect(t, m, "gra pick:albumsa")
	if err := e.Cfg.Update(func(c *config.Config) error { // kroki sceny idą naraz, więc żaden nie może czekać na podgląd
		c.Scenes = []config.Scene{{ID: "s", Name: "S", Steps: []config.Action{{Entity: "m:gra", Do: "@next:albums"}, {Entity: "m:gra.cover", Do: "@prev:albums"}, {Entity: "core:nav", Do: "home"}}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	m.take()
	if err := e.Do(config.Action{Entity: "core:scene.s", Do: "run"}); err != nil {
		t.Error(err)
	}
	if c := m.take(); len(c) != 2 || !slices.Contains(c, "gra pick:albumsc") || !slices.Contains(c, "gra pick:albumsa") {
		t.Errorf("scena: %q", c)
	}
	e.press(panel.Key, 5, 0)
	time.Sleep(50 * time.Millisecond)
	if l := e.View().Looks; l[1].Text != "Dodaj playlisty" {
		t.Errorf("pusta lista: %+v", l)
	}
	set(0) // radio: nie ma czego przewijać
	if err := e.Do(config.Action{Entity: "m:gra", Do: "@up:position"}); err == nil {
		t.Error("przewinięto radio")
	}
	if err := e.Do(config.Action{Entity: "m:brak", Do: "@up:volume"}); err == nil {
		t.Error("nieznane urządzenie bez błędu")
	}
	if err := e.Do(config.Action{Entity: "core:panel", Do: "@down:brightness", Value: "20"}); err != nil {
		t.Error(err)
	}
}

// Urządzenie, którego ustawienia i odczyty są osobnymi pozycjami, pokazuje je na ekranie sterowania.
func TestControlParts(t *testing.T) {
	e, m, _ := setup(t, true)
	choice := func(now string, n int) (a []Choice) {
		a = []Choice{{ID: "next", Label: "Następny"}}
		for i := range n {
			a = append(a, Choice{ID: fmt.Sprint("=", i), Label: fmt.Sprint("Program ", i), On: fmt.Sprint(i) == now})
		}
		return
	}
	set := func(state, program string) {
		e.SetEntities("m", []Entity{
			{ID: "pralka", Name: "Pralka", Kind: "value", State: state, Icon: "washer", Status: "Gotowe do pracy", Actions: []Choice{{ID: "refresh", Label: "Odśwież"}}},
			{ID: "pralka.drzwi", Of: "pralka", Part: "Drzwi", Name: "Pralka: drzwi", Kind: "value", State: "off", Label: "Zamknięte", Status: "Zamknięte"},
			{ID: "pralka.program", Of: "pralka", Part: "Program", Name: "Pralka: program", Kind: "choice", State: "info", Status: "Program " + program, Actions: choice(program, 9)},
			{ID: "pralka.temp", Of: "pralka", Part: "Temperatura", Name: "Pralka: temperatura", Kind: "choice", State: "info", Big: "40°", Actions: choice("1", 2)},
			{ID: "pralka.start", Of: "pralka", Part: "Start", Name: "Pralka: start", Kind: "button", State: "on", Icon: "play", Actions: []Choice{{ID: "run", Label: "Start"}}},
			{ID: "pralka.stop", Of: "pralka", Part: "Stop", Name: "Pralka: stop", Kind: "button", State: "off", Icon: "stop", Actions: []Choice{{ID: "run", Label: "Stop"}}},
			{ID: "pralka.brak", Of: "pralka", Part: "Brak", Name: "Pralka: brak", Kind: "value", State: "offline"},
			{ID: "pralka.dwa", Of: "pralka", Part: "Dwa", Name: "Pralka: dwa", Kind: "value", State: "info", Big: "2", Skip: true},
			{ID: "gniazdko", Name: "Gniazdko", Kind: "switch", State: "on", Icon: "plug", Actions: []Choice{{ID: "toggle", Label: "Przełącz"}, {ID: "on", Label: "Włącz"}, {ID: "off", Label: "Wyłącz"}}},
			{ID: "gniazdko.moc", Of: "gniazdko", Part: "Pobór mocy", Label: "Pobór mocy", Name: "Gniazdko: pobór mocy", Kind: "value", State: "info", Icon: "bolt", Big: "1240 W", Status: "1240 W"},
			{ID: "gniazdko.za", Of: "gniazdko", Part: "Wyłącz za", Label: "Wyłącz za", Name: "Gniazdko: wyłącz za", Kind: "number", State: "info", Big: "5 min", Levels: []Level{{ID: "set", Label: "Wyłącz za", Value: 5, Min: 0, Max: 60, Unit: " min", Step: 5}}},
			{ID: "czujnik.t", Name: "Salon: temperatura", Label: "Salon", Part: "Temperatura", Kind: "value", State: "info", Icon: "thermometer", Big: "21°", Swap: "czujnik.h"},
			{ID: "czujnik.h", Of: "czujnik.t", Name: "Salon: wilgotność", Label: "Salon", Part: "Wilgotność", Kind: "value", State: "info", Icon: "drop", Big: "45%", Swap: "czujnik.t"},
			{ID: "sam", Name: "Sam", Kind: "value", State: "info", Big: "1"},
			{ID: "sierota", Of: "nie-ma", Name: "Sierota", Kind: "value", State: "info", Big: "1"},
		})
	}
	set("info", "7")
	look := func() string {
		var out []string
		for _, l := range e.View().Looks[:6] {
			out = append(out, strings.Join(strings.Fields(l.Big+" "+l.Text+" ["+l.Label+"]"), " "))
		}
		return strings.Join(out, " | ")
	}
	see := func(want string) {
		t.Helper()
		if got := look(); got != want {
			t.Errorf("widać  %s\nmiało być %s", got, want)
		}
	}
	open := func(id string) {
		t.Helper()
		if err := e.Do(config.Action{Entity: "m:" + id, Do: "@panel"}); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]bool{"pralka": true, "pralka.drzwi": true, "pralka.start": true, "czujnik.t": true, "czujnik.h": true, "sam": false, "sierota": false} {
		e.mu.Lock()
		x := e.entities["m:"+id]
		e.mu.Unlock()
		if x.can("@panel") != want {
			t.Errorf("%s: ekran sterowania %v", id, !want)
		}
	}

	open("pralka.drzwi") // odczyt otwiera całe urządzenie
	see("Gotowe do pracy [Pralka] | [Start] | Program 7 [Program] | [Wstecz] | 40° [Temperatura] | [1 z 2]")
	e.press(panel.Key, 1, 0)
	expect(t, m, "pralka.start run")
	e.press(panel.Key, 4, 0) // mało możliwości: kolejna od razu
	expect(t, m, "pralka.temp next")
	e.press(panel.Key, 2, 0) // dużo: lista, otwarta na tym, co jest wybrane
	see("Program 4 [] | Program 5 [] | Program 6 [] | [Wstecz] | Program 7 [] | [2 z 3]")
	e.press(panel.Key, 1, 0)
	expect(t, m, "pralka.program =5")
	see("Gotowe do pracy [Pralka] | [Start] | Program 7 [Program] | [Wstecz] | 40° [Temperatura] | [1 z 2]")
	e.press(panel.Key, 5, 0)
	see("[Stop] | Zamknięte [Drzwi] | [] | [Wstecz] | [] | [2 z 2]")
	e.press(panel.Key, 1, 0) // cały opis
	if l := e.View().Looks; l[1].Text != "Zamknięte" || l[0].Text != "Drzwi" {
		t.Errorf("opis odczytu: %+v", l[:3])
	}
	e.press(panel.Key, 1, 0)
	e.press(panel.Key, 3, 0)
	if look() == "" || e.control != nil {
		t.Error("ekran się nie zamknął")
	}

	open("gniazdko") // ustawienie z liczbą zajmuje wolne pokrętło
	see("[Wyłącz] | 5 min [wyłącz za] | [Wyłącz za] | [Wstecz] | 1240 W [Pobór mocy] | []")
	e.press(panel.Key, 1, 0) // liczbę zmienia pokrętło, a naciśnięty klawisz mówi które
	if l := e.View().Looks[1]; l.Text != "Kręć dużym pokrętłem" || l.State != "on" {
		t.Errorf("podpowiedź: %+v", l)
	}
	quiet(t, m)
	e.Input(panel.Event{Kind: panel.Turn, Index: big, Delta: 1})
	expect(t, m, "gniazdko.za set=10")
	open("czujnik.h")
	see("21° [Temperatura] | 45% [Wilgotność] | [] | [Wstecz] | [] | []")
	set("offline", "7") // główny wpis nie ma danych, ale reszta przychodzi
	open("pralka.start")
	see("Gotowe do pracy [Pralka] | [Start] | Program 7 [Program] | [Wstecz] | 40° [Temperatura] | [1 z 2]")

	// Czujnik podpisany nazwą urządzenia pokazuje na tym ekranie, co mierzy, także po zmianie nazwy.
	set("info", "7")
	for _, id := range []string{"m:czujnik.t", "m:czujnik.h"} {
		if err := e.Cfg.Update(func(c *config.Config) error { c.Names = map[string]string{id: "Sypialnia"}; return nil }); err != nil {
			t.Fatal(err)
		}
		open("czujnik.h")
		if s := look(); !strings.Contains(s, "45%") || strings.Contains(s, "[Salon]") {
			t.Errorf("po zmianie nazwy %s: %s", id, s)
		}
	}

	// Nowy klawisz z odczytem nie dostaje polecenia, bo naciśnięcie zmienia na nim odczyt.
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, want := range map[string]string{"czujnik.t": "", "pralka": "refresh", "pralka.start": "run", "gniazdko.za": "@panel"} {
		x, got := e.entities["m:"+id], ""
		if a := x.own(); a != nil {
			got = a.Do
		}
		if got != want {
			t.Errorf("%s: nowy klawisz dostaje %q zamiast %q", id, got, want)
		}
	}
}

func TestControl(t *testing.T) {
	e, m, _ := setup(t, true)
	set := func(bri float64, state string) {
		var many []Choice
		for i := range 6 {
			many = append(many, Choice{ID: fmt.Sprint("app:", i), Label: fmt.Sprint("Włącz: Program ", i)})
		}
		e.SetEntities("m", []Entity{
			{ID: "lampa", Name: "Lampa", Kind: "light", State: state, Icon: "lamp", Actions: []Choice{{ID: "toggle", Label: "Przełącz"}, {ID: "on", Label: "Włącz"}, {ID: "off", Label: "Wyłącz"}}, Levels: []Level{{ID: "brightness", Label: "Jasność", Value: bri}}},
			{ID: "klima", Name: "Klima", Kind: "climate", State: "on", Icon: "ac", Actions: append([]Choice{{ID: "toggle", Label: "Przełącz"}, {ID: "off", Label: "Wyłącz"}, {ID: "warmer", Label: "Cieplej"}, {ID: "mode:cool", Label: "Chłodzenie", On: true}, {ID: "mode:next", Label: "Następny tryb"}, {ID: "quiet", Label: "Cichy", On: true}}, many...),
				Levels: []Level{{ID: "temp", Label: "Temperatura", Value: 22, Min: 16, Max: 30, Unit: "°"}, {ID: "fan", Label: "Nawiew", Value: 40}}},
			{ID: "zamek", Name: "Zamek", Kind: "switch", State: "on", Icon: "key", Actions: []Choice{{ID: "on", Label: "Zamknij"}, {ID: "off", Label: "Otwórz"}}},
			{ID: "gra", Name: "Gra", Kind: "speaker", State: "on", Icon: "speaker", Actions: []Choice{{ID: "toggle", Label: "Graj"}, {ID: "pause", Label: "Wstrzymaj"}}, Levels: []Level{{ID: "volume", Label: "Głośność", Value: 30}, {ID: "position", Label: "Przewijanie", Unit: Time, Value: 65, Max: 200}},
				Lists: []List{{ID: "songs", Label: "Wybór utworu", Items: []Item{{ID: "a", Name: "Pierwszy"}, {ID: "b", Name: "Drugi"}}}}},
			{ID: "gra.cover", Name: "Okładka", Kind: "cover", State: "info", Card: &Item{Name: "Pierwszy"}, Actions: []Choice{{ID: "toggle", Label: "Graj"}}},
			{ID: "temp", Name: "Czujnik", Kind: "value", State: "info", Big: "20°"},
		})
	}
	set(40, "on")
	turn := func(k, d int) { e.Input(panel.Event{Kind: panel.Turn, Index: k, Delta: d}) }
	open := func(id string) {
		t.Helper()
		if err := e.Do(config.Action{Entity: id, Do: "@panel"}); err != nil {
			t.Fatal(err)
		}
	}
	shut := func() bool { return e.View().Looks[3].Label != "Wstecz" }
	tap := func(name string) {
		t.Helper()
		for i, l := range e.View().Looks {
			if l.Label == name || l.Text == name || l.Big == name {
				e.press(panel.Key, i, 0)
				return
			}
		}
		t.Fatalf("nie widać kafelka %q: %+v", name, e.View().Looks)
	}

	// Przytrzymanie klawisza bez własnego polecenia otwiera sterowanie, a krótkie naciśnięcie działa po staremu.
	e.press(panel.Key, 1, 0)
	expect(t, m, "lampa zle")
	e.press(panel.Key, 1, holdTime+100*time.Millisecond)
	until(t, "sterowanie", func() bool { return e.View().Looks[1].Big == "40%" && !shut() })
	if l := e.View().Looks; l[0].Label != "Wyłącz" || l[0].State != "on" || l[1].Bar == nil {
		t.Errorf("lampa: %+v", l)
	}
	turn(big, 1)
	expect(t, m, "lampa brightness=42")
	if e.View().Looks[1].Big != "42%" {
		t.Error("nowy poziom nie jest widoczny od razu")
	}
	set(42, "on")
	e.press(panel.Round, right, 0) // reszta kafelków
	tap("50%")
	expect(t, m, "lampa brightness=50")
	e.press(panel.Round, right, 0)

	// Wyłącznik czasowy: ustawia się jak minutnik i wraca na ekran sterowania.
	tap("Wyłącz za")
	if l := e.View().Looks; l[1].Big != "30" || l[3].Label != "Anuluj" {
		t.Errorf("wyłącz za: %+v", l)
	}
	turn(left, 1)
	e.press(panel.Key, 5, 0)
	if l := e.View().Looks; !slices.ContainsFunc(l[:], func(l render.Look) bool { return l.Big == "0:31" && l.Label == "do wyłącz." }) {
		t.Errorf("odliczanie do wyłączenia: %+v", l)
	}
	e.mu.Lock()
	e.offs.set("m:lampa", time.Now())
	e.mu.Unlock()
	expect(t, m, "lampa off")
	e.mu.Lock() // niedostępne: wyłącznik czeka, aż wróci
	e.offs.set("m:lampa", time.Now())
	e.mu.Unlock()
	set(42, "offline")
	time.Sleep(1300 * time.Millisecond)
	if got := m.take(); len(got) != 0 {
		t.Errorf("wyłączanie niedostępnego: %v", got)
	}
	set(42, "on")
	expect(t, m, "lampa off")
	set(0, "off")
	tap("Wstecz")
	if !shut() {
		t.Error("sterowanie się nie zamknęło")
	}

	open("m:klima")
	if l := e.View().Looks; l[1].Big != "22°" || l[0].Big != "40%" || l[2].Label != "Wyłącz" || l[5].Label != "1 z 3" {
		t.Errorf("klimatyzacja: %+v", l)
	}
	turn(left, 1) // lewe zmienia nawiew
	expect(t, m, "klima fan=42")
	e.press(panel.Key, 5, 0)
	if l := e.View().Looks; l[0].Label != "Chłodzenie" || l[1].State != "on" || l[1].Label != "Cichy" {
		t.Errorf("tryb i funkcje: %+v", l)
	}
	tap("Cichy")
	expect(t, m, "klima quiet")
	turn(big, 1) // na dalszych stronach poziom widać przez chwilę na całym panelu
	expect(t, m, "klima temp=23")
	if l := e.View().Looks; l[1].Big != "23°" || l[4].Bar == nil {
		t.Errorf("poziom na drugiej stronie: %+v", l)
	}
	e.press(panel.Round, big, 0) // chowa poziom
	e.press(panel.Round, big, 0)
	if !shut() {
		t.Error("środkowy przycisk nie zamknął sterowania")
	}

	// Okładka i „co teraz gra” prowadzą do głośnika.
	open("core:playing")
	if l := e.View().Looks; l[1].Big != "30%" || l[0].Text != "Pierwszy" || l[0].Label != "Utwór" || l[2].Big != "1:05" {
		t.Errorf("muzyka: %+v", l)
	}
	turn(left, 1)
	if l := e.View().Looks; l[2].Text != "Drugi" {
		t.Errorf("wybór utworu: %+v", l)
	}
	e.press(panel.Knob, left, 0)
	expect(t, m, "gra pick:songsb")
	if shut() {
		t.Error("wybór utworu zamknął sterowanie")
	}
	open("m:zamek") // „off” zamka to „otwórz”, więc bez wyłącznika czasowego
	if l := e.View().Looks; l[0].Label != "Zamknij" || l[1].Label != "Otwórz" || l[2].State != "empty" {
		t.Errorf("zamek: %+v", l)
	}
	if err := e.Do(config.Action{Entity: "m:brak", Do: "@panel"}); err == nil {
		t.Error("sterowanie nieznanym urządzeniem")
	}
	e.SetEntities("m", nil)
	if l := e.View().Looks; l[0].State != "offline" {
		t.Errorf("urządzenie zniknęło: %+v", l)
	}
	e.mu.Lock()
	e.lastInput = time.Now().Add(-controlIdle - time.Second)
	e.mu.Unlock()
	until(t, "powrót na stronę", shut)
}

func TestScroll(t *testing.T) {
	e, m, _ := setup(t, true)
	set := func(at int) {
		e.SetEntities("m", []Entity{{ID: "gra", Name: "Gra", State: "on", Icon: "note", Card: &Item{Name: fmt.Sprint("Utwór ", at)},
			Actions: []Choice{{ID: "toggle", Label: "Graj"}, {ID: "next", Label: "Następny"}, {ID: "prev", Label: "Poprzedni"}},
			Lists:   []List{{ID: "songs", Label: "Utwory", At: at, Items: []Item{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}, {ID: "c", Name: "C", Detail: "Zespół"}}}}}})
	}
	set(0)
	next := config.Action{Entity: "m:gra", Do: "next"}
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[0].Knobs[0] = &config.Control{Turn: &config.Turn{Entity: "m:gra", Level: "list:songs"}, Press: &config.Action{Entity: "m:gra", Do: "toggle"}}
		c.Pages[0].Knobs[1] = &config.Control{Turn: &config.Turn{Level: "@do", Left: &next, Right: &next}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	turn := func(k, d int) { e.Input(panel.Event{Kind: panel.Turn, Index: k, Delta: d}) }
	turn(0, 1)
	turn(0, 1)
	turn(0, 1) // koniec listy
	if l := e.View().Looks; l[2].Text != "C" || l[5].Text != "Zespół" || l[5].Label != "3 z 3" || l[0].Icon != "note" {
		t.Errorf("podgląd bez okładki: %+v", l)
	}
	e.press(panel.Knob, 0, 0)
	expect(t, m, "gra pick:songsc")
	turn(0, -2) // moduł jeszcze nie potwierdził zmiany, więc powrót do A też trzeba wysłać
	expect(t, m, "gra pick:songsa")
	set(1)
	turn(0, 1)
	turn(0, -1) // powrót do tego, co gra: bez polecenia
	time.Sleep(pickTime + 200*time.Millisecond)
	if c := m.take(); len(c) != 0 {
		t.Errorf("niepotrzebne polecenie %q", c)
	}
	turn(1, 1)
	expect(t, m, "gra next")
	set(2)
	if l := e.View().Looks; l[2].Text != "Utwór 2" {
		t.Errorf("po zmianie utworu: %+v", l)
	}
	e.press(panel.Knob, 0, 0)
	expect(t, m, "gra toggle")
}

func TestSaver(t *testing.T) {
	e, m, u := setup(t, true)
	pic := func(st string) Entity {
		return Entity{ID: "okl", Name: "Okładka", Kind: "cover", State: st, Label: "Utwór", Card: &Item{Name: "Utwór", Art: "http://x"}, Actions: []Choice{{ID: "toggle", Label: "x"}}}
	}
	e.Picture = func(mod, url string) string { return "a:" + mod + url }
	e.SetEntities("m", []Entity{{ID: "lampa", Name: "Lampa", State: "on", Levels: []Level{{ID: "jasnosc", Value: 40}}}, pic("info")})
	lit := func(want byte) {
		t.Helper()
		until(t, fmt.Sprint("jasność ", want), func() bool {
			u.mu.Lock()
			defer u.mu.Unlock()
			b := u.out.Bytes()
			i := bytes.LastIndex(b, []byte("CRT\x00\x00LIG"))
			return i >= 0 && i+11 <= len(b) && b[i+10] == want
		})
	}
	hour := time.Now().In(e.Zone()).Hour()
	night := func(from, to int) {
		if err := e.Cfg.Update(func(c *config.Config) error {
			c.Panel.NightFrom, c.Panel.NightTo = (from+24)%24, (to+24)%24
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		e.Reload()
	}
	idle := func() {
		e.mu.Lock()
		e.lastInput = time.Now().Add(-2 * time.Minute)
		e.mu.Unlock()
		until(t, "wygaszacz", func() bool { return e.View().Saver })
	}
	if err := e.Do(config.Action{Entity: "core:page.dwa", Do: "open"}); err != nil {
		t.Fatal(err)
	}
	night(hour+2, hour+4)
	lit(70)
	idle()
	lit(50)
	night(hour-1, hour+2)
	lit(5)
	l := e.View().Looks
	if now := time.Now().In(e.Zone()); l[0].Big != now.Format("2.01") || l[0].Label == "" || l[1].Big != now.Format("15") || l[1].Label != "" || len(l[2].Big) != 2 {
		t.Errorf("data i godzina: %+v", l)
	}
	if l[3].State != "empty" || l[4].State != "empty" || l[5].Icon != "a:mhttp://x" || !l[5].Full {
		t.Errorf("pogoda bez modułu i okładka: %+v", l)
	}
	e.press(panel.Round, 2, 0) // „następna strona” nie może zadziałać
	if v := e.View(); v.Saver || v.Page != "dwa" {
		t.Errorf("po naciśnięciu: %+v", v)
	}
	lit(70)
	if err := e.Do(config.Action{Entity: "core:playing", Do: "toggle"}); err != nil {
		t.Fatal(err)
	}
	expect(t, m, "okl toggle")
	e.SetEntities("m", []Entity{pic("off")})
	if err := e.Do(config.Action{Entity: "core:panel", Do: "saver"}); err != nil {
		t.Fatal(err)
	}
	if l := e.View().Looks; l[5].State != "empty" {
		t.Errorf("okładka w ciszy: %+v", l[5])
	}
	e.Input(panel.Event{Kind: panel.Turn, Index: 2, Delta: 1}) // pokrętło działa od razu
	if v := e.View(); v.Saver || v.Looks[1].Big != "75%" {
		t.Errorf("obrót podczas wygaszacza: %+v", v)
	}
}

// Okładka na wygaszaczu: klawisz ją powiększa, tytuł się odświeża, a naciśnięcie czegokolwiek wraca do wygaszacza.
func TestPoster(t *testing.T) {
	e, _, _ := setup(t, true)
	e.Picture = func(mod, url string) string { return url }
	play := func(state, name string) {
		x := Entity{ID: "okl", Name: "Okładka", Kind: "cover", State: state, Label: name}
		if name != "" {
			x.Card = &Item{Name: name, Detail: "Wykonawca", Art: name}
		}
		e.SetEntities("m", []Entity{{ID: "lampa", Name: "Lampa", State: "on", Levels: []Level{{ID: "jasnosc", Value: 40}}}, x})
	}
	saver := func() {
		t.Helper()
		if err := e.Do(config.Action{Entity: "core:panel", Do: "saver"}); err != nil {
			t.Fatal(err)
		}
	}
	big := func(name string) bool {
		l := e.View().Looks
		return e.View().Saver && l[2].Text == name && l[5].Text == "Wykonawca" && l[0].Icon == name && l[0].Part == 1 && l[4].Part == 4
	}
	small := func() bool { v := e.View(); return v.Saver && v.Looks[0].Big != "" }
	play("info", "Jeden")
	saver()
	if !small() {
		t.Fatalf("bez opcji od razu widać okładkę: %+v", e.View().Looks)
	}
	e.press(panel.Key, 5, 0)
	if !big("Jeden") {
		t.Fatalf("po naciśnięciu okładki: %+v", e.View().Looks)
	}
	if play("info", "Dwa"); !big("Dwa") {
		t.Error("nowy utwór")
	}
	e.Input(panel.Event{Kind: panel.Turn, Index: 1, Delta: 1})
	if !e.View().Saver {
		t.Error("obrót pokrętła zamknął okładkę")
	}
	if err := e.Do(config.Action{Entity: "core:nav", Do: "next"}); err != nil {
		t.Fatal(err)
	}
	if e.View().Saver {
		t.Error("zmiana strony pod okładką")
	}
	saver()
	e.press(panel.Key, 5, 0)
	e.mu.Lock()
	e.cover = "m:okl" // klawisz tego jednego odtwarzacza, a gra inny
	e.mu.Unlock()
	e.SetEntities("m", []Entity{{ID: "okl", Kind: "cover", State: "off", Card: &Item{Name: "Dwa"}}, {ID: "inny", Kind: "cover", State: "info", Card: &Item{Name: "Inny"}}})
	e.mu.Lock()
	e.posterTick(time.Now().Add(2 * time.Minute))
	kept := e.cover
	e.cover = playing
	e.mu.Unlock()
	if kept != "" {
		t.Error("okładka zatrzymanego odtwarzacza została")
	}
	play("info", "Dwa")
	for _, kind := range []panel.Kind{panel.Key, panel.Round, panel.Knob} {
		if e.press(kind, 1, 0); !small() {
			t.Errorf("wyjście, %v: %+v", kind, e.View())
		}
		e.press(panel.Key, 5, 0)
	}
	if play("off", ""); !small() {
		t.Error("okładka w ciszy")
	}
	e.press(panel.Key, 5, 0) // nie ma czego powiększyć
	if e.View().Saver {
		t.Error("naciśnięcie w ciszy nie wyłączyło wygaszacza")
	}

	if err := e.Cfg.Update(func(c *config.Config) error { c.Panel.SaverCover = true; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	if saver(); !small() {
		t.Error("okładka sama, choć nic nie gra")
	}
	if play("info", "Trzy"); !big("Trzy") {
		t.Error("okładka nie pokazała się sama")
	}
	if e.press(panel.Key, 0, 0); !small() {
		t.Error("zamknięta okładka")
	}
	if play("info", "Cztery"); !small() {
		t.Error("zamknięta okładka wróciła z następnym utworem")
	}
	e.press(panel.Key, 0, 0)
	if e.View().Saver {
		t.Error("drugie naciśnięcie nie pokazało strony")
	}
	if saver(); !big("Cztery") {
		t.Error("przy następnym wygaszaczu")
	}
	if err := e.Do(config.Action{Entity: "core:lock", Do: "lock"}); err != nil {
		t.Fatal(err)
	}
	if !big("Cztery") || !e.View().Looks[2].Lock {
		t.Error("okładka na zablokowanym panelu")
	}
	for range 2 { // na zablokowanym panelu też można ją zmniejszać i powiększać
		if e.press(panel.Key, 1, 0); !small() || !e.View().Locked || !e.View().Looks[2].Lock {
			t.Errorf("zmniejszona na zablokowanym panelu: %+v", e.View())
		}
		if e.press(panel.Key, 5, 0); !big("Cztery") || !e.View().Locked {
			t.Errorf("powiększona na zablokowanym panelu: %+v", e.View())
		}
	}
	e.press(panel.Round, 1, 0)
	e.press(panel.Key, 1, 0) // zwykły klawisz dalej pyta o odblokowanie
	if v := e.View(); !v.Locked || v.Looks[5].Icon != "unlock" {
		t.Errorf("zablokowany panel po naciśnięciu: %+v", v)
	}
	e.press(panel.Key, 3, 0) // Wróć
	e.Input(panel.Event{Kind: panel.Turn, Index: 1, Delta: 1})
	if v := e.View(); !v.Locked || v.Looks[5].Icon != "unlock" {
		t.Errorf("obrót na zablokowanym panelu: %+v", v)
	}
	saved(t, e, true)
}

func TestDial(t *testing.T) {
	e, m, _ := setup(t, true)
	set := func(state string) {
		e.SetEntities("m", []Entity{{ID: "min", Name: "Minutnik", Kind: "timer", State: state, Icon: "timer", Big: "5:00", Dial: 300,
			Actions: []Choice{{ID: "step", Label: "Ustaw"}}, Levels: []Level{{ID: "set", Label: "Minuty", Value: 5, Max: 180, Step: 1}}}})
	}
	set("info")
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[0].Keys[4] = &config.Key{Entity: "m:min", Press: &config.Action{Entity: "m:min", Do: "step"}}
		c.Pages[0].Knobs[2] = &config.Control{Turn: &config.Turn{Entity: "m:min", Level: "set"}, Press: &config.Action{Entity: "m:min", Do: "step"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	turn := func(k, d int) { e.Input(panel.Event{Kind: panel.Turn, Index: k, Delta: d}) }
	open := func() bool { return e.View().Looks[3].Label == "Anuluj" }
	key := func() { t.Helper(); e.press(panel.Key, 4, 0); until(t, "ustawianie", open) }
	looks := func(min, sec string, secs bool) {
		t.Helper()
		if l := e.View().Looks; l[1].Big != min || l[2].Big != sec || l[1].Frame == secs || l[2].Frame != secs {
			t.Errorf("%s:%s, jest %+v", min, sec, l)
		}
	}
	key()
	looks("5", "00", false)
	turn(big, 2) // duże pokrętło nie zmienia teraz jasności lampy
	looks("7", "00", false)
	e.press(panel.Knob, big, 0)
	turn(big, -15)
	looks("7", "45", true)
	e.press(panel.Knob, big, 0)
	expect(t, m, "min start465")
	if open() {
		t.Error("ustawianie nie zamknęło się po starcie")
	}

	key() // rezygnacja klawiszem i okrągłym przyciskiem niczego nie uruchamia i nie zmienia strony
	e.press(panel.Key, 3, 0)
	key()
	e.press(panel.Round, 2, 0)
	if v := e.View(); open() || v.Page != "dom" || len(m.take()) != 0 {
		t.Errorf("rezygnacja: %+v", v)
	}
	key()
	turn(left, -9) // zero wraca do minut zamiast uruchamiać
	e.press(panel.Key, 5, 0)
	looks("0", "00", false)
	e.press(panel.Key, 2, 0)
	turn(right, 1)
	looks("0", "01", true)
	e.press(panel.Key, 5, 0)
	expect(t, m, "min start1")

	turn(right, 1) // przypisane pokrętło też otwiera ustawianie
	looks("6", "00", false)
	e.mu.Lock()
	e.lastInput = time.Now().Add(-dialIdle - time.Second)
	e.mu.Unlock()
	until(t, "porzucone ustawianie", func() bool { return !open() })
	e.mu.Lock()
	e.saver = false
	e.mu.Unlock()
	key()
	if err := e.Do(config.Action{Entity: "core:panel", Do: "saver"}); err != nil || open() || !e.View().Saver {
		t.Errorf("wygaszacz podczas ustawiania: %v", err)
	}
	set("on") // w trakcie odliczania naciśnięcie trafia do modułu
	e.mu.Lock()
	e.saver = false
	e.mu.Unlock()
	e.press(panel.Key, 4, 0)
	expect(t, m, "min step")
}

// lcd rysuje obrazki tak jak panel: bez skalowania, od stałego punktu klawisza, a za duże przesuwa, żeby się zmieściły.
func lcd(t *testing.T, raw []byte, sizes map[image.Point]int) *image.RGBA {
	t.Helper()
	o := image.NewRGBA(image.Rect(0, 0, 320, 240))
	var pend []func()
	for len(raw) >= 1025 {
		d := raw[1:1025]
		raw = raw[1025:]
		switch {
		case string(d[:8]) == "CRT\x00\x00CLE":
			clear(o.Pix)
		case string(d[:8]) == "CRT\x00\x00STP":
			for _, f := range pend {
				f()
			}
			pend = nil
		case string(d[:8]) == "CRT\x00\x00BAT":
			n, key := int(d[10])<<8|int(d[11]), int(d[12])-1
			if n > 8192 {
				t.Errorf("obrazek ma %d B, a bufor panelu 8192", n)
			}
			var b []byte
			for len(b) < n {
				b = append(b, raw[1:1025]...)
				raw = raw[1025:]
			}
			im, err := jpeg.Decode(bytes.NewReader(b[:n]))
			if err != nil {
				t.Fatal(err)
			}
			w, h := im.Bounds().Dy(), im.Bounds().Dx() // na panelu obraz jest obrócony
			sizes[image.Pt(w, h)]++
			up := func(n int) int { return (n + 15) &^ 15 } // panel liczy miejsce całymi blokami JPEG
			x, bottom := min([]int{20, 124, 228}[key%3], 320-up(w)), max([]int{92, 195}[key/3], up(h))
			pend = append(pend, func() {
				for v := range h {
					for u := range w {
						o.Set(x+u, bottom-h+v, im.At(h-1-v, u))
					}
				}
			})
		}
	}
	return o
}

func TestScreen(t *testing.T) {
	e, _, _ := setup(t, true)
	e.SetEntities("m", []Entity{{ID: "lampa", Name: "Lampa", State: "on", Icon: "lamp"}, {ID: "nic", Name: "Czwartek", State: "off", Big: "31.12"}})
	set := func(f func(*config.Config)) {
		t.Helper()
		if err := e.Cfg.Update(func(c *config.Config) error { f(c); return nil }); err != nil {
			t.Fatal(err)
		}
		e.Reload()
	}
	set(func(c *config.Config) {
		c.Panel.ImageSize = 126 // zostało ze starszej wersji
		for i := range c.Pages[0].Keys {
			c.Pages[0].Keys[i] = &config.Key{Entity: "m:nic"}
		}
		c.Pages[0].Keys[3] = &config.Key{Entity: "m:lampa"}
	})
	rev, _ := panel.RevisionFor(0x0300, 0x3002)
	u := &usb{stop: make(chan struct{})}
	defer u.Close()
	go e.Attach(panel.New(u, rev))
	view := func(want map[image.Point]int) *image.RGBA {
		t.Helper()
		time.Sleep(400 * time.Millisecond)
		u.mu.Lock()
		defer u.mu.Unlock()
		got := map[image.Point]int{}
		o := lcd(t, u.out.Bytes(), got)
		if !maps.Equal(got, want) {
			t.Errorf("wysłane obrazki: %v, powinno być %v", got, want)
		}
		if d := os.Getenv("ZRZUT"); d != "" {
			f, _ := os.Create(fmt.Sprintf("%s-%d.png", d, len(got)*100+got[image.Pt(320, 240)]*10+got[image.Pt(88, 80)]))
			_ = png.Encode(f, o)
			f.Close()
		}
		return o
	}
	amber := func(o *image.RGBA, x, y int) bool { c := o.RGBAAt(x, y); return c.R > 200 && c.B < 90 }
	white := func(o *image.RGBA, r image.Rectangle) image.Rectangle {
		var in image.Rectangle
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if o.RGBAAt(x, y).R > 110 {
					in = in.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		return in
	}
	full, tile, column := image.Pt(320, 240), image.Pt(88, 80), image.Pt(96, 240)
	o := view(map[image.Point]int{full: 1})
	for _, p := range []image.Point{{16, 131}, {91, 131}, {16, 202}, {91, 202}} {
		if !amber(o, p.X, p.Y) {
			t.Errorf("tło nie sięga rogu klawisza %v", p)
		}
	}
	for i, w := range rev.Screen.Windows {
		if i == 3 {
			continue
		}
		in := white(o, w)
		l, r, up, down := in.Min.X-w.Min.X, w.Max.X-in.Max.X, in.Min.Y-w.Min.Y, w.Max.Y-in.Max.Y
		if l < 3 || r < 3 || max(l-r, r-l) > 2 || down < 5 || up < 5 {
			t.Errorf("klawisz %d: %v w okienku %v", i+1, in, w)
		}
	}
	// Zmiana ikony na jednym klawiszu nie rysuje całego ekranu, a zmiana koloru tła, które sięga brzegu, już tak.
	e.SetEntities("m", []Entity{{ID: "lampa", Name: "Lampa", State: "on", Icon: "plug"}, {ID: "nic", Name: "Czwartek", State: "off", Big: "31.12"}})
	view(map[image.Point]int{full: 1, column: 1})
	e.SetEntities("m", []Entity{{ID: "lampa", Name: "Lampa", State: "off", Icon: "plug"}, {ID: "nic", Name: "Czwartek", State: "off", Big: "31.12"}})
	if o := view(map[image.Point]int{full: 2, column: 1}); amber(o, 16, 202) {
		t.Error("po zgaszeniu został brzeg")
	}
	set(func(c *config.Config) { c.Panel.Fill = config.FillTiles })
	o = view(map[image.Point]int{full: 2, column: 1, tile: 6})
	for i, w := range rev.Screen.Windows {
		if in := white(o, w); in.Min.X-w.Min.X < 2 || in.Max.Y >= rev.Screen.Origins[i].Y {
			t.Errorf("osobno, klawisz %d: ucięty, %v w %v", i+1, in, w)
		}
	}
	set(func(c *config.Config) { c.Panel.Fill, c.Panel.ImageSize = config.FillOld, 64 })
	view(map[image.Point]int{full: 2, column: 1, tile: 6, image.Pt(64, 64): 6})
}

// Szczegółowe obrazki na wszystkich klawiszach nie mieszczą się w buforze panelu w dobrej jakości, więc po całym ekranie
// idą jeszcze klawisze osobno.
func TestScreenPhotos(t *testing.T) {
	e, _, _ := setup(t, true)
	rev, _ := panel.RevisionFor(0x0300, 0x3002)
	pic := image.NewRGBA(image.Rect(0, 0, 192, 192))
	x := uint32(1)
	for v := range 192 {
		for u := range 192 {
			x = x*1664525 + 1013904223
			pic.SetRGBA(u, v, color.RGBA{uint8(u + int(x>>27)), uint8(v + int(x>>26&31)), uint8(u*v/150 + 40), 255})
		}
	}
	for i := range 40 {
		draw.Draw(pic, image.Rect(i*9%180, i*31%180, i*9%180+12, i*31%180+7), image.White, image.Point{}, draw.Src)
	}
	var b bytes.Buffer
	_ = png.Encode(&b, pic)
	render.Custom.Load(t.TempDir())
	name, err := render.Custom.Add(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var l Looks
	for i := range l {
		l[i] = render.Look{State: "on", Icon: name, Full: true, Label: []string{"Składanka", "I Know A Name", "Bohemian Rhapsody", "I Know A Name", "Konstantynopolitańczykowianeczka"}[i%5]}
	}
	l[5] = render.Look{State: "empty"}
	e.Takeover(&l)
	u := &usb{stop: make(chan struct{})}
	defer u.Close()
	go e.Attach(panel.New(u, rev))
	time.Sleep(600 * time.Millisecond)
	u.mu.Lock()
	defer u.mu.Unlock()
	got := map[image.Point]int{}
	o := lcd(t, u.out.Bytes(), got)
	if want := (map[image.Point]int{{X: 320, Y: 240}: 1, {X: 96, Y: 240}: 2, {X: 96, Y: 112}: 1}); !maps.Equal(got, want) {
		t.Errorf("wysłane obrazki: %v, powinno być %v", got, want)
	}
	if d := os.Getenv("ZRZUT"); d != "" {
		f, _ := os.Create(d + "-okladki.png")
		_ = png.Encode(f, o)
		f.Close()
	}
}

// W trybie ustawiania ramki mają wszystkie klawisze naraz. Obraz jest wtedy duży, a ramka ma być równa z każdej strony.
func TestScreenFrames(t *testing.T) {
	e, _, _ := setup(t, true)
	rev, _ := panel.RevisionFor(0x0300, 0x3002)
	var l Looks
	for i, n := range []string{"speaker", "coffee", "", "timer", "", "clock"} {
		l[i] = render.Look{State: "info", Icon: n, Label: "Telewizor", Frame: true}
		if n == "" {
			l[i] = render.Look{State: "empty", Big: "+", Frame: true}
		}
	}
	e.Takeover(&l)
	u := &usb{stop: make(chan struct{})}
	defer u.Close()
	go e.Attach(panel.New(u, rev))
	time.Sleep(500 * time.Millisecond)
	u.mu.Lock()
	defer u.mu.Unlock()
	o := lcd(t, u.out.Bytes(), map[image.Point]int{})
	if d := os.Getenv("ZRZUT"); d != "" {
		f, _ := os.Create(d + "-ramki.png")
		_ = png.Encode(f, o)
		f.Close()
	}
	for i, w := range rev.Screen.Windows {
		x, y := (w.Min.X+w.Max.X)/2, w.Min.Y+12 // z dala od rysunku
		var got [4]int
		for k, d := range []image.Point{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			p := []image.Point{{w.Min.X, y}, {w.Max.X - 1, y}, {x, w.Min.Y}, {x, w.Max.Y - 1}}[k]
			for ; o.RGBAAt(p.X, p.Y).R > 128 && got[k] < 20; p = p.Add(d) {
				got[k]++
			}
		}
		if slices.Min(got[:]) < 4 || slices.Max(got[:]) > 6 {
			t.Errorf("klawisz %d: ramka ma z lewej, prawej, góry i dołu %v pikseli", i+1, got)
		}
	}
}

// Kalibracja: klawisz naciśnięciem, lewe pokrętło w poziomie, prawe w pionie, okrągły przycisk zapisuje.
func TestCalib(t *testing.T) {
	e, _, first := setup(t, true)
	if err := e.Calibrate("start", 0, config.Fit{}); err == nil {
		t.Error("kalibracja na panelu bez znanego położenia klawiszy")
	}
	first.Close()
	until(t, "odłączenie", func() bool { return e.View().Panel == "" })
	if err := e.Cfg.Update(func(c *config.Config) error { c.Panel.ShiftX = 2; return nil }); err != nil { // z wersji 1.4.2
		t.Fatal(err)
	}
	e.Reload()
	rev, _ := panel.RevisionFor(0x0300, 0x3002)
	u := &usb{stop: make(chan struct{})}
	defer u.Close()
	go e.Attach(panel.New(u, rev))
	until(t, "panel", func() bool { return e.View().Panel != "" })
	if err := e.Calibrate("start", 0, config.Fit{}); err != nil {
		t.Fatal(err)
	}
	shift := func() [6]config.Fit { return e.View().Calib.Fit }
	if shift() != [6]config.Fit{{2}, {2}, {2}, {2}, {2}, {2}} {
		t.Errorf("dotychczasowe przesunięcie przepadło: %v", shift())
	}
	turn := func(k, d int) { e.Input(panel.Event{Kind: panel.Turn, Index: k, Delta: d}) }
	e.press(panel.Key, 5, 0)
	for range 6 {
		turn(left, -1)
	}
	turn(right, 1)
	turn(big, -1)
	turn(big, -1)
	e.press(panel.Key, 0, 0)
	e.press(panel.Key, 0, 0) // drugi raz: wszystkie
	turn(right, 1)
	want := [6]config.Fit{{2, 1}, {2, 1}, {2, 1}, {2, 1}, {2, 1}, {-4, 2, -2, -2}}
	if v := e.View(); v.Calib.Fit != want || v.Calib.Key != -1 || v.Looks[5].Text != "x-4 y2 74×74" || v.Calib.Size[5] != [2]int{74, 74} {
		t.Errorf("%+v", v.Calib)
	}
	time.Sleep(400 * time.Millisecond)
	u.mu.Lock()
	o := lcd(t, u.out.Bytes(), map[image.Point]int{})
	u.mu.Unlock()
	if d := os.Getenv("ZRZUT"); d != "" {
		f, _ := os.Create(d + "-kalibracja.png")
		_ = png.Encode(f, o)
		f.Close()
	}
	// Lewy bok ramki ostatniego klawisza: 5 pikseli w okienku i 6 zapasu, przesunięte o 4 w lewo, a okienko o 2 węższe. Starego śladu nie ma.
	w := rev.Screen.Windows[5]
	for _, c := range []struct {
		x    int
		edge bool
	}{{w.Min.X - 4, true}, {w.Min.X - 1, true}, {w.Min.X + 4, false}, {w.Max.X - 12, false}, {w.Max.X - 8, true}, {w.Max.X - 1, true}} {
		if p := o.RGBAAt(c.x, w.Min.Y+20); (p.R > 200 && p.B < 110) != c.edge {
			t.Errorf("x=%d: %v", c.x, p)
		}
	}
	if e.Cfg.Get().Panel.ShiftX != 2 {
		t.Error("zapisało się przed końcem")
	}
	if e.Do(config.Action{Entity: "core:panel", Do: "saver"}) == nil || e.Do(config.Action{Entity: "core:panel", Do: "setup"}) == nil {
		t.Error("coś przejęło ekran w czasie kalibracji")
	}
	e.press(panel.Round, 1, 0)
	if p := e.Cfg.Get().Panel; e.View().Calib != nil || p.KeyFit != want || p.ShiftX != 0 {
		t.Errorf("po zapisie: %+v", p)
	}
	_ = e.Calibrate("start", 0, config.Fit{})
	_ = e.Calibrate("reset", 0, config.Fit{})
	if err := e.Calibrate("cancel", 0, config.Fit{}); err != nil || e.Cfg.Get().Panel.KeyFit != want {
		t.Error("anulowanie zmieniło zapisane wartości")
	}
	if e.Calibrate("move", 0, config.Fit{1}) == nil {
		t.Error("ruch po zakończeniu")
	}
}

// Logo zapisuje się dopiero, gdy na klawiszach coś jest, a po nieudanym zapisie nie wolno uruchamiać systemu ponownie.
func TestLogo(t *testing.T) {
	panel.LogoTimes.After, panel.LogoTimes.Pause, panel.LogoTimes.Reply = 0, time.Millisecond, 50*time.Millisecond
	ours, err := panel.LogoPNG("ajazz")
	if err != nil {
		t.Fatal(err)
	}
	e, _, _ := setup(t, true)
	if err := e.SetLogo(ours); err == nil {
		t.Error("zapis bez sterownika logo")
	}
	rev, _ := panel.RevisionFor(0x0300, 0x3002)
	u := &usb{stop: make(chan struct{})}
	defer u.Close()
	go e.Attach(panel.New(u, rev))
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	wait("brak obrazu", func() bool { return e.View().Logo && u.count("STP") > 0 && e.drawn() })
	turn := 270
	e.mu.Lock()
	e.pcfg.Rotate = &turn
	e.mu.Unlock()
	if err := e.SetLogo(ours); err == nil || e.View().Logo {
		t.Errorf("zapis przy zmienionym obrocie: %v", err)
	}
	e.mu.Lock()
	e.pcfg.Rotate = nil
	e.mu.Unlock()
	e.sleep()
	wait("nie zasnął", func() bool { return e.View().Asleep && e.drawn() })
	u.mu.Lock()
	u.out.Reset()
	u.mu.Unlock()
	if err := e.LogoBusy(); err != nil {
		t.Error(err)
	}
	if err := e.SetLogo(ours); err == nil { // ten panel nie potwierdza zapisu
		t.Error("zapis bez potwierdzenia")
	}
	u.mu.Lock()
	out := u.out.Bytes()
	bat, logo := bytes.Index(out, []byte("CRT\x00\x00BAT")), bytes.Index(out, []byte("CRT\x00\x00LOG"))
	after := bytes.Contains(out[max(logo, 0):], []byte("CRT\x00\x00STP"))
	u.mu.Unlock()
	if bat < 0 || logo < bat || after {
		t.Errorf("klawisze %d, logo %d, odświeżenie po logo: %v", bat, logo, after)
	}
	if v := e.View(); !v.Replug || e.LogoBusy() != errReplug || e.SetLogo(ours) != errReplug {
		t.Errorf("po nieudanym zapisie %+v, %v", v, e.LogoBusy())
	}
}
