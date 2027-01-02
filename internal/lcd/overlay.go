package lcd

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
)

// drivers to sterowniki fbtft, których nakładki da się zamienić na opis.
var drivers = map[string]struct {
	w, h   int
	mirror bool
	init   []step // gdy nakładka nie ma własnych poleceń
}{
	"ilitek,ili9340":   {320, 240, false, ili9341},
	"ilitek,ili9341":   {320, 240, false, ili9341},
	"ilitek,ili9486":   {480, 320, false, ili9486a},
	"sitronix,st7789v": {320, 240, true, nil},
	"samsung,s6d02a1":  {480, 320, true, nil},
}

const maxSpeed = 48 // MHz; nakładki podają więcej, a jądro i tak zwalnia zegar

// Parse czyta plik z opisem ekranu: nasz JSON albo nakładkę .dtbo dla Raspberry Pi OS. Nazwa pliku służy za nazwę ekranu z nakładki.
func Parse(b []byte, file string) (*config.Display, error) {
	d := &config.Display{}
	if bytes.HasPrefix(b, []byte{0xD0, 0x0D, 0xFE, 0xED}) {
		var err error
		if d, err = overlay(b); err != nil {
			return nil, err
		}
		file, _, _ = strings.Cut(file[strings.LastIndexAny(file, `/\`)+1:], ".")
		if d.Name = strings.TrimSuffix(file, "-overlay"); d.Name == "" {
			d.Name = lang.T("Ekran z pliku")
		}
		if r := []rune(d.Name); len(r) > 40 {
			d.Name = string(r[:40])
		}
	} else {
		r := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))))
		r.DisallowUnknownFields()
		if err := r.Decode(d); err != nil {
			if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
				return nil, fmt.Errorf(lang.T("opis ekranu: nieznane pole %s"), field)
			}
			return nil, errors.New(lang.T("to nie jest opis ekranu ani nakładka .dtbo"))
		}
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return d, nil
}

// node to węzeł drzewa urządzeń, bez położenia w drzewie.
type node map[string][]byte

func (n node) is(name string) bool {
	for s := range bytes.SplitSeq(n["compatible"], []byte{0}) {
		if string(s) == name {
			return true
		}
	}
	return false
}

func (n node) cells(name string) []uint32 {
	b := n[name]
	out := make([]uint32, len(b)/4)
	for i := range out {
		out[i] = binary.BigEndian.Uint32(b[4*i:])
	}
	return out
}

func (n node) cell(name string, i int) int {
	if c := n.cells(name); i < len(c) && c[i] <= math.MaxInt32 {
		return int(c[i])
	}
	return 0
}

// tree czyta skompilowane drzewo urządzeń (FDT).
func tree(b []byte) ([]node, error) {
	bad := errors.New(lang.T("plik .dtbo jest uszkodzony"))
	if len(b) < 40 {
		return nil, bad
	}
	at := func(i int) int { return int(binary.BigEndian.Uint32(b[i:])) }
	pos, text := at(8), at(12)
	if pos < 0 || text < 0 || pos > len(b) || text > len(b) {
		return nil, bad
	}
	var all []node
	var open []node
	for pos+4 <= len(b) {
		token := at(pos)
		pos += 4
		switch token {
		case 1: // początek węzła i jego nazwa
			n := bytes.IndexByte(b[pos:], 0)
			if n < 0 {
				return nil, bad
			}
			pos += (n + 4) &^ 3
			x := node{}
			all, open = append(all, x), append(open, x)
		case 2:
			if len(open) == 0 {
				return nil, bad
			}
			open = open[:len(open)-1]
		case 3:
			if pos+8 > len(b) || len(open) == 0 {
				return nil, bad
			}
			size, name := at(pos), text+at(pos+4)
			pos += 8
			if size < 0 || size > len(b)-pos || name < 0 || name >= len(b) {
				return nil, bad
			}
			end := bytes.IndexByte(b[name:], 0)
			if end < 0 {
				return nil, bad
			}
			open[len(open)-1][string(b[name:name+end])] = b[pos : pos+size]
			pos += (size + 3) &^ 3
		case 4:
		case 9:
			return all, nil
		default:
			return nil, bad
		}
	}
	return nil, bad
}

// overlay zamienia nakładkę sterownika fbtft na opis.
func overlay(b []byte) (*config.Display, error) {
	all, err := tree(b)
	if err != nil {
		return nil, err
	}
	var pen node
	for _, n := range all {
		if n.is("ti,ads7846") && n.cell("reg", 0) == 1 {
			pen = n
		}
	}
	for _, n := range all {
		for name, drv := range drivers {
			if !n.is(name) {
				continue
			}
			if n.cell("reg", 0) != 0 {
				return nil, errors.New(lang.T("ten ekran jest podłączony do innego wyprowadzenia SPI niż CE0"))
			}
			if pen == nil {
				return nil, errors.New(lang.T("dotyk tego ekranu nie jest obsługiwany, działa tylko układ XPT2046 albo ADS7846"))
			}
			d := &config.Display{Format: 1, Width: drv.w, Height: drv.h, Mirror: drv.mirror, Speed: min(float64(n.cell("spi-max-frequency", 0))/1e6, maxSpeed), Registers: 8}
			if n.cell("regwidth", 0) == 16 {
				d.Registers = 16
			}
			if _, on := n["spi-cpha"]; on {
				d.Mode |= 1
			}
			if _, on := n["spi-cpol"]; on {
				d.Mode |= 2
			}
			_, blue := n["bgr"] // jak w jądrze: liczy się samo pole, nie jego wartość
			d.Swap = !blue
			pin := func(n node, name string) int { return n.cell(name, 1) } // układ GPIO, numer, znaczniki
			d.Pins = config.Pins{DC: pin(n, "dc-gpios"), Reset: pin(n, "reset-gpios"), Touch: pen.cell("interrupts", 0)}
			if p := pin(pen, "pendown-gpio"); p > 0 {
				d.Pins.Touch = p
			}
			d.Pins.Backlight = pin(n, "led-gpios") // znacznik się nie liczy: starsze jądra go pomijały, więc w nakładkach bywa odwrotny
			if w, h := n.cell("width", 0), n.cell("height", 0); w > 0 && h > 0 {
				d.Width, d.Height = max(w, h), min(w, h) // w nakładce obraz stoi
			}
			if d.Init = sequence(n.cells("init")); d.Init == nil {
				if drv.init == nil {
					return nil, errors.New(lang.T("w tej nakładce nie ma poleceń startowych ekranu"))
				}
				for _, s := range drv.init {
					d.Init = append(d.Init, line(s.cmd, s.data))
					if s.wait > 0 {
						d.Init = append(d.Init, fmt.Sprint("wait ", s.wait.Milliseconds()))
					}
				}
			}
			return d, nil
		}
	}
	return nil, errors.New(lang.T("tego ekranu nie da się odczytać z nakładki; obsługiwane są układy ILI9340, ILI9341, ILI9486, ST7789V i S6D02A1 ze sterownikiem fbtft"))
}

func line(cmd byte, data []byte) string { return strings.TrimSpace(fmt.Sprintf("%02X % X", cmd, data)) }

// sequence zamienia pole init sterownika fbtft na zapis z opisu.
func sequence(v []uint32) []string {
	var out []string
	for i := 0; i < len(v); {
		x := v[i]
		i++
		switch x >> 24 {
		case 1:
			s := line(byte(x), nil)
			for ; i < len(v) && v[i]>>16 == 0; i++ {
				s += fmt.Sprintf(" %02X", v[i]) // większa liczba nie przejdzie sprawdzania
			}
			out = append(out, s)
		case 2:
			out = append(out, fmt.Sprint("wait ", x&0xFFFF))
		}
	}
	return out
}
