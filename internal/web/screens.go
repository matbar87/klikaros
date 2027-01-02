package web

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/home"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/lcd"
	"github.com/matbar87/klikaros/internal/modules"
)

// screenInfo opisuje ekran w konfiguratorze.
type screenInfo struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	Name     string          `json:"name"`
	Model    string          `json:"model,omitempty"`
	Own      *config.Display `json:"own,omitempty"`   // wgrany opis, zamiast modelu z listy
	Trial    bool            `json:"trial,omitempty"` // bez potwierdzenia wróci poprzedni ekran
	Grid     string          `json:"grid,omitempty"`
	Turn     int             `json:"turn"`
	Swap     bool            `json:"swap"`
	Negative bool            `json:"negative"`
	Seen     bool            `json:"seen"`
	On       bool            `json:"on"` // podłączony; ekran na GPIO tylko włączony, bo sam się nie zgłasza
	Error    string          `json:"error,omitempty"`
	Touching bool            `json:"touching,omitempty"`
	Tuned    bool            `json:"tuned"` // dotyk był ustawiany
	TouchErr string          `json:"touchError,omitempty"`
	Shape    config.Shape    `json:"shape"`
	Logo     string          `json:"logo,omitempty"` // własny obraz startowy
	W        int             `json:"w,omitempty"`    // wielkość obrazu na GPIO
	H        int             `json:"h,omitempty"`
}

// screens wymienia ekrany. Panelu AKP03E, którego nigdy nie było, nie ma na liście, gdy jest coś innego.
func (s *Server) screens(c *config.Config) []screenInfo {
	out := []screenInfo{}
	on := func(id string) bool { e := s.Engine.Screen(id); return e != nil && e.View().Panel != "" }
	if len(c.Screens) == 0 || on("") || c.Layout.Used() {
		out = append(out, screenInfo{Kind: config.AKP03, Name: "AKP03E", On: on(""), Shape: config.Main, Seen: true})
	}
	for i := range c.Screens {
		x := &c.Screens[i]
		size := lcd.Size(x)
		if x.Turn%180 != 0 {
			size.X, size.Y = size.Y, size.X
		}
		out = append(out, screenInfo{x.ID, x.Kind, x.Name, x.Model, x.Own, x.Was != nil, x.Grid, x.Turn, x.Swap, x.Negative, x.Seen || x.Kind != config.GPIO, on(x.ID),
			s.Screens.Error(x.ID), s.Screens.Touching(x.ID), x.Touch != nil, s.Screens.TouchError(x.ID), x.Shape(), x.Logo, size.X, size.Y})
	}
	return out
}

// mains to panele, do których można dołączyć.
func (s *Server) mains() []home.Panel {
	return slices.DeleteFunc(s.Home.Others(), func(p home.Panel) bool { return p.First || p.Main != "" })
}

// moduleList zwraca moduły, a w dołączonym panelu te z panelu głównego, tylko z nazwy.
func (s *Server) moduleList() any {
	if s.Modules.Remote == nil {
		return s.Modules.List()
	}
	seen := map[string]bool{}
	out := []modules.Info{}
	for _, e := range s.Engine.Entities() {
		id, _, _ := strings.Cut(e.ID, ":")
		if id != "core" && !seen[id] {
			seen[id] = true
			out = append(out, modules.Info{Manifest: modules.Manifest{ID: id, Name: s.Engine.Title(id)}, Enabled: true, OK: true, Values: map[string]any{}, Saved: map[string]bool{}})
		}
	}
	return out
}

