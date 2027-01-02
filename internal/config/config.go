// Package config przechowuje ustawienia użytkownika w jednym pliku JSON.
package config

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/matbar87/klikaros/internal/lang"
)

const (
	Keys   = 6 // klawisze AKP03E i zarazem tyle, ile zajmuje każdy komunikat
	Rounds = 3
	Knobs  = 3
)

// Action to jedno polecenie: „zrób Do z Entity”. Do w postaci „level:<id>” ustawia poziom na Value.
type Action struct {
	Entity string `json:"entity"`
	Do     string `json:"do"`
	Value  string `json:"value,omitempty"`
}

// Override zmienia wygląd klawisza w jednym stanie; puste pola zostają domyślne.
type Override struct {
	Icon  string  `json:"icon,omitempty"`
	Label *string `json:"label,omitempty"`
	Big   string  `json:"big,omitempty"`
	Bg    string  `json:"bg,omitempty"`
	Fg    string  `json:"fg,omitempty"`
	Tint  string  `json:"tint,omitempty"` // kolor ikony
	Full  bool    `json:"full,omitempty"` // własna ikona na cały klawisz
}

// Key to przypisanie klawisza LCD.
type Key struct {
	Entity string              `json:"entity"`
	Name   string              `json:"name,omitempty"` // używane, gdy urządzenia nie ma w sieci
	Icon   string              `json:"icon,omitempty"`
	Label  *string             `json:"label,omitempty"` // własny napis we wszystkich stanach
	Press  *Action             `json:"press,omitempty"`
	Hold   *Action             `json:"hold,omitempty"`
	Looks  map[string]Override `json:"looks,omitempty"`
}

// Control to okrągły przycisk albo pokrętło.
type Control struct {
	Name  string  `json:"name,omitempty"` // własna nazwa w konfiguratorze
	Press *Action `json:"press,omitempty"`
	Hold  *Action `json:"hold,omitempty"`
	Turn  *Turn   `json:"turn,omitempty"`
}

// Turn mówi, co zmienia obrót pokrętła. Level „@page” przełącza strony, a „@do” wykonuje Left albo Right.
type Turn struct {
	Entity string  `json:"entity"`
	Level  string  `json:"level"`
	Step   float64 `json:"step"`            // procent zakresu, a dla czasu sekundy
	Quiet  bool    `json:"quiet,omitempty"` // nie pokazuj poziomu na klawiszach
	Left   *Action `json:"left,omitempty"`
	Right  *Action `json:"right,omitempty"`
}

// Page to strona panelu. Rounds i Knobs zastępują ustawienia wspólne, gdy nie są puste.
type Page struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Parent string           `json:"parent,omitempty"` // strona, której to jest podstrona
	View   string           `json:"view,omitempty"`   // gotowy widok tego urządzenia; klawisze z Keys leżą na nim
	Still  bool             `json:"still,omitempty"`  // widok nie zmienia się sam z innymi
	Keys   []*Key           `json:"keys"`             // tyle, ile ma ekran
	Rounds [Rounds]*Control `json:"rounds"`
	Knobs  [Knobs]*Control  `json:"knobs"`
}

type Scene struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Steps []Action `json:"steps"`
}

const (
	FillTiles = "osobno" // obrazek każdego klawisza osobno; lewy i dolny brzeg zostają czarne
	FillOld   = "stary"  // jak do wersji 1.3: obrazek ImageSize w miejscu, które wybiera panel
)

