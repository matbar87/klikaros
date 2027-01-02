package core

import (
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/panel"
)

func (e *Engine) tap(k panel.Kind, i int) { e.press(k, i, 0) }

func (e *Engine) lockMode(t *testing.T, code string, auto bool) {
	t.Helper()
	if err := e.Cfg.Update(func(c *config.Config) error { c.Panel.LockCode, c.Panel.LockAuto = code, auto; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
}

func saved(t *testing.T, e *Engine, want bool) {
	t.Helper()
	until(t, "zapis blokady", func() bool { return e.Cfg.Get().Locked == want })
}

var lockNow, unlockNow = config.Action{Entity: "core:lock", Do: "lock"}, config.Action{Entity: "core:lock", Do: "unlock"}

func TestLock(t *testing.T) {
	e, m, _ := setup(t, true)
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[0].Keys[3] = &config.Key{Entity: "core:lock", Press: &lockNow}
		c.Panel.SaverMin = 0 // blokada pokazuje wygaszacz także wtedy, gdy sam się nie włącza
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	e.tap(panel.Key, 3)
	until(t, "blokada", func() bool { v := e.View(); return v.Locked && v.Saver && v.Looks[2].Lock })
	saved(t, e, true)

	// Nic nie działa, a ekran mówi dlaczego.
	page := e.View().Page
	for _, ev := range []panel.Event{{Kind: panel.Turn, Index: 1, Delta: 1}, {Kind: panel.Turn, Index: 0, Delta: 1}, {Kind: panel.Knob, Index: 2, Down: true}, {Kind: panel.Knob, Index: 2}, {Kind: panel.Key, Index: 0, Down: true}, {Kind: panel.Key, Index: 0}} {
		e.Input(ev)
	}
	e.press(panel.Key, 0, holdTime+100*time.Millisecond)
	if v := e.View(); !v.Locked || v.Page != page || v.Asleep || v.Looks[0].Icon != "lock" || v.Looks[unlockKey].Icon != "unlock" {
		t.Errorf("po naciśnięciach: %+v", v)
	}
	e.press(panel.Round, 1, editHold+200*time.Millisecond) // ustawianie na panelu
	if v := e.View(); v.Editing || !v.Locked || v.Looks[0].Icon == "lock" {
		t.Errorf("okrągły przycisk miał wrócić do wygaszacza: %+v", v)
	}
	if c := m.take(); len(c) > 0 {
		t.Errorf("zablokowany panel wysłał %v", c)
	}
	for _, a := range []config.Action{{Entity: "core:panel", Do: "setup"}, {Entity: "m:lampa", Do: controlDo}} {
		if e.Do(a) == nil {
			t.Errorf("%v przejęło zablokowany panel", a)
		}
	}
	if err := e.Do(config.Action{Entity: "m:lampa", Do: "toggle"}); err != nil { // przeglądarka steruje dalej
		t.Fatal(err)
	}
	expect(t, m, "lampa toggle")

	// Przypomnienie widać i można je zamknąć bez odblokowania.
	e.Alert(Alert{Icon: "timer", Big: "0:00", Text: "Koniec"})
	if item(e, 1).Cut.Text+item(e, 2).Cut.Text != "KONIEC" || item(e, 4).Big != "0:00" {
		t.Errorf("przypomnienie: %+v", item(e, 1))
	}
	e.tap(panel.Key, 5)
	if v := e.View(); !v.Locked || item(e, 4).Big == "0:00" || v.Looks[0].Icon == "lock" {
		t.Errorf("po przypomnieniu: %+v", v)
	}

	// Numery na panelu.
	e.tap(panel.Key, 4)
	e.tap(panel.Key, unlockKey)
	at := func(n string) int {
		for i, l := range e.View().Looks {
			if l.Big == n {
				return i
			}
		}
		t.Fatalf("nie widać %s: %+v", n, e.View().Looks)
		return 0
	}
	one, two, three, four := at("1"), at("2"), at("3"), at("4")
	e.tap(panel.Key, one)
	e.tap(panel.Key, one) // drugie naciśnięcie tego samego nie szkodzi
	if l := e.View().Looks[one]; l.Icon != "check" {
		t.Errorf("trafiony klawisz: %+v", l)
	}
	e.tap(panel.Key, three)
	if at("1") != one {
		t.Error("po pomyłce numery zmieniły miejsca")
	}
	for _, i := range []int{one, two, three} {
		e.tap(panel.Key, i)
	}
	if !e.View().Locked {
		t.Error("odblokowany za wcześnie")
	}
	e.tap(panel.Key, four)
	if v := e.View(); v.Locked || v.Saver || v.Page != page {
		t.Errorf("po odblokowaniu: %+v", v)
	}
	saved(t, e, false)
	if c := m.take(); len(c) > 0 {
		t.Errorf("odblokowanie wysłało %v", c)
	}
}

func TestLockCode(t *testing.T) {
	e, _, _ := setup(t, false) // ta rewizja nie zgłasza puszczenia
	e.lockMode(t, "3316", false)
	if err := e.Do(lockNow); err != nil {
		t.Fatal(err)
	}
	down := func(keys ...int) {
		for _, i := range keys {
			e.Input(panel.Event{Kind: panel.Key, Index: i, Down: true})
		}
	}
	down(0, unlockKey)
	down(2, 2)
	if l := e.View().Looks; l[5].Big != "6" || l[0].Bar == nil || l[0].Bar.Fill != 0.5 {
		t.Errorf("wpisywanie kodu: %+v", l)
	}
	down(0, 0)
	if l := e.View().Looks; l[0].Label != "Zły kod" {
		t.Errorf("zły kod: %+v", l)
	}
	down(2, 2, 0)
	if !e.View().Locked {
		t.Fatal("trzy cyfry nie wystarczą")
	}
	down(5)
	if v := e.View(); v.Locked || v.Saver {
		t.Errorf("po dobrym kodzie: %+v", v)
	}

	// Po pięciu złych kodach trzeba poczekać.
	if err := e.Do(lockNow); err != nil {
		t.Fatal(err)
	}
	down(0, unlockKey)
	for range lockTries {
		down(0, 0, 0, 0)
	}
	if l := e.View().Looks; l[unlockKey].Big != "30" {
		t.Errorf("czekanie: %+v", l)
	}
	down(unlockKey, 2, 2, 0, 5)
	if !e.View().Locked {
		t.Error("kod przyjęty mimo czekania")
	}
	e.mu.Lock()
	e.lockedOut = time.Now()
	e.lastInput = time.Now().Add(-lockIdle)
	e.mu.Unlock()
	until(t, "powrót wygaszacza", func() bool { return e.View().Looks[2].Lock })
	down(0, unlockKey, 2, 2, 0, 5)
	if e.View().Locked {
		t.Error("po odczekaniu dobry kod nie działa")
	}
	saved(t, e, false)
}

func TestLockAuto(t *testing.T) {
	e, _, _ := setup(t, true)
	e.lockMode(t, "", true)
	e.mu.Lock()
	e.lastInput = time.Now().Add(-2 * time.Minute)
	e.mu.Unlock()
	until(t, "blokada z wygaszaczem", func() bool { v := e.View(); return v.Saver && v.Locked })
	saved(t, e, true)

	// Po ponownym uruchomieniu panel jest nadal zablokowany.
	n := New(e.Cfg)
	if v := n.View(); !v.Locked || !v.Saver {
		t.Errorf("po uruchomieniu: %+v", v)
	}
	// Zgaszony panel po naciśnięciu od razu mówi, że jest zablokowany.
	e.sleep()
	e.tap(panel.Key, 1)
	if v := e.View(); v.Asleep || !v.Locked || v.Looks[0].Icon != "lock" {
		t.Errorf("po obudzeniu: %+v", v)
	}
	if err := e.Do(unlockNow); err != nil {
		t.Fatal(err)
	}
	if v := e.View(); v.Locked || v.Saver {
		t.Errorf("odblokowanie z przeglądarki: %+v", v)
	}
	// Ustawianie na panelu chroni przed blokadą.
	if err := e.Do(config.Action{Entity: "core:panel", Do: "setup"}); err != nil {
		t.Fatal(err)
	}
	if e.Do(lockNow) == nil || e.View().Locked {
		t.Error("blokada przerwała ustawianie klawiszy")
	}
	saved(t, e, false)
}