// Accept wstawia na ekran układ skopiowany z innego, dopasowany do jego kształtu.
func (s *Server) Accept(from config.Shape, l config.Layout, screen string) error {
	none := s.Engine.View().Panel == "" // silnika nie wolno pytać w środku Update, bo sam zapisuje ustawienia
	err := s.Cfg.Update(func(c *config.Config) error {
		if screen == "" && len(c.Screens) > 0 && !c.Layout.Used() && none {
			screen = c.Screens[0].ID // panelu AKP03E tu nie ma
		}
		p, ok := c.Of(screen)
		if !ok {
			return errScreen
		}
		for _, x := range l.Scenes { // sceny dochodzą, a istniejące zostają
			if i := slices.IndexFunc(c.Scenes, func(y config.Scene) bool { return y.ID == x.ID }); i < 0 {
				c.Scenes = append(c.Scenes, x)
			}
		}
		out := l.Adapt(from, p.Shape)
		out.Scenes = nil
		if p.Screen == nil {
			out.Scenes = c.Scenes
		}
		*p.Layout = out
		return nil
	})
	s.Engine.Reload()
	return err
}

// UpdateNow sprawdza, czy jest nowa wersja, i ją instaluje. Wraca tylko z błędem albo tuż przed ponownym uruchomieniem.
func (s *Server) UpdateNow() error {
	if err := s.hold(); err != nil {
		return err
	}
	s.check(context.Background())
	if st := s.updateState(); st.Error != "" {
		return errors.New(st.Error)
	}
	if err := s.startUpdate(false); err != nil {
		return err
	}
	for {
		time.Sleep(time.Second)
		switch st := s.updateState(); st.Stage {
		case "":
			return errors.New(st.Error)
		case "reboot":
			return nil
		}
	}
}

