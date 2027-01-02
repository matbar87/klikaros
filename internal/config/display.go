package config

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/matbar87/klikaros/internal/lang"
)

// Display opisuje ekran na GPIO, którego nie ma na liście modeli. Użytkownik wgrywa taki opis z pliku, a format jest
// w docs/pl/EKRANY.md. To same dane: piny, wielkość i polecenia startowe.
type Display struct {
	Format    int      `json:"klikarosScreen"`
	Name      string   `json:"name"`
	Width     int      `json:"width"` // obraz leżący
	Height    int      `json:"height"`
	Speed     float64  `json:"speed"`               // zegar SPI w MHz
	Mode      int      `json:"mode,omitempty"`      // tryb SPI
	Registers int      `json:"registers,omitempty"` // 8 albo 16 bitów
	Swap      bool     `json:"swap,omitempty"`      // czerwony zamieniony z niebieskim względem ekranów z listy
	Mirror    bool     `json:"mirror,omitempty"`    // sterownik liczy kolumny z drugiej strony, jak ST7789
	Pins      Pins     `json:"pins"`
	Init      []string `json:"init"` // „C0 23 10” to polecenie z danymi, a „wait 120” czeka tyle milisekund
}

// Pins to numery GPIO; zero oznacza brak.
type Pins struct {
	DC        int   `json:"dc"`
	Reset     int   `json:"reset,omitempty"`
	Touch     int   `json:"touch"`
	Backlight int   `json:"backlight,omitempty"`
	Buttons   []int `json:"buttons,omitempty"`
}

// All wymienia używane wyprowadzenia.
func (p Pins) All() []int {
	return slices.DeleteFunc(append([]int{p.DC, p.Reset, p.Touch, p.Backlight}, p.Buttons...), func(n int) bool { return n == 0 })
}

// Step to polecenie startowe, po którym trzeba chwilę poczekać.
type Step struct {
	Cmd  byte
	Data []byte
	Wait time.Duration
}

// Validate sprawdza opis, zanim cokolwiek trafi na wyprowadzenia.
func (d *Display) Validate() error {
	d.Name = strings.TrimSpace(d.Name)
	switch {
	case d.Format != 1:
		return errors.New(lang.T("opis ekranu jest dla innej wersji systemu"))
	case d.Name == "" || len([]rune(d.Name)) > 40:
		return errors.New(lang.T("ekran musi mieć nazwę, najwyżej 40 znaków"))
	case d.Width < 320 || d.Width > 800 || d.Height < 240 || d.Height > 480 || d.Width < d.Height:
		return errors.New(lang.T("opis ekranu: obraz musi mieć od 320 × 240 do 800 × 480 punktów i leżeć"))
	case !(d.Speed >= 1 && d.Speed <= 64):
		return errors.New(lang.T("opis ekranu: prędkość SPI musi być od 1 do 64 MHz"))
	case d.Registers != 0 && d.Registers != 8 && d.Registers != 16:
		return errors.New(lang.T("opis ekranu: rejestry mają 8 albo 16 bitów"))
	case d.Mode < 0 || d.Mode > 3:
		return errors.New(lang.T("opis ekranu: tryb SPI musi być od 0 do 3"))
	case d.Pins.DC == 0 || d.Pins.Touch == 0 || len(d.Pins.Buttons) > Rounds || slices.Contains(d.Pins.Buttons, 0):
		return errors.New(lang.T("opis ekranu: podaj piny „dc” i „touch”, a przyciski najwyżej trzy"))
	}
	seen := map[int]bool{}
	for _, n := range d.Pins.All() {
		if n < 2 || n > 27 {
			return fmt.Errorf(lang.T("opis ekranu: na złączu nie ma GPIO %d"), n)
		}
		if n >= 7 && n <= 11 {
			return fmt.Errorf(lang.T("opis ekranu: GPIO %d należy do SPI"), n)
		}
		if seen[n] {
			return fmt.Errorf(lang.T("opis ekranu: GPIO %d występuje dwa razy"), n)
		}
		seen[n] = true
	}
	_, err := d.Steps()
	return err
}

const maxSteps = 200

// Steps zamienia polecenia startowe z opisu na bajty. Kierunek obrazu (36) i włączenie (29) dokłada sterownik,
// więc tutaj się je pomija, a wyjście ze snu (11) jest zawsze i z przerwą, której wymagają te układy.
func (d *Display) Steps() ([]Step, error) {
	if len(d.Init) == 0 || len(d.Init) > maxSteps {
		return nil, fmt.Errorf(lang.T("opis ekranu: poleceń startowych musi być od 1 do %d"), maxSteps)
	}
	var out []Step
	total, awake := time.Duration(0), -1
	for _, line := range d.Init {
		bad := fmt.Errorf(lang.T("opis ekranu: niezrozumiałe polecenie %q"), line)
		f := strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
		if len(f) == 0 || len(f) > 64 {
			return nil, bad
		}
		if f[0] == "wait" {
			if len(f) != 2 {
				return nil, bad
			}
			n, err := strconv.Atoi(f[1])
			if err != nil || n < 0 || n > 2000 {
				return nil, bad
			}
			t := time.Duration(n) * time.Millisecond
			if total += t; total > 5*time.Second {
				return nil, errors.New(lang.T("opis ekranu: przerwy trwają razem ponad 5 sekund"))
			}
			if len(out) > 0 {
				out[len(out)-1].Wait += t
			}
			continue
		}
		b := make([]byte, len(f))
		for i, x := range f {
			n, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(x), "0x"), 16, 8)
			if err != nil {
				return nil, bad
			}
			b[i] = byte(n)
		}
		switch b[0] {
		case 0x29, 0x2A, 0x2B, 0x2C, 0x36:
			continue
		case 0x11:
			if awake < 0 {
				awake = len(out)
			}
		}
		out = append(out, Step{Cmd: b[0], Data: b[1:]})
	}
	if awake < 0 {
		awake, out = len(out), append(out, Step{Cmd: 0x11})
	}
	out[awake].Wait = max(out[awake].Wait, 120*time.Millisecond)
	return append(out, Step{Cmd: 0x29}), nil
}