type Panel struct {
	Brightness int       `json:"brightness"`
	BrightDark int       `json:"brightnessNight,omitempty"` // jasność w nocy; 0 = taka jak w dzień
	SleepMin   int       `json:"sleepMin"`                  // 0 = nigdy
	SaverMin   int       `json:"saverMin"`                  // wygaszacz po tylu minutach, 0 = nigdy
	SaverDay   int       `json:"saverDay"`                  // jasność wygaszacza w dzień i w nocy, w procentach
	SaverNight int       `json:"saverNight"`
	SaverCover bool      `json:"saverCover,omitempty"` // gdy gra muzyka, wygaszacz sam pokazuje dużą okładkę
	SaverViews bool      `json:"saverViews,omitempty"` // wygaszacz pokazuje po kolei gotowe widoki zamiast swoich klawiszy
	ViewSec    int       `json:"viewSec,omitempty"`    // co ile sekund zmienia się widok; 0 = co 20, a -1 = nie zmienia się sam
	ViewAuto   bool      `json:"viewAuto,omitempty"`   // widoki zmieniają się same także bez wygaszacza, gdy któryś jest otwarty
	ViewWait   int       `json:"viewWait,omitempty"`   // tyle sekund po dotknięciu panelu nic się samo nie zmienia; 0 = minuta
	NightFrom  int       `json:"nightFrom"`            // godziny, te same dla wszystkich ekranów; równe oznaczają, że nocy nie ma
	NightTo    int       `json:"nightTo"`
	WakeActs   bool      `json:"wakeActs"`
	LockAuto   bool      `json:"lockAuto,omitempty"` // blokuj panel, gdy włącza się wygaszacz albo gasną ekrany
	LockCode   string    `json:"lockCode,omitempty"` // numery klawiszy do odblokowania; "" = panel pokazuje je sam
	Fill       string    `json:"fill,omitempty"`     // "" = całe klawisze, FillTiles albo FillOld
	IconSize   int       `json:"iconSize,omitempty"` // bok rysunku w pikselach; 0 = na cały klawisz
	ShiftX     int       `json:"shiftX,omitempty"`   // przesunięcie wszystkich rysunków w prawo i w dół
	ShiftY     int       `json:"shiftY,omitempty"`
	KeyFit     [Keys]Fit `json:"window,omitzero"`     // z kalibracji, dla każdego klawisza osobno; keyFit i fit z 1.4.3 i 1.4.4 liczyły się od innych okienek
	ImageSize  int       `json:"imageSize,omitempty"` // wielkość obrazka przy FillOld i na innych rewizjach; 0 = dobierz
	Rotate     *int      `json:"rotate,omitempty"`
	Theme      string    `json:"theme,omitempty"`   // motyw ikon
	OwnLogo    bool      `json:"ownLogo,omitempty"` // logo startowe panelu zostało zmienione i można przywrócić logo Ajazz
}

// Turning mówi, co ile zmienia się widok (0 = wcale) i na jak długo odkłada to dotknięcie panelu.
func (p *Panel) Turning() (every, wait time.Duration) {
	return time.Duration(max(cmp.Or(p.ViewSec, 20), 0)) * time.Second, time.Duration(max(cmp.Or(p.ViewWait, 60), 0)) * time.Second
}

// CodeLen to liczba klawiszy, które odblokowują panel.
const CodeLen = 4

// CodeOK mówi, czy kod da się nacisnąć: cztery cyfry od 1 do 6 albo nic.
func CodeOK(s string) bool { return s == "" || len(s) == CodeLen && strings.Trim(s, "123456") == "" }

// MaxFit to największa poprawka klawisza w pikselach.
const MaxFit = 12

// Fit to poprawka okienka klawisza: przesunięcie w prawo i w dół oraz zmiana szerokości i wysokości.
type Fit [4]int

// Add dodaje poprawkę, pilnując zakresu, bo kopia ustawień może mieć cokolwiek.
func (f Fit) Add(d Fit) Fit {
	for i := range f {
		f[i] = min(max(min(max(f[i], -99), 99)+min(max(d[i], -99), 99), -MaxFit), MaxFit)
	}
	return f
}

// OK mówi, czy poprawka jest w dozwolonym zakresie.
func (f Fit) OK() bool { return f == f.Add(Fit{}) }

// Apply przesuwa okienko, a rozszerza je po równo na obie strony.
func (f Fit) Apply(r image.Rectangle) image.Rectangle {
	w, h := f[2]>>1, f[3]>>1
	return image.Rect(r.Min.X-w, r.Min.Y-h, r.Max.X+f[2]-w, r.Max.Y+f[3]-h).Add(image.Pt(f[0], f[1]))
}

// Fit to cała poprawka klawisza i, razem z przesunięciem wszystkich klawiszy ze starszej wersji.
func (p *Panel) Fit(i int) Fit {
	var f Fit
	if i < len(p.KeyFit) {
		f = p.KeyFit[i]
	}
	return f.Add(Fit{p.ShiftX, p.ShiftY})
}

