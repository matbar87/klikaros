package modules

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/mdns"
	"github.com/matbar87/klikaros/internal/panel"
	builtin "github.com/matbar87/klikaros/modules"
)

// Testy modułów rozmawiają z atrapami z test/fakes.py. Zmienna FAKES_PYTHON wskazuje interpreter
// z bibliotekami z test/requirements.txt; bez niej te testy są pomijane.
type rig struct {
	t *testing.T
	e *core.Engine
	m *Manager

	mu     sync.Mutex
	alerts []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	py := os.Getenv("FAKES_PYTHON")
	if py == "" {
		t.Skip("brak FAKES_PYTHON")
	}
	if _, err := http.Get("http://127.0.0.1:9900/state"); err != nil {
		c := exec.Command(py, "../../test/fakes.py")
		c.Stderr = os.Stderr
		out, _ := c.StdoutPipe()
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
		if _, err := out.Read(make([]byte, 10)); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	boards := NewBoards(18080)
	mux := http.NewServeMux()
	mux.Handle("GET /tv/{key}/{id}", boards)
	mux.HandleFunc("GET /tv/{key}/sygnal.wav", boards.Chime)
	srv := &http.Server{Addr: ":18080", Handler: mux}
	go srv.ListenAndServe()
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
			if strings.HasSuffix(a, ":443") {
				a = "127.0.0.1:9443"
			}
			return (&net.Dialer{}).DialContext(ctx, n, a)
		},
	}}
	e := core.New(cfg)
	m := &Manager{Cfg: cfg, Engine: e, Dir: dir + "/modules", Host: &Host{Client: client, MDNS: mdns.New(ctx, 80, "ajazz-test"), Boards: boards}}
	pkgs, err := LoadDir(builtin.FS)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, e: e, m: m}
	m.Init(pkgs)
	show := m.Host.Alert
	m.Host.Alert = func(a core.Alert) {
		show(a)
		r.mu.Lock()
		r.alerts = append(r.alerts, a.Text)
		r.mu.Unlock()
	}
	t.Cleanup(func() { m.StopAll(); cancel(); srv.Close() })
	return r
}

func (r *rig) alerted(text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.alerts, text)
}

func (r *rig) ent(id string) core.Entity {
	for _, x := range r.e.Entities() {
		if x.ID == id {
			return x
		}
	}
	return core.Entity{}
}

func (r *rig) until(what string, ok func() bool) {
	r.t.Helper()
	start := time.Now()
	defer func() { r.t.Logf("%s: %v", what, time.Since(start).Round(time.Millisecond)) }()
	for end := time.Now().Add(25 * time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		if ok() {
			return
		}
	}
	var b strings.Builder
	for _, i := range r.m.List() {
		b.WriteString(i.ID + ": " + i.Status + "\n")
	}
	for _, x := range r.e.Entities() {
		if !strings.HasPrefix(x.ID, "core:") {
			b.WriteString(x.ID + " " + x.State + " " + x.Name + ": " + x.Status + "\n")
		}
	}
	r.t.Fatalf("nie doczekałem się: %s\n%s", what, b.String())
}

func (r *rig) do(entity, do, value string) {
	r.t.Helper()
	if err := r.e.Do(config.Action{Entity: entity, Do: do, Value: value}); err != nil {
		r.t.Fatalf("%s %s: %v", entity, do, err)
	}
}

func (r *rig) fails(entity, do, want string) {
	r.t.Helper()
	if err := r.e.Do(config.Action{Entity: entity, Do: do}); err == nil || !strings.Contains(err.Error(), want) {
		r.t.Fatalf("%s %s: błąd %v, oczekiwano %q", entity, do, err, want)
	}
}

