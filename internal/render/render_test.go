package render

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestSheet rysuje wszystkie ikony i typowe klawisze. Z SHEET=plik.png zapisuje arkusz do obejrzenia.
func TestSheet(t *testing.T) {
	var looks []Look
	names := make([]string, 0, len(Icons))
	for n := range Icons {
		names = append(names, n)
	}
	sort.Strings(names)
	for i, n := range names {
		looks = append(looks, Look{Icon: n, Label: n, State: []string{"on", "off", "info", "nav"}[i%4]})
	}
	looks = append(looks,
		Look{Icon: "kettle", Label: "Czajnik", State: "offline"}, Look{Big: "40%", Label: "Taśma", State: "on"},
		Look{Big: "−12°", Label: "Odczuwalna", State: "info"}, Look{Big: "8", State: "nav"},
		Look{Label: "Łazienka górna", Icon: "lamp", State: "off"}, Look{Bar: &Bar{0.14}}, Look{Icon: "home", State: "nav"},
		Look{Big: "21:37", Label: "czwartek", State: "info"}, Look{State: "empty"})
	const n, cols = 64, 12
	sheet := image.NewRGBA(image.Rect(0, 0, cols*(n+6), (len(looks)+cols-1)/cols*(n+6)))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{90, 98, 104, 255}), image.Point{}, draw.Src)
	for i, l := range looks {
		im := Key(l, n)
		if l.State != "empty" && uniform(im) {
			t.Errorf("klawisz %+v jest pusty", l)
		}
		draw.Draw(sheet, image.Rect(i%cols*(n+6), i/cols*(n+6), i%cols*(n+6)+n, i/cols*(n+6)+n), im, image.Point{}, draw.Src)
	}
	if p := os.Getenv("SHEET"); p != "" {
		f, _ := os.Create(p)
		defer f.Close()
		if err := png.Encode(f, sheet); err != nil {
			t.Fatal(err)
		}
	}
}

func uniform(im *image.RGBA) bool {
	for i := 4; i < len(im.Pix); i += 4 {
		if im.Pix[i] != im.Pix[0] || im.Pix[i+1] != im.Pix[1] {
			return false
		}
	}
	return true
}

func TestBadPaths(t *testing.T) {
	for _, d := range []string{"", "M", "M1", "M0 0 L", "x", "M0 0A", "M0 0a1 1 0 2 0 3 3", "Mz", "M1e9 1e9L-1e9 0", "M0 0h.h"} {
		Key(Look{Icon: "M" + d, Label: "x"}, 60)
	}
}

func BenchmarkKey(b *testing.B) {
	for range b.N {
		Key(Look{Icon: "lamp", Label: "Salon", State: "on"}, 64)
	}
}

// TestThemes rysuje każdy motyw. Z SHEET2=plik.png zapisuje arkusz do obejrzenia.
func TestThemes(t *testing.T) {
	Custom.Load(t.TempDir())
	add := func(f func(x, y int) color.NRGBA) string {
		im := image.NewNRGBA(image.Rect(0, 0, 90, 60))
		for y := range 60 {
			for x := range 90 {
				im.SetNRGBA(x, y, f(x, y))
			}
		}
		var b bytes.Buffer
		_ = png.Encode(&b, im)
		n, err := Custom.Add(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	black := add(func(x, y int) color.NRGBA {
		if (x-45)*(x-45)+(y-30)*(y-30) < 700 {
			return color.NRGBA{0, 0, 0, 255}
		}
		return color.NRGBA{}
	})
	photo := add(func(x, y int) color.NRGBA { return color.NRGBA{uint8(x * 2), uint8(y * 4), 120, 255} })
	if !Custom.m[black[2:]].mono || Custom.m[photo[2:]].mono || len(Custom.List()) != 2 {
		t.Fatal("złe rozpoznanie jednokolorowej ikony")
	}
	base := []Look{{State: "on", Icon: "lamp", Label: "Salon"}, {State: "off", Icon: "plug", Label: "Biurko"}, {State: "on", Icon: "plug", Label: "Czajnik"}, {State: "info", Icon: "rain", Label: "Jutro"},
		{State: "info", Big: "21°", Label: "Teraz"}, {State: "nav", Icon: "home", Label: "Dom"}, {State: "offline", Icon: "speaker", Label: "Kuchnia"}, {State: "on", Icon: "note", Label: "Spotify"},
		{State: "on", Icon: "tv", Label: "TV"}, {State: "on", Big: "40%", Label: "Taśma"}, {State: "off", Icon: black, Label: "Własna"}, {State: "on", Icon: photo, Full: true, Label: "Zdjęcie"}, {Bar: &Bar{0.6}}}
	const n = 64
	sheet := image.NewRGBA(image.Rect(0, 0, len(base)*(n+6), len(Themes)*(n+6)))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{90, 98, 104, 255}), image.Point{}, draw.Src)
	for j, th := range Themes {
		for i, l := range base {
			l.Theme = th.ID
			im := Key(l, n)
			if uniform(im) {
				t.Errorf("%s: %+v jest pusty", th.Name, l)
			}
			draw.Draw(sheet, image.Rect(i*(n+6), j*(n+6), i*(n+6)+n, j*(n+6)+n), im, image.Point{}, draw.Src)
		}
	}
	if p := os.Getenv("SHEET2"); p != "" {
		f, _ := os.Create(p)
		defer f.Close()
		_ = png.Encode(f, sheet)
	}
	dir := Custom.dir
	Custom.Load(dir)
	if len(Custom.List()) != 2 || Custom.Remove(black) != nil || Custom.Remove("u:../../x") == nil || len(Custom.List()) != 1 {
		t.Fatal("zapis ikon")
	}
	for _, b := range [][]byte{nil, []byte("GIF89a"), []byte("\x89PNG\r\n\x1a\n")} {
		if _, err := Custom.Add(b); err == nil {
			t.Error("przyjęto zły plik")
		}
	}
	if Key(Look{Icon: "u:brak"}, 64) == nil {
		t.Fatal("brakująca ikona")
	}
}

