package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/modules"
	"github.com/matbar87/klikaros/internal/panel"
)

// Ekran na GPIO dodaje się, zmienia i usuwa w konfiguratorze, a układ ma własny.
func TestScreensAPI(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := r.enter()
	if err := r.s.Cfg.Update(func(c *config.Config) error { c.Pages[0].Keys[5] = &config.Key{Entity: "core:date"}; return nil }); err != nil {
		t.Fatal(err)
	}
	r.s.Engine.Reload()
	list := r.call(c, "GET", "/api/screens", nil, 200)
	if len(list["models"].([]any)) < 5 || len(list["screens"].([]any)) != 1 {
		t.Fatalf("lista: %v", list)
	}
	r.call(c, "POST", "/api/screens", map[string]any{"model": "ws99"}, 400)
	r.call(c, "POST", "/api/screens", map[string]any{"model": "ws32b", "grid": "9x9"}, 400)
	id, _ := r.call(c, "POST", "/api/screens", map[string]any{"model": "ws32b", "grid": "4x3", "from": ""}, 200)["id"].(string)
	r.call(c, "POST", "/api/screens", map[string]any{"model": "ws35a"}, 400) // złącze jest jedno
	conf := r.call(c, "GET", "/api/config?screen="+id, nil, 200)
	shape := conf["shape"].(map[string]any)
	if shape["cols"] != 4.0 || shape["rounds"] != 3.0 || shape["touch"] != true || len(conf["screens"].([]any)) != 2 {
		t.Fatalf("%v", conf["shape"])
	}
	at := func(screen string, key int) string {
		p, _ := r.s.Cfg.Get(), 0
		part, _ := p.Of(screen)
		if k := part.Layout.Pages[0].Keys[key]; k != nil {
			return k.Entity
		}
		return ""
	}
	if at(id, 6) != "core:date" {
		t.Errorf("układ nie został dopasowany: %v", at(id, 6))
	}
	screen := "/api/screen?screen=" + id
	r.call(c, "PUT", screen, map[string]any{"grid": "3x2", "turn": 180, "name": "Biurko", "seen": true}, 200)
	r.call(c, "PUT", screen, map[string]any{"turn": 45}, 400)
	r.call(c, "PUT", screen, map[string]any{"grid": "x"}, 400)
	r.call(c, "PUT", "/api/screen?screen=", map[string]any{"name": "x"}, 400)
	r.call(c, "PUT", "/api/screen?screen=zly", map[string]any{"name": "x"}, 400)
	s := r.s.Cfg.Get().Screens[0]
	if s.Grid != "3x2" || s.Turn != 180 || s.Name != "Biurko" || !s.Seen || at(id, 5) != "core:date" {
		t.Errorf("po zmianie: %+v", s)
	}
	// Obraz startowy: własny, w kopii ustawień, a potem znowu KlikarOS. Logo Ajazz tu nie pasuje.
	own, _ := panel.LogoPNG("klikaros")
	r.s.Engine.Open(id) // zwykle robi to pętla ekranów
	logo := func(query string, b []byte) int {
		q, _ := http.NewRequest("POST", r.url+"/api/logo?screen="+id+query, bytes.NewReader(b))
		q.Header.Set("X-Ajazz", "1")
		x, err := c.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		x.Body.Close()
		return x.StatusCode
	}
	if a, b, d := logo("", []byte("nie")), logo("&name=ajazz", nil), logo("", nil); a != 400 || b != 400 || d != 400 {
		t.Error("przyjęte złe logo", a, b, d)
	}
	if logo("", own) != 200 || r.s.Cfg.Get().Screens[0].Logo == "" {
		t.Error("własne logo nie zapisane")
	}
	if b, err := r.s.Backup.Export(); err != nil || !bytes.Contains(b, []byte(base64.StdEncoding.EncodeToString(own))) {
		t.Error("brak logo w kopii", err)
	}
	if logo("&name=klikaros", nil) != 200 || r.s.Cfg.Get().Screens[0].Logo != "" {
		t.Error("nie wróciło logo KlikarOS")
	}
	r.call(c, "PUT", screen, map[string]any{"model": "ws35a"}, 200)
	if s := r.s.Cfg.Get().Screens[0]; s.Seen {
		t.Error("po zmianie modelu znowu nie wiadomo, czy coś widać")
	}

	// Ekran z pliku: odczyt niczego nie włącza, a działający ekran czeka na potwierdzenie.
	file := `{"klikarosScreen":1,"name":"Z Allegro","width":480,"height":320,"speed":16,"registers":16,"pins":{"dc":24,"reset":25,"touch":17,"buttons":[5]},"init":["11"]}`
	r.call(c, "POST", "/api/screens/read?name=x.dtbo", "#!/bin/sh", 400)
	if g := r.call(c, "POST", "/api/screens/read", json.RawMessage(strings.Replace(file, "24", "8", 1)), 400); !strings.Contains(g["error"].(string), "GPIO 8") {
		t.Error(g)
	}
	disp := r.call(c, "POST", "/api/screens/read", json.RawMessage(file), 200)
	if disp["name"] != "Z Allegro" || r.s.Cfg.Get().Screens[0].Own != nil {
		t.Error("odczyt opisu", disp)
	}
	r.call(c, "PUT", screen, map[string]any{"seen": true, "swap": true}, 200)
	r.call(c, "PUT", screen, map[string]any{"own": map[string]any{"klikarosScreen": 1}}, 400)
	r.call(c, "PUT", screen, map[string]any{"own": disp}, 200)
	first := func() map[string]any {
		l := r.call(c, "GET", "/api/screens", nil, 200)["screens"].([]any)
		return l[len(l)-1].(map[string]any)
	}
	if x := first(); x["trial"] != true || x["seen"] != false || x["swap"] != false || x["w"] != 480.0 || x["own"].(map[string]any)["name"] != "Z Allegro" || x["shape"].(map[string]any)["rounds"] != 1.0 {
		t.Error("po wgraniu", x)
	}
	r.call(c, "POST", "/api/screen/back?screen="+id, nil, 200)
	if x := first(); x["trial"] != nil || x["seen"] != true || x["swap"] != true || x["model"] != "ws35a" || x["own"] != nil {
		t.Error("po powrocie", x)
	}
	r.call(c, "PUT", screen, map[string]any{"own": disp}, 200)
	r.call(c, "PUT", screen, map[string]any{"seen": true}, 200)
	if x := first(); x["trial"] != nil || x["own"] == nil {
		t.Error("po potwierdzeniu", x)
	}
	if b, err := r.s.Backup.Export(); err != nil || !bytes.Contains(b, []byte("Z Allegro")) {
		t.Error("brak opisu w kopii", err)
	}
	r.call(c, "PUT", screen, map[string]any{"model": "ws35a", "seen": true}, 200) // z powrotem z listy
	if x := first(); x["own"] != nil || x["trial"] != nil {
		t.Error("model z listy", x)
	}

	// Układ zapisuje się dla właściwego ekranu.
	l := conf["layout"].(map[string]any)
	r.call(c, "PUT", "/api/layout?screen="+id, l, 400) // dwanaście klawiszy na ekranie z sześcioma
	l = r.call(c, "GET", "/api/config?screen="+id, nil, 200)["layout"].(map[string]any)
	l["pages"].([]any)[0].(map[string]any)["name"] = "Biurko"
	r.call(c, "PUT", "/api/layout?screen="+id, l, 200)
	if g := r.s.Cfg.Get(); g.Screens[0].Layout.Pages[0].Name != "Biurko" || g.Pages[0].Name == "Biurko" {
		t.Error("układ trafił na zły ekran")
	}
	r.call(c, "POST", "/api/screen/copy?screen=", map[string]any{"from": id}, 200)
	if r.s.Cfg.Get().Pages[0].Name != "Biurko" {
		t.Error("układ nie został skopiowany")
	}
	r.call(c, "POST", "/api/screen/copy?screen=", map[string]any{"main": true}, 400)
	r.call(c, "POST", "/api/screen/touch?screen="+id, map[string]any{}, 400) // ekran nie działa
	r.call(c, "DELETE", screen, nil, 200)
	r.call(c, "GET", "/api/config?screen="+id, nil, 400)
	r.call(browser(), "GET", "/api/screens", nil, 401)
}

