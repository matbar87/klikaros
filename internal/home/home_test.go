package home

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/mdns"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

type lamp struct {
	mu   sync.Mutex
	got  []string
	fail bool
}

func (l *lamp) Action(_ context.Context, id, a, v string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, id+" "+a+" "+v)
	if l.fail {
		return errors.New("zepsuta")
	}
	return nil
}
func (l *lamp) Level(_ context.Context, id, a string, v float64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, id+" "+a)
	return nil
}

type node struct {
	*Home
	t       *testing.T
	srv     *httptest.Server
	restart chan bool
	update  chan error
	stop    func()
}

func start(t *testing.T, dir string) *node {
	t.Helper()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	n := &node{t: t, restart: make(chan bool, 4), update: make(chan error, 4)}
	n.Home = &Home{Cfg: cfg, Engine: core.New(cfg), MDNS: mdns.New(ctx, 80), Client: http.DefaultClient, Version: "2.1.0", File: filepath.Join(dir, "dom.json"),
		Picture: func(string, string) string { return "" },
		Check: func(s string) error {
			if s != "haslo-glownego" {
				return errors.New("złe hasło")
			}
			return nil
		},
		Update:  func() error { return <-n.update },
		Copy:    func(config.Shape, config.Layout, string) error { return nil },
		Restart: func() { n.restart <- true }}
	n.Engine.Title = func(m string) string { return "Moduł " + m }
	n.Init() // w dołączonym panelu podmienia nazwy modułów
	n.srv = httptest.NewServer(n.Handler())
	n.stop = func() { cancel(); n.srv.CloseClientConnections(); n.srv.Close() }
	t.Cleanup(n.stop)
	go n.Engine.Run(ctx)
	if n.Joined() {
		go n.follow(ctx)
	}
	return n
}

func (n *node) addr() string { return strings.TrimPrefix(n.srv.URL, "http://") }

func (n *node) entity(id string) core.Entity {
	for _, x := range n.Engine.Entities() {
		if x.ID == id {
			return x
		}
	}
	return core.Entity{}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("nie doczekałem się: " + what)
}