func (s *Server) more(get, post func(string, api), m *http.ServeMux) {
	get("/api/screens", func(*http.Request) (any, error) {
		c := s.Cfg.Get()
		type model struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			W       int    `json:"w"`
			H       int    `json:"h"`
			Buttons int    `json:"buttons"`
		}
		var list []model
		for _, x := range lcd.Models {
			list = append(list, model{x.ID, x.Name, x.Size.X, x.Size.Y, len(x.Buttons)})
		}
		return map[string]any{"screens": s.screens(&c), "models": list, "grids": config.Grids}, nil
	})
	type form struct {
		Name, Model, Grid, From *string
		Turn                    *int
		Swap, Negative, Seen    *bool
		Own                     *config.Display
	}
	set := func(x *config.Screen, q form) {
		if q.Name != nil {
			x.Name = *q.Name
		}
		if q.Own != nil {
			x.Choose("", q.Own)
		} else if q.Model != nil && (*q.Model != x.Model || x.Own != nil) {
			x.Choose(*q.Model, nil)
		}
		if q.Grid != nil {
			x.Grid = *q.Grid
		}
		if q.Turn != nil {
			x.Turn = *q.Turn
		}
		if q.Swap != nil {
			x.Swap = *q.Swap
		}
		if q.Negative != nil {
			x.Negative = *q.Negative
		}
		if q.Seen != nil {
			if x.Seen = *q.Seen; x.Seen {
				x.Was = nil
			}
		}
	}
	post("/api/screens", func(r *http.Request) (any, error) {
		var q form
		if err := body(r, &q); err != nil {
			return nil, err
		}
		x := config.Screen{Kind: config.GPIO, Grid: "4x3"}
		set(&x, q)
		if strings.TrimSpace(x.Name) == "" {
			x.Name = lang.T("Ekran dotykowy")
		}
		from := ""
		if q.From != nil {
			from = *q.From
		}
		if err := s.Screens.Add(&x, from); err != nil {
			return nil, err
		}
		s.Screens.Kick()
		return map[string]string{"id": x.ID}, nil
	})
	one := func(r *http.Request, f func(c *config.Config, x *config.Screen) error) error {
		err := s.Cfg.Update(func(c *config.Config) error {
			p, ok := c.Of(r.URL.Query().Get("screen"))
			if !ok || p.Screen == nil {
				return errScreen
			}
			return f(c, p.Screen)
		})
		s.Engine.Reload()
		s.Screens.Kick()
		return err
	}
	m.HandleFunc("PUT /api/screen", s.json(func(r *http.Request) (any, error) {
		var q form
		if err := body(r, &q); err != nil {
			return nil, err
		}
		if q.Own != nil || q.Model != nil {
			s.Screens.Try(r.URL.Query().Get("screen"))
		}
		return nil, one(r, func(_ *config.Config, x *config.Screen) error {
			was := x.Shape()
			set(x, q)
			if is := x.Shape(); is != was && is.Main() > 0 && is.Main() <= 15 {
				x.Layout = x.Layout.Adapt(was, is)
			}
			return nil
		})
	}))
	m.HandleFunc("DELETE /api/screen", s.json(func(r *http.Request) (any, error) {
		if e, err := s.screen(r); err == nil && e.View().Panel != "" {
			if c := s.Cfg.Get(); slices.ContainsFunc(c.Screens, func(x config.Screen) bool { return x.ID == e.ID && x.Kind != config.GPIO }) {
				return nil, errors.New(lang.T("najpierw odłącz ten panel od USB"))
			}
		}
		return nil, one(r, func(c *config.Config, x *config.Screen) error {
			id := x.ID
			c.Screens = slices.DeleteFunc(c.Screens, func(y config.Screen) bool { return y.ID == id })
			return nil
		})
	}))
	post("/api/screens/read", func(r *http.Request) (any, error) { // czyta plik z opisem ekranu, ale jeszcze nic nie włącza
		b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			return nil, err
		}
		return lcd.Parse(b, r.URL.Query().Get("name"))
	})
	post("/api/screen/back", func(r *http.Request) (any, error) {
		return nil, one(r, func(_ *config.Config, x *config.Screen) error { x.Revert(); return nil })
	})
	post("/api/screen/touch", func(r *http.Request) (any, error) {
		return nil, s.Screens.StartTouch(r.URL.Query().Get("screen"))
	})
	post("/api/screen/copy", func(r *http.Request) (any, error) {
		var q struct {
			From string
			Main bool // z panelu głównego
		}
		if err := body(r, &q); err != nil {
			return nil, err
		}
		to := r.URL.Query().Get("screen")
		if q.Main {
			return nil, s.Home.CopyFrom(r.Context(), q.From, to)
		}
		c := s.Cfg.Get()
		p, ok := c.Of(q.From)
		if !ok {
			return nil, errScreen
		}
		return nil, s.Accept(p.Shape, *p.Layout, to)
	})

	get("/api/home", func(*http.Request) (any, error) { return s.Home.Info(), nil })
	m.HandleFunc("PUT /api/home", s.json(func(r *http.Request) (any, error) {
		var q struct{ Name string }
		if err := body(r, &q); err != nil {
			return nil, err
		}
		return nil, s.Home.SetName(q.Name)
	}))
	post("/api/home/join", func(r *http.Request) (any, error) {
		var q struct{ ID, Addr, Secret string }
		if err := body(r, &q); err != nil {
			return nil, err
		}
		if s.Home.Joined() {
			return nil, errors.New(lang.T("ten panel jest już dołączony"))
		}
		return s.restartAfter(func() error { return s.Home.Join(r.Context(), q.ID, q.Addr, strings.TrimSpace(q.Secret)) }) // moduły ruszają tylko przy starcie
	})
	post("/api/home/leave", func(*http.Request) (any, error) { return s.restartAfter(s.Home.Leave) })
	get("/api/home/layouts", func(r *http.Request) (any, error) { return s.Home.Shares(r.Context()) })
	m.HandleFunc("DELETE /api/home/members/{id}", s.json(func(r *http.Request) (any, error) { return nil, s.Home.Remove(r.PathValue("id")) }))
	post("/api/home/members/{id}/copy", func(r *http.Request) (any, error) { return nil, s.Home.CopyTo(r.PathValue("id"), "") })
	post("/api/home/update", func(r *http.Request) (any, error) {
		s.check(r.Context())
		st := s.updateState()
		switch {
		case s.Boot.Trial():
			return nil, errTrial
		case st.Error != "":
			return nil, errors.New(st.Error)
		case st.Latest == "":
			st.Latest = s.Version // dołączone mogą być starsze niż ten
		}
		log.Printf(lang.T("dom: aktualizuję panele do wersji %s"), st.Latest)
		return nil, s.Home.UpdateAll(context.Background(), st.Latest)
	})
}
