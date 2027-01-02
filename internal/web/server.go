// Package web udostępnia konfigurator w sieci lokalnej.
package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rsc.io/qr"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/home"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/modules"
	"github.com/matbar87/klikaros/internal/netcfg"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
	"github.com/matbar87/klikaros/internal/screens"
	"github.com/matbar87/klikaros/internal/stats"
	"github.com/matbar87/klikaros/internal/update"
)

//go:embed ui
var ui embed.FS

type Server struct {
	Version   string
	Home      *home.Home
	Screens   *screens.Manager
	Cfg       *config.Store
	Engine    *core.Engine
	Modules   *modules.Manager
	Boards    *modules.Boards
	Net       *netcfg.Manager // nil poza Raspberry Pi
	Client    *update.Client
	Boot      *update.Boot
	started   time.Time
	Backup    *Backup
	Log       func() string
	Takeover  func(who string, l *core.Looks)
	Secured   func()                      // po ustawieniu hasła do konfiguratora
	CardPass  string                      // hasło z pliku na karcie, gdy panel nie może pokazać kodu
	Stats     *stats.Log                  // zużycie Raspberry Pi; nil, gdy nikt nie mierzy
	Card      *stats.Card                 // stan karty pamięci; nil, gdy nikt nie pilnuje
	Diagnosis func() (why, report string) // opis problemu z panelem
	Console   func(string)                // wypis na podłączony monitor
	Failed    string                      // wersja, która się nie sprawdziła i została wycofana
	Prepare   func()                      // zapamiętuje stan przed próbnym uruchomieniem
	Restart   func()                      // ponowne uruchomienie Raspberry Pi

	guard guard
	code  code

	mu  sync.Mutex
	upd UpdateState
	rel *update.Release

	gate           sync.Mutex // pilnuje, żeby zapis logo i ponowne uruchomienie się nie spotkały
	leaving, logos int        // zaplanowane ponowne uruchomienia i trwające zapisy logo

	faulty map[string]string         // wersje modułów, które się nie uruchomiły; używa ich tylko updateModules
	busyAt atomic.Pointer[time.Time] // kiedy ktoś ostatnio coś zrobił w konfiguratorze
}

// UpdateState to stan aktualizacji pokazywany w konfiguratorze.
type UpdateState struct {
	Running  string `json:"running"`
	Previous string `json:"previous"`
	Trial    bool   `json:"trial"`
	Failed   string `json:"failed,omitempty"`
	Latest   string `json:"latest"`
	Notes    string `json:"notes"`
	Error    string `json:"error"`
	Checked  bool   `json:"checked"`
	Stage    string `json:"stage"` // "", download, reboot
	Percent  int    `json:"percent"`
}

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

type api func(r *http.Request) (any, error)

func (s *Server) json(h api) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := h(r)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			code := http.StatusBadRequest
			var he httpError
			if errors.As(err, &he) {
				code = he.code
			}
			w.WriteHeader(code)
			v = map[string]string{"error": err.Error()}
		} else if v == nil {
			v = map[string]bool{"ok": true}
		}
		_ = json.NewEncoder(w).Encode(v)
	}
}

func body(r *http.Request, v any) error {
	d := json.NewDecoder(io.LimitReader(r.Body, 8<<20))
	if err := d.Decode(v); err != nil {
		return errors.New(lang.T("niezrozumiałe dane"))
	}
	return nil
}

// Restart w czasie próby cofnąłby aktualizację.
var errTrial error = lang.Err("nowa wersja jest jeszcze sprawdzana, spróbuj za minutę")

// hold mówi, dlaczego nie można teraz uruchomić systemu ponownie.
func (s *Server) hold() error {
	if s.Boot.Trial() {
		return errTrial
	}
	return s.Engine.LogoBusy()
}

// leave rezerwuje ponowne uruchomienie: od tej chwili nie zacznie się zapis logo. Gdy jednak do niego nie dojdzie, trzeba wywołać stay.
func (s *Server) leave() (stay func(), err error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.hold(); err != nil {
		return nil, err
	}
	if s.logos > 0 {
		return nil, core.ErrSaving
	}
	s.leaving++
	return func() { s.gate.Lock(); s.leaving--; s.gate.Unlock() }, nil
}

// restartAfter wykonuje f i uruchamia system ponownie, gdy się udało.
func (s *Server) restartAfter(f func() error) (any, error) {
	stay, err := s.leave()
	if err != nil {
		return nil, err
	}
	if err := f(); err != nil {
		stay()
		return nil, err
	}
	time.AfterFunc(time.Second, s.Restart) // przeglądarka musi zdążyć dostać odpowiedź
	return nil, nil
}

// RestartWhenFree uruchamia system ponownie, gdy skończy się zapis logo albo próba nowej wersji.
func (s *Server) RestartWhenFree() {
	for {
		if _, err := s.leave(); err == nil {
			s.Restart()
			return
		}
		time.Sleep(time.Second)
	}
}

// beginLogo zaczyna zapis logo, jeśli system nie ma się zaraz uruchomić ponownie.
func (s *Server) beginLogo() (end func(), err error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	switch {
	case s.Boot.Trial():
		return nil, errTrial
	case s.updateState().Stage != "":
		return nil, errors.New(lang.T("aktualizacja już trwa"))
	case s.leaving > 0:
		return nil, errors.New(lang.T("system zaraz uruchomi się ponownie"))
	}
	s.logos++
	return func() { s.gate.Lock(); s.logos--; s.gate.Unlock() }, nil
}

