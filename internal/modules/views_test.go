package modules

import (
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/render"
)

// shows opisuje podstronę widoku. Z WIDOKI=katalog zapisuje też jej obrazek.
func (r *rig) shows(id string, sub int) string {
	l, s, ok := r.e.ViewLooks(id, sub)
	if !ok || l[0].View == nil {
		return ""
	}
	if dir := os.Getenv("WIDOKI"); dir != "" {
		f, err := os.Create(filepath.Join(dir, strings.NewReplacer(":", "-", "/", "-").Replace(id)+"-"+strconv.Itoa(sub)+".png"))
		if err == nil {
			_ = png.Encode(f, render.Sheet(l[:s.Main()], s.Cols, 152))
			f.Close()
		}
	}
	var out []string
	for _, x := range l {
		if x.View == nil {
			continue
		}
		i := x.View.Item
		t := strings.Join(strings.Fields(strings.Join([]string{i.Top, i.Icon, i.Big, i.Text, i.Low}, " ")), " ")
		if i.Press {
			t = "[" + t + "]"
		}
		out = append(out, t)
	}
	return strings.Join(out, " | ")
}

func TestViews(t *testing.T) {
	r := newRig(t)
	views := func(id string, want ...string) {
		t.Helper()
		for i, w := range want {
			r.until(id+" "+w, func() bool { return strings.Contains(r.shows(id, i), w) })
			t.Log(id, i, r.shows(id, i))
		}
	}
	at := time.Now().Add(40 * time.Minute)
	ics := "BEGIN:VCALENDAR\r\n"
	for i, n := range []string{"Dentysta", "Trening", "Zebranie", "Przegląd auta", "Urodziny"} {
		ics += "BEGIN:VEVENT\r\nUID:" + strconv.Itoa(i) + "\r\nDTSTART:" + at.Add(time.Duration(i)*26*time.Hour).UTC().Format("20060102T150405Z") + "\r\nDURATION:PT1H\r\nSUMMARY:" + n + "\r\nEND:VEVENT\r\n"
	}
	fake(t, obj{"ics": obj{"body": ics + "END:VCALENDAR\r\n"}, "hon": obj{"conn": "CONNECTED", "par": obj{"machMode": 2, "prPhase": 4, "remainingTimeMM": 72, "onOffStatus": 1, "spinSpeed": 1000, "temp": 60}}})
	day := func(n int) string { return time.Now().In(r.e.Zone()).AddDate(0, 0, n).Format("2.01") }
	r.install("weather", obj{"city": "Kraków"})
	r.install("air", obj{"city": "Kraków"})
	r.install("departures", obj{"stops": "Rondo Matecznego Kraków"})
	r.install("waste", obj{"hour": "", "plan": "Papier | " + day(1) + "\nSzkło | " + day(4) + "\nBio | " + day(6) + "\nPopiół | " + day(9)})
	r.install("timer", obj{"timers": "Herbata = 3\nMakaron = 9"})
	for id, v := range map[string]obj{"calendar": {"url1": "https://calendar.google.com/calendar/ical/x/basic.ics"}, "hon": {"email": "ja@dom.pl", "password": "ha&s=ło"}} {
		if err := r.m.Configure(id, v); err != nil {
			t.Fatal(err)
		}
	}
	views("weather:now", "−4° Kraków | Częściowe zachmurzenie czuć −10°", "Jutro clouds", "drop 70% deszcz")
	views("air:index", "Złe powietrze | Nie otwieraj okien | PM10 62")
	views("calendar:next", "Dentysta", "Urodziny")
	views("departures:p1.0", "Łagiewniki")
	views("waste:next", "trash Papier | trash Szkło | trash Bio | Jutro", "trash Popiół")
	views("timer:own", "[Herbata 3:00] | [Makaron 9:00] | [Stoper 0:00]")
	r.do("timer:t.Herbata", "toggle", "")
	views("timer:own", "timer Herbata | [+1 minuta] | [pause] | [stop]")
	r.do("timer:own", "toggle", "")
	r.do("timer:t.Herbata", "reset", "")
	views("timer:own", "timer Minutnik | [+1 minuta] | [+5 minut] | [stop]")
	r.do("timer:own", "plus", "5")
	if s := r.ent("timer:own").Big; !strings.HasPrefix(s, "9:5") && s != "10:00" {
		t.Errorf("dodane minuty: %s", s)
	}
	views("hon:aabbcc001122", "zostało 1:12")
	views(core.Home, "na dworze")
	if r.shows("weather:now", 0) == "" || r.shows("nie:ma", 0) != "" {
		t.Error("nieznany widok")
	}
}

// Po ponownym uruchomieniu modułu ruszenie minutnika dalej ucisza jego sygnał.
func TestTimerRingRestart(t *testing.T) {
	r := newRig(t)
	r.install("timer", obj{"timers": "Herbata = 0,01", "sound": "x:glosnik", "again": "5"})
	r.do("timer:t.Herbata", "toggle", "")
	r.until("sygnał", func() bool { return r.e.View().Ring })
	p, err := r.m.get("timer")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.m.renew("timer", p.pkg); err != nil {
		t.Fatal(err)
	}
	r.until("po uruchomieniu", func() bool { return r.ent("timer:t.Herbata").State == "off" })
	if !r.e.View().Ring {
		t.Fatal("sygnał zgasł razem z modułem")
	}
	r.do("timer:t.Herbata", "reset", "")
	r.until("cisza", func() bool { return !r.e.View().Ring })
}