func fake(t *testing.T, set any) map[string]map[string]any {
	t.Helper()
	if set != nil {
		b, _ := json.Marshal(set)
		resp, err := http.Post("http://127.0.0.1:9900/set", "application/json", strings.NewReader(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	resp, err := http.Get("http://127.0.0.1:9900/state")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{"": {"calls": raw["calls"]}}
	for k, v := range raw {
		if m, ok := v.(map[string]any); ok {
			out[k] = m
		}
	}
	return out
}

func called(t *testing.T, want string) bool {
	calls, _ := fake(t, nil)[""]["calls"].([]any)
	return slices.ContainsFunc(calls, func(c any) bool { return strings.Contains(c.(string), want) })
}

type obj = map[string]any

func TestTuya(t *testing.T) {
	homeNet(t)
	r := newRig(t)
	ids := []string{"bfgniazdko33aaaa", "bflampa34bbbbbbb", "bflistwa35cccccc", "20031eccccdddddd", "bfsciemniaczeeee"}
	fake(t, obj{ids[4]: obj{"1": true, "2": 505, "3": 10}, ids[0]: obj{"1": false}, ids[1]: obj{"20": true, "22": 505}, ids[2]: obj{"1": true, "2": false}, ids[3]: obj{"1": false}})
	r.until("wykrycie bez kluczy", func() bool {
		return r.ent("tuya:"+ids[0]).Status == "Czeka na klucz" && r.ent("tuya:"+ids[2]).Icon == "key"
	})
	if _, err := r.m.Setup("tuya", "cloud", obj{"region": "eu", "accessId": "cid123", "secret": "zle"}); err == nil || !strings.Contains(err.Error(), "sign invalid") {
		t.Fatalf("zły sekret: %v", err)
	}
	res, err := r.m.Setup("tuya", "cloud", obj{"region": "eu", "accessId": " cid123", "secret": "tajne456"})
	if err != nil || !strings.Contains(res.(map[string]any)["message"].(string), "urządzenia: 5") {
		t.Fatalf("pobranie kluczy: %v %v", res, err)
	}
	for _, id := range ids {
		r.until("połączenie "+id, func() bool { s := r.ent("tuya:" + id).State; return s == "on" || s == "off" })
	}
	lamp := r.ent("tuya:" + ids[1])
	if lamp.Kind != "light" || lamp.Big != "51%" || lamp.Name != "Lampa salon" {
		t.Errorf("lampa: %+v", lamp)
	}
	if n := r.ent("tuya:" + ids[2] + ".2").Name; n != "Listwa TV 2" {
		t.Errorf("listwa: %q", n)
	}
	for _, id := range []string{ids[0], ids[1], ids[2] + ".2", ids[3]} {
		was := r.ent("tuya:" + id).State
		start := time.Now()
		r.do("tuya:"+id, "toggle", "")
		took := time.Since(start)
		r.until("przełączenie "+id, func() bool { s := r.ent("tuya:" + id).State; return s != was && s != "offline" })
		t.Logf("%s przełączone w %v", id, took)
	}
	if s := r.ent("tuya:" + ids[0]).Status; s != "Włączone, 123 W" {
		t.Errorf("pobór mocy: %q", s)
	}
	dim := func() any { return fake(t, nil)[ids[4]]["2"] }
	if x := r.ent("tuya:" + ids[4]); x.Big != "51%" {
		t.Errorf("ściemniacz: %+v", x)
	}
	r.do("tuya:"+ids[4], "level:brightness", "20")
	r.until("przygaszony", func() bool { return r.ent("tuya:"+ids[4]).Big == "20%" })
	r.do("tuya:"+ids[4], "level:brightness", "100")
	if d := fake(t, nil)[ids[4]]; dim() != 1000.0 || d["3"] != 10.0 {
		t.Errorf("ściemniacz: %v", d)
	}
	r.do("tuya:"+ids[1], "level:brightness", "100") // lampa jest zgaszona, więc ma się też włączyć
	r.until("jasność 100%", func() bool { return r.ent("tuya:"+ids[1]).Big == "100%" })
	if d := fake(t, nil)[ids[1]]; d["22"] != 1000.0 || d["20"] != true {
		t.Errorf("lampa po ustawieniu jasności: %v", d)
	}
	fake(t, obj{ids[0]: obj{"1": false}}) // ktoś wyłączył gniazdko telefonem
	r.until("zmiana z zewnątrz", func() bool { return r.ent("tuya:"+ids[0]).State == "off" })
	fake(t, obj{ids[3]: obj{"up": false}})
	r.until("brak sieci", func() bool { return r.ent("tuya:"+ids[3]).State == "offline" })
	r.fails("tuya:"+ids[3], "on", "")
	fake(t, obj{ids[3]: obj{"up": true}})
	r.until("powrót", func() bool { return r.ent("tuya:"+ids[3]).State != "offline" })

	// Listwa bez sieci dalej ma te same gniazda, więc klawisze nie tracą przypisania.
	fake(t, obj{ids[2]: obj{"up": false}})
	r.until("listwa bez sieci", func() bool { return r.ent("tuya:"+ids[2]).State == "offline" })
	if x := r.ent("tuya:" + ids[2] + ".2"); x.Name != "Listwa TV 2" || x.State != "offline" {
		t.Errorf("drugie gniazdo zniknęło: %+v", x)
	}
	fake(t, obj{ids[2]: obj{"up": true}})

	// Zły klucz musi dać zrozumiały komunikat, a nie ciszę.
	for i, id := range ids[:3] {
		if _, err := r.m.Setup("tuya", "manual", obj{"id": id, "key": "zzzzzzzzzzzzzzz" + string(rune('0'+i)), "name": "X"}); err != nil {
			t.Fatal(err)
		}
		r.until("komunikat o kluczu "+id, func() bool { return strings.Contains(strings.ToLower(r.ent("tuya:"+id).Status), "klucz") })
	}
	if _, err := r.m.Setup("tuya", "manual", obj{"id": ids[0], "key": "0123456789abcdef", "name": "Biurko"}); err != nil {
		t.Fatal(err)
	}
	r.until("ręczny klucz", func() bool { return r.ent("tuya:"+ids[0]).State == "off" && r.ent("tuya:"+ids[0]).Name == "Biurko" })
	r.m.restart("tuya")
	r.until("klucze po restarcie", func() bool { return r.ent("tuya:"+ids[0]).State == "off" })
}

func TestSonoff(t *testing.T) {
	r := newRig(t)
	r.until("DIY", func() bool { return r.ent("sonoff:1000bbbb02").State == "on" })
	r.do("sonoff:1000bbbb02.1", "on", "")
	r.until("drugi kanał", func() bool { return r.ent("sonoff:1000bbbb02.1").State == "on" })
	r.until("bez klucza", func() bool { return r.ent("sonoff:1000aaaa01").Status == "Czeka na klucz" })
	r.fails("sonoff:1000aaaa01", "on", "klucz")
	if _, err := r.m.Setup("sonoff", "key", obj{"id": "1000aaaa01", "name": "Ekspres", "key": "zly"}); err == nil {
		t.Error("zły klucz został przyjęty")
	}
	if _, err := r.m.Setup("sonoff", "key", obj{"id": "1000aaaa01", "name": "Ekspres", "key": "11111111-2222-3333-4444-555555555555"}); err != nil {
		t.Fatal(err)
	}
	r.m.restart("sonoff")
	r.until("odszyfrowany stan", func() bool {
		return r.ent("sonoff:1000aaaa01").State != "offline" && r.ent("sonoff:1000aaaa01").Name == "Ekspres"
	})
	r.do("sonoff:1000aaaa01", "on", "")
	if !called(t, `sonoff /zeroconf/switch {"switch": "on"}`) {
		t.Error("urządzenie nie dostało polecenia")
	}
}

// Konto eWeLink podaje nazwy i klucze wszystkich urządzeń naraz.
func TestSonoffAccount(t *testing.T) {
	r := newRig(t)
	r.until("bez klucza", func() bool { return r.ent("sonoff:1000aaaa01").Status == "Czeka na klucz" })
	r.setup("sonoff", "finish", obj{"url": "x"}, "Zacznij od logowania")
	r.setup("sonoff", "login", obj{"appId": "APPID"}, "Wpisz APP ID")
	login := func(secret string) string {
		res, err := r.m.Setup("sonoff", "login", obj{"appId": "APPID", "secret": secret})
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(res.(map[string]any)["open"].(string))
		if err != nil || u.Host != "c2ccdn.coolkit.cc" {
			t.Fatal(u, err)
		}
		q := u.Query()
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte("APPID_" + q.Get("seq")))
		if q.Get("authorization") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) || q.Get("clientId") != "APPID" {
			t.Fatal("podpis logowania", q)
		}
		return "http://127.0.0.1:8888/callback?code=KOD&region=eu&state=" + q.Get("state")
	}
	r.setup("sonoff", "finish", obj{"url": login("zly")}, "sign error")
	at := login("SEKRET")
	r.setup("sonoff", "finish", obj{"url": strings.Replace(at, "state=", "state=0", 1)}, "ostatniego logowania")
	r.setup("sonoff", "finish", obj{"url": at}, "Pobrane urządzenia: 2, widoczne teraz w sieci: 1.")
	r.until("odszyfrowany stan", func() bool { x := r.ent("sonoff:1000aaaa01"); return x.State != "offline" && x.Name == "Ekspres" })
	r.do("sonoff:1000aaaa01", "on", "")
}

func TestSonos(t *testing.T) {
	r := newRig(t)
	fake(t, obj{"calls": nil, "RINCON_A": obj{"volume": 32, "state": "PLAYING", "mute": 0, "pos": 10, "title": "Żółta łódź & <inne>", "uri": "x-rincon-queue:RINCON_A#0"}, "RINCON_B": obj{"volume": 32}, "RINCON_C": obj{"state": "STOPPED"}})
	if err := r.m.Configure("sonos", obj{"ip": "127.0.0.21"}); err != nil {
		t.Fatal(err)
	}
	r.until("głośniki", func() bool { return r.ent("sonos:RINCON_A").State == "on" && r.ent("sonos:RINCON_C").State == "off" })
	if s := r.ent("sonos:RINCON_A").Status; s != "Gra, 32%: Żółta łódź & <inne>" {
		t.Errorf("stan: %q", s)
	}
	if n := r.ent("sonos:RINCON_B").Name; n != "Kuchnia & jadalnia" {
		t.Errorf("nazwa: %q", n)
	}
	r.do("sonos:RINCON_B", "level:volume", "45")
	if v := fake(t, nil)["RINCON_B"]["volume"]; v != 45.0 {
		t.Errorf("głośność: %v", v)
	}
	r.do("sonos:RINCON_B", "toggle", "") // Kuchnia jest w grupie z Salonem, polecenie musi iść do Salonu
	if !called(t, "sonos RINCON_A Pause") {
		t.Error("pauza nie trafiła do głównego głośnika grupy")
	}
	r.do("sonos:RINCON_C", "mute", "")
	r.until("wyciszenie", func() bool { return r.ent("sonos:RINCON_C").Icon == "mute" })
	fake(t, obj{"RINCON_C": obj{"volume": 7, "mute": 0}})
	r.until("głośność z telefonu", func() bool { return r.ent("sonos:RINCON_C").Big == "7%" })
	// Kuchnia gra w grupie z Salonem, więc przewijanie też idzie do Salonu.
	if l := r.ent("sonos:RINCON_B").Levels[1]; l.ID != "position" || l.Max != 180 || l.Value != 10 {
		t.Errorf("długość utworu: %+v", l)
	}
	r.do("sonos:RINCON_B", "level:position", "95")
	if v := fake(t, nil)["RINCON_A"]["pos"]; v != 95.0 {
		t.Errorf("przewijanie: %v", v)
	}
	fake(t, obj{"RINCON_A": obj{"pos": 10}})
	r.until("ulubione", func() bool { return r.ent("sonos:fav.FV:2_1").Name == "Radio Trójka" })
	r.do("sonos:fav.FV:2_1", "play:RINCON_C", "")
	r.do("sonos:fav.FV:2_2", "play:RINCON_C", "")
	if !called(t, `RINCON_C SetAVTransportURI {"InstanceID": "0", "CurrentURI": "x-sonosapi-stream:s1?sid=254&flags=32", "CurrentURIMetaData": "<DIDL-Lite`) ||
		!called(t, "x-rincon-queue:RINCON_C#0") {
		t.Error("ulubione nie zostały włączone")
	}
}

// covers sprawdza, że obrót pokrętła pokazał okładkę na czterech klawiszach i nazwę obok.
func (r *rig) covers(name string) bool {
	l := r.e.View().Looks
	return l[0].Part == 1 && l[1].Part == 2 && l[3].Part == 3 && l[4].Part == 4 && l[2].Text == name
}

func (r *rig) knob(entity, list string) {
	r.t.Helper()
	if err := r.m.Cfg.Update(func(c *config.Config) error {
		c.Layout.Knobs[0] = &config.Control{Turn: &config.Turn{Entity: entity, Level: "list:" + list}, Press: &config.Action{Entity: entity, Do: "toggle"}}
		c.Pages[0].Keys[0] = &config.Key{Entity: entity + ".cover"}
		if entity == "spotify:player" {
			c.Pages[0].Keys[0].Entity = "spotify:cover"
		}
		return nil
	}); err != nil {
		r.t.Fatal(err)
	}
	r.e.Reload()
}

// Nowsze głośniki mają własny dzwonek, a starsze dostają nagranie z panelu, po którym wraca to, co było.
func TestChime(t *testing.T) {
	r := newRig(t)
	fake(t, obj{"calls": nil, "cast": obj{"app": nil, "media": nil}, "RINCON_A": obj{"state": "PLAYING", "uri": "x-rincon-queue:RINCON_A#0", "n": 3, "pos": 65}, "RINCON_C": obj{"state": "STOPPED", "uri": ""}})
	if err := r.m.Configure("sonos", obj{"ip": "127.0.0.21"}); err != nil {
		t.Fatal(err)
	}
	r.until("głośniki", func() bool { return r.ent("sonos:RINCON_A").State == "on" && r.ent("sonos:RINCON_C").State == "off" })
	r.do("sonos:RINCON_C", "chime", "")
	if !called(t, "sonos dzwonek RINCON_C CHIME") || called(t, "RINCON_C SetAVTransportURI") {
		t.Error("nowy głośnik powinien użyć własnego dzwonka")
	}
	r.fails("sonos:RINCON_A", "chime", "w trakcie muzyki")
	fake(t, obj{"RINCON_A": obj{"state": "PAUSED_PLAYBACK"}})
	r.until("pauza", func() bool { return r.ent("sonos:RINCON_A").State != "on" })
	r.do("sonos:RINCON_A", "chime", "")
	if s := fake(t, nil)["RINCON_A"]; s["uri"] != "x-rincon-queue:RINCON_A#0" || s["n"] != 3.0 || s["pos"] != 65.0 || !called(t, "sygnal.wav") {
		t.Errorf("po sygnale: %+v", s)
	}
	const tv = "cast:aabbccdd00112233aabbccdd00112233"
	r.until("ekran", func() bool { return r.ent(tv).State == "off" })
	if slices.ContainsFunc(r.ent(tv).Actions, func(c core.Choice) bool { return c.ID == "chime" }) {
		t.Error("sygnał włączyłby telewizor")
	}
	r.do(tv, "chime", "")
	r.until("sygnał na głośniku", func() bool { n, _ := fake(t, nil)["cast"]["fetched"].(float64); return n > 10000 })
	r.until("koniec sygnału", func() bool { return fake(t, nil)["cast"]["app"] == nil })
}

func TestSonosCovers(t *testing.T) {
	r := newRig(t)
	fake(t, obj{"calls": nil, "RINCON_A": obj{"state": "PLAYING", "n": 2, "title": "Utwór 2", "uri": "x-rincon-queue:RINCON_A#0"}})
	if err := r.m.Configure("sonos", obj{"ip": "127.0.0.21"}); err != nil {
		t.Fatal(err)
	}
	r.until("okładka", func() bool { return r.ent("sonos:RINCON_A.cover").Cover != "" })
	r.knob("sonos:RINCON_B", "songs") // Kuchnia gra w grupie z Salonem
	if l := r.e.View().Looks[0]; !l.Full || !strings.HasPrefix(l.Icon, "a:") || l.Label != "Utwór 2" {
		t.Errorf("klawisz z okładką: %+v", l)
	}
	for range 2 {
		r.e.Input(panel.Event{Kind: panel.Turn, Delta: 1})
	}
	r.until("podgląd utworu", func() bool { return r.covers("Utwór 4") })
	r.until("wybrany utwór", func() bool {
		return called(t, `sonos RINCON_A Seek {"InstanceID": "0", "Unit": "TRACK_NR", "Target": "4"}`)
	})
	r.until("gra czwarty", func() bool { return r.ent("sonos:RINCON_B.cover").Label == "Utwór 4" })
	r.knob("sonos:RINCON_A", "favs")
	r.e.Input(panel.Event{Kind: panel.Turn, Delta: 1})
	r.e.Input(panel.Event{Kind: panel.Turn, Delta: 1})
	r.until("podgląd ulubionych", func() bool { return r.covers("Poranna playlista") })
	r.e.Input(panel.Event{Kind: panel.Knob, Down: true}) // naciśnięcie wybiera od razu, a nie wstrzymuje
	r.until("ulubione włączone", func() bool { return called(t, "RINCON_A AddURIToQueue") })
	if called(t, "sonos RINCON_A Pause") {
		t.Error("naciśnięcie wykonało też zwykłe polecenie")
	}
	// Albumy i playlisty z ulubionych, także klawiszem. Po ostatnim jest znowu pierwszy.
	r.until("playlista gra", func() bool { return r.ent("sonos:RINCON_A").Lists[2].At == 0 })
	r.do("sonos:RINCON_B.cover", "@next:albums", "")
	r.do("sonos:RINCON_B.cover", "@next:albums", "")
	r.until("podgląd albumu", func() bool { return r.covers("Płyta B") })
	r.until("drugi album", func() bool { return called(t, "cpcontainer:album4") })
	r.do("sonos:RINCON_A", "@next:albums", "")
	r.until("znowu pierwszy", func() bool { return called(t, "cpcontainer:album3") })
	fake(t, obj{"calls": nil})
	r.do("core:playing", "@prev:playlists", "")
	r.until("jedyna playlista", func() bool { return called(t, "playlist") })
}

func TestSpotifyCovers(t *testing.T) {
	r := newRig(t)
	fake(t, obj{"calls": nil, "spotify": obj{"playing": true, "device": true, "track": "Pierwszy", "down": false, "context": obj{"uri": "spotify:album:a2"}}})
	r.m.Host.Load = func(string) map[string]any { return obj{"auth": obj{"refresh": "R1"}, "client": "ID"} }
	if err := r.m.Configure("spotify", obj{}); err != nil {
		t.Fatal(err)
	}
	r.until("okładka", func() bool { return r.ent("spotify:cover").Cover != "" })
	r.until("albumy", func() bool { return len(r.ent("spotify:player").Lists) == 3 })
	r.until("kolejka", func() bool { return called(t, "spotify kolejka") })
	time.Sleep(200 * time.Millisecond)
	r.knob("spotify:player", "songs")
	turn := func(d int) { r.e.Input(panel.Event{Kind: panel.Turn, Delta: d}) }
	turn(1)
	r.until("podgląd utworu", func() bool { return r.covers("Drugi") })
	turn(1)
	turn(1)
	r.until("trzeci z kolei", func() bool { return r.covers("Czwarty") })
	r.until("skok w albumie", func() bool {
		return called(t, `{"context_uri":"spotify:album:a2","offset":{"uri":"spotify:track:Czwarty"}}`)
	})
	r.until("gra czwarty", func() bool { return r.ent("spotify:cover").Label == "Czwarty" })
	r.knob("spotify:player", "songs")
	turn(-1) // wcześniej grał Pierwszy, choć na płycie przed Czwartym jest Trzeci
	r.until("wcześniejszy utwór", func() bool {
		return called(t, `{"context_uri":"spotify:album:a2","offset":{"uri":"spotify:track:Pierwszy"}}`)
	})
	r.until("gra pierwszy", func() bool { return r.ent("spotify:cover").Label == "Pierwszy" })
	r.do("spotify:player", "pick:songs", "spotify:track:Drugi")
	r.do("spotify:player", "pick:songs", "spotify:track:Pierwszy") // od razu z powrotem
	r.until("powrót", func() bool { return fake(t, nil)["spotify"]["track"] == "Pierwszy" })
	if called(t, "POST /me/player/previous") {
		t.Error("cofanie poszło kolejnością płyty")
	}
	r.do("spotify:player", "pick:songs", "spotify:track:Czwarty")
	r.until("znowu czwarty", func() bool { return r.ent("spotify:cover").Label == "Czwarty" })
	r.knob("spotify:player", "albums")
	turn(1) // teraz gra drugi album, więc następny jest trzeci
	r.until("podgląd albumu", func() bool { return r.covers("Płyta 3") })
	r.until("album włączony", func() bool { return called(t, `{"context_uri":"spotify:album:a3"}`) })
	r.do("spotify:cover", "@next:albums", "") // po trzecim jest pierwszy
	r.until("pierwszy album", func() bool { return called(t, `{"context_uri":"spotify:album:a1"}`) })
	r.do("spotify:player", "@prev:playlists", "")
	r.until("ostatnia playlista", func() bool { return called(t, `{"context_uri":"spotify:playlist:p`) })
	r.do("spotify:cover", "@cover", "")
	if v := r.e.View().Looks; v[2].Text != "Czwarty" || v[5].Text != "Zespół" {
		t.Errorf("duża okładka: %+v", v)
	}
	if !called(t, "okladka /image/b3") {
		t.Error("pobrano okładkę w złej wielkości")
	}
}

func TestCastAndWeather(t *testing.T) {
	r := newRig(t)
	const tv = "cast:aabbccdd00112233aabbccdd00112233"
	fake(t, obj{"cast": obj{"app": nil, "media": nil, "volume": 0.5, "muted": false}})
	if err := r.m.Configure("weather", obj{"city": "Kraków"}); err != nil {
		t.Fatal(err)
	}
	r.until("pogoda", func() bool { return r.ent("weather:now").Big == "−4°" })
	r.sees("weather:day1", "−4° [Teraz] | −1° [Dziś] | 0° [Jutro] | 2° [Sobota] || 6° [Niedziela] | 6° [Poniedz.]", "[Wilgotność]")
	if x := r.ent("weather:day2"); x.Label != "Sobota" || x.Icon != "sun" || x.Big != "2°" {
		t.Errorf("prognoza: %+v", x)
	}
	if a, b := r.ent("weather:sky"), r.ent("weather:sky1"); a.Icon != "moon-cloud" || b.Icon != "clouds" {
		t.Errorf("niebo w nocy i jutro: %+v, %+v", a, b)
	}
	if err := r.m.Configure("cast", obj{"links": "Film | http://127.0.0.1:9900/a.mp4\nzły wiersz"}); err != nil {
		t.Fatal(err)
	}
	r.until("ekran", func() bool { return r.ent(tv).State == "off" })
	r.do(tv, "level:volume", "30")
	if v := fake(t, nil)["cast"]["volume"]; v != 0.3 {
		t.Errorf("głośność: %v", v)
	}
	r.fails(tv, "toggle", "nic teraz nie gra")
	r.do(tv, "app:yt", "")
	r.until("YouTube", func() bool { return r.ent(tv).Status == "YouTube" })
	r.do(tv, "board:weather.forecast", "")
	c := fake(t, nil)["cast"]
	if n, ok := c["fetched"].(float64); !ok || n < 5000 {
		t.Errorf("telewizor nie pobrał planszy: %v", c)
	}
	r.do(tv, "link:Film", "")
	if !called(t, `"contentType": "video/mp4", "streamType": "BUFFERED"`) {
		t.Error("film nie został wysłany")
	}
	r.until("długość filmu", func() bool { return r.ent(tv).Levels[1].Max == 600.5 })
	r.do(tv, "level:position", "120")
	r.until("przewinięcie", func() bool { return r.ent(tv).Levels[1].Value == 120 })
	r.do(tv, "toggle", "")
	r.until("pauza", func() bool { return strings.HasPrefix(r.ent(tv).Status, "Pauza") })
	r.do(tv, "stop", "")
	r.until("koniec", func() bool { return r.ent(tv).State == "off" })
	if err := r.m.Configure("weather", obj{"city": "Nigdzie"}); err != nil {
		t.Fatal(err)
	}
	r.until("nieznane miasto", func() bool {
		return slices.ContainsFunc(r.m.List(), func(i Info) bool { return i.ID == "weather" && strings.Contains(i.Status, "Nie znalazłem") })
	})
}

func TestSpotify(t *testing.T) {
	r := newRig(t)
	fake(t, obj{"spotify": obj{"playing": true, "device": true, "track": "Pierwszy", "liked": false, "volume": 40, "down": false}})
	r.setup("spotify", "login", obj{"clientId": ""}, "Wklej Client ID")
	r.setup("spotify", "login", obj{"clientId": "http://127.0.0.1"}, "nie wygląda")
	var open string
	r.until("adres logowania", func() bool {
		res, err := r.m.Setup("spotify", "login", obj{"clientId": " ID "})
		if err == nil {
			open = res.(map[string]any)["open"].(string)
		}
		return err == nil
	})
	arg := func(k string) string {
		s := open[strings.Index(open, k+"=")+len(k)+1:]
		s, _, _ = strings.Cut(s, "&")
		return s
	}
	if _, err := r.m.Setup("spotify", "code", obj{"url": "http://127.0.0.1:8888/callback?code=x&state=y"}); err == nil {
		t.Error("obcy adres został przyjęty")
	}
	if _, err := r.m.Setup("spotify", "code", obj{"url": "http://127.0.0.1:8888/callback?code=KOD-" + arg("code_challenge") + "&state=" + arg("state")}); err != nil {
		t.Fatal(err)
	}
	r.until("stan", func() bool { return r.ent("spotify:player").Status == "Pierwszy, Zespół" })
	r.do("spotify:player", "next", "")
	r.until("następny", func() bool { return r.ent("spotify:title").Label == "Drugi" })
	r.do("spotify:like", "like", "")
	r.until("polubienie", func() bool { return r.ent("spotify:like").State == "on" })
	r.do("spotify:player", "level:volume", "55")
	r.do("spotify:player", "mute", "")
	if v := fake(t, nil)["spotify"]["volume"]; v != 0.0 {
		t.Errorf("wyciszenie: %v", v)
	}
	r.do("spotify:player", "mute", "")
	r.fails("spotify:pl.brak", "play", "Nie ma już")
	if x := r.ent("spotify:al.a2"); x.Name != "Płyta 2" || !strings.HasPrefix(x.Art, "https://i.scdn.co/image/") || x.Status != "Zespół" {
		t.Errorf("album: %+v", x)
	}
	r.do("spotify:al.a2", "play", "")
	r.do("spotify:player", "level:position", "90.5")
	if v := fake(t, nil)["spotify"]["pos"]; v != 90500.0 || r.ent("spotify:player").Levels[1].Max != 200 {
		t.Errorf("przewijanie: %v", v)
	}
	r.do("spotify:player", "toggle", "")
	if s := fake(t, nil)["spotify"]; s["volume"] != 55.0 || s["playing"] != false {
		t.Errorf("po poleceniach: %v", s)
	}
	fake(t, obj{"spotify": obj{"device": false}})
	r.do("spotify:pl.p1", "play", "") // brak aktywnego urządzenia: moduł ma wybrać laptop
	if !called(t, "device_id=D1") {
		t.Error("playlista nie trafiła na dostępne urządzenie")
	}
	fake(t, obj{"spotify": obj{"down": true}})
	r.until("awaria serwera", func() bool { return r.ent("spotify:player").State == "offline" })
	fake(t, obj{"spotify": obj{"down": false}})
	if b, _ := json.Marshal(r.m.List()); strings.Contains(string(b), "R1") {
		t.Error("token wyciekł do konfiguratora")
	}
}

// Liczniki, czyszczenie i zdalny start programu.
// screen otwiera ekran sterowania i zapisuje, co na nim widać, strona po stronie.
func (r *rig) screen(id string) string {
	r.t.Helper()
	if err := r.e.Do(config.Action{Entity: id, Do: "@panel"}); err != nil {
		r.t.Fatalf("ekran sterowania %s: %v", id, err)
	}
	var pages []string
	for range 12 {
		var out []string
		looks := r.e.View().Looks[:6]
		for i, l := range looks {
			if i != 3 && !(i == 5 && l.Icon == "next") && l.State != "empty" {
				out = append(out, strings.TrimSpace(strings.TrimSpace(l.Big+" "+l.Text)+" ["+l.Label+"]"))
			}
		}
		page := strings.Join(out, " | ")
		if slices.Contains(pages, page) {
			break
		}
		pages = append(pages, page)
		r.e.Input(panel.Event{Kind: panel.Round, Index: 2, Down: true})
		r.e.Input(panel.Event{Kind: panel.Round, Index: 2})
	}
	return strings.Join(pages, " || ")
}

// sees sprawdza, czy na ekranie sterowania jest to, co ma być, w tej kolejności.
func (r *rig) sees(id string, want ...string) {
	r.t.Helper()
	got := r.screen(id)
	rest := got
	for _, w := range want {
		i := strings.Index(rest, w)
		if i < 0 {
			r.t.Errorf("%s: brak %q na ekranie sterowania: %s", id, w, got)
			return
		}
		rest = rest[i+len(w):]
	}
}

func TestHonMore(t *testing.T) {
	r := newRig(t)
	const id = "hon:aabbcc001122"
	fake(t, obj{"hon": obj{"conn": "CONNECTED", "par": obj{"machMode": 1, "remainingTimeMM": 0, "onOffStatus": 1, "remoteCtrValid": 0, "doorStatus": 1, "doorLockStatus": 0, "errors": "00", "totalWashCycle": 215, "totalElectricityUsed": 131.4, "totalWaterUsed": 9120, "currentElectricityUsed": 0.42, "currentWaterUsed": 0, "spinSpeed": 1000, "temp": 60}}})
	if err := r.m.Configure("hon", obj{"email": "ja@dom.pl", "password": "ha&s=ło"}); err != nil {
		t.Fatal(err)
	}
	r.until("pralka", func() bool { return r.ent(id+".start").ID != "" && r.ent(id+".filter").ID != "" })
	check := func(want map[string]string) {
		t.Helper()
		for k, w := range want {
			if x := r.ent(id + "." + k); x.Kind+" "+x.Part+": "+x.Status != w || x.Of != id {
				t.Errorf("%s: %q zamiast %q", k, x.Kind+" "+x.Part+": "+x.Status, w)
			}
		}
	}
	check(map[string]string{
		"end": "value Koniec: Nie pracuje", "left": "value Pozostały czas: Nie pracuje", "program": "choice Program: Bawełna (cottons)", "temp": "choice Temperatura prania: 40°", "spin": "choice Wirowanie: 800 obr./min",
		"start": "button Uruchom program: Włącz zdalne sterowanie na urządzeniu", "door": "value Drzwi: Otwarte", "lock": "value Blokada drzwi: Odblokowane", "error": "value Błąd: Brak", "cycles": "value Liczba prań: 214",
		"kwh": "value Prąd w tym programie: 0,42 kWh", "water": "value Woda w tym programie: 0 l", "kwh-all": "value Prąd łącznie: 131,4 kWh", "water-all": "value Woda łącznie: 9120 l", "filter": "value Czyszczenie filtra: Zostało prań: 56", "drum": "value Czyszczenie bębna: Czas wyczyścić",
	})
	r.sees(id, "Gotowe do pracy [Pralka] | Bawełna (cottons) [Program] | 40° [Temperatura prania] | 800 obr./min [Wirowanie] || Uruchom program", "Otwarte [Drzwi]")
	r.sees(id+".door", "Gotowe do pracy [Pralka]")
	r.fails(id+".start", "run", "Włącz zdalne sterowanie")
	r.fails(id+".stop", "run", "Nie pracuje")
	r.fails(id+".cycles", "toggle", "To tylko odczyt")
	fake(t, obj{"hon": obj{"par": obj{"machMode": 1, "remoteCtrValid": 1, "onOffStatus": 1}}})
	r.do(id, "refresh", "")
	r.do(id+".temp", "=60", "")
	check(map[string]string{"program": "choice Program: Bawełna (cottons)", "temp": "choice Temperatura prania: 60°"})
	r.do(id+".program", "=hqd_quick_15", "")
	check(map[string]string{"program": "choice Program: Szybkie", "temp": "choice Temperatura prania: 30°"})
	r.do(id+".temp", "next", "")
	r.do(id+".spin", "=1200", "")
	r.do(id+".start", "run", "")
	if !called(t, `hon send startProgram PROGRAMS.WM_WD.HQD_QUICK_15 {'temp': 20, 'spinSpeed': '1200', 'prCode': '61', 'onOffStatus': '1', 'program': 'hqd_quick_15'} {'remoteActionable': '1', 'programFamily': '[dashboard]'}`) {
		t.Errorf("start: %v", fake(t, nil)[""]["calls"])
	}
	r.do(id, "refresh", "")
	r.fails(id+".program", "next", "Zmienisz to, gdy skończy")
	r.do(id+".pause", "run", "")
	r.do(id, "refresh", "")
	if x := r.ent(id); x.Label != "Pauza" || r.ent(id+".resume").State != "on" {
		t.Errorf("pauza: %+v", x)
	}
	r.do(id+".stop", "run", "")
	r.do(id, "refresh", "")
	check(map[string]string{"left": "value Pozostały czas: Nie pracuje", "start": "button Uruchom program: Szybkie"})
	r.m.restart("hon") // wybrany program i opis modelu są zapisane
	r.until("po restarcie", func() bool { return r.ent(id+".spin").Status == "1200 obr./min" })
	n := 0
	for _, c := range fake(t, nil)[""]["calls"].([]any) {
		if c == "hon retrieve" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("opis modelu pobrany %d razy", n)
	}
}

func TestHon(t *testing.T) {
	r := newRig(t)
	const id = "hon:aabbcc001122"
	par := func(v obj) {
		fake(t, obj{"hon": obj{"conn": "CONNECTED", "par": v}})
		_ = r.e.Do(config.Action{Entity: id, Do: "refresh"})
	}
	par(obj{"machMode": 2, "prPhase": 4, "remainingTimeMM": 72, "onOffStatus": 1})
	if err := r.m.Configure("hon", obj{"email": "ja@dom.pl", "password": "zle"}); err != nil {
		t.Fatal(err)
	}
	r.until("odmowa logowania", func() bool {
		return slices.ContainsFunc(r.m.List(), func(i Info) bool { return i.ID == "hon" && strings.Contains(i.Status, "Sprawdź e-mail i hasło") })
	})
	if err := r.m.Configure("hon", obj{"password": "ha&s=ło"}); err != nil {
		t.Fatal(err)
	}
	r.until("pralka", func() bool { return r.ent(id).State == "on" })
	x := r.ent(id)
	if x.Big != "1:12" || x.Label != "Płukanie" || !strings.Contains(x.Status, "program: Bawełna") {
		t.Errorf("stan: %+v", x)
	}
	if end := r.ent(id + ".end"); end.State != "info" || !strings.Contains(end.Big, ":") {
		t.Errorf("koniec: %+v", end)
	}
	fake(t, obj{"hon": obj{"token": "wygasł"}}) // serwer odrzuca stary token: moduł loguje się raz jeszcze
	par(obj{"machMode": 2, "prPhase": 11, "remainingTimeMM": 3})
	if x := r.ent(id); x.Big != "0:03" || x.Label != "Wirowanie" {
		t.Errorf("po wygaśnięciu: %+v", x)
	}
	if r.alerted("Pranie skończone") {
		t.Error("za wczesne powiadomienie")
	}
	fake(t, obj{"hon": obj{"conn": "DISCONNECTED", "when": 1000}}) // przerwa w Wi-Fi przed samym końcem
	r.do(id, "refresh", "")
	if x := r.ent(id); x.State != "offline" {
		t.Errorf("brak połączenia: %+v", x)
	}
	par(obj{"machMode": 7})
	if x := r.ent(id); x.Label != "Gotowe" || x.Color == "" || !r.alerted("Pranie skończone") {
		t.Errorf("koniec prania: %+v", x)
	}
	par(obj{"machMode": 4, "delayTime": 90, "remainingTimeMM": 60})
	if x := r.ent(id); x.Big != "1:30" || x.Label != "Start za" {
		t.Errorf("opóźniony start: %+v", x)
	}
	fake(t, obj{"hon": obj{"conn": "DISCONNECTED", "when": 1000, "par": obj{"machMode": 1}}})
	r.do(id, "refresh", "")
	if x := r.ent(id); x.State != "off" || x.Status != "Wyłączone" {
		t.Errorf("wyłączona: %+v", x)
	}
	if b, _ := json.Marshal(r.m.List()); strings.Contains(string(b), "ha&s") || strings.Contains(string(b), `ha\u0026s`) {
		t.Error("hasło trafiło do konfiguratora")
	}
}

func TestSinclair(t *testing.T) {
	r := newRig(t)
	const a, b = "sinclair:f4911e0a3f2a", "sinclair:f4911e0a77bb"
	idle := obj{"Pow": 0, "Mod": 1, "SetTem": 24, "WdSpd": 0, "Quiet": 0, "up": true, "drop": 0}
	fake(t, obj{"f4911e0a3f2a": idle, "f4911e0a77bb": idle})
	if err := r.m.Configure("sinclair", obj{"ip": "127.0.0.51, 127.0.0.52", "names": "77bb = Salon"}); err != nil {
		t.Fatal(err)
	}
	r.until("oba klimatyzatory", func() bool { return r.ent(a).State == "off" && r.ent(b).State == "off" })
	if x := r.ent(a); x.Name != "Sypialnia" || x.Status != "Wyłączony, w pokoju 21°" || r.ent(a+".room").Big != "21°" || r.ent(b+".room").Big != "23°" || r.ent(b).Name != "Salon" {
		t.Errorf("odczyt: %+v %+v", x, r.ent(b))
	}
	for i, id := range []string{a, b} {
		mac := []string{"f4911e0a3f2a", "f4911e0a77bb"}[i]
		r.do(id, "mode:heat", "")
		r.do(id, "level:temp", "27")
		r.do(id, "level:temp", "99") // poza zakresem
		if x := r.ent(id); x.State != "on" || x.Big != "30°" || !strings.HasPrefix(x.Status, "Grzeje do 30°") {
			t.Errorf("po poleceniach: %+v", x)
		}
		if s := fake(t, nil)[mac]; s["SetTem"] != 30.0 || s["Mod"] != 4.0 || s["Pow"] != 1.0 {
			t.Errorf("urządzenie: %v", s)
		}
	}
	fake(t, obj{"f4911e0a77bb": obj{"drop": 1}}) // zgubiony pakiet
	r.do(b, "cooler", "")
	fake(t, obj{"f4911e0a3f2a": obj{"Pow": 0}}) // pilot
	r.until("zmiana pilotem", func() bool { return r.ent(a).State == "off" && r.ent(b).Big == "29°" })
	fake(t, obj{"f4911e0a3f2a": obj{"up": false}})
	r.fails(a, "on", "nie odpowiada")
	// Po resecie Wi-Fi klimatyzator ma nowy klucz i trzeba go sparować jeszcze raz.
	fake(t, obj{"f4911e0a3f2a": obj{"up": true, "reset": fmt.Sprint(time.Now().UnixNano())[3:19]}})
	fake(t, obj{"calls": nil})
	r.until("nowe parowanie", func() bool { return called(t, "gree bind") })
	r.until("odpowiedź", func() bool { return r.ent(a).State == "off" })
	r.do(a, "on", "")
}

func TestTimer(t *testing.T) {
	r := newRig(t)
	if err := r.m.Configure("timer", obj{"timers": "Herbata = 0,02\nzły\nMakaron = 9", "zones": "Tokio = Asia/Tokyo\nNigdzie = X/Y"}); err != nil {
		t.Fatal(err)
	}
	r.until("start", func() bool { return r.ent("timer:stopwatch").State == "off" })
	if x := r.ent("timer:t.Makaron"); x.Name != "Makaron" || x.Status != "Gotowy" {
		t.Errorf("minutnik: %+v", x)
	}
	if want := time.Now().UTC().Add(9 * time.Hour).Format("15:04"); r.ent("timer:z.Tokio").Big != strings.TrimPrefix(want, "0") && r.ent("timer:z.Tokio").Big != want {
		t.Errorf("Tokio: %q, powinno być %q", r.ent("timer:z.Tokio").Big, want)
	}
	r.do("timer:stopwatch", "cycle", "")
	r.do("timer:t.Herbata", "toggle", "")
	r.until("sekunda", func() bool { return r.ent("timer:stopwatch").Big == "0:01" })
	r.do("timer:stopwatch", "cycle", "")
	if r.ent("timer:stopwatch").State != "info" {
		t.Error("stoper się nie zatrzymał")
	}
	r.do("timer:stopwatch", "cycle", "")
	if x := r.ent("timer:stopwatch"); x.State != "off" || x.Big != "" {
		t.Errorf("po wyzerowaniu: %+v", x)
	}
	r.until("koniec minutnika", func() bool { return r.ent("timer:t.Herbata").State == "off" })
	r.until("przypomnienie Herbata", func() bool { return r.alerted("Herbata") })
	r.do("timer:t.Makaron", "pause", "")
	r.do("timer:t.Makaron", "plus", "")
	r.do("timer:t.Makaron", "pause", "")
	if x := r.ent("timer:t.Makaron"); x.State != "info" || x.Big != "10:00" {
		t.Errorf("pauza: %+v", x)
	}
}

// Własny minutnik ustawia się pokrętłem: minuty, naciśnięcie, sekundy, naciśnięcie.
func TestKnobTimer(t *testing.T) {
	r := newRig(t)
	const id = "timer:own"
	r.until("start", func() bool { return r.ent(id).Big == "5:00" })
	knob := func(delta int) {
		if delta == 0 {
			r.e.Input(panel.Event{Kind: panel.Knob, Index: 1, Down: true})
			r.e.Input(panel.Event{Kind: panel.Knob, Index: 1})
			return
		}
		r.e.Input(panel.Event{Kind: panel.Turn, Index: 1, Delta: delta})
	}
	r.do(id, "step", "") // naciśnięcie klawisza oddaje pokrętła minutnikowi
	knob(-3)
	knob(0)
	knob(30)
	if l := r.e.View().Looks; l[1].Big != "2" || l[2].Big != "30" || !l[2].Frame {
		t.Errorf("ustawianie: %+v", l)
	}
	knob(0)
	r.until("odliczanie", func() bool { return r.ent(id).State == "on" })
	if x := r.ent(id); x.Big != "2:30" {
		t.Errorf("odliczanie: %+v", x)
	}
	r.do(id, "level:set", "4") // obrót w trakcie dodaje minuty
	if x := r.ent(id); !strings.HasPrefix(x.Big, "4:") {
		t.Errorf("dodane minuty: %+v", x)
	}
	r.do(id, "step", "") // w trakcie zatrzymuje
	if x := r.ent(id); x.State != "info" || x.Big != "2:30" || r.e.View().Looks[3].Label == "Anuluj" {
		t.Errorf("zatrzymany: %+v", x)
	}
	r.do("timer:t.Herbata", "step", "")
	if l := r.e.View().Looks; l[0].Label != "Herbata" || l[1].Big != "3" {
		t.Errorf("inny czas gotowego minutnika: %+v", l)
	}
	knob(1)
	knob(0)
	knob(0)
	r.until("herbata", func() bool { return r.ent("timer:t.Herbata").Big == "4:00" })
	r.do(id, "start", "1")
	r.until("koniec", func() bool { return r.ent(id).State == "info" })
	r.until("przypomnienie Minutnik", func() bool { return r.alerted("Minutnik") })
	// Ponowne uruchomienie modułu, np. po zmianie języka, nie gubi odliczania ani stopera.
	r.do(id, "start", "90")
	r.do("timer:t.Makaron", "toggle", "")
	r.do("timer:t.Herbata", "pause", "") // już odlicza
	r.do("timer:stopwatch", "toggle", "")
	time.Sleep(1200 * time.Millisecond)
	r.do("timer:t.Przerwa", "start", "1")
	r.m.Relaunch()
	r.until("nowy start", func() bool { return r.ent(id).State == "offline" || r.ent("timer:t.Przerwa").State == "off" })
	r.until("odliczanie trwa", func() bool {
		own, pasta, tea, watch := r.ent(id), r.ent("timer:t.Makaron"), r.ent("timer:t.Herbata"), r.ent("timer:stopwatch")
		return own.State == "on" && own.Big >= "1:20" && own.Big < "1:30" && pasta.State == "on" && tea.State == "info" && tea.Big >= "3:50" && watch.State == "on" && watch.Big >= "0:01"
	})
	r.until("przerwa minęła", func() bool { return r.alerted("Przerwa") })
}

func TestCalendar(t *testing.T) {
	r := newRig(t)
	at := time.Now().Add(5 * time.Minute).UTC()
	fake(t, obj{"ics": obj{"body": "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1\r\nDTSTART:" + at.Format("20060102T150405Z") + "\r\nDURATION:PT1H\r\nSUMMARY:Dentysta\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"}})
	if err := r.m.Configure("calendar", obj{"url1": "https://calendar.google.com/calendar/ical/x/basic.ics"}); err != nil {
		t.Fatal(err)
	}
	r.until("wydarzenie", func() bool { return r.ent("calendar:next").Label == "Dentysta" })
	r.until("przypomnienie Dentysta", func() bool { return r.alerted("Dentysta") })
	r.until("lista wydarzeń", func() bool { // przypomnienie zasłania na chwilę ekran
		s := r.screen("calendar:next")
		return strings.Contains(s, "Dentysta [dziś "+at.In(r.e.Zone()).Format("15:04")+"]") || strings.Contains(s, "Dentysta [jutro ")
	})
	// Zamiast tajnego adresu łatwo skopiować link do udostępniania.
	const share = "https://calendar.google.com/calendar/u/0?cid=amFuLmtvd2Fsc2tpQGdtYWlsLmNvbQ"
	for _, c := range [][3]string{
		{share, "", "a ten kalendarz jest prywatny. Skopiuj „Tajny adres w formacie iCal”"},
		{share, "publiczny", "Wydarzenia na 60 dni: 1"},
		{"https://calendar.google.com/calendar/embed?src=jan.kowalski%40gmail.com&ctz=Europe%2FWarsaw", "publiczny", "Wydarzenia na 60 dni: 1"},
		{"https://calendar.app.google/AbCdEf", "", "To nie jest adres iCal. Skopiuj"},
		{"https://calendar.google.com/calendar/ical/x/basic.ics", "strona", "nie ma kalendarza iCal"},
		{"https://calendar.google.com/calendar/ical/zly/basic.ics", "pusto", "nieprawidłowy"},
	} {
		set := obj{"public": c[1] == "publiczny"}
		if c[1] == "strona" {
			set["body"] = "<html>"
		} else if c[1] == "pusto" {
			set["body"] = ""
		}
		fake(t, obj{"ics": set})
		if err := r.m.Configure("calendar", obj{"url1": c[0]}); err != nil {
			t.Fatal(err)
		}
		r.until(c[2], func() bool { return strings.Contains(r.status("calendar"), c[2]) })
	}
}

// Reszta odczytów i ustawień wynika z opisu modelu, a sceny z konta.
func TestXiaomiMore(t *testing.T) {
	r := newRig(t)
	const vac, cam, move = "xiaomi:111", "xiaomi:222", "xiaomi:lumi.158d01"
	fake(t, obj{"mi": obj{"scanned": true, "session": true, "local": true}})
	fake(t, obj{"mi": obj{"v": obj{"111": obj{"2.1": 4, "2.19": 1, "3.1": 88}, "222": obj{"2.1": true, "5.1": false}}}})
	fake(t, obj{"mi": obj{"twin": []obj{{"did": "lumi.158d01", "name": "Ruch korytarz", "model": "lumi.motion.v9", "mac": "", "isOnline": true, "v": obj{"2.2": 12.5, "2.3": true, "2.5": 120, "3.1": 77}}}}})
	defer fake(t, obj{"mi": obj{"twin": []obj{}}})
	if _, err := r.m.Setup("xiaomi", "login", nil); err != nil {
		t.Fatal(err)
	}
	r.until("odczyty", func() bool {
		return r.ent(vac+".x5_1").ID != "" && r.ent(cam+".x2_3").ID != "" && r.ent(move+".x2_2").ID != "" && r.ent(cam+".m").ID != ""
	})
	for id, want := range map[string]string{
		vac + ".b": "value Bateria: Bateria 88%", vac + ".x5_1": "value Filtr: 64%", vac + ".x6_1": "value Szczotka wystarczy na: 210 h", vac + ".x6_2": "value Szczotka: 58%", vac + ".x7_2": "value Szczotka boczna: 31%",
		vac + ".x9_1": "number Głośność: 50%", vac + ".x2_4": "choice Rodzaj sprzątania: Odkurzanie", vac + ".x2_8": "choice Poziom wody: Średni", vac + ".x2_9": "value Sprzątnięta powierzchnia: 27 m²", vac + ".x2_19": "choice Tryb: Zwykły",
		cam + ".m": "camera Monitoring: Monitoring wyłączony", cam + ".x2_3": "choice Widzenie w nocy: Automatycznie", cam + ".x2_7": "choice Tryb nagrywania: Gdy coś się dzieje", cam + ".x3_1": "switch Kontrolka: Włączone", cam + ".x5_3": "choice Czułość na ruch: Średni", cam + ".x5_2": "number Przerwa między powiadomieniami: 3 min",
		move: "value : Ruch", move + ".x2_2": "value Oświetlenie: 12,5 lx", move + ".x2_5": "value Czas bez ruchu: 120 s",
	} {
		if x := r.ent(id); x.Kind+" "+x.Part+": "+x.Status != want || strings.Contains(id[7:], ".x") && (x.Of == "" || !strings.HasPrefix(id, x.Of)) {
			t.Errorf("%s: %q zamiast %q (%s)", id, x.Kind+" "+x.Part+": "+x.Status, want, x.Of)
		}
	}
	r.sees(vac, "[Sprzątaj] | 50% [głośność]", "Średni [Poziom wody]", "Odkurzanie [Rodzaj sprzątania]", "88% [Bateria]", "58% [Szczotka]")
	r.sees(cam, "Przerwa między powiadomieniami [3 min]", "[Uśpij] | [Monitoring]", "Automatycznie [Widzenie w nocy]", "Średni [Czułość na ruch]")
	if s := r.screen(cam); strings.Count(s, "[Monitoring]") != 1 || strings.Contains(s, "[Kontrolka]") {
		t.Errorf("kamera pokazuje to samo dwa razy: %s", s)
	}
	r.sees(move, "Ruch [Ruch korytarz] | 77% [Bateria] | 12,5 lx [Oświetlenie]")
	if x := r.ent(vac + ".x3_1"); x.ID != "" || r.ent(move+".x3_1").ID != "" || r.ent(move+".b").Big != "77%" {
		t.Errorf("bateria dwa razy: %+v %+v", x, r.ent(move+".b"))
	}
	if x := r.ent(vac + ".x2_11"); x.ID != "" {
		t.Errorf("właściwość techniczna: %+v", x)
	}
	r.do(vac+".x2_8", "=2", "")
	r.do(vac+".x9_1", "level:set", "73")
	if !called(t, `miio set_properties [{"did": "111", "siid": 2, "piid": 8, "value": 2}]`) || !called(t, `miio set_properties [{"did": "111", "siid": 9, "piid": 1, "value": 70}]`) {
		t.Error("ustawienia odkurzacza nie doszły")
	}
	r.do(cam+".x2_3", "next", "")
	r.do(cam+".x3_1", "off", "")
	if x := r.ent(cam + ".x2_3"); x.Status != "Wyłączone" || r.ent(cam+".x3_1").State != "off" {
		t.Errorf("kamera: %+v", x)
	}
	r.fails(move, "toggle", "tylko podaje odczyt")
	if x := r.ent("xiaomi:scene.9001"); x.Name != "Odkurz kuchnię" {
		t.Errorf("scena: %+v", x)
	}
	r.do("xiaomi:scene.9001", "run", "")
	if !called(t, `xiaomi scena {"scene_id": "9001", "scene_type": 2, "phone_id": "null", "home_id": "55", "owner_uid": 777}`) {
		t.Error("scena nie ruszyła")
	}
	// Główny odczyt czujnika z baterią odświeża się tak samo często jak bateria.
	fake(t, obj{"mi": obj{"twin": []obj{{"did": "lumi.158d01", "name": "Ruch korytarz", "model": "lumi.motion.v9", "mac": "", "isOnline": true, "v": obj{"2.2": 12.5, "2.3": false, "2.5": 300, "3.1": 76}}}}})
	time.Sleep(8 * time.Second) // panel pyta co pół minuty
	r.until("koniec ruchu", func() bool { return r.ent(move).State == "off" && r.ent(move+".b").Big == "76%" })
}

func TestXiaomi(t *testing.T) {
	r := newRig(t)
	const vac, cam, temp, hum = "xiaomi:111", "xiaomi:222", "xiaomi:blt.3.1abc.t", "xiaomi:blt.3.1abc.h"
	fake(t, obj{"mi": obj{"scanned": false, "session": true, "local": true}})
	fake(t, obj{"mi": obj{"v": obj{"111": obj{"2.1": 4, "2.19": 1, "3.1": 88}, "222": obj{"2.1": true, "5.1": false}}}})
	if err := r.m.Configure("xiaomi", obj{}); err != nil {
		t.Fatal(err)
	}
	r.fails(vac, "start", "niedostępne")
	x, err := r.m.Setup("xiaomi", "login", nil)
	if err != nil || !strings.Contains(fmt.Sprint(x), "longPolling/login?ticket=lp_1") {
		t.Fatalf("logowanie: %v %v", x, err)
	}
	fake(t, obj{"mi": obj{"scanned": true}})
	r.until("urządzenia", func() bool { return r.ent(vac).State == "off" && r.ent(cam).State == "on" && r.ent(temp).Big != "" })
	if v := r.ent(vac); v.Status != "Ładuje się, bateria 88%" || v.Link != "Lokalnie" || r.ent(vac+".b").Big != "88%" {
		t.Errorf("odkurzacz: %+v", v)
	}
	if c := r.ent(cam); c.Status != "Nagrywa i czuwa" || c.Link != "Przez internet" || len(c.Actions) != 6 {
		t.Errorf("kamera: %+v", c)
	}
	if r.ent(temp).Big != "−3,4°" || r.ent(hum).Big != "51%" || !strings.HasSuffix(r.ent(temp).Status, "bateria 90%") {
		t.Errorf("czujnik: %+v %+v", r.ent(temp), r.ent(hum))
	}
	r.do(vac, "toggle", "")
	r.until("sprząta", func() bool { return strings.HasPrefix(r.ent(vac).Status, "Sprząta, bateria") })
	r.do(vac, "fan", "")
	r.do(vac, "toggle", "")
	r.until("pauza", func() bool { return strings.HasPrefix(r.ent(vac).Status, "Pauza") })
	if w := r.ent(vac).When; w[0].On || !w[1].On {
		t.Errorf("pauza to nie koniec sprzątania: %+v", w)
	}
	if !called(t, `miio set_properties [{"did": "111", "siid": 2, "piid": 19, "value": 2}]`) {
		t.Error("moc ssania nie poszła siecią domową")
	}
	// Jeden region nie odpowiada: jego urządzenia zostają.
	fake(t, obj{"mi": obj{"broken": "de"}})
	if _, err := r.m.Setup("xiaomi", "refresh", nil); err != nil || r.ent(vac).Name != "Odkurzacz" || r.ent(cam).Name == "" || r.ent(temp).Name == "" {
		t.Errorf("urządzenia zniknęły: %v %+v", err, r.ent(vac))
	}
	fake(t, obj{"mi": obj{"broken": ""}})
	r.do(cam, "toggle", "")
	r.do(cam, "motion", "")
	if x := r.ent(cam + ".m"); x.State != "on" || x.Status != "Monitoring włączony" {
		t.Errorf("monitoring: %+v", x)
	}
	r.do(cam+".m", "off", "")
	if x := r.ent(cam + ".m"); x.State != "off" || r.ent(cam).State != "off" {
		t.Errorf("wyłączony monitoring: %+v", x)
	}
	if c := r.ent(cam); c.State != "off" || c.Status != "Uśpiona" {
		t.Errorf("uśpiona kamera: %+v", c)
	}
	// Prawdziwy komunikat czujnika z testów biblioteki xiaomi-ble: 46,7% wilgotności.
	adv := "\x04\x3e\x22\x02\x01\x00\x00\xf4\x83\x02\x38\xc1\xa4\x16\x15\x16\x95\xfe" + "XX[\x05P\xf4\x83\x028\xc1\xa4\x95\xefXv<&\x00\x00\x97\xe2\xab\xb5"
	b := []byte(adv)
	b[13], b[14] = byte(len(b)-14), byte(len(b)-15)
	r.m.Host.BLE.Packet(append(b, 0xC4))
	r.until("Bluetooth", func() bool { return r.ent(hum).Big == "47%" && r.ent(hum).Link == "Bluetooth" })
	if r.ent(temp).Swap != hum || r.ent(hum).Swap != temp {
		t.Errorf("odczyty nie są parą: %+v", r.ent(temp))
	}
	// Czujnik dodany w aplikacji od nowa ma inny numer i klucz, a na klawiszach zostaje ten sam.
	fake(t, obj{"mi": obj{"bkey": "00112233445566778899aabbccddeeff"}})
	fake(t, obj{"mi": obj{"sensor": obj{"did": "blt.3.5yyy", "mac": "A4:C1:38:00:00:00", "v": obj{}}}}) // usunięty z konta
	if _, err := r.m.Setup("xiaomi", "refresh", nil); err != nil {
		t.Error(err)
	}
	r.until("usunięty czujnik", func() bool { return r.ent(temp).Name == "" })
	// Milczący czujnik mówi, czy panel go słyszy: najpierw nic, potem znak życia bez odczytu, potem szyfr do innego klucza.
	const mute = "xiaomi:blt.3.5yyy.t"
	hear := func(data string) {
		b := []byte("\x04\x3e\x00\x02\x01\x00\x00\x00\x00\x00\x38\xc1\xa4\x00\x00\x16\x95\xfe" + data + "\xb0")
		b[2], b[13], b[14] = byte(len(b)-3), byte(len(b)-15), byte(len(b)-16)
		r.m.Host.BLE.Packet(b)
	}
	r.until("nasłuch", func() bool {
		x := r.ent(mute)
		return x.State == "offline" && (strings.HasPrefix(x.Status, "Nasłuchuję") || strings.HasPrefix(x.Status, "Konto Xiaomi nie ma"))
	})
	hear("\x10\x58\x5b\x05\x01\x00\x00\x00\x38\xc1\xa4")
	r.until("słychać", func() bool { return r.ent(mute).Status == "Słychać czujnik, czekam na odczyt. Sygnał -80 dBm" })
	hear("\x58\x58\x5b\x05\x02\x00\x00\x00\x38\xc1\xa4\x95\xef\x58\x76\x3c\x26\x00\x00\x97\xe2\xab\xb5")
	r.until("zły klucz", func() bool { return strings.HasSuffix(r.ent(mute).Status, "klucz od Xiaomi nie pasuje") })
	// Po ponownym uruchomieniu widać ostatni odczyt.
	_ = r.m.Enable("xiaomi", false)
	d := r.m.Host.Load("xiaomi")
	d["last"] = obj{"blt.3.1abc": obj{"v": obj{"temperature": 1}, "seen": time.Now().Add(48 * time.Hour).UnixMilli()}, "blt.3.5yyy": obj{"v": obj{"temperature": 12.3}, "seen": time.Now().Add(-20 * time.Minute).UnixMilli(), "via": "ble"}}
	if err := r.m.Host.Save("xiaomi", d); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Enable("xiaomi", true); err != nil {
		t.Fatal(err)
	}
	r.until("zapamiętany odczyt", func() bool { x := r.ent(mute); return x.Big == "12,3°" && x.Link == "Bluetooth" })
	fake(t, obj{"mi": obj{"sensor": obj{"did": "blt.3.9zzz", "mac": "A4:C1:38:02:83:F4", "v": obj{"2.1": -3.4, "2.2": 51, "3.1": 90}}}})
	if _, err := r.m.Setup("xiaomi", "refresh", nil); err != nil {
		t.Error(err)
	}
	r.until("czujnik pod dawnym numerem", func() bool { return r.ent(temp).Name != "" })
	if r.ent("xiaomi:blt.3.9zzz.t").Name != "" {
		t.Error("czujnik jest dwa razy")
	}
	b = []byte("\x04\x3e\x00\x02\x01\x00\x00\xf4\x83\x02\x38\xc1\xa4\x00\x00\x16\x95\xfe" + "\x58\x58\x5b\x05\x51\xf4\x83\x02\x38\xc1\xa4\x94\x1d\x2e\x72\xf7\xd5\x73\x31\xf2\xdf\x7b\x27\x00\x00\xb9\x36\x7d\xcb" + "\xc4")
	b[2], b[13], b[14] = byte(len(b)-3), byte(len(b)-15), byte(len(b)-16)
	r.until("nowy klucz", func() bool {
		r.m.Host.BLE.Packet(b)
		return r.ent(temp).Big == "21,5°" && r.ent(hum).Big == "44%"
	})
	// Czujnik za bramką w kamerze: odczyty są tylko w historii w chmurze, a zwykłe pytanie nic nie daje.
	const far = "xiaomi:blt.3.7hub"
	at := func(d time.Duration) int64 { return time.Now().Add(-d).Unix() }
	fake(t, obj{"mi": obj{"sensor": obj{"did": "blt.3.7hub", "mac": "A4:C1:38:77:77:77", "v": obj{}}}})
	hub := func(age time.Duration, temp string) {
		fake(t, obj{"mi": obj{"hub": obj{"blt.3.7hub": obj{"4100": []obj{{"time": at(age + time.Hour), "value": `["0000"]`}, {"time": at(age), "value": temp}},
			"4102": []obj{{"time": at(age + time.Minute), "value": `["d601"]`}}, "4106": []obj{{"time": at(50 * time.Hour), "value": `["5b"]`}}}}}})
	}
	hub(5*time.Hour, `["cdff"]`)
	if _, err := r.m.Setup("xiaomi", "refresh", nil); err != nil {
		t.Error(err)
	}
	r.until("stary odczyt z bramki", func() bool {
		x := r.ent(far + ".t")
		return x.State == "offline" && strings.Contains(x.Status, "był 5 godz. temu")
	})
	if called(t, `xiaomi historia blt.3.1abc`) {
		t.Error("historia czytana dla czujnika, który odpowiada na zwykłe pytanie")
	}
	hub(10*time.Minute, `["cdff"]`)
	if _, err := r.m.Setup("xiaomi", "refresh", nil); err != nil {
		t.Error(err)
	}
	r.until("odczyt z bramki", func() bool {
		x := r.ent(far + ".t")
		return x.Big == "−5,1°" && x.Link == "Przez bramkę Xiaomi" && strings.HasSuffix(x.Status, "bateria 91%") && r.ent(far+".h").Big == "47%"
	})
	// Po ponownym uruchomieniu każdy odczyt wraca osobno, choć wilgotność i bateria są starsze niż temperatura.
	_ = r.m.Enable("xiaomi", false)
	d = r.m.Host.Load("xiaomi")
	d["last"] = obj{"blt.3.7hub": obj{"v": obj{"temperature": 1, "humidity": 2, "battery": 3}, "seen": time.Now().Add(-time.Hour).UnixMilli(), "via": "hub"}}
	if err := r.m.Host.Save("xiaomi", d); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Enable("xiaomi", true); err != nil {
		t.Fatal(err)
	}
	r.until("odczyty z bramki po restarcie", func() bool {
		x := r.ent(far + ".t")
		return x.Big == "−5,1°" && strings.HasSuffix(x.Status, "bateria 91%") && r.ent(far+".h").Big == "47%"
	})
	// Dwa różne czujniki miewają na koncie ten sam adres. Milczący mówi, co odpowiada konto, i nigdy nie pokazuje odczytu sąsiada.
	old := func(did, mac string) obj {
		return obj{"did": did, "name": "Stary", "model": "miaomiaoce.sensor_ht.t2", "mac": mac, "isOnline": false, "v": obj{}}
	}
	rpc := old("blt.1.rpc", "A4:C1:38:88:88:88") // ten odpowiada dopiero, gdy chmura zapyta bramkę
	rpc["source"], rpc["v"] = 1, obj{"2.1": 18.5, "2.2": 44, "3.1": 70}
	stale := old("blt.1.gone", "A4:C1:38:66:66:66") // wpis, do którego konto nie ma już dostępu
	stale["name"], stale["code"] = "Stary czujnik", -704010000
	fake(t, obj{"mi": obj{"twin": []obj{old("blt.1.old", "A4:C1:38:77:77:77"), old("blt.1.lost", "A4:C1:38:99:99:99"), rpc, stale}}})
	if _, err := r.m.Setup("xiaomi", "refresh", nil); err != nil {
		t.Error(err)
	}
	r.until("dwa czujniki z tym samym adresem", func() bool {
		x := r.ent("xiaomi:blt.1.old.t")
		return x.Name == "Stary: temperatura" && x.Big == "" && x.State == "offline" && strings.Contains(x.Status, "ten sam adres co dla: Czujnik") && r.ent(far+".t").Big == "−5,1°" &&
			strings.HasPrefix(r.ent("xiaomi:blt.1.lost.t").Status, "Konto Xiaomi nie ma odczytu tego czujnika (kod -704040003, offline, region de)")
	})
	// Czujnik bywa tylko w domu udostępnionym przez rodzinę, na osobnej liście albo w spisie pokoi.
	hidden := []obj{}
	for _, where := range []string{"share", "cnt", "page", "room", "cn"} {
		x := old("blt.4."+where, "")
		x["name"], x["where"], x["v"] = "Teo "+where, where, obj{"2.1": 26.8, "2.2": 37}
		hidden = append(hidden, x)
	}
	odd := obj{"did": "333", "name": "Nowa kamera", "model": "nowa.camera.x1", "isOnline": true, "where": "share", "v": obj{"2.1": true}} // modelu nie ma w spisie Xiaomi
	hidden2 := append(slices.Clone(hidden), odd)
	fake(t, obj{"mi": obj{"twin": append(hidden2, old("blt.1.old", "A4:C1:38:77:77:77"), old("blt.1.lost", "A4:C1:38:99:99:99"), rpc, stale)}})
	if _, err := r.m.Setup("xiaomi", "refresh", nil); err != nil {
		t.Error(err)
	}
	r.until("czujniki spoza zwykłej listy", func() bool {
		for _, x := range hidden {
			if r.ent("xiaomi:"+x["did"].(string)+".t").Big != "26,8°" {
				return false
			}
		}
		return true
	})
	// Gdy konto przez chwilę nie poda spisów dodatkowych, ich urządzenia zostają. Tak samo kamera nieznanego modelu po odświeżeniu.
	for _, fail := range []obj{{"nopage": true}, {"nopage": true, "nohome": true}, {"nopage": false, "nohome": false}} {
		fake(t, obj{"mi": fail})
		if _, err := r.m.Setup("xiaomi", "refresh", nil); err != nil {
			t.Error(err)
		}
		for _, x := range hidden {
			if r.ent("xiaomi:"+x["did"].(string)+".t").Name == "" {
				t.Errorf("%v: zniknął %v", fail, x["name"])
			}
		}
		if r.ent("xiaomi:333").Name != "Nowa kamera" {
			t.Errorf("%v: zniknęła kamera", fail)
		}
	}
	all, err := r.m.Suggest(t.Context(), "xiaomi", "account", "", nil)
	if text := fmt.Sprint(all); err != nil || !strings.Contains(text, "Teo page") || !strings.Contains(text, "konto nie podaje, co to jest, region de, blt.9.none") || !strings.Contains(text, "nieaktualny wpis, miaomiaoce.sensor_ht.t2, region de, blt.1.gone") {
		t.Errorf("spis konta: %v %v", text, err)
	}
	r.until("nieaktualny wpis", func() bool {
		return r.ent("xiaomi:blt.1.gone.t").Status == "Nieaktualny wpis. Działający czujnik na koncie to „Czujnik”, wybierz go dla klawisza (region de)"
	})
	r.until("czujnik pytany przez bramkę", func() bool {
		x := r.ent("xiaomi:blt.1.rpc.t")
		return x.Big == "18,5°" && x.Link == "Przez bramkę Xiaomi" && r.ent("xiaomi:blt.1.rpc.h").Big == "44%"
	})
	if called(t, `xiaomi historia blt.1.rpc`) {
		t.Error("historia czytana niepotrzebnie")
	}
	fake(t, obj{"mi": obj{"twin": []obj{}}})
	fake(t, obj{"mi": obj{"bkey": "", "sensor": obj{"did": "blt.3.1abc", "mac": "A4:C1:38:02:83:F4"}}})
	fake(t, obj{"mi": obj{"bkey": ""}})
	// Konto podaje zły adres, ale klucz pasuje, więc odczyt z Bluetooth trafia do właściwego czujnika.
	fake(t, obj{"mi": obj{"bkey": "00112233445566778899aabbccddeeff"}})
	fake(t, obj{"mi": obj{"sensor": obj{"did": "blt.3.air", "mac": "A4:C1:38:55:55:55", "v": obj{}}}})
	if _, err := r.m.Setup("xiaomi", "refresh", nil); err != nil {
		t.Error(err)
	}
	r.until("zły adres na koncie", func() bool {
		r.m.Host.BLE.Packet(b)
		x := r.ent("xiaomi:blt.3.air.t")
		return x.Big == "21,5°" && x.Link == "Bluetooth"
	})
	fake(t, obj{"mi": obj{"bkey": ""}})
	fake(t, obj{"mi": obj{"sensor": obj{"did": "blt.3.1abc", "mac": "A4:C1:38:02:83:F4"}}})
	// Klucz dostępu wygasa, a sieć domowa milknie: moduł odnawia klucz i przechodzi na chmurę.
	fake(t, obj{"mi": obj{"token": "stary", "local": false}})
	r.do(vac, "dock", "")
	r.until("wraca przez chmurę", func() bool {
		x := r.ent(vac)
		return strings.HasPrefix(x.Status, "Wraca do stacji") && x.Link == "Przez internet"
	})
	if !called(t, "xiaomi renew PASS") || called(t, "xiaomi zły podpis") || called(t, "miio zły") {
		t.Error("odnawianie klucza albo podpisy są złe")
	}
	fake(t, obj{"mi": obj{"token": "stary", "session": false}})
	r.fails(cam, "on", "aloguj się") // wygaśnięcie mogło już zauważyć pytanie w tle
	if _, err := r.m.Setup("xiaomi", "logout", nil); err != nil {
		t.Fatal(err)
	}
	fake(t, obj{"mi": obj{"local": true}})
}

// Zużycie prądu, wilgotność i funkcje, które zgłasza sam klimatyzator, także przez internet.
func TestMideaMore(t *testing.T) {
	r := newRig(t)
	const a, b, far = "midea:b7c0112a3f9a", "midea:554433221100", "midea:f7ea0c00008c"
	idle := obj{"on": false, "set": 24, "mode": 2, "fan": 102, "turbo": false, "eco": true, "up": true, "drop": 0, "display": true, "swing": 0, "filter": false, "error": 0, "clean": false}
	fake(t, obj{"midea3": idle, "midea2": idle, "midea4": idle, "mideacloud": obj{"nethome": true, "owner": true, "acs": true, "silent": 0, "pass": "Haslo&1="}})
	if err := r.m.Configure("midea", obj{"ip": "127.0.0.53, 127.0.0.54"}); err != nil {
		t.Fatal(err)
	}
	r.until("wykrycie", func() bool { return r.ent(a).ID != "" && r.ent(b).State == "off" })
	r.setup("midea", "pair", obj{"email": "jan+dom@example.com", "password": "Haslo&1="}, "Połączono w sieci domowej: Klimatyzator C0B7. Połączono przez internet: Korytarz")
	for _, id := range []string{a, far} {
		r.until("dodatki "+id, func() bool { return r.ent(id+".p9").ID != "" && r.ent(id+".hz").ID != "" })
		for k, want := range map[string]string{
			"room": "value Temperatura: 21,3°", "hum": "value Wilgotność: 47%", "watts": "value Pobór mocy: 812,5 W", "total": "value Energia łącznie: 1234,56 kWh", "day": "value Energia dziś: 0 kWh",
			"filter": "value Filtr: Czysty", "error": "value Błąd: Brak", "defrost": "value Odszranianie: Nie", "hz": "value Sprężarka: Nie pracuje", "dry": "number Wilgotność docelowa: 55%",
			"p9": "choice Żaluzje w pionie: Ruchome", "p10": "choice Żaluzje w poziomie: Położenie 3", "p67": "choice Łagodny nawiew: Wyłączony", "p72": "choice Ograniczenie mocy: Bez ograniczenia", "p75": "number Świeże powietrze: 0%",
			"p227": "switch iECO: Wyłączone", "p57": "switch Samoczyszczenie: Wyłączone", "ion": "switch Jonizator: Wyłączone", "frost": "switch Ochrona przed zamarzaniem: Wyłączone",
		} {
			if x := r.ent(id + "." + k); x.Kind+" "+x.Part+": "+x.Status != want || x.Of != id {
				t.Errorf("%s.%s: %q zamiast %q", id, k, x.Kind+" "+x.Part+": "+x.Status, want)
			}
		}
		r.sees(id, "24° [temp.] | Wilgotność docelowa [55%]", "Ruchome [Żaluzje w pionie]", "47% [Wilgotność]", "Energia dziś [0 kWh]", "Brak [Błąd]")
		if x := r.ent(id + ".p66"); x.ID != "" {
			t.Errorf("funkcja, której model nie ma: %+v", x)
		}
		r.do(id+".p227", "toggle", "")
		r.do(id+".p72", "=40", "")
		r.do(id+".p9", "next", "")
		r.do(id+".p75", "level:set", "60")
		r.do(id+".dry", "level:set", "50")
		r.do(id+".ion", "on", "")
		r.do(id, "side", "")
		r.do(id, "swing", "")
		r.do(id, "level:temp", "99")
		if x, y, z := r.ent(id+".p227"), r.ent(id+".p72"), r.ent(id+".p9"); x.State != "on" || y.Status != "40%" || z.Status != "Położenie 1" || r.ent(id+".p75").Status != "60%" {
			t.Errorf("po zmianach: %+v %+v %+v", x, y, z)
		}
		g := fake(t, nil)[map[string]string{a: "midea3", far: "midea4"}[id]]
		p := g["props"].(map[string]any)
		if got, _ := json.Marshal([]any{p["227"], p["72"], p["9"], p["75"], g["hum"], g["clean"], g["swing"], g["set"]}); string(got) != `[[1,1],[40],[1],[1,60,255],50,true,15,30]` {
			t.Errorf("urządzenie: %s", got)
		}
		r.fails(id+".hum", "toggle", "To tylko odczyt")
	}
	if x := r.ent(b + ".error"); x.Status != "Brak" || r.ent(b+".hum").ID != "" || r.ent(b+".p9").ID != "" {
		t.Errorf("starszy model: %+v", x)
	}
	fake(t, obj{"midea3": obj{"filter": true, "error": 12}})
	r.until("filtr i błąd", func() bool { return r.ent(a+".filter").Status == "Do czyszczenia" && r.ent(a+".error").Big == "E12" })
}

func TestMidea(t *testing.T) {
	r := newRig(t)
	const a, b = "midea:b7c0112a3f9a", "midea:554433221100"
	idle := obj{"on": false, "set": 24, "mode": 2, "fan": 102, "turbo": false, "eco": true, "up": true, "drop": 0, "error": 0, "filter": false, "clean": false, "hum": 55, "swing": 0}
	fake(t, obj{"midea3": idle, "midea2": idle})
	if err := r.m.Configure("midea", obj{"ip": "127.0.0.53, 127.0.0.54"}); err != nil {
		t.Fatal(err)
	}
	r.until("starsza wersja bez klucza", func() bool { return r.ent(b).State == "off" })
	if x := r.ent(b); x.Status != "Wyłączony, w pokoju 21,3°" || r.ent(b+".out").Big != "−3,5°" || x.Name != "Klimatyzator 4455" {
		t.Errorf("odczyt: %+v %+v", x, r.ent(b+".out"))
	}
	r.until("nowsza wersja czeka na klucz", func() bool {
		return r.ent(a).Status == "Czeka na logowanie" && r.status("midea") == "Zaloguj się do NetHome Plus"
	})
	const pass = "Haslo&1="
	plus := obj{"email": "jan+dom@example.com", "password": pass}
	r.setup("midea", "pair", obj{"email": "jan@example.com", "password": "x"}, "zły e-mail albo hasło (3102)")
	r.setup("midea", "pair", obj{"email": "jan+dom@example.com", "password": "x"}, "zły e-mail albo hasło (3101)")
	fake(t, obj{"mideacloud": obj{"acs": false, "nethome": false, "owner": false}})
	r.setup("midea", "pair", plus, "Na tym koncie NetHome Plus nie ma klimatyzatora")
	fake(t, obj{"mideacloud": obj{"owner": true}})
	r.setup("midea", "pair", obj{"email": "smart@example.com", "password": pass}, "Połączono w sieci domowej: Klimatyzator C0B7") // konto tylko w SmartHome
	r.until("klucz ze SmartHome", func() bool { return r.ent(a).State == "off" })
	fake(t, obj{"mideacloud": obj{"nethome": true}})
	r.setup("midea", "pair", plus, "Na tym koncie") // działa już z kluczem
	r.until("nowsza wersja", func() bool { return r.ent(a).State == "off" })
	for id, s := range map[string]string{a: "midea3", b: "midea2"} {
		r.do(id, "mode:heat", "")
		r.do(id, "level:temp", "21.5")
		if x := r.ent(id); x.State != "on" || x.Big != "21,5°" || !strings.HasPrefix(x.Status, "Grzeje do 21,5°") {
			t.Errorf("po poleceniach: %+v", x)
		}
		r.do(id, "level:temp", "99")
		r.do(id, "fan:next", "")
		r.do(id, "swing", "")
		if g := fake(t, nil)[s]; g["on"] != true || g["set"] != 30.0 || g["mode"] != 4.0 || g["fan"] != 20.0 || g["swing"] != 12.0 || g["eco"] != true || g["hum"] != 55.0 {
			t.Errorf("urządzenie: %v", g)
		}
		r.do(id, "level:temp", "16")
		if g := fake(t, nil)[s]; g["set"] != 16.0 {
			t.Errorf("16 stopni: %v", g)
		}
		r.do(id, "light", "")
		if g := fake(t, nil)[s]; g["display"] != false {
			t.Errorf("wyświetlacz: %v", g)
		}
	}
	fake(t, obj{"midea3": obj{"drop": 1}}) // zgubiony pakiet
	r.do(a, "warmer", "")
	fake(t, obj{"midea3": obj{"on": false}}) // pilot
	r.until("zmiana pilotem", func() bool { return r.ent(a).State == "off" })
	r.m.restart("midea") // klucz jest zapisany
	r.until("po restarcie", func() bool { return r.ent(a).State == "off" && r.ent(b).State == "on" })
	fake(t, obj{"midea2": obj{"up": false}})
	r.fails(b, "on", "limatyzator")
	fake(t, obj{"midea2": obj{"up": true}})
	r.do(b, "off", "")
}

// Nowszym klimatyzatorem bez klucza steruje chmura NetHome Plus, także takim spoza sieci panelu.
func TestMideaCloud(t *testing.T) {
	r := newRig(t)
	const a, b, far = "midea:b7c0112a3f9a", "midea:554433221100", "midea:f7ea0c00008c"
	idle := obj{"on": false, "set": 24, "mode": 2, "fan": 102, "turbo": false, "eco": true, "up": true, "drop": 0, "display": true, "error": 0, "filter": false, "clean": false, "hum": 55, "swing": 0}
	fake(t, obj{"midea3": idle, "midea2": idle, "midea4": idle, "mideacloud": obj{"nethome": false, "owner": false, "acs": true, "silent": 0, "pass": "Haslo&1="}})
	plus := obj{"email": "jan+dom@example.com", "password": "Haslo&1="}
	r.setup("midea", "pair", plus, "Połączono przez internet: Salon, Stary, Korytarz") // panel nie widzi w sieci żadnego
	if err := r.m.Configure("midea", obj{"ip": "127.0.0.53, 127.0.0.54"}); err != nil {
		t.Fatal(err)
	}
	// Starszy nie potrzebuje klucza, więc po wykryciu przechodzi na sieć domową.
	r.until("starszy lokalnie", func() bool { return r.ent(b).Link == "Lokalnie" && r.ent(a).Link == "Przez internet" })
	r.setup("midea", "logout", nil, "Wylogowano")
	r.until("nowsza wersja czeka na konto", func() bool { return r.ent(a).Status == "Czeka na logowanie" && r.ent(b).State == "off" })
	fake(t, obj{"midea3": obj{"up": false}, "midea4": obj{"up": false}})
	r.setup("midea", "pair", plus, "ale klimatyzator się nie odezwał. Sprawdź, czy działa w aplikacji NetHome Plus, i spróbuj ponownie. NetHome Plus: klimatyzator nie odpowiada (3176)")
	if r.ent(far).ID != "" || r.ent(b).State != "off" {
		t.Error("nieudane połączenie zostawiło ślad")
	}
	fake(t, obj{"midea3": obj{"up": true}, "midea4": obj{"up": true}})
	r.setup("midea", "pair", plus, "Połączono przez internet: Salon, Korytarz")
	if x, y := r.ent(a), r.ent(b); x.State != "off" || x.Name != "Salon" || x.Link != "Przez internet" || x.Status != "Wyłączony, w pokoju 21,3°" || y.Link != "Lokalnie" {
		t.Errorf("odczyt przez chmurę: %+v %+v", x, y)
	}
	for id, s := range map[string]string{a: "midea3", far: "midea4"} {
		r.do(id, "mode:heat", "")
		r.do(id, "level:temp", "21.5")
		if x, g := r.ent(id), fake(t, nil)[s]; !strings.HasPrefix(x.Status, "Grzeje do 21,5°") || g["on"] != true || g["set"] != 21.5 || g["mode"] != 4.0 || g["hum"] != 55.0 {
			t.Errorf("polecenie przez chmurę: %+v %v", x, g)
		}
	}
	// Telefon zalogował się na to samo konto: panel loguje się ponownie i powtarza polecenie.
	fake(t, obj{"mideacloud": obj{"session": "telefon"}})
	r.do(a, "warmer", "")
	if x := r.ent(a); !strings.HasPrefix(x.Status, "Grzeje do 22,5°") {
		t.Errorf("po wygaśnięciu sesji: %+v", x)
	}
	// Chmura nie doczekała się potwierdzenia, ale polecenie doszło. Przełącznik nie może zadziałać dwa razy.
	fake(t, obj{"mideacloud": obj{"silent": 1}})
	r.do(a, "toggle", "")
	r.do(a, "light", "")
	if g := fake(t, nil)["midea3"]; g["on"] != false || g["display"] != false || r.ent(a).State != "off" {
		t.Errorf("bez potwierdzenia: %v", g)
	}
	r.m.restart("midea")
	r.until("po restarcie", func() bool { return r.ent(a).State == "off" && r.ent(far).State == "on" && r.ent(b).State == "off" })
	// Po zmianie hasła panel próbuje raz, żeby nie zablokować konta.
	fake(t, obj{"mideacloud": obj{"session": "", "pass": "Nowe"}, "calls": nil})
	r.fails(a, "on", "NetHome Plus: zły e-mail albo hasło (3101)")
	r.fails(far, "on", "NetHome Plus: zły e-mail albo hasło (3101)")
	n := 0
	for _, c := range fake(t, nil)[""]["calls"].([]any) {
		if c == "nethome /v1/user/login" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("logowań ze złym hasłem: %d", n)
	}
	r.setup("midea", "pair", obj{"email": "jan+dom@example.com", "password": "Nowe"}, "Połączono przez internet: Salon, Korytarz")
	r.do(a, "on", "")
	r.setup("midea", "logout", nil, "Wylogowano")
	if r.ent(far).ID != "" || r.ent(a).Status != "Czeka na logowanie" || r.ent(b).State != "off" {
		t.Errorf("po wylogowaniu: %+v", r.ent(a))
	}
	// Gdy producent znów wyda klucz, panel wybiera sieć domową.
	fake(t, obj{"mideacloud": obj{"nethome": true}})
	r.setup("midea", "pair", obj{"email": "jan+dom@example.com", "password": "Nowe"}, "Połączono w sieci domowej: Salon. Połączono przez internet: Korytarz")
	if r.ent(a).Link != "Lokalnie" || r.ent(far).Link != "Przez internet" {
		t.Errorf("klucz z NetHome Plus: %+v", r.ent(a))
	}
}

// Konto Smart Life łączy się kodem QR, bez przepisywania identyfikatorów i kluczy.
func TestTuyaAccount(t *testing.T) {
	homeNet(t)
	r := newRig(t)
	fake(t, obj{"tuyaqr": obj{"scanned": false, "expired": false}})
	r.until("wykrycie bez kluczy", func() bool { return r.ent("tuya:bfgniazdko33aaaa").Status == "Czeka na klucz" })
	r.setup("tuya", "account", obj{"code": "x y"}, "Wpisz kod")
	r.setup("tuya", "account", obj{"code": "zlykod"}, "user code error")
	res, err := r.m.Setup("tuya", "account", obj{"code": " KOD123 "})
	if m, _ := res.(map[string]any); err != nil || m["qr"] != "tuyaSmart--qrLogin?token=tok-1" || m["then"] != "scan" {
		t.Fatal(res, err)
	}
	if res, err = r.m.Setup("tuya", "scan", nil); err != nil || res.(map[string]any)["wait"] != true {
		t.Fatal(res, err)
	}
	r.until("stan w trakcie", func() bool { return r.status("tuya") == "Czekam na potwierdzenie w aplikacji Smart Life" })
	if !r.m.States()["tuya"].Busy {
		t.Error("oczekiwanie nie jest oznaczone jako łączenie")
	}
	fake(t, obj{"tuyaqr": obj{"scanned": true, "life": 30}}) // dostęp zaraz wygaśnie, więc panel musi go odnowić
	// Telefon zamknął stronę, gdy na wierzchu była Smart Life, więc nikt nie pyta o wynik.
	r.until("połączenie bez udziału strony", func() bool { return r.status("tuya") == "Połączone urządzenia: 13 z 13" })
	r.setup("tuya", "scan", nil, "Znalezione urządzenia: 13. Łączę się z nimi i sprawdzam, co potrafią.")
	r.setup("tuya", "scan", nil, "Znalezione urządzenia: 13") // telefon nie odebrał odpowiedzi i pyta jeszcze raz
	for id, link := range map[string]string{"bfgniazdko33aaaa": "Lokalnie", "bflistwa35cccccc": "Lokalnie", "bfchmura66ffffff": "Przez internet", "bfzarowkaggggggg": "Przez internet", "sub2": "Przez internet"} {
		if x := r.ent("tuya:" + id); x.Link != link || x.State != "on" && x.State != "off" {
			t.Errorf("%s: %s %s, oczekiwano %s", id, x.State, x.Link, link)
		}
	}
	tuyaReadings(t, r)
	// Czego nie ma w sieci domowej, tym panel steruje przez konto.
	far := func(id string) map[string]any { return fake(t, nil)["tuyafar"][id].(map[string]any) }
	r.do("tuya:bfchmura66ffffff", "toggle", "")
	r.until("gniazdko przez konto", func() bool {
		return far("bfchmura66ffffff")["switch_1"] == true && r.ent("tuya:bfchmura66ffffff").Status == "Włączone, 12 W"
	})
	if x := r.ent("tuya:bfzarowkaggggggg"); x.Kind != "light" || x.Big != "51%" {
		t.Errorf("żarówka przez konto: %+v", x)
	}
	r.do("tuya:bfzarowkaggggggg", "level:brightness", "100")
	if far("bfzarowkaggggggg")["bright_value"] != 255.0 {
		t.Errorf("jasność przez konto: %v", far("bfzarowkaggggggg"))
	}
	if !called(t, "tuya konto GET /v1.0/m/token/RT") {
		t.Error("panel nie odnowił dostępu do konta")
	}
	// Lokalne urządzenie znika z sieci i przejmuje je konto, a potem wraca.
	fake(t, obj{"tuyafar": obj{"bfgniazdko33aaaa": obj{"switch_1": true}}, "bfgniazdko33aaaa": obj{"up": false}})
	r.until("przejęcie przez konto", func() bool { return r.ent("tuya:bfgniazdko33aaaa").Link == "Przez internet" })
	fake(t, obj{"bfgniazdko33aaaa": obj{"up": true}})
	r.until("powrót do sieci domowej", func() bool { return r.ent("tuya:bfgniazdko33aaaa").Link == "Lokalnie" })
	// Cudze urządzenie i takie, którego nie ma już na koncie, nie psują reszty.
	r.setup("tuya", "manual", obj{"id": "bfobceeeeeeeeeeeeeee", "key": "0123456789abcdef", "name": "Obce"}, "")
	fake(t, obj{"tuyaqr": obj{"deny": "sub2"}})
	// Po ponownym uruchomieniu panel łączy się sam, bez logowania.
	if err := r.m.Enable("tuya", false); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Enable("tuya", true); err != nil {
		t.Fatal(err)
	}
	r.until("po restarcie", func() bool {
		return strings.HasSuffix(r.status("tuya"), ": 12 z 14") || strings.HasSuffix(r.status("tuya"), ": 12 z 13")
	})
	r.setup("tuya", "logout", nil, "Odłączono konto")
	if fake(t, nil)["tuyaqr"]["expired"] != true {
		t.Error("panel nie wylogował się z konta")
	}
	r.until("bez konta", func() bool {
		x := r.ent("tuya:bfchmura66ffffff")
		return x.State == "offline" && r.ent("tuya:sub2").ID == ""
	})
}

// tuyaReadings sprawdza odczyty i ustawienia ze spisu, który zna konto.
func tuyaReadings(t *testing.T, r *rig) {
	far := func(id string) map[string]any { return fake(t, nil)["tuyafar"][id].(map[string]any) }
	plug, door, room, blind, heat, meter := "tuya:bfgniazdko33aaaa", "tuya:sub1", "tuya:sub3", "tuya:bfroletahhhhhhhh", "tuya:bftermostatiiiii", "tuya:bflicznikjjjjjjj"
	r.until("spis odczytów", func() bool {
		return r.ent(meter+".phase_a-w").ID != "" && r.ent(plug+".relay_status").ID != "" && r.ent(plug+".light_mode").ID != ""
	})
	for id, want := range map[string]string{
		plug + ".cur_power": "value 123 W", plug + ".cur_voltage": "value 230 V", plug + ".cur_current": "value 0,51 A", plug + ".countdown_1": "number Nieustawiony", plug + ".relay_status": "choice Jak przedtem",
		plug + ".light_mode": "choice Świeci, gdy włączone", plug + ".child_lock": "switch Wyłączone", plug + ".add_ele": "value 0 kWh",
		door: "value Otwarte", door + ".battery_percentage": "value 80%", door + ".temper_alarm": "value Na miejscu", door + ".presence_state": "value Ktoś jest", "tuya:bflampa34bbbbbbb.colour_data_v2": "number 180°", room: "value 21,5°", room + ".va_humidity": "value 48%", room + ".battery_state": "value Słaba",
		blind: "switch Otwarte w 70%", heat: "climate Włączone do 21°, w pokoju 19,5°", heat + ".mode": "choice Automatycznie", heat + ".fault": "value E2", heat + ".window_check": "switch Włączone",
		meter: "switch Włączone", meter + ".phase_a-v": "value 235 V", meter + ".phase_a-a": "value 0,5 A", meter + ".phase_a-w": "value 115 W", meter + ".forward_energy_total": "value 1235 kWh", meter + ".cycle_length": "number 7",
	} {
		if x := r.ent(id); x.Kind+" "+x.Status != want {
			t.Errorf("%s: %q zamiast %q", id, x.Kind+" "+x.Status, want)
		}
	}
	for _, id := range []string{plug + ".switch_1", plug + ".cycle_time", plug + ".fault", meter + ".alarm_set_1", meter + ".add_ele", blind + ".control", blind + ".percent_state"} {
		if x := r.ent(id); x.ID != "" {
			t.Errorf("zbędny odczyt: %+v", x)
		}
	}
	if x := r.ent(plug + ".cur_voltage"); x.Of != plug || x.Part != "Napięcie" || x.Name != "Lampka biurko: napięcie" || x.State != "info" {
		t.Errorf("napięcie: %+v", x)
	}
	if a, b := r.ent(room), r.ent(room+".va_humidity"); a.Swap != b.ID || b.Swap != a.ID || a.State != "info" {
		t.Errorf("temperatura i wilgotność na zmianę: %+v %+v", a, b)
	}
	if x := r.ent(meter + ".cycle_length"); x.Part != "Cycle length" || len(x.Levels) != 1 || x.Levels[0].Max != 50 {
		t.Errorf("nieznane ustawienie: %+v", x)
	}
	// Co jest w sieci domowej, zmienia się tam, a reszta przez konto.
	local := func() map[string]any { return fake(t, nil)["bfgniazdko33aaaa"] }
	r.do(plug+".relay_status", "=power_on", "")
	if r.until("stan po zaniku prądu", func() bool { return r.ent(plug+".relay_status").Status == "Włączone" }); local()["38"] != "on" {
		t.Errorf("stan po zaniku prądu: %v", local())
	}
	r.do(plug+".relay_status", "next", "")
	r.until("następna wartość", func() bool { return local()["38"] == "memory" })
	r.do(plug+".countdown_1", "level:set", "15")
	if r.until("wyłącznik czasowy", func() bool { return r.ent(plug+".countdown_1").Big == "15 min" }); local()["9"] != 900.0 {
		t.Errorf("wyłącznik czasowy: %v", local())
	}
	r.do(plug+".child_lock", "toggle", "")
	r.until("blokada", func() bool { return local()["41"] == true && r.ent(plug+".child_lock").State == "on" })
	r.do(plug+".light_mode", "=none", "")
	r.until("kontrolka przez konto", func() bool {
		return far("bfgniazdko33aaaa")["light_mode"] == "none" && r.ent(plug+".light_mode").Status == "Zawsze zgaszona"
	})
	fake(t, obj{"bfgniazdko33aaaa": obj{"17": 50}})
	fake(t, obj{"bfgniazdko33aaaa": obj{"17": 75}})
	r.until("suma energii", func() bool {
		return r.ent(plug+".add_ele").Status == "0,13 kWh" && r.ent(plug+".add_ele-all").Name == "Lampka biurko: energia łącznie"
	})
	r.do(blind, "level:position", "100")
	r.until("roleta otwarta", func() bool {
		return far("bfroletahhhhhhhh")["percent_control"] == 0.0 && r.ent(blind).Status == "Otwarte"
	})
	r.do(blind, "toggle", "")
	r.until("roleta w dół", func() bool { return far("bfroletahhhhhhhh")["control"] == "close" })
	r.do(heat, "level:temp", "22.5")
	r.until("temperatura", func() bool { return far("bftermostatiiiii")["temp_set"] == 225.0 && r.ent(heat).Big == "22,5°" })
	r.do(heat, "off", "")
	r.until("termostat wyłączony", func() bool { return far("bftermostatiiiii")["switch"] == false && r.ent(heat).State == "off" })
	r.do(heat+".mode", "next", "")
	r.until("tryb", func() bool { return r.ent(heat+".mode").Status == "Ręcznie" })
	r.fails(door, "toggle", "")
}

// homeNet udaje, że atrapy są w sieci domowej.
func homeNet(t *testing.T) {
	old := homeNets
	homeNets = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("127.0.0.250")} }
	t.Cleanup(func() { homeNets = old })
}