// inSetup mówi, czy panel działa jako własna sieć Wi-Fi.
func (s *Server) inSetup() bool { return s.Net != nil && s.Net.Status().Mode == "setup" }

// viaSetup mówi, czy zapytanie przyszło przez własną sieć panelu. Jej hasło widać tylko
// na klawiszach, więc kto się połączył, stoi przy panelu.
func (s *Server) viaSetup(r *http.Request) bool { return s.inSetup() && fromAP(r) }

func fromAP(r *http.Request) bool {
	to, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if to == nil {
		return false
	}
	at, err1 := netip.ParseAddrPort(to.String())
	from, err2 := netip.ParseAddrPort(r.RemoteAddr)
	ap := netip.MustParseAddr(netcfg.APIP)
	return err1 == nil && err2 == nil && at.Addr().Unmap() == ap && netip.PrefixFrom(ap, 24).Masked().Contains(from.Addr().Unmap())
}

func (s *Server) Handler() http.Handler {
	s.started = time.Now()
	pub, priv := http.NewServeMux(), http.NewServeMux()

	pub.Handle("GET /tv/{key}/{id}", s.Boards)
	pub.Handle("GET /tv/{key}/sygnal.wav", http.HandlerFunc(s.Boards.Chime))
	files, err := fs.Sub(ui, "ui")
	if err != nil {
		panic(err)
	}
	static := http.FileServerFS(files)
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		panic(err)
	}
	pub.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", `"`+s.Version+"-"+lang.Get()+`"`)
		if strings.HasPrefix(r.URL.Path, "/fonts/") {
			w.Header().Set("Cache-Control", "max-age=31536000")
		}
		if r.URL.Path == "/" { // strona dowiaduje się stąd, w jakim ma być języku
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(bytes.Replace(index, []byte(`lang="en"`), []byte(`lang="`+lang.Get()+`"`), 1)))
			return
		}
		static.ServeHTTP(w, r)
	})
	pub.HandleFunc("GET /manifest.json", s.manifest)
	pub.HandleFunc("GET /logo.png", func(w http.ResponseWriter, r *http.Request) {
		b := screens.Logo
		if !r.URL.Query().Has("gpio") {
			b, _ = panel.LogoPNG("klikaros")
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	})
	pub.HandleFunc("GET /api/session", s.json(func(r *http.Request) (any, error) {
		first, visible := s.password() == "", s.Engine.Visible()
		v := map[string]any{"lang": lang.Get(), "first": first, "auth": s.authed(r), "panel": visible, "wifiSetup": s.viaSetup(r)}
		if (first || s.viaSetup(r)) && s.Diagnosis != nil && !visible {
			v["why"], v["report"] = s.Diagnosis()
		}
		if first {
			v["homes"] = s.mains()
		}
		if s.viaSetup(r) {
			n := s.Net.Status()
			v["networks"], v["error"] = n.Networks, n.Error
		}
		return v, nil
	}))
	// Zanim ktoś ustawi hasło, język wybiera się na pierwszej stronie, a potem już tylko po zalogowaniu.
	pub.HandleFunc("PUT /api/lang", s.json(func(r *http.Request) (any, error) {
		if s.password() != "" && !s.authed(r) {
			return nil, httpError{401, lang.T("zaloguj się")}
		}
		var q struct{ Lang string }
		if err := body(r, &q); err != nil {
			return nil, err
		}
		return nil, s.SetLang(q.Lang)
	}))
	pub.HandleFunc("POST /api/code", s.json(func(*http.Request) (any, error) { return nil, s.showCode() }))
	pub.HandleFunc("POST /api/password", func(w http.ResponseWriter, r *http.Request) {
		s.json(func(r *http.Request) (any, error) {
			var q struct{ Code, Password, TimeZone string }
			if err := body(r, &q); err != nil {
				return nil, err
			}
			if err := s.guard.try(func() bool { return s.checkCode(q.Code) }); err != nil {
				return nil, err
			}
			h, err := s.setPassword(q.Password, q.TimeZone)
			if err != nil {
				return nil, err
			}
			s.hideCode()
			s.code.mu.Lock()
			s.code.quiet = 0
			s.code.mu.Unlock()
			s.Engine.Reload()
			s.Home.Kick()
			s.login(w, h)
			return nil, nil
		})(w, r)
	})
	pub.HandleFunc("POST /api/join", func(w http.ResponseWriter, r *http.Request) {
		s.json(func(r *http.Request) (any, error) {
			var q struct{ Code, ID, Addr, Password, Name, TimeZone string }
			if err := body(r, &q); err != nil {
				return nil, err
			}
			if s.password() != "" {
				return nil, httpError{401, lang.T("zaloguj się")}
			}
			if len([]rune(q.Password)) < 8 { // hasło tamtego panelu będzie też hasłem tego
				return nil, errBad
			}
			if err := s.guard.try(func() bool { return s.checkCode(q.Code) }); err != nil {
				return nil, err
			}
			if err := s.Home.SetName(q.Name); err != nil {
				return nil, err
			}
			return s.restartAfter(func() error {
				if err := s.Home.Join(r.Context(), q.ID, q.Addr, q.Password); err != nil {
					return err
				}
				h, err := s.setPassword(q.Password, "")
				if err != nil {
					return err
				}
				s.hideCode()
				s.login(w, h)
				return nil
			})
		})(w, r)
	})
	pub.Handle("/api/link/", s.Home.Handler())
	pub.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		s.json(func(r *http.Request) (any, error) {
			var q struct{ Password string }
			if err := body(r, &q); err != nil {
				return nil, err
			}
			h := s.password()
			if err := s.guard.try(func() bool { return checkPassword(h, q.Password) }); err != nil {
				return nil, err
			}
			s.login(w, h)
			return nil, nil
		})(w, r)
	})
	pub.HandleFunc("POST /api/wifi", s.json(func(r *http.Request) (any, error) {
		if s.Net == nil {
			return nil, errors.New(lang.T("ustawienia Wi-Fi działają tylko na Raspberry Pi"))
		}
		if !s.viaSetup(r) && !s.authed(r) {
			return nil, httpError{401, lang.T("zaloguj się")}
		}
		var c netcfg.Creds
		if err := body(r, &c); err != nil {
			return nil, err
		}
		return nil, s.Net.Submit(c)
	}))
	s.private(priv)
	pub.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authed(r) {
			s.json(func(*http.Request) (any, error) { return nil, httpError{401, lang.T("zaloguj się")} })(w, r)
			return
		}
		// Otwarta strona sama pyta o stan i obrazki, więc to jeszcze nie znaczy, że ktoś przy niej siedzi.
		if p := r.URL.Path; r.Method != "GET" || p == "/api/modules" || p == "/api/store" || p == "/api/config" {
			now := time.Now()
			s.busyAt.Store(&now)
		}
		priv.ServeHTTP(w, r)
	}))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil && p != http.ErrAbortHandler {
				log.Printf("www: %v\n%s", p, debug.Stack())
			}
		}()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-ancestors 'none'")
		if !s.hostOK(r.Host) {
			if s.inSetup() { // telefon sprawdza, czy sieć wymaga logowania
				http.Redirect(w, r, "http://"+netcfg.APIP+"/", http.StatusFound)
				return
			}
			http.Error(w, lang.T("Otwórz http://")+s.Home.Host()+".local", http.StatusMisdirectedRequest)
			return
		}
		// Obca strona nie doda tego nagłówka bez zgody CORS, której nie dajemy.
		if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-Ajazz") == "" {
			http.Error(w, lang.T("brak nagłówka"), http.StatusForbidden)
			return
		}
		pub.ServeHTTP(w, r)
	})
}