type Module struct {
	Off      bool           `json:"off,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
}

type Updates struct {
	Check   bool   `json:"check"`
	Modules bool   `json:"modules"`
	Auto    bool   `json:"auto"` // system aktualizuje się sam o godzinie Hour
	Hour    int    `json:"hour"`
	Skip    string `json:"skip,omitempty"` // wersja, z której użytkownik się wycofał; sama już nie wróci
}

// Layout to część ustawień, którą zapisuje edytor układu.
type Layout struct {
	Pages  []Page           `json:"pages"`
	Rounds [Rounds]*Control `json:"rounds"`
	Knobs  [Knobs]*Control  `json:"knobs"`
	Scenes []Scene          `json:"scenes"`
	Saver  *Page            `json:"saver"` // klawisze wygaszacza; naciśnięcie tylko go wyłącza
}

// SaverID to identyfikator wygaszacza, żeby nie pomylił się z żadną stroną.
const SaverID = "@wygaszacz"

// DefaultSaver pokazuje datę, godzinę, minuty, pogodę, temperaturę i okładkę tego, co gra.
func DefaultSaver() *Page {
	none, out := "", lang.T("Na dworze")
	return &Page{ID: SaverID, Name: lang.T("Wygaszacz"), Keys: []*Key{
		{Entity: "core:date", Name: lang.T("Data"), Icon: "calendar"}, {Entity: "core:hour", Name: lang.T("Godzina"), Icon: "clock", Label: &none}, {Entity: "core:minute", Name: lang.T("Minuty"), Icon: "clock", Label: &none},
		{Entity: "weather:sky", Name: lang.T("Niebo teraz"), Icon: "cloud", Label: &none}, {Entity: "weather:now", Name: lang.T("Temperatura teraz"), Icon: "thermometer", Label: &out}, {Entity: "core:playing", Name: lang.T("Co teraz gra"), Icon: "note"}}}
}

type Config struct {
	Layout
	Names    map[string]string  `json:"names,omitempty"` // własne nazwy urządzeń
	Panel    Panel              `json:"panel"`
	Modules  map[string]*Module `json:"modules"`
	Updates  Updates            `json:"updates"`
	Password string             `json:"password,omitempty"` // skrót hasła
	TimeZone string             `json:"timeZone"`
	Lang     string             `json:"lang"`
	Locked   bool               `json:"locked,omitempty"` // panel jest zablokowany, także po ponownym uruchomieniu
	Screens  []Screen           `json:"screens,omitempty"`
	Home     Home               `json:"home,omitzero"` // ten panel wśród innych w domu
	Rules    []Rule             `json:"rules,omitempty"`
}

// Night mówi, czy o tej godzinie jest noc: panel i wygaszacz świecą słabiej, a sygnały milczą.
func (p *Panel) Night(hour int) bool {
	if p.NightFrom <= p.NightTo {
		return hour >= p.NightFrom && hour < p.NightTo
	}
	return hour >= p.NightFrom || hour < p.NightTo
}

// own to nazwy, które nadaje sam system. Przy zmianie języka zmieniają się, jeśli nikt ich nie poprawił.
var own = []string{"Dom", "Wygaszacz", "Zegar", "Data", "Godzina", "Minuty", "Niebo teraz", "Temperatura teraz", "Na dworze", "Co teraz gra"}

// Translate zmienia język razem z nazwami nadanymi przez system.
func (c *Config) Translate(code string) {
	old := c.Lang
	c.Lang = code
	swap := func(s *string) {
		for _, k := range own {
			if s != nil && *s == lang.In(old, k) {
				*s = lang.In(code, k)
				return
			}
		}
	}
	var pages []*Page
	add := func(l *Layout) {
		for i := range l.Pages {
			pages = append(pages, &l.Pages[i])
		}
		if l.Saver != nil {
			pages = append(pages, l.Saver)
		}
	}
	add(&c.Layout)
	for i := range c.Screens {
		add(&c.Screens[i].Layout)
	}
	for _, p := range pages {
		swap(&p.Name)
		for _, k := range p.Keys {
			if k != nil {
				swap(&k.Name)
				swap(k.Label)
			}
		}
	}
}

// NewID zwraca krótki losowy identyfikator.
func NewID() string { return strings.ToLower(rand.Text()[:8]) }

// Default to ustawienia pierwszego uruchomienia.
func Default() Config {
	return Config{
		Layout: Layout{
			Pages: []Page{{ID: "dom", Name: lang.T("Dom"), Keys: make([]*Key, Keys)}},
			Rounds: [Rounds]*Control{
				{Press: &Action{Entity: "core:nav", Do: "prev"}},
				{Press: &Action{Entity: "core:nav", Do: "home"}},
				{Press: &Action{Entity: "core:nav", Do: "next"}},
			},
			Saver: DefaultSaver(),
			Knobs: [Knobs]*Control{
				nil, nil,
				{Turn: &Turn{Entity: "core:panel", Level: "brightness", Step: 5}, Press: &Action{Entity: "core:panel", Do: "sleep"}},
			},
		},
		Panel:    Panel{Brightness: 70, SleepMin: 30, SaverMin: 1, SaverDay: 50, SaverNight: 5, NightFrom: 22, NightTo: 6},
		Modules:  map[string]*Module{},
		Updates:  Updates{Check: true, Modules: true, Hour: 3},
		TimeZone: "Europe/Warsaw",
		Lang:     lang.Get(),
	}
}

// fit dopasowuje liczbę klawiszy strony do ekranu.
func (p *Page) fit(s Shape) {
	keys := make([]*Key, s.Keys())
	copy(keys, p.Keys)
	p.Keys = keys
}

// Check sprawdza układ przed zapisem i dopasowuje go do ekranu.
func (l *Layout) Check(s Shape) error {
	if len(l.Pages) == 0 {
		return errors.New(lang.T("musi zostać co najmniej jedna strona"))
	}
	if len(l.Pages) > 50 || len(l.Scenes) > 200 {
		return errors.New(lang.T("za dużo stron lub scen"))
	}
	if l.Saver == nil {
		l.Saver = DefaultSaver().moved(Main, s)
	}
	l.Saver.fit(s)
	l.Saver.ID, l.Saver.Name = SaverID, lang.T("Wygaszacz")
	l.Saver.View, l.Saver.Still = "", false // wygaszacz bierze widoki ze stron
	seen := map[string]bool{SaverID: true}
	for i := range l.Pages {
		p := &l.Pages[i]
		p.fit(s)
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" {
			return errors.New(lang.T("strona musi mieć nazwę"))
		}
		if p.ID == "" {
			p.ID = NewID()
		}
		if len(p.View) > 200 {
			return errors.New(lang.T("niedozwolona wartość"))
		}
		if seen[p.ID] {
			return fmt.Errorf(lang.T("strona %q występuje dwa razy"), p.Name)
		}
		seen[p.ID] = true
	}
	l.nest()
	for i := range l.Scenes {
		s := &l.Scenes[i]
		s.Name = strings.TrimSpace(s.Name)
		if s.Name == "" {
			return errors.New(lang.T("scena musi mieć nazwę"))
		}
		if s.ID == "" {
			s.ID = NewID()
		}
		if seen["s"+s.ID] {
			return fmt.Errorf(lang.T("scena %q występuje dwa razy"), s.Name)
		}
		seen["s"+s.ID] = true
	}
	return nil
}

// nest ustawia podstrony zaraz za ich stroną. Podstrona nie ma własnych podstron, a bez swojej strony jest zwykłą stroną.
func (l *Layout) nest() {
	top := map[string]bool{}
	for _, p := range l.Pages {
		top[p.ID] = p.Parent == ""
	}
	out := make([]Page, 0, len(l.Pages))
	for _, p := range l.Pages {
		if top[p.Parent] {
			continue // trafi za swoją stronę
		}
		p.Parent = ""
		out = append(out, p)
		for _, s := range l.Pages {
			if s.Parent == p.ID && top[p.ID] {
				out = append(out, s)
			}
		}
	}
	l.Pages = out
}

// Store trzyma ustawienia w pamięci i zapisuje je na karcie.
type Store struct {
	mu   sync.Mutex
	path string
	cur  Config
	rev  int
}

// Open wczytuje ustawienia. Gdy plik jest uszkodzony, próbuje poprzedniej kopii.
func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "config.json")}
	var first error
	for _, p := range []string{s.path, s.path + ".bak"} {
		b, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		// Układ musi zacząć pusty: usunięte przypisania nie mogą wrócić z ustawień domyślnych.
		c := Default()
		c.Layout = Layout{}
		c.Lang = lang.PL // sprzed wersji 1.6, gdy był tylko polski
		if err == nil {
			err = json.Unmarshal(b, &c)
		}
		if err == nil {
			err = c.Validate()
		}
		if err == nil {
			if !lang.OK(c.Lang) {
				c.Lang = lang.EN
			}
			if c.Modules == nil {
				c.Modules = map[string]*Module{}
			}
			s.cur = c
			return s, first
		}
		if first == nil {
			first = fmt.Errorf("%s: %w", p, err)
		}
	}
	s.cur = Default()
	return s, first
}

func clone(c Config) Config {
	b, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	var out Config
	if err := json.Unmarshal(b, &out); err != nil {
		panic(err)
	}
	if out.Modules == nil {
		out.Modules = map[string]*Module{}
	}
	return out
}

// Get zwraca niezależną kopię ustawień.
func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.cur)
}

// Rev rośnie po każdej zmianie ustawień, więc nie trzeba ich kopiować, żeby sprawdzić, czy są te same.
func (s *Store) Rev() int { s.mu.Lock(); defer s.mu.Unlock(); return s.rev }

// Update zmienia ustawienia i zapisuje je na karcie, jeśli fn nie zwróci błędu.
func (s *Store) Update(fn func(*Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := clone(s.cur)
	if err := fn(&c); err != nil {
		return err
	}
	if err := c.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(s.path); err == nil && json.Valid(old) {
		if err := WriteFile(s.path+".bak", old); err != nil {
			return err
		}
	}
	if err := WriteFile(s.path, b); err != nil {
		return err
	}
	s.cur = c
	s.rev++
	return nil
}

// WriteFile zapisuje plik tak, żeby zanik prądu zostawił starą albo nową wersję, nigdy połowę.
func WriteFile(path string, b []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	err = errors.Join(err, f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}