// Ciemne tło musi być czysto czarne, bo klawisz jest mniejszy od okienka i szary kwadrat byłby widoczny.
func TestBlack(t *testing.T) {
	for _, th := range Themes {
		if th.ID == "jasny" || th.ID == "piksele" || th.ID == "glebia" {
			continue
		}
		for _, s := range []string{"off", "info", "empty"} {
			if c := Key(Look{State: s, Icon: "lamp", Theme: th.ID}, 64).RGBAAt(32, 2); c != (color.RGBA{0, 0, 0, 255}) {
				t.Errorf("%s, %s: %v", th.Name, s, c)
			}
		}
	}
	if im := Key(Look{State: "on", Icon: "lamp"}, 64); im.RGBAAt(0, 0) != (color.RGBA{0, 0, 0, 255}) || im.RGBAAt(32, 0).R == 0 {
		t.Error("rogi kolorowego klawisza")
	}
}

// Motyw „Piksele” ma własny rysunek każdej ikony.
func TestPixels(t *testing.T) {
	for n := range Icons {
		if pixels[n] == nil {
			t.Error("brak ikony", n)
		}
	}
	for n, rows := range pixels {
		for _, r := range rows {
			if Icons[n] == "" || len(rows) > 16 || len(r) > 16 || len(r) != len(rows[0]) || strings.Trim(r, "#o.") != "" {
				t.Errorf("%s: %q", n, r)
			}
		}
	}
}

// Kolor ikony nie zmienia koloru napisu.
func TestTint(t *testing.T) {
	has := func(l Look, want color.RGBA, y0, y1 int) bool {
		im := Key(l, 128)
		for y := y0; y < y1; y++ {
			for x := range 128 {
				if im.RGBAAt(x, y) == want {
					return true
				}
			}
		}
		return false
	}
	pink, white := color.RGBA{0xFF, 0x5F, 0xB0, 255}, color.RGBA{255, 255, 255, 255}
	for _, l := range []Look{{Icon: "lamp"}, {Big: "21"}} {
		l.State, l.Label, l.Tint, l.Fg = "off", "Nazwa", "#FF5FB0", "#FFFFFF"
		if !has(l, pink, 0, 80) || has(l, white, 0, 80) || !has(l, white, 95, 128) || has(l, pink, 95, 128) {
			t.Errorf("kolory: %+v", l)
		}
	}
}