func TestHome(t *testing.T) {
	lang.Set(lang.PL)
	a, dir := start(t, t.TempDir()), t.TempDir()
	b := start(t, dir)
	ctx := context.Background()
	if b.Join(ctx, "", a.addr(), "haslo-glownego") == nil {
		t.Error("dołączony do panelu bez hasła")
	}
	if err := a.Cfg.Update(func(c *config.Config) error {
		c.Password, c.Home.Name, c.TimeZone = "x", "Salon", "Europe/London"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if b.Join(ctx, "", a.addr(), "zgaduję") == nil || b.Joined() || len(a.Cfg.Get().Home.Members) != 0 {
		t.Error("przyjęte złe hasło")
	}
	for _, s := range []string{"8.8.8.8", "example.com", "", "127.0.0.1@example.com"} {
		if err := b.Join(ctx, "", s, "haslo-glownego"); err == nil || !strings.Contains(err.Error(), "nie widzę") {
			t.Errorf("%q: %v", s, err)
		}
	}
	_ = b.SetName("Biuro")
	if err := b.Join(ctx, "", a.addr(), "haslo-glownego"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(must(a.Cfg.Get().Home.Members[0].Token)), b.Cfg.Get().Home.Main.Token) {
		t.Error("główny trzyma klucz jawnie")
	}
	b.stop()

	// Po ponownym uruchomieniu urządzenia pojawiają się same.
	l := &lamp{}
	a.Engine.SetProvider("dom", l)
	a.Engine.SetEntities("dom", []core.Entity{{ID: "lampa", Name: "Lampa", Kind: "light", State: "on", Actions: []core.Choice{{ID: "toggle", Label: "Przełącz"}}, Levels: []core.Level{{ID: "bright", Label: "Jasność", Value: 40}}}})
	b = start(t, dir)
	until(t, "lampa", func() bool { return b.entity("dom:lampa").State == "on" })
	if c := b.Cfg.Get(); c.TimeZone != "Europe/London" || c.Home.Main.Name != "Salon" {
		t.Errorf("%+v", c.Home)
	}
	if i := a.Info(); len(i.Members) != 1 || !i.Members[0].Online || i.Members[0].Name != "Biuro" || i.Members[0].Ver != "2.1.0" {
		t.Errorf("%+v", i)
	}
	if i := b.Info(); i.Main == nil || !i.Main.Online {
		t.Errorf("%+v", i)
	}
	if err := b.Engine.Do(config.Action{Entity: "dom:lampa", Do: "toggle"}); err != nil {
		t.Error(err)
	}
	l.mu.Lock()
	if len(l.got) != 1 || l.got[0] != "lampa toggle " {
		t.Errorf("%q", l.got)
	}
	l.fail = true
	l.mu.Unlock()
	if err := b.Engine.Do(config.Action{Entity: "dom:lampa", Do: "toggle"}); err == nil || err.Error() != "zepsuta" {
		t.Errorf("błąd: %v", err)
	}
	// Nazwa nadana na głównym i zmiana stanu.
	_ = a.Cfg.Update(func(c *config.Config) error { c.Names = map[string]string{"dom:lampa": "Kinkiet"}; return nil })
	a.Engine.Reload()
	until(t, "nowa nazwa", func() bool { return b.entity("dom:lampa").Name == "Kinkiet" })
	// Przypomnienie pokazuje się wszędzie i znika wszędzie.
	a.Engine.Alert(core.Alert{Big: "Koniec", Text: "Minutnik"})
	until(t, "przypomnienie", func() bool { return b.Engine.Idle(0) == false })
	b.relay(nil)
	b.Engine.Hush()
	until(t, "zdjęte przypomnienie", func() bool { return a.Engine.Idle(0) })
	// Powtarzany sygnał ucisza naciśnięcie czegokolwiek na dowolnym panelu.
	a.Engine.Alert(core.Alert{Big: "Koniec", Text: "Minutnik"})
	until(t, "drugie przypomnienie", func() bool { return !b.Engine.Idle(0) })
	b.Engine.Hush() // tylko u siebie, jak po minucie
	a.Engine.Alert(core.Alert{Ring: true})
	until(t, "cisza po naciśnięciu na drugim panelu", func() bool {
		b.Engine.Input(panel.Event{Kind: panel.Round, Index: 1, Down: true})
		b.Engine.Input(panel.Event{Kind: panel.Round, Index: 1})
		return a.Engine.Idle(0)
	})
	// Migający klawisz miga na obu panelach, a uspokojony na jednym przestaje na obu.
	a.Engine.Alert(core.Alert{Blink: "dom:lampa"})
	blinks := func(x *core.Engine) bool {
		return slices.ContainsFunc(x.View().Looks, func(l render.Look) bool { return l.Bg == "#FFB020" })
	}
	for _, x := range []*node{a, b} {
		if err := x.Cfg.Update(func(c *config.Config) error { c.Pages[0].Keys[0] = &config.Key{Entity: "dom:lampa"}; return nil }); err != nil {
			t.Fatal(err)
		}
		x.Engine.Reload()
		until(t, "miganie", func() bool { return blinks(x.Engine) })
	}
	b.Engine.Input(panel.Event{Kind: panel.Key, Down: true})
	time.Sleep(500 * time.Millisecond)
	for end := time.Now().Add(2200 * time.Millisecond); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if blinks(a.Engine) || blinks(b.Engine) {
			t.Fatal("klawisz dalej miga")
		}
	}
	// Wyłączony moduł znika.
	a.Engine.SetProvider("inny", l)
	a.Engine.SetEntities("inny", []core.Entity{{ID: "x", Name: "X", Kind: "value"}})
	until(t, "drugi moduł", func() bool { return b.entity("inny:x").ID != "" })
	a.Engine.SetProvider("inny", nil)
	until(t, "brak modułu", func() bool { return b.entity("inny:x").ID == "" })

	// Aktualizacja: najpierw dołączony, potem główny.
	a.Version, b.Version = "2.0.0", "2.1.0"
	if err := a.UpdateAll(ctx, "2.2.0"); err != nil {
		t.Fatal(err)
	}
	if a.UpdateAll(ctx, "2.2.0") == nil {
		t.Error("dwie aktualizacje naraz")
	}
	b.update <- errors.New("brak miejsca")
	until(t, "błąd aktualizacji", func() bool { i := a.Info(); return i.Members[0].Error == "brak miejsca" })
	a.update <- errors.New("koniec testu")
	until(t, "koniec aktualizacji", func() bool { return a.Info().Job == nil })

	// Panel główny znika: urządzenia zostają, ale są niedostępne. Po ponownym uruchomieniu też widać ich nazwy.
	a.srv.CloseClientConnections()
	a.srv.Close()
	until(t, "brak głównego", func() bool { return b.entity("dom:lampa").State == "offline" })
	b.stop()
	b = start(t, dir)
	until(t, "nazwy z karty", func() bool { x := b.entity("dom:lampa"); return x.Name == "Kinkiet" && x.State == "offline" })

	// Główny wraca pod innym adresem.
	a.srv = httptest.NewServer(a.Handler())
	b.found(mdns.Service{IP: "127.0.0.1", Port: a.srv.Listener.Addr().(*net.TCPAddr).Port, TXT: map[string]string{"id": a.Cfg.Get().Home.ID, "name": "Salon"}})
	until(t, "ponowne połączenie", func() bool { return b.entity("dom:lampa").State == "on" })
	if err := a.Remove(b.Cfg.Get().Home.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-b.restart:
	case <-time.After(5 * time.Second):
		t.Error("odłączony panel się nie uruchomił ponownie")
	}
	if b.Joined() || len(a.Cfg.Get().Home.Members) != 0 {
		t.Error("nadal dołączony")
	}
	a.srv.CloseClientConnections()
	a.srv.Close()
}

func must(s string) []byte { return []byte(s) }

func TestLinkAccess(t *testing.T) {
	a := start(t, t.TempDir())
	for _, p := range []string{"GET /api/link/stream", "POST /api/link/do", "GET /api/link/picture", "GET /api/link/layouts", "GET /api/link/icon/u:0"} {
		m, path, _ := strings.Cut(p, " ")
		for _, tok := range []string{"", "Bearer ", "Bearer x"} {
			q, _ := http.NewRequest(m, a.srv.URL+path, strings.NewReader("{}"))
			q.Header.Set("Authorization", tok)
			r, err := http.DefaultClient.Do(q)
			if err != nil {
				t.Fatal(err)
			}
			r.Body.Close()
			if r.StatusCode != 401 {
				t.Errorf("%s %q: %d", p, tok, r.StatusCode)
			}
		}
	}
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{"Mała Kuchnia ": "mala-kuchnia", "Żółć 2": "zolc-2", "🙂": "", "a--b": "a-b", "Łazienka/góra": "lazienka-gora"} {
		if got := Slug(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	// Panel sprzed wersji 2.1 ma pierwszeństwo, potem starsze, nowe i na końcu dołączone.
	order := []Panel{{ID: "z"}, {ID: "b", born: 5}, {ID: "a", born: 9}, {ID: "0", First: true}, {ID: "1", Main: "z"}}
	for i := range order {
		for j := range order {
			if before(order[i], order[j]) != (i < j) {
				t.Errorf("%d przed %d", i, j)
			}
		}
	}
	h := start(t, t.TempDir())
	_ = h.Cfg.Update(func(c *config.Config) error { c.Password, c.Home.Born, c.Home.Name = "x", 100, "Biuro"; return nil })
	h.address()
	if s := strings.Join(h.Hosts(), " "); s != "klikaros-biuro klikaros ajazz" {
		t.Error(s)
	}
	h.found(mdns.Service{IP: "192.168.1.9", Port: 80, TXT: map[string]string{"id": "0000", "name": "Biuro", "born": "0"}})
	h.address()
	if s := h.Hosts(); len(s) != 1 || !strings.HasPrefix(s[0], "klikaros-biuro-") || h.Host() != s[0] {
		t.Error(s)
	}
}

// Podstawione urządzenie nie dostaje klucza, a po przerwie znikają moduły, które w tym czasie usunięto.
func TestImpostor(t *testing.T) {
	lang.Set(lang.PL)
	a, dir := start(t, t.TempDir()), t.TempDir()
	b := start(t, dir)
	_ = a.Cfg.Update(func(c *config.Config) error { c.Password = "x"; return nil })
	if err := b.Join(context.Background(), "", a.addr(), "haslo-glownego"); err != nil {
		t.Fatal(err)
	}
	b.stop()
	l := &lamp{}
	for _, m := range []string{"dom", "inny"} {
		a.Engine.SetProvider(m, l)
		a.Engine.SetEntities(m, []core.Entity{{ID: "x", Name: m, Kind: "value", State: "info"}})
	}
	b = start(t, dir)
	until(t, "oba moduły", func() bool { return b.entity("dom:x").State == "info" && b.entity("inny:x").State == "info" })
	b.stop()

	var mu sync.Mutex
	var got []string
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"proof":"00"}`))
	}))
	defer bad.Close()
	// Panel główny uruchomił się ponownie bez jednego modułu.
	only := []string{"dom"}
	a.Engine = core.New(a.Cfg)
	a.Engine.Title = func(m string) string { return m }
	a.Engine.SetProvider("dom", l)
	a.Engine.SetEntities("dom", []core.Entity{{ID: "x", Name: "dom", Kind: "value", State: "info"}})
	a.Modules = func() []string { return only }
	c, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := c.Get().Home.Main.ID
	b = start(t, dir)
	b.found(mdns.Service{IP: "127.0.0.1", Port: bad.Listener.Addr().(*net.TCPAddr).Port, TXT: map[string]string{"id": id}})
	b.found(mdns.Service{IP: "8.8.8.8", Port: 80, TXT: map[string]string{"id": "obcy"}})
	if len(b.Others()) != 1 {
		t.Errorf("adres spoza domu: %+v", b.Others())
	}
	until(t, "prawdziwy panel", func() bool { return b.entity("dom:x").State == "info" })
	until(t, "brak usuniętego modułu", func() bool { return b.entity("inny:x").ID == "" })
	b.mu.Lock()
	b.link.proved = ""
	b.mu.Unlock()
	if err := b.Engine.Do(config.Action{Entity: "dom:x", Do: "toggle"}); err != nil {
		t.Error(err)
	}
	until(t, "próba u obcego", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) > 0 })
	mu.Lock()
	for _, g := range got {
		if !strings.HasPrefix(g, "/api/link/prove ") || strings.Contains(g, "Bearer") {
			t.Errorf("obcy dostał %q", g)
		}
	}
	mu.Unlock()

	// Odłączenie w czasie próby nowej wersji nie uruchamia panelu od razu.
	var trial atomic.Bool
	trial.Store(true)
	b.Trial = trial.Load
	if err := a.Remove(b.me().ID); err != nil {
		t.Fatal(err)
	}
	until(t, "odłączony", func() bool { return !b.Joined() })
	select {
	case <-b.restart:
		t.Error("ponowne uruchomienie w czasie próby")
	case <-time.After(1200 * time.Millisecond):
	}
	trial.Store(false)
	<-b.restart
}