// Nowy panel dołącza do panelu, który już działa, a potem wszystko idzie przez niego.
func TestJoinAPI(t *testing.T) {
	a, b := newRig(t, "127.0.0.1:0"), newRig(t, "127.0.0.1:0")
	ca, cb := a.enter(), browser()
	a.call(ca, "PUT", "/api/home", map[string]string{"name": "Salon"}, 200)
	a.call(ca, "PUT", "/api/home", map[string]string{"name": strings.Repeat("x", 31)}, 400)
	join := func(code, pass string, want int) map[string]any {
		t.Helper()
		return b.call(cb, "POST", "/api/join", map[string]string{"code": code, "password": pass, "addr": strings.TrimPrefix(a.url, "http://"), "name": "Biuro"}, want)
	}
	b.call(cb, "POST", "/api/code", nil, 200)
	join("000000", "długiehasło", 400)
	if e := join(b.shown(), "złe hasło", 400)["error"].(string); !strings.Contains(e, "tamten panel") {
		t.Errorf("nie wiadomo, które hasło jest złe: %s", e)
	}
	if b.s.Home.Joined() || b.s.Cfg.Get().Password != "" {
		t.Fatal("dołączony ze złym hasłem")
	}
	join(b.shown(), "długiehasło", 200)
	if g := b.s.Cfg.Get(); g.Home.Main == nil || g.Home.Main.Name != "Salon" || g.Home.Name != "Biuro" || g.Password == "" {
		t.Fatalf("%+v", g.Home)
	}
	b.call(cb, "GET", "/api/home", nil, 200)                                                   // od razu zalogowany
	b.call(browser(), "POST", "/api/login", map[string]string{"password": "długiehasło"}, 200) // to samo hasło
	b.call(browser(), "POST", "/api/join", map[string]string{"code": "123456", "password": "długiehasło"}, 401)
	b.call(cb, "POST", "/api/home/join", map[string]string{"addr": strings.TrimPrefix(a.url, "http://"), "secret": "długiehasło"}, 400)
	m := a.call(ca, "GET", "/api/home", nil, 200)["members"].([]any)
	if len(m) != 1 || m[0].(map[string]any)["name"] != "Biuro" {
		t.Fatalf("%v", m)
	}
	id := m[0].(map[string]any)["id"].(string)
	a.call(ca, "POST", "/api/home/members/"+id+"/copy", map[string]any{}, 400) // jeszcze się nie połączył
	a.call(ca, "DELETE", "/api/home/members/"+id, nil, 200)
	b.call(cb, "POST", "/api/home/leave", map[string]any{}, 200)
	if b.s.Home.Joined() {
		t.Error("nadal dołączony")
	}
	for _, p := range []string{"home", "home/layouts"} {
		b.call(browser(), "GET", "/api/"+p, nil, 401)
	}
	b.call(browser(), "POST", "/api/home/update", nil, http.StatusUnauthorized)
}

// Kopia z dołączonego panelu zawiera dane modułów, choć tam nie działają.
func TestBackupJoined(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "spotify"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "spotify", "data.json"), []byte(`{"token":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "spotify", "package.json"), []byte(`{"manifest":{"id":"spotify","api":9999}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := (&Backup{Cfg: cfg, Modules: &modules.Manager{Dir: dir}}).Export()
	if err != nil || !strings.Contains(string(b), `"token": "x"`) || strings.Contains(string(b), "9999") {
		t.Errorf("%v %s", err, b)
	}
}