func (s *Server) private(m *http.ServeMux) {
	get := func(p string, h api) { m.HandleFunc("GET "+p, s.json(h)) }
	post := func(p string, h api) { m.HandleFunc("POST "+p, s.json(h)) }

	m.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1})
		s.json(func(*http.Request) (any, error) { return nil, nil })(w, r)
	})
	get("/api/state", func(r *http.Request) (any, error) {
		e, err := s.screen(r)
		if err != nil {
			return nil, err
		}
		return map[string]any{"view": e.View(), "entities": e.Entities(), "modules": s.Modules.States(), "cardFailed": s.Card != nil && s.Card.Broken()}, nil
	})
	get("/api/config", func(r *http.Request) (any, error) {
		c := s.Cfg.Get()
		p, ok := c.Of(r.URL.Query().Get("screen"))
		if !ok {
			return nil, errScreen
		}
		icons := make([]string, 0, len(render.Icons))
		for n := range render.Icons {
			icons = append(icons, n)
		}
		p.Layout.Scenes = c.Scenes
		return map[string]any{"layout": p.Layout, "panel": p.Panel, "shape": p.Shape, "screens": s.screens(&c), "home": s.Home.Info(), "updates": c.Updates, "icons": icons, "custom": render.Custom.List(), "themes": render.ThemeList(), "lang": lang.Get(), "version": s.Version, "source": "https://github.com/" + update.Repo}, nil
	})
	m.HandleFunc("GET /api/events", s.events)
	m.HandleFunc("PUT /api/layout", s.json(func(r *http.Request) (any, error) {
		var l config.Layout
		if err := body(r, &l); err != nil {
			return nil, err
		}
		id := r.URL.Query().Get("screen")
		if err := s.Cfg.Update(func(c *config.Config) error {
			p, ok := c.Of(id)
			if !ok {
				return errScreen
			}
			for _, x := range l.Pages {
				if len(x.Keys) > p.Shape.Keys() {
					return errors.New(lang.T("ekran ma teraz inną liczbę klawiszy, odśwież stronę"))
				}
			}
			c.Scenes = l.Scenes // są wspólne
			if p.Screen != nil {
				l.Scenes = nil
			}
			*p.Layout = l
			return nil
		}); err != nil {
			return nil, err
		}
		s.Engine.Reload()
		c := s.Cfg.Get()
		p, _ := c.Of(id)
		if p.Layout == nil {
			return nil, errScreen
		}
		p.Layout.Scenes = c.Scenes
		return map[string]any{"layout": p.Layout}, nil
	}))
	get("/api/rules", func(*http.Request) (any, error) {
		rules := s.Cfg.Get().Rules
		if rules == nil {
			rules = []config.Rule{}
		}
		return map[string]any{"rules": rules, "info": s.Engine.Rules()}, nil
	})
	m.HandleFunc("PUT /api/rules", s.json(func(r *http.Request) (any, error) {
		var v []config.Rule
		if err := body(r, &v); err != nil {
			return nil, err
		}
		if s.Home.Joined() {
			return nil, errors.New(lang.T("reguły działają na panelu głównym"))
		}
		if err := s.Cfg.Update(func(c *config.Config) error { c.Rules = v; return nil }); err != nil {
			return nil, err
		}
		s.Engine.Reload()
		return map[string]any{"rules": s.Cfg.Get().Rules, "info": s.Engine.Rules()}, nil
	}))
	post("/api/rules/try", func(r *http.Request) (any, error) {
		var v config.Rule
		if err := body(r, &v); err != nil {
			return nil, err
		}
		v.Night, v.Again = true, 0
		return nil, s.Engine.RunRule(v)
	})
	post("/api/hush", func(*http.Request) (any, error) { s.Engine.Silence(); return nil, nil })
	m.HandleFunc("PUT /api/panel", s.json(func(r *http.Request) (any, error) {
		// Przychodzą tylko zmienione pola, bo jasność mogło w międzyczasie zmienić pokrętło.
		var raw json.RawMessage
		if err := body(r, &raw); err != nil {
			return nil, err
		}
		var sent struct {
			Brightness, BrightnessNight, NightFrom, NightTo *int
		}
		_ = json.Unmarshal(raw, &sent)
		e, err := s.screen(r)
		if err != nil {
			return nil, err
		}
		cfg := s.Cfg.Get()
		at, ok := cfg.Of(e.ID)
		if !ok {
			return nil, errScreen
		}
		p := *at.Panel
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, errors.New(lang.T("niedozwolona wartość"))
		}
		if p.Brightness < 0 || p.Brightness > 100 || p.BrightDark < 0 || p.BrightDark > 100 || p.SleepMin < 0 || p.SaverMin < 0 || p.SaverDay < 1 || p.SaverDay > 100 || p.SaverNight < 1 || p.SaverNight > 100 ||
			p.ViewSec < -1 || p.ViewSec > 3600 || p.ViewWait < 0 || p.ViewWait > 3600 || p.NightFrom < 0 || p.NightFrom > 23 || p.NightTo < 0 || p.NightTo > 23 || p.ImageSize != 0 && (p.ImageSize < 32 || p.ImageSize > 128) ||
			p.IconSize != 0 && (p.IconSize < 40 || p.IconSize > 80) || !(config.Fit{p.ShiftX, p.ShiftY}).OK() || slices.ContainsFunc(p.KeyFit[:], func(f config.Fit) bool { return !f.OK() }) || p.Fill != "" && p.Fill != config.FillTiles && p.Fill != config.FillOld {
			return nil, errors.New(lang.T("niedozwolona wartość"))
		}
		if p.Rotate != nil && *p.Rotate%90 != 0 {
			return nil, errors.New(lang.T("niedozwolony obrót"))
		}
		if !config.CodeOK(p.LockCode) {
			return nil, errors.New(lang.T("kod to cztery cyfry od 1 do 6"))
		}
		if !render.ThemeOK(p.Theme) {
			return nil, errors.New(lang.T("nie ma takiego motywu"))
		}
		if sent.Brightness != nil {
			e.ForgetBrightness(false)
		}
		if sent.BrightnessNight != nil {
			e.ForgetBrightness(true)
		}
		if err := s.Cfg.Update(func(c *config.Config) error {
			at, ok := c.Of(e.ID)
			if !ok {
				return errScreen
			}
			if sent.Brightness == nil {
				p.Brightness = at.Panel.Brightness
			}
			if sent.BrightnessNight == nil {
				p.BrightDark = at.Panel.BrightDark
			}
			p.OwnLogo = at.Panel.OwnLogo
			*at.Panel = p
			if sent.NightFrom != nil { // noc jest wspólna dla wszystkich ekranów
				c.Panel.NightFrom = p.NightFrom
			}
			if sent.NightTo != nil {
				c.Panel.NightTo = p.NightTo
			}
			return nil
		}); err != nil {
			return nil, err
		}
		s.Engine.Reload()
		return nil, nil
	}))
	m.HandleFunc("PUT /api/name", s.json(func(r *http.Request) (any, error) {
		var q struct{ Entity, Name string }
		if err := body(r, &q); err != nil {
			return nil, err
		}
		q.Name = strings.TrimSpace(q.Name)
		if q.Entity == "" || len([]rune(q.Name)) > 60 {
			return nil, errors.New(lang.T("nazwa może mieć najwyżej 60 znaków"))
		}
		err := s.Cfg.Update(func(c *config.Config) error {
			if c.Names == nil {
				c.Names = map[string]string{}
			}
			c.Names[q.Entity] = q.Name
			if q.Name == "" { // wraca nazwa z modułu
				delete(c.Names, q.Entity)
			}
			return nil
		})
		s.Engine.Reload()
		return nil, err
	}))
	post("/api/icons", func(r *http.Request) (any, error) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err != nil {
			return nil, err
		}
		name, err := render.Custom.Add(b)
		return map[string]any{"name": name, "custom": render.Custom.List()}, err
	})
	m.HandleFunc("DELETE /api/icons/{name}", s.json(func(r *http.Request) (any, error) {
		if err := render.Custom.Remove(r.PathValue("name")); err != nil {
			return nil, err
		}
		s.Engine.Reload()
		return map[string]any{"custom": render.Custom.List()}, nil
	}))
	m.HandleFunc("PUT /api/updates", s.json(func(r *http.Request) (any, error) {
		u := s.Cfg.Get().Updates
		if err := body(r, &u); err != nil {
			return nil, err
		}
		if u.Hour < 0 || u.Hour > 23 {
			return nil, errors.New(lang.T("nie ma takiej godziny"))
		}
		return nil, s.Cfg.Update(func(c *config.Config) error { u.Skip = c.Updates.Skip; c.Updates = u; return nil })
	}))
	post("/api/do", func(r *http.Request) (any, error) {
		var a config.Action
		if err := body(r, &a); err != nil {
			return nil, err
		}
		e, err := s.screen(r)
		if err != nil {
			return nil, err
		}
		return nil, e.Do(a)
	})
	post("/api/calibrate", func(r *http.Request) (any, error) {
		var q struct {
			Do              string
			Key, X, Y, W, H int
		}
		if err := body(r, &q); err != nil {
			return nil, err
		}
		e, err := s.screen(r)
		if err != nil {
			return nil, err
		}
		return nil, e.Calibrate(q.Do, q.Key, config.Fit{q.X, q.Y, q.W, q.H})
	})
	m.HandleFunc("GET /api/logo", func(w http.ResponseWriter, r *http.Request) { // własny obraz startowy ekranu na GPIO
		b, err := os.ReadFile(s.Screens.File)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	})
	post("/api/logo", func(r *http.Request) (any, error) {
		e, err := s.screen(r)
		if err != nil {
			return nil, err
		}
		cfg := s.Cfg.Get()
		at, ok := cfg.Of(e.ID)
		if !ok {
			return nil, errScreen
		}
		name := r.URL.Query().Get("name")
		if name == "ajazz" && !at.Panel.OwnLogo {
			return nil, errors.New(lang.T("ten panel ma nadal swoje logo"))
		}
		picture, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err != nil {
			return nil, err
		}
		if at.Screen != nil && at.Screen.Kind == config.GPIO { // tu obraz pokazuje system, a nie sam ekran
			if name == "klikaros" {
				return nil, s.Screens.SetLogo(e.ID, nil)
			} else if len(picture) == 0 {
				return nil, errors.New(lang.T("to nie jest obrazek PNG"))
			}
			return nil, s.Screens.SetLogo(e.ID, picture)
		}
		end, err := s.beginLogo()
		if err != nil {
			return nil, err
		}
		defer end()
		if name != "" {
			if picture, err = panel.LogoPNG(name); err != nil {
				return nil, err
			}
		}
		err = e.SetLogo(picture)
		if err == nil || errors.Is(err, panel.ErrNoReply) { // po niepotwierdzonym zapisie w panelu może być już nowe logo
			if err := s.Cfg.Update(func(c *config.Config) error {
				if at, ok := c.Of(e.ID); ok {
					at.Panel.OwnLogo = name != "ajazz" || err != nil
				}
				return nil
			}); err != nil {
				log.Print(err)
			}
		}
		return nil, err
	})
	post("/api/input", func(r *http.Request) (any, error) {
		var q struct {
			Kind  string
			Index int
			Delta int
		}
		if err := body(r, &q); err != nil {
			return nil, err
		}
		k, ok := map[string]panel.Kind{"key": panel.Key, "round": panel.Round, "knob": panel.Knob, "turn": panel.Turn, "swipe": panel.Swipe}[q.Kind]
		e, err := s.screen(r)
		if err != nil {
			return nil, err
		}
		if !ok || q.Index < 0 || q.Index >= 3 && (k != panel.Key || q.Index >= len(e.View().Looks)) {
			return nil, errors.New(lang.T("nie ma takiego elementu"))
		}
		e.Input(panel.Event{Kind: k, Index: q.Index, Down: true, Delta: min(max(q.Delta, -1), 1)})
		if k != panel.Turn && k != panel.Swipe {
			e.Input(panel.Event{Kind: k, Index: q.Index}) // puszczenie
		}
		return nil, nil
	})
	// Podgląd rysuje ten sam kod co panel, więc wygląd zgadza się co do piksela.
	m.HandleFunc("GET /api/key.png", func(w http.ResponseWriter, r *http.Request) {
		var l render.Look
		q := r.URL.Query()
		if v := q.Get("look"); v != "" {
			if json.Unmarshal([]byte(v), &l) != nil {
				http.Error(w, lang.T("zły opis"), 400)
				return
			}
		} else {
			var k config.Key
			if json.Unmarshal([]byte(q.Get("key")), &k) != nil {
				http.Error(w, lang.T("zły opis"), 400)
				return
			}
			e, err := s.screen(r)
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			l = e.Resolve(&k, q.Get("state"))
		}
		n, _ := strconv.Atoi(q.Get("size"))
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		_ = enc.Encode(w, render.Key(l, min(max(n, 32), 256)))
	})

	// Gotowe widoki: lista i obrazki do galerii. Bez numeru klawisza rysuje się cały panel.
	get("/api/views", func(r *http.Request) (any, error) {
		e, err := s.screen(r)
		if err != nil {
			return nil, err
		}
		return e.Views(), nil
	})
	m.HandleFunc("GET /api/view.png", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		num := func(k string, d int) int {
			if n, err := strconv.Atoi(q.Get(k)); err == nil {
				return n
			}
			return d
		}
		e, err := s.screen(r)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		l, shape, ok := e.ViewLooks(q.Get("id"), num("sub", 0))
		if !ok {
			http.NotFound(w, r)
			return
		}
		n, key := min(max(num("size", 0), 32), 256), num("key", -1)
		var im image.Image
		if key >= 0 && key < len(l) {
			im = render.Key(l[key], n)
		} else {
			im = render.Sheet(l[:shape.Main()], shape.Cols, min(n, 96))
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=60")
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		_ = enc.Encode(w, im)
	})

	// Kod QR, który moduł każe zeskanować telefonem.
	m.HandleFunc("GET /api/qr.png", func(w http.ResponseWriter, r *http.Request) {
		c, err := qr.Encode(r.URL.Query().Get("text"), qr.M)
		if err != nil {
			http.Error(w, lang.T("za długi tekst"), 400)
			return
		}
		c.Scale = 6
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(c.PNG())
	})

	s.more(get, post, m)
	get("/api/modules", func(*http.Request) (any, error) { return s.moduleList(), nil })
	post("/api/modules/{id}", func(r *http.Request) (any, error) {
		var v map[string]any
		if err := body(r, &v); err != nil {
			return nil, err
		}
		return nil, s.Modules.Configure(r.PathValue("id"), v)
	})
	post("/api/modules/{id}/enable", func(r *http.Request) (any, error) {
		var v struct{ On bool }
		if err := body(r, &v); err != nil {
			return nil, err
		}
		return nil, s.Modules.Enable(r.PathValue("id"), v.On)
	})
	post("/api/modules/{id}/setup/{step}", func(r *http.Request) (any, error) {
		var v map[string]any
		if err := body(r, &v); err != nil {
			return nil, err
		}
		if v != nil { // moduł może zapamiętać telefon, z którego ktoś go ustawia
			if a, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
				v["@ip"] = a.Addr().Unmap().String()
			}
		}
		return s.Modules.Setup(r.PathValue("id"), r.PathValue("step"), v)
	})
	post("/api/modules/{id}/suggest", func(r *http.Request) (any, error) {
		var v struct {
			Field, Text string
			Form        any
		}
		if err := body(r, &v); err != nil {
			return nil, err
		}
		return s.Modules.Suggest(r.Context(), r.PathValue("id"), v.Field, v.Text, v.Form)
	})
	m.HandleFunc("DELETE /api/modules/{id}", s.json(func(r *http.Request) (any, error) {
		return nil, s.Modules.Remove(r.PathValue("id"))
	}))
	get("/api/store", func(r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		return s.Client.Store(ctx)
	})
	post("/api/store/{id}", func(r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		return nil, s.install(ctx, r.PathValue("id"))
	})

	get("/api/system", func(*http.Request) (any, error) {
		v := map[string]any{"update": s.updateState(), "hostname": s.Home.Host(), "home": s.Home.Info()}
		if s.Net != nil {
			v["net"] = s.Net.Status()
			if s.Engine.USB() == "" { // hasła własnej sieci może nie być widać na ekranie
				v["setupNet"], v["setupPass"] = netcfg.APName, s.CardPass
			}
		}
		return v, nil
	})
	get("/api/stats", func(*http.Request) (any, error) {
		if s.Stats == nil {
			return stats.View{}, nil
		}
		return s.Stats.View(), nil
	})
	post("/api/wifi/scan", func(r *http.Request) (any, error) {
		if s.Net == nil {
			return nil, errors.New(lang.T("ustawienia Wi-Fi działają tylko na Raspberry Pi"))
		}
		s.Net.Rescan(r.Context())
		return s.Net.Status().Networks, nil
	})
	post("/api/update/check", func(r *http.Request) (any, error) { s.check(r.Context()); return s.updateState(), nil })
	post("/api/update/install", func(*http.Request) (any, error) { return nil, s.startUpdate(false) })
	post("/api/update/previous", func(*http.Request) (any, error) {
		if err := s.Boot.CanTry(); err != nil {
			return nil, err
		}
		stay, err := s.leave()
		if err != nil {
			return nil, err
		}
		time.AfterFunc(time.Second, func() { // przeglądarka musi zdążyć dostać odpowiedź
			if err := s.Cfg.Update(func(c *config.Config) error { c.Updates.Skip = s.Version; return nil }); err != nil {
				log.Printf(lang.T("poprzednia wersja: %v"), err)
			}
			s.Prepare()
			if err := s.Boot.Try(); err != nil {
				stay()
				log.Printf(lang.T("poprzednia wersja: %v"), err)
				s.mu.Lock()
				s.upd.Error = err.Error()
				s.mu.Unlock()
			}
		})
		return nil, nil
	})
	post("/api/restart", func(*http.Request) (any, error) { return s.restartAfter(func() error { return nil }) })
	m.HandleFunc("GET /api/log", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.URL.Query().Has("file") {
			w.Header().Set("Content-Disposition", `attachment; filename="klikaros-log.txt"`)
		}
		_, _ = io.WriteString(w, s.Log())
	})
	m.HandleFunc("GET /api/backup", func(w http.ResponseWriter, _ *http.Request) {
		b, err := s.Backup.Export()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="ajazz-kopia.json"`)
		_, _ = w.Write(b)
	})
	post("/api/restore", func(r *http.Request) (any, error) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if err != nil {
			return nil, err
		}
		stay, err := s.leave()
		if err != nil {
			return nil, err
		}
		stopped, err := s.Backup.Import(b)
		if stopped { // moduły już nie działają, więc restart jest potrzebny także po błędzie
			time.AfterFunc(time.Second, s.Restart)
		} else {
			stay()
		}
		return nil, err
	})
	post("/api/newpassword", func(r *http.Request) (any, error) {
		var q struct{ Old, New string }
		if err := body(r, &q); err != nil {
			return nil, err
		}
		if err := s.guard.try(func() bool { return checkPassword(s.password(), q.Old) }); err != nil {
			return nil, err
		}
		_, err := s.setPassword(q.New, "")
		return nil, err
	})
}

var errScreen error = lang.Err("nie ma takiego ekranu")

// screen zwraca ekran, którego dotyczy zapytanie; bez parametru chodzi o ten z góry ustawień.
func (s *Server) screen(r *http.Request) (*core.Engine, error) {
	if e := s.Engine.Screen(r.URL.Query().Get("screen")); e != nil {
		return e, nil
	}
	return nil, errScreen
}

// SetLang zmienia język systemu i uruchamia od nowa moduły, bo nazwy urządzeń i napisy pochodzą z nich.
func (s *Server) SetLang(code string) error {
	if !lang.OK(code) {
		return errors.New(lang.T("niedozwolona wartość"))
	}
	if code == lang.Get() {
		return nil
	}
	if err := s.Cfg.Update(func(c *config.Config) error {
		if c.Password != "" { // wcześniej nikt jeszcze niczego nie przypisał
			s.Modules.KeepDefaults(c)
		}
		c.Translate(code)
		return nil
	}); err != nil {
		return err
	}
	lang.Set(code)
	s.Engine.Reload()
	s.mu.Lock()
	if s.rel != nil {
		s.upd.Notes = s.rel.NotesSince(s.Version)
	}
	s.mu.Unlock()
	s.Modules.Relaunch()
	return nil
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	f, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, lang.T("brak obsługi"), 500)
		return
	}
	ch, stop := s.Engine.Subscribe()
	defer stop()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, "retry: 2000\ndata: 1\n\n")
	f.Flush()
	beat := time.NewTicker(20 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			fmt.Fprint(w, ": \n\n")
		case <-ch:
			fmt.Fprint(w, "data: 1\n\n")
			f.Flush()
			time.Sleep(150 * time.Millisecond) // łączy serie zmian w jedną
			continue
		}
		f.Flush()
	}
}

func (s *Server) updateState() UpdateState {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.upd
	u.Running, u.Previous, u.Trial, u.Failed = s.Version, s.Boot.Previous(), s.Boot.Trial(), s.Failed
	return u
}

func (s *Server) check(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rel, err := s.Client.Latest(ctx)
	s.mu.Lock()
	s.upd.Checked, s.upd.Error, s.upd.Latest, s.upd.Notes, s.rel = true, "", "", "", nil
	if err != nil {
		s.upd.Error = err.Error()
	} else if modules.Newer(rel.Version, s.Version) {
		s.upd.Latest, s.upd.Notes, s.rel = rel.Version, rel.NotesSince(s.Version), rel
	}
	s.mu.Unlock()
}

// updateModules pobiera nowsze wersje zainstalowanych modułów. Kłopot z jednym nie zatrzymuje pozostałych, a gdy ktoś zacznie
// używać panelu, reszta czeka na następny raz.
func (s *Server) updateModules(ctx context.Context) error {
	if s.Modules.Remote != nil { // moduły działają na panelu głównym
		return nil
	}
	items, err := s.Client.Store(ctx)
	if err != nil {
		return err
	}
	have := s.Modules.Versions()
	var bad []error
	for _, it := range items {
		v, ok := have[it.ID]
		if !ok || !modules.Newer(it.Version, v) || it.API > modules.APIVersion || s.faulty[it.ID] == it.Version {
			continue
		}
		b, err := s.Client.Module(ctx, it)
		if err != nil {
			bad = append(bad, fmt.Errorf("%s: %w", it.ID, err))
			continue
		}
		done, err := s.Modules.Upgrade(b, s.modulesDue)
		switch {
		case err != nil:
			bad = append(bad, fmt.Errorf("%s: %w", it.ID, err))
			if !errors.As(err, new(modules.FaultyError)) {
				continue
			}
			if s.faulty == nil {
				s.faulty = map[string]string{}
			}
			s.faulty[it.ID] = it.Version // bez kolejnych prób, bo każda wyłącza na chwilę działającą wersję
		case done:
			log.Printf(lang.T("moduł %s zaktualizowany do %s"), it.ID, it.Version)
		case !s.modulesDue():
			return errors.Join(append(bad, errors.New(lang.T("ktoś używa panelu, więc nowa wersja poczeka")))...)
		}
	}
	return errors.Join(bad...)
}

func (s *Server) install(ctx context.Context, id string) error {
	items, err := s.Client.Store(ctx)
	if err != nil {
		return err
	}
	for _, it := range items {
		if it.ID == id {
			b, err := s.Client.Module(ctx, it)
			if err != nil {
				return err
			}
			return s.Modules.Install(b)
		}
	}
	return errors.New(lang.T("nie ma takiego modułu w sklepie"))
}

// AutoModules aktualizuje moduły po uruchomieniu panelu, czyli także po aktualizacji systemu, a potem raz na dobę.
func (s *Server) AutoModules(ctx context.Context) {
	start := time.Now()
	next := start.Add(2 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
		if time.Now().Before(next) || !s.modulesDue() {
			continue
		}
		c, cancel := context.WithTimeout(ctx, 10*time.Minute)
		err := s.updateModules(c)
		cancel()
		if err != nil {
			log.Printf(lang.T("aktualizacja modułów: %v"), err)
		}
		next = time.Now().Add(modulesWait(time.Since(start), err))
	}
}

var modulesIdle = time.Minute

// modulesDue: nowa wersja uruchamia moduł od nowa, więc nie wtedy, gdy ktoś go ustawia, używa panelu albo coś odlicza.
func (s *Server) modulesDue() bool {
	if at := s.busyAt.Load(); at != nil && time.Since(*at) < 10*modulesIdle {
		return false
	}
	return s.Cfg.Get().Updates.Modules && !s.Boot.Trial() && s.updateState().Stage == "" && s.Engine.Idle(modulesIdle) && s.Home.Idle(modulesIdle)
}

// modulesWait mówi, kiedy zajrzeć do sklepu znowu. Moduły pojawiają się w nim trochę później niż wydanie systemu, więc przez
// pierwsze godziny po uruchomieniu częściej.
func modulesWait(up time.Duration, err error) time.Duration {
	if err != nil || up < 3*time.Hour {
		return 30 * time.Minute
	}
	return 24 * time.Hour
}

// AutoUpdate raz na dobę o wybranej godzinie szuka nowej wersji systemu i ją instaluje, jeśli użytkownik to włączył.
func (s *Server) AutoUpdate(ctx context.Context) {
	last := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
		if now := time.Now(); now.Sub(last) >= autoRetry && s.autoDue(now) {
			last = now
			s.autoUpdate(ctx)
		}
	}
}

const autoRetry = 20 * time.Minute // tyle czeka następna próba w tej samej godzinie, gdy nie ma sieci albo ktoś używa panelu

var autoIdle = 10 * time.Minute // tyle panel musi być nieużywany

func (s *Server) autoDue(now time.Time) bool {
	c := s.Cfg.Get()
	u := c.Updates
	if l, err := time.LoadLocation(c.TimeZone); err == nil {
		now = now.In(l)
	}
	return u.Auto && now.Year() > 2024 && now.Hour() == u.Hour && s.hold() == nil && s.Engine.Idle(autoIdle) // bez sieci zegar stoi w 1970 roku
}

func (s *Server) autoUpdate(ctx context.Context) {
	s.check(ctx)
	st := s.updateState()
	switch {
	case st.Error != "":
		log.Printf(lang.T("automatyczna aktualizacja: %s"), st.Error)
	case st.Latest == "":
	case st.Latest == s.Failed, st.Latest == s.Cfg.Get().Updates.Skip:
		log.Printf(lang.T("automatyczna aktualizacja: pomijam wersję %s, bo panel się z niej wycofał"), st.Latest)
	default:
		log.Printf(lang.T("automatyczna aktualizacja do wersji %s"), st.Latest)
		if err := s.startUpdate(true); err != nil {
			log.Printf(lang.T("automatyczna aktualizacja: %v"), err)
		}
	}
}

// startUpdate pobiera nową wersję i uruchamia ją próbnie. Automatyczna nie zajmuje ekranów, więc nie świeci w nocy.
func (s *Server) startUpdate(auto bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.upd.Stage != "" {
		return errors.New(lang.T("aktualizacja już trwa"))
	}
	if s.rel == nil {
		return errors.New(lang.T("nie ma nowszej wersji"))
	}
	rel := s.rel
	s.upd.Stage, s.upd.Percent, s.upd.Error = "download", 0, ""
	go func() {
		show := func(p int) {
			s.mu.Lock()
			s.upd.Percent = p
			s.mu.Unlock()
			if auto {
				return
			}
			l := core.Looks{{State: "info", Icon: "download", Label: lang.T("Nowa wersja")}, {State: "info", Big: strconv.Itoa(p) + "%", Label: rel.Version}, {State: "empty"}}
			for i := range 3 {
				l[3+i] = render.Look{State: "empty", Bar: &render.Bar{Fill: float64(p)/100*3 - float64(i)}}
			}
			s.Takeover("aktualizacja", &l)
		}
		show(0)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		err := s.Boot.Install(ctx, s.Client, rel, func(done, total int64) { show(int(done * 100 / total)) })
		if err == nil && auto && !s.Engine.Idle(autoIdle) {
			err = errors.New(lang.T("ktoś używa panelu, więc nowa wersja poczeka"))
		}
		if err == nil {
			err = s.Engine.LogoBusy()
		}
		if err == nil {
			s.mu.Lock()
			s.upd.Stage = "reboot"
			s.mu.Unlock()
			if !auto {
				s.Takeover("aktualizacja", &core.Looks{{State: "nav", Icon: "power", Label: "Restart"}, {State: "empty"}, {State: "empty"}, {State: "empty"}, {State: "empty"}, {State: "empty"}})
			}
			time.Sleep(1500 * time.Millisecond)
			s.Prepare()
			err = s.Boot.Try()
		}
		if err != nil {
			log.Printf(lang.T("aktualizacja: %v"), err)
			s.mu.Lock()
			s.upd.Stage, s.upd.Error = "", err.Error()
			s.mu.Unlock()
			s.Takeover("aktualizacja", nil)
		}
	}()
	return nil
}