// Każda ikona, której używa moduł pogody, istnieje i różni się od pozostałych.
func TestWeatherIcons(t *testing.T) {
	b, err := os.ReadFile("../../modules/weather/module.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`\[\d+, '([a-z-]+)', (?:tr\()?'[^']+'\)?(?:, '([a-z-]+)')?\]`).FindAllStringSubmatch(string(b), -1)
	if len(m) != 15 {
		t.Fatalf("ikon nieba: %d", len(m))
	}
	seen := map[string]string{}
	for _, x := range m {
		for _, n := range x[1:] {
			if n == "" {
				continue
			}
			if Icons[n] == "" {
				t.Errorf("nie ma ikony %s", n)
			}
			if o := seen[Icons[n]]; o != "" && o != n {
				t.Errorf("%s i %s wyglądają tak samo", n, o)
			}
			seen[Icons[n]] = n
		}
	}
}

// Okładka na czterech polach, które nie są kwadratowe, nie ma czarnych pasów.
func TestTileCover(t *testing.T) {
	Custom.Load(t.TempDir())
	im := image.NewRGBA(image.Rect(0, 0, 300, 300))
	draw.Draw(im, im.Rect, image.NewUniform(color.RGBA{200, 30, 30, 255}), image.Point{}, draw.Src)
	im.SetRGBA(0, 0, color.RGBA{255, 255, 255, 255})
	var b bytes.Buffer
	_ = png.Encode(&b, im)
	n, err := Custom.Add(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []image.Point{{120, 106}, {96, 106}, {100, 100}} {
		dst := image.NewRGBA(image.Rectangle{Max: size.Mul(2)})
		for i := range 4 {
			Tile(dst, image.Rectangle{Max: size}.Add(image.Pt(i%2*size.X, i/2*size.Y)), Look{State: "on", Icon: n, Full: true, Part: i + 1}, 0)
		}
		for y := 3; y < dst.Rect.Dy(); y++ {
			for x := 3; x < dst.Rect.Dx(); x++ {
				if c := dst.RGBAAt(x, y); c.R < 150 || c.R > 230 {
					t.Fatalf("%v: %d,%d ma kolor %v", size, x, y, c)
				}
			}
		}
	}
}

// Gęsto podzielony łuk ma wyglądać tak samo jak narysowany z długich kawałków, bez zgrubień na stykach.
func TestStroke(t *testing.T) {
	draw := func(d string) *image.RGBA {
		im := image.NewRGBA(image.Rect(0, 0, 48, 48))
		strokePath(im, d, 0, 0, 2, 2, color.White)
		return im
	}
	a, b := draw("M4 7L20 15"), draw("M4 7L6 8L8 9L10 10L12 11L14 12L16 13L18 14L20 15")
	for i := range a.Pix {
		if d := int(a.Pix[i]) - int(b.Pix[i]); max(d, -d) > 2 {
			t.Fatalf("bajt %d: %d i %d", i, a.Pix[i], b.Pix[i])
		}
	}
}

// Nazwa, która się nie mieści, dostaje drugi wiersz, a krótka zostaje w jednym, pod dużą ikoną.
func TestLongLabel(t *testing.T) {
	rows := func(l Look) (n int) { // wiersze pisma poniżej ikony: pasma, w których coś jest narysowane
		im, was := Key(l, 76), false
		for y := 42; y < 76; y++ {
			ink := false
			for x := range 76 {
				r, _, _, _ := im.At(x, y).RGBA()
				ink = ink || r > 0xA000
			}
			if ink && !was {
				n++
			}
			was = ink
		}
		return
	}
	one, two := rows(Look{State: "info", Big: "21°", Label: "MMMM"}), rows(Look{State: "info", Big: "21°", Label: "MMMMMM MMMMMM"})
	if one != 1 || two != 2 {
		t.Errorf("wiersze: krótka nazwa %d, długa %d", one, two)
	}
}

func TestSplit(t *testing.T) {
	fits := func(s string) bool { return len([]rune(s)) <= 11 }
	for s, want := range map[string]string{"Pralkosuszarka": "Pralko-|suszarka", "KLIMATYZACJA": "KLIMA-|TYZACJA", "Oczyszczacz": "Oczyszczacz", "Bzzzzzzzzzzzzz": "Bzzzzzzzzz-|zzzz",
		"Pralko-suszarka": "Pralko-|suszarka", "Lodówko-zamrażarka": "Lodówko-|zamrażarka", "Salon Pralko-suszarka": "Salon|Pralko-|suszarka"} {
		if got := strings.Join(wrap(split(s, true, fits), fits), "|"); got != want {
			t.Errorf("%s: %s", s, got)
		}
	}
	if got := strings.Join(wrap(split("Pralkosuszarka Haier", false, fits), fits), "|"); got != "Pralkosusz-|arka Haier" {
		t.Errorf("zwykły podział: %s", got)
	}
}

func TestSpread(t *testing.T) {
	for w, want := range map[string]string{"Koniec": "KO NI EC", "ja": " JA ", "Minutnik": "", "abcdefghijklmnopqrst": "nil", "dwa słowa": "nil", "": "nil"} {
		l, got := Spread(w, 3), []string{}
		for i, x := range l {
			if x.Cut == nil {
				got = append(got, "")
				continue
			}
			got = append(got, x.Cut.Text)
			if x.Cut.Size < 0.4 || x.Cut.Size > 1 || len(l) == 3 && i == 0 && x.Cut.Side != -1 {
				t.Errorf("%s: %+v", w, x.Cut)
			}
		}
		if s := strings.Join(got, " "); want != "" && s != want && !(want == "nil" && l == nil) {
			t.Errorf("%s: %q", w, s)
		}
	}
}
