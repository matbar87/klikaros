package lcd

import (
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/matbar87/klikaros/internal/config"
)

type prop struct {
	name string
	val  []byte
}

func u32(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

// blob składa drzewo urządzeń z węzłami obok siebie.
func blob(nodes ...[]prop) []byte {
	var body, text []byte
	pad := func(b []byte) []byte {
		for len(b)%4 > 0 {
			b = append(b, 0)
		}
		return b
	}
	body = append(body, u32(1, 0)...)
	for _, n := range nodes {
		body = append(pad(append(append(body, u32(1)...), "wezel@0\x00"...)), u32(4)...)
		for _, p := range n {
			body = pad(append(append(body, u32(3, uint32(len(p.val)), uint32(len(text)))...), p.val...))
			text = append(text, p.name+"\x00"...)
		}
		body = append(body, u32(2)...)
	}
	body = append(body, u32(2, 9)...)
	head := u32(0xD00DFEED, uint32(40+len(body)+len(text)), 40, uint32(40+len(body)), 40, 17, 16, 0, uint32(len(text)), uint32(len(body)))
	return append(append(head, body...), text...)
}

func sample(extra ...prop) []byte {
	return blob(append([]prop{
		{"compatible", []byte("ilitek,ili9486\x00")}, {"reg", u32(0)}, {"spi-max-frequency", u32(115e6)}, {"regwidth", u32(16)}, {"bgr", u32(0)},
		{"reset-gpios", u32(0xFFFFFFFF, 25, 1)}, {"dc-gpios", u32(0xFFFFFFFF, 24, 0)}, {"led-gpios", u32(0xFFFFFFFF, 22, 1)},
		{"init", u32(0x10000B0, 0, 0x1000011, 0x2000000|200, 0x100003A, 0x55, 0x1000036, 0x28, 0x1000029)},
	}, extra...), []prop{{"compatible", []byte("ti,ads7846\x00")}, {"reg", u32(1)}, {"interrupts", u32(17, 2)}, {"pendown-gpio", u32(0xFFFFFFFF, 5, 1)}})
}

func TestOverlay(t *testing.T) {
	d, err := Parse(sample(), `C:\fakepath\mhs35-overlay.dtb`)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "mhs35" || d.Width != 480 || d.Height != 320 || d.Speed != 48 || d.Registers != 16 || d.Swap || d.Mirror ||
		!slices.Equal(d.Pins.All(), []int{24, 25, 5, 22}) || strings.Join(d.Init, ";") != "B0 00;11;wait 200;3A 55;36 28;29" {
		t.Errorf("%+v", d)
	}
	if d, err := Parse(sample(prop{"width", u32(320)}, prop{"height", u32(400)}), ""); err != nil || d.Width != 400 || d.Height != 320 {
		t.Errorf("wielkość z nakładki: %+v %v", d, err)
	}
	b, _ := json.Marshal(d)
	if e, err := Parse(b, ""); err != nil || e.Name != "mhs35" || len(e.Init) != len(d.Init) {
		t.Errorf("z powrotem: %+v %v", e, err)
	}
	// Ten sam układ bez własnych poleceń dostaje te ze sterownika jądra.
	if d, err := Parse(blob([]prop{{"compatible", []byte("coś\x00ilitek,ili9341\x00")}, {"spi-max-frequency", u32(16e6)}, {"dc-gpios", u32(1, 24, 0)}}, []prop{{"compatible", []byte("ti,ads7846\x00")}, {"reg", u32(1)}, {"interrupts", u32(17, 2)}}), ""); err != nil ||
		d.Width != 320 || !d.Swap || d.Pins.Reset != 0 || len(d.Init) != len(ili9341)+1 {
		t.Errorf("%+v %v", d, err)
	}
	for name, b := range map[string][]byte{
		"pusty":       nil,
		"tekst":       []byte("#!/bin/bash"),
		"nieznany":    blob([]prop{{"compatible", []byte("waveshare,hdmi\x00")}}),
		"bez dotyku":  blob([]prop{{"compatible", []byte("ilitek,ili9486\x00")}, {"dc-gpios", u32(1, 24, 0)}}),
		"bez poleceń": blob([]prop{{"compatible", []byte("sitronix,st7789v\x00")}}, []prop{{"compatible", []byte("ti,ads7846\x00")}, {"reg", u32(1)}}),
		"CE1":         sample(prop{"reg", u32(1)}),
		"zły pin":     sample(prop{"dc-gpios", u32(1, 47, 0)}),
	} {
		if d, err := Parse(b, "x"); err == nil {
			t.Errorf("%s: przyjęty %+v", name, d)
		}
	}
	// Uszkodzony plik nie może wywrócić programu.
	good := sample()
	for i := range good {
		_, _ = Parse(good[:i], "x")
		bad := slices.Clone(good)
		bad[i] ^= 0xFF
		_, _ = Parse(bad, "x")
	}
}

// Nakładki producentów, gdy są pod ręką: EKRANY=katalog go test ./internal/lcd
func TestVendorOverlays(t *testing.T) {
	dir := os.Getenv("EKRANY")
	if dir == "" {
		t.Skip("bez EKRANY")
	}
	_ = filepath.WalkDir(dir, func(p string, e os.DirEntry, _ error) error {
		if strings.Contains(p, ".dtb") && !e.IsDir() {
			b, _ := os.ReadFile(p)
			d, err := Parse(b, filepath.Base(p))
			t.Logf("%s: %+v %v", filepath.Base(p), d, err)
		}
		return nil
	})
}

// Opis z dokumentacji ma działać, a jego kolory i kierunek zgadzać się z tym, co napisano.
func TestOwnScreen(t *testing.T) {
	var first string
	for _, doc := range []string{"../../docs/SCREENS.md", "../../docs/pl/EKRANY.md"} {
		text, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		found := regexp.MustCompile("(?s)```json\n(.*?)```").FindSubmatch(text)
		if found == nil {
			t.Fatal("brak przykładu", doc)
		}
		d, err := Parse(found[1], "")
		if err != nil {
			t.Fatal(doc, err)
		}
		if b, _ := json.Marshal(d.Init); first == "" {
			first = string(b)
		} else if first != string(b) {
			t.Error("przykłady się różnią")
		}
	}
	d, err := Parse([]byte(`{"klikarosScreen":1,"name":"Próba","width":320,"height":240,"speed":20,"mirror":true,"pins":{"dc":24,"touch":17,"buttons":[5,6]},"init":["0xC0, 0x23","29","3A 55"]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	s := config.Screen{Kind: config.GPIO, Model: "ws35a", Own: d, Turn: 90}
	m, err := of(&s)
	if err != nil {
		t.Fatal(err)
	}
	var order []byte
	for _, x := range m.Init {
		order = append(order, x.cmd)
	}
	if string(order) != "\x01\xC0\x3A\x11\x29" || m.Init[3].wait < 120e6 || s.Shape().Rounds != 2 {
		t.Errorf("% X %+v", order, m.Init)
	}
	b := newBoard(m)
	l, err := start(m, s, b)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if b.dir != 0x00 || !b.on { // stojący ST7789: bez odbić
		t.Errorf("kierunek %x", b.dir)
	}
	im := image.NewRGBA(image.Rect(0, 0, 240, 320))
	im.Set(0, 0, color.RGBA{255, 0, 0, 255})
	_ = l.Draw(im, []image.Rectangle{im.Rect})
	if b.pixel(0, 0) != 0xF800 {
		t.Error("róg jest gdzie indziej")
	}
}

// Standardowe kolory są bez bitu BGR, tak jak sprawdzono na prawdziwym ekranie, a przełącznik je odwraca.
func TestColours(t *testing.T) {
	for _, x := range []struct {
		own, swap bool
		want      byte
	}{{false, false, 0x20}, {false, true, 0x28}, {true, false, 0x28}, {true, true, 0x20}} {
		d := &config.Display{Format: 1, Name: "x", Width: 320, Height: 240, Speed: 16, Swap: x.own, Pins: config.Pins{DC: 24, Touch: 17}, Init: []string{"11"}}
		s := config.Screen{Kind: config.GPIO, Model: "ws32b", Own: d, Swap: x.swap}
		m, err := of(&s)
		if err != nil {
			t.Fatal(err)
		}
		b := newBoard(m)
		l, err := start(m, s, b)
		if err != nil {
			t.Fatal(err)
		}
		if l.Close(); b.dir != x.want {
			t.Errorf("%+v: %x", x, b.dir)
		}
	}
}
