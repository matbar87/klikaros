package render

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strconv"
	"strings"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Widok to jeden obraz przez wszystkie klawisze: każdy klawisz pokazuje swój fragment tła, także z tym, co wypada na przerwach.
// Tło opisuje Back, a na nim leży treść klawisza. Przycisk ma jasną płytkę, a sama informacja jej nie ma.

// Back opisuje tło widoku. Tak samo opisane tło rysuje się raz.
type Back struct {
	Kind  string  `json:"kind"`            // sky, tint, cover, water, burst (fale od pierwszego klawisza, np. przy alarmie)
	Sky   string  `json:"sky,omitempty"`   // ikona pogody, np. rain
	Plain bool    `json:"plain,omitempty"` // niebo bez dużego obrazu pogody na pierwszym klawiszu
	Hour  float64 `json:"hour,omitempty"`  // pora dnia: 0 noc, 1 świt albo zmierzch, 2 dzień
	Color string  `json:"color,omitempty"` // barwa tint i water
	Art   string  `json:"art,omitempty"`   // nazwa pobranej okładki
	Big   bool    `json:"big,omitempty"`   // okładka jest też ostra, na czterech lewych klawiszach
	Line  string  `json:"line,omitempty"`  // wartości po przecinku; układa się z nich linia wzgórz
	X     float64 `json:"x,omitempty"`     // środek fal, w klawiszach od lewej i od góry
	Y     float64 `json:"y,omitempty"`
	Fill  float64 `json:"fill,omitempty"` // poziom wody albo zamglenie, 0–1
	Cols  int     `json:"cols"`
	Rows  int     `json:"rows"`
	Gap   float64 `json:"gap"`            // przerwa między klawiszami jako część klawisza
	GapY  float64 `json:"gapY,omitempty"` // w pionie, gdy jest inna; na ekranie dotykowym wynika z kształtu pola
}

// Spot to klawisz widoku: jego miejsce na wspólnym tle i treść.
type Spot struct {
	Back Back `json:"back"`
	At   int  `json:"at"`
	Item Item `json:"item"`
}

type sceneKey struct {
	Back
	n int
}

var scenes = map[sceneKey]*image.RGBA{}

// backdrop rysuje całe tło dla klawiszy o boku n; wymaga trzymania mu.
func backdrop(b Back, n int) *image.RGBA {
	if b.GapY == 0 {
		b.GapY = b.Gap
	}
	b.Cols, b.Rows, b.Gap, b.GapY = min(max(b.Cols, 1), 8), min(max(b.Rows, 1), 8), min(max(b.Gap, 0), 1), min(max(b.GapY, -0.5), 1)
	k := sceneKey{b, n}
	if im := scenes[k]; im != nil {
		return im
	}
	if len(scenes) > 8 {
		clear(scenes)
	}
	w, h := span(b.Cols, n, b.Gap), span(b.Rows, n, b.GapY)
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	switch b.Kind {
	case "sky":
		skyBack(im, b, float64(n))
	case "cover":
		coverBack(im, b, n)
	case "water":
		waterBack(im, b, float64(n))
	case "burst":
		burstBack(im, b, float64(n))
	default:
		tintBack(im, b, float64(n))
	}
	scenes[k] = im
	return im
}

func span(keys, n int, gap float64) int {
	return keys*n + int(float64(keys-1)*gap*float64(n)+0.5)
}

// offset to lewy górny róg klawisza i na tle widoku.
func (b *Back) offset(i, n int) image.Point {
	x, y := float64(n)*(1+b.Gap), float64(n)*(1+b.Gap)
	if b.GapY != 0 {
		y = float64(n) * (1 + b.GapY)
	}
	return image.Pt(int(float64(i%max(b.Cols, 1))*x+0.5), int(float64(i/max(b.Cols, 1))*y+0.5))
}

// behind kopiuje na area tło klawisza, którego okienko o boku n zaczyna się w at. Brzeg obrazu ciągnie się dalej.
func (s *Spot) behind(dst *image.RGBA, area image.Rectangle, at image.Point, n int) {
	src := backdrop(s.Back, n)
	d := s.Back.offset(s.At, n).Sub(at)
	area = area.Intersect(dst.Rect)
	for y := area.Min.Y; y < area.Max.Y; y++ {
		v := min(max(y+d.Y, 0), src.Rect.Max.Y-1)
		for x := area.Min.X; x < area.Max.X; x++ {
			dst.SetRGBA(x, y, src.RGBAAt(min(max(x+d.X, 0), src.Rect.Max.X-1), v))
		}
	}
}

// put rysuje klawisz widoku w okienku win; size to wielkość treści.
func (s *Spot) put(dst *image.RGBA, win, area image.Rectangle, size int) {
	n := min(win.Dx(), win.Dy())
	s.behind(dst, area, win.Min, win.Dx())
	if s.Item.Art != "" {
		size = n
	}
	size = min(size, n)
	box := image.Rectangle{Max: image.Pt(size, size)}.Add(win.Min.Add(win.Size().Sub(image.Pt(size, size)).Div(2))).Intersect(dst.Rect)
	if box.Dx() != size || box.Dy() != size {
		return
	}
	part := *dst.SubImage(box).(*image.RGBA)
	part.Rect = part.Rect.Sub(box.Min)
	drawItem(&part, s.Item, size)
}

func rgb(s string) color.RGBA { c, _ := Color(s); return c }

func alpha(c color.RGBA, a float64) color.NRGBA {
	return color.NRGBA{c.R, c.G, c.B, uint8(min(max(a, 0), 1)*255 + 0.5)}
}

// gradient wypełnia obraz przejściem kolorów z góry na dół.
func gradient(im *image.RGBA, stops ...color.RGBA) {
	b := im.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		t := float64(y-b.Min.Y) / float64(max(b.Dy()-1, 1)) * float64(len(stops)-1)
		i := min(int(t), len(stops)-2)
		fill(im, image.Rect(b.Min.X, y, b.Max.X, y+1), mix(stops[i], stops[i+1], t-float64(i)))
	}
}

// glow rozjaśnia okolice punktu miękkim kołem.
func glow(im *image.RGBA, x, y, r float64, c color.RGBA, a float64) {
	b := image.Rect(int(x-r), int(y-r), int(x+r)+1, int(y+r)+1).Intersect(im.Bounds())
	for v := b.Min.Y; v < b.Max.Y; v++ {
		for u := b.Min.X; u < b.Max.X; u++ {
			if k := 1 - math.Hypot(float64(u)+0.5-x, float64(v)+0.5-y)/r; k > 0 {
				im.SetRGBA(u, v, mix(im.RGBAAt(u, v), c, k*k*a))
			}
		}
	}
}

// disc rysuje gładkie koło; r2 > 0 wycina z niego drugie, np. sierp księżyca.
func disc(im *image.RGBA, x, y, r float64, c color.RGBA, a float64, cutX, cutY, r2 float64) {
	b := image.Rect(int(x-r-1), int(y-r-1), int(x+r)+2, int(y+r)+2).Intersect(im.Bounds())
	for v := b.Min.Y; v < b.Max.Y; v++ {
		for u := b.Min.X; u < b.Max.X; u++ {
			px, py := float64(u)+0.5, float64(v)+0.5
			k := min(max(r+0.5-math.Hypot(px-x, py-y), 0), 1)
			if r2 > 0 {
				k *= min(max(math.Hypot(px-cutX, py-cutY)-r2+0.5, 0), 1)
			}
			if k > 0 {
				im.SetRGBA(u, v, mix(im.RGBAAt(u, v), c, k*a))
			}
		}
	}
}

// under wypełnia wszystko pod krzywą.
func under(im *image.RGBA, y func(x float64) float64, top, bottom color.RGBA, a float64) {
	b := im.Bounds()
	for u := b.Min.X; u < b.Max.X; u++ {
		e := y(float64(u) + 0.5)
		for v := max(int(e), b.Min.Y); v < b.Max.Y; v++ {
			k := min(float64(v)+1-e, 1)
			t := min((float64(v)-e)/max(float64(b.Max.Y)-e, 1), 1)
			im.SetRGBA(u, v, mix(im.RGBAAt(u, v), mix(top, bottom, max(t, 0)), k*a))
		}
	}
}

// ridge to gładka linia przez podane wartości, po jednej na środku każdego klawisza w wierszu. Zwraca wysokość 0–1.
func ridge(line string, cols int) func(t float64) float64 {
	var v []float64
	for _, s := range strings.Split(line, ",") {
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			v = append(v, f)
		}
	}
	if len(v) < 2 {
		return func(t float64) float64 { return 0.5 + 0.3*math.Sin(t*5+0.6) + 0.2*math.Sin(t*11) }
	}
	lo, hi := v[0], v[0]
	for _, x := range v {
		lo, hi = min(lo, x), max(hi, x)
	}
	d := max(hi-lo, 3)
	return func(t float64) float64 {
		p := min(max(t*float64(len(v))-0.5, 0), float64(len(v)-1))
		i := min(int(p), len(v)-2)
		k := p - float64(i)
		k = k * k * (3 - 2*k)
		return (v[i]*(1-k) + v[i+1]*k - lo) / d
	}
}

// Niebo: góra, środek i dół przy horyzoncie oraz bliższe i dalsze wzgórza.
var heavens = map[string][5]string{
	"clear0": {"#0B1437", "#1B2C63", "#3C4F8F", "#1A2750", "#0D1532"},
	"clear1": {"#2D3C82", "#A8567F", "#F2925C", "#5A3A63", "#2A2145"},
	"clear2": {"#1E6FCC", "#4A9BE8", "#9BD0F7", "#2F7F78", "#175553"},
	"grey0":  {"#121A2E", "#242F49", "#3D4A66", "#1B253B", "#0F1626"},
	"grey1":  {"#39405F", "#7A6A80", "#B98F86", "#443F58", "#24233A"},
	"grey2":  {"#4C6A87", "#7C97B0", "#AFC2D2", "#3F6068", "#264247"},
	"wet0":   {"#0E1626", "#1B283D", "#2E3E57", "#152236", "#0B1422"},
	"wet1":   {"#2C364E", "#4F5D78", "#76839A", "#2C3B50", "#182435"},
	"wet2":   {"#34506B", "#55738F", "#829DB4", "#2F4F5C", "#1B353F"},
	"storm0": {"#0E0F22", "#20213D", "#3A3A5C", "#181A30", "#0C0D1C"},
	"storm1": {"#1F2140", "#3D3D63", "#615D80", "#25274A", "#14152B"},
	"storm2": {"#2A3050", "#4B5175", "#757A9A", "#2C3552", "#191F34"},
	"snow0":  {"#16213B", "#2C3C5E", "#4A5D80", "#5E7596", "#3B4E6E"},
	"snow1":  {"#3A4870", "#6C7599", "#9C96AE", "#74839F", "#4B5B79"},
	"snow2":  {"#3E6288", "#6586A7", "#8FAEC8", "#6F90AE", "#45657F"},
}

func mood(sky string) string {
	switch sky {
	case "sun", "moon", "sun-cloud", "moon-cloud", "clear":
		return "clear"
	case "rain", "drizzle", "downpour", "showers", "sleet":
		return "wet"
	case "storm", "snow":
		return sky
	case "snowfall":
		return "snow"
	}
	return "grey"
}

func skyBack(im *image.RGBA, b Back, n float64) {
	w, h := float64(im.Rect.Dx()), float64(im.Rect.Dy())
	m, hour := mood(b.Sky), int(min(max(b.Hour, 0), 2))
	c := heavens[m+strconv.Itoa(hour)]
	gradient(im, rgb(c[0]), rgb(c[1]), rgb(c[2]))
	if hour == 0 && (m == "clear" || m == "grey" && b.Sky == "") {
		for i := range 46 { // gwiazdy; zawsze w tych samych miejscach
			x, y := float64(i*7919%997)/997*w, float64(i*104729%991)/991*h*0.62
			disc(im, x, y, 0.55+float64(i%4)*0.22*n/76, rgb("#FFFFFF"), 0.35+float64(i%5)*0.12, 0, 0, 0)
		}
	}
	p := ridge(b.Line, b.Cols)
	base := n * (1 + b.GapY) // górna krawędź drugiego rzędu
	if b.Rows == 1 {
		base = h * 0.7
	}
	far := func(x float64) float64 { return base - n*b.Gap - n*0.02 - n*0.13*math.Sin(x/w*5.2+0.9) }
	near := func(x float64) float64 { return base + n*0.23 - n*0.21*p(x/w) }
	under(im, far, mix(rgb(c[2]), rgb(c[3]), 0.55), rgb(c[3]), 1)
	under(im, near, rgb(c[3]), rgb(c[4]), 1)
	// Duży obraz pogody jest na pierwszym klawiszu i wychodzi poza niego.
	if !b.Plain {
		WeatherArt(im, b.Sky, n*0.5, n*0.5, n*0.5, hour == 0, true)
	}
	falling(im, b.Sky, n)
}

// falling rysuje deszcz, śnieg i mgłę na całym widoku.
func falling(im *image.RGBA, sky string, n float64) {
	w, h := float64(im.Rect.Dx()), float64(im.Rect.Dy())
	many, size, snow := 0, 0.0, false
	switch sky {
	case "drizzle":
		many, size = 40, 0.07
	case "rain", "showers", "sleet":
		many, size = 70, 0.13
	case "downpour", "storm":
		many, size = 110, 0.17
	case "snow", "snowfall":
		many, snow = 70, true
	case "fog":
		for i := range 5 {
			y := h * (0.28 + 0.16*float64(i))
			band := func(x float64) float64 { return y + n*0.05*math.Sin(x/n*1.7+float64(i)*2) }
			for u := range im.Rect.Dx() {
				e := band(float64(u))
				for v := max(int(e-n*0.1), 0); v < min(int(e+n*0.1), im.Rect.Dy()); v++ {
					k := 1 - math.Abs(float64(v)-e)/(n*0.1)
					im.SetRGBA(u, v, mix(im.RGBAAt(u, v), rgb("#DCE6EC"), k*0.34))
				}
			}
		}
	}
	for i := range many {
		x, y := float64(i*7919%1009)/1009*w*1.1, float64(i*6007%1013)/1013*h
		switch {
		case snow || sky == "sleet" && i%3 == 0:
			disc(im, x, y, n*(0.012+0.006*float64(i%4)), rgb("#FFFFFF"), 0.45+0.12*float64(i%4), 0, 0, 0)
		default:
			l := n * size * (0.7 + 0.15*float64(i%4))
			streak(im, x, y, x-l*0.28, y+l, n*0.016, rgb("#CFE6FA"), 0.28+0.08*float64(i%4))
		}
	}
}

func streak(im *image.RGBA, x1, y1, x2, y2, w float64, c color.RGBA, a float64) {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	r := image.Rect(int(min(x1, x2)-w-2), int(min(y1, y2)-w-2), int(max(x1, x2)+w+3), int(max(y1, y2)+w+3)).Intersect(im.Rect)
	if r.Empty() {
		return
	}
	strokePath(im.SubImage(r).(*image.RGBA), "M"+f(x1)+" "+f(y1)+"L"+f(x2)+" "+f(y2), 0, 0, 1, w*2, alpha(c, a))
}

// WeatherArt rysuje kolorową pogodę w kwadracie o środku x, y i połowie boku r. Duża ma blask.
func WeatherArt(im *image.RGBA, sky string, x, y, r float64, night, big bool) {
	night = night || strings.HasPrefix(sky, "moon")
	sun := func(x, y, r float64) {
		if big {
			glow(im, x, y, r*3.4, rgb("#FFE9A8"), 0.55)
		}
		if night {
			disc(im, x, y, r, rgb("#F4EFD8"), 1, x+r*0.52, y-r*0.34, r*0.86)
			return
		}
		if !big {
			for i := range 8 {
				s, c := math.Sincos(float64(i) * math.Pi / 4)
				streak(im, x+c*r*1.36, y+s*r*1.36, x+c*r*1.68, y+s*r*1.68, r*0.12, rgb("#FFC53D"), 1)
			}
		}
		disc(im, x, y, r, rgb("#FFC53D"), 1, 0, 0, 0)
		if big {
			disc(im, x-r*0.08, y-r*0.08, r*0.84, rgb("#FFD76A"), 1, 0, 0, 0)
		}
	}
	// Chmura: dół ma cień, a góra jest jasna.
	cloud := func(x, y, r float64, top, low string) {
		for k, c := range []string{low, top} {
			d := -float64(k) * r * 0.10
			for _, p := range [][3]float64{{-0.62, 0.22, 0.36}, {-0.18, -0.06, 0.50}, {0.38, 0.06, 0.42}, {0.70, 0.28, 0.30}} {
				disc(im, x+p[0]*r, y+p[1]*r+d, p[2]*r, rgb(c), 1, 0, 0, 0)
			}
			fillRect(im, x-0.62*r, y+0.10*r, x+0.70*r, y+0.58*r+d, rgb(c))
		}
	}
	white, grey, dark := [2]string{"#FFFFFF", "#CBDAE6"}, [2]string{"#DCE6EE", "#A9BCCB"}, [2]string{"#9DB0C1", "#71879A"}
	if night {
		white, grey, dark = [2]string{"#D3DCEC", "#9AA9C4"}, [2]string{"#AEBBD0", "#7E8DA8"}, [2]string{"#74839C", "#525F78"}
	}
	drops := func(c string, n int) {
		for i := range n {
			dx := (float64(i) - float64(n-1)/2) * r * 0.44
			streak(im, x+dx+r*0.08, y+r*0.58, x+dx-r*0.06, y+r*0.88, r*0.075, rgb(c), 1)
		}
	}
	flakes := func() {
		for i := range 3 {
			disc(im, x+(float64(i)-1)*r*0.46, y+r*(0.72+0.12*float64(i%2)), r*0.10, rgb("#FFFFFF"), 1, 0, 0, 0)
		}
	}
	switch sky {
	case "sun", "moon":
		if big {
			sun(x, y, r*0.66)
		} else {
			sun(x, y, r*0.52)
		}
	case "sun-cloud", "moon-cloud":
		sun(x+r*0.26, y-r*0.30, r*0.44)
		cloud(x-r*0.10, y+r*0.24, r*0.80, white[0], white[1])
	case "cloud":
		cloud(x, y, r*0.94, white[0], white[1])
	case "clouds", "fog", "":
		if sky == "" {
			return
		}
		cloud(x+r*0.28, y-r*0.30, r*0.66, grey[0], grey[1])
		cloud(x-r*0.12, y+r*0.16, r*0.84, white[0], white[1])
	case "showers":
		sun(x+r*0.34, y-r*0.42, r*0.36)
		cloud(x-r*0.04, y-r*0.10, r*0.82, grey[0], grey[1])
		drops("#6CC4FF", 3)
	case "drizzle", "rain", "downpour":
		cloud(x, y-r*0.20, r*0.90, grey[0], grey[1])
		drops("#6CC4FF", map[string]int{"drizzle": 2, "rain": 3, "downpour": 4}[sky])
	case "sleet":
		cloud(x, y-r*0.20, r*0.90, grey[0], grey[1])
		drops("#6CC4FF", 2)
		disc(im, x, y+r*0.76, r*0.10, rgb("#FFFFFF"), 1, 0, 0, 0)
	case "snow", "snowfall":
		cloud(x, y-r*0.20, r*0.90, white[0], white[1])
		flakes()
	case "storm":
		cloud(x, y-r*0.20, r*0.90, dark[0], dark[1])
		shape(im, rgb("#FFD23F"), x+r*0.10, y+r*0.14, x-r*0.24, y+r*0.60, x-r*0.02, y+r*0.60, x-r*0.14, y+r*0.98, x+r*0.30, y+r*0.44, x+r*0.06, y+r*0.44, x+r*0.22, y+r*0.14)
	case "wind":
		strokePath(im, Icons["wind"], x-r*0.8, y-r*0.8, r*1.6/24, 2, rgb("#FFFFFF"))
	}
}

func fillRect(im *image.RGBA, x1, y1, x2, y2 float64, c color.RGBA) {
	shape(im, c, x1, y1, x2, y1, x2, y2, x1, y2)
}

// shape wypełnia wielokąt o podanych wierzchołkach.
func shape(im *image.RGBA, c color.Color, p ...float64) {
	b := im.Bounds()
	r := vector.NewRasterizer(b.Dx(), b.Dy())
	r.DrawOp = draw.Over
	for i := 0; i+1 < len(p); i += 2 {
		x, y := float32(p[i]-float64(b.Min.X)), float32(p[i+1]-float64(b.Min.Y))
		if i == 0 {
			r.MoveTo(x, y)
		} else {
			r.LineTo(x, y)
		}
	}
	r.ClosePath()
	r.Draw(im, b, image.NewUniform(c), image.Point{})
}

// tintBack to spokojne tło jednej barwy z miękkimi pasmami, np. powietrze albo nawiew klimatyzacji.
func tintBack(im *image.RGBA, b Back, n float64) {
	w, h := float64(im.Rect.Dx()), float64(im.Rect.Dy())
	c, ok := Color(b.Color)
	if !ok {
		c = rgb("#3B5B7A")
	}
	black := rgb("#05080C")
	gradient(im, mix(c, black, 0.22), mix(c, black, 0.48), mix(c, black, 0.74))
	light := mix(c, rgb("#FFFFFF"), 0.30)
	glow(im, w*0.16, h*0.10, n*2.1, light, 0.42)
	for i := range 3 {
		f := float64(i)
		under(im, func(x float64) float64 {
			return h*(0.46+0.19*f) + n*0.13*math.Sin(x/n*(1.35-0.2*f)+f*1.9)
		}, mix(c, light, 0.34-0.1*f), mix(c, black, 0.66), 0.20+0.05*f)
	}
}

// coverBack to rozmyta i przyciemniona okładka.
func coverBack(im *image.RGBA, b Back, n int) {
	p, ok := find(b.Art)
	if !ok {
		b.Color = "#3A3560"
		tintBack(im, b, float64(n))
		return
	}
	small := image.NewRGBA(image.Rect(0, 0, 9, 6))
	r := p.im.Bounds()
	r.Min.Y, r.Max.Y = r.Min.Y+r.Dy()/6, r.Max.Y-r.Dy()/6
	xdraw.BiLinear.Scale(small, small.Rect, p.im, r, draw.Src, nil)
	xdraw.CatmullRom.Scale(im, im.Rect, small, small.Rect, draw.Src, nil)
	dark := rgb("#07090D")
	h := float64(im.Rect.Dy())
	for y := range im.Rect.Dy() {
		k := 0.42 + 0.26*float64(y)/h
		for x := range im.Rect.Dx() {
			im.SetRGBA(x, y, mix(im.RGBAAt(x, y), dark, k))
		}
	}
	if b.Big { // okładka leży pod klawiszami jak za szybą, więc jej części do siebie pasują
		n := min(span(2, n, b.Gap), im.Rect.Dy())
		xdraw.CatmullRom.Scale(im, image.Rect(0, 0, n, n), p.im, p.im.Bounds(), draw.Src, nil)
	}
}

// waterBack to woda do poziomu Fill: postęp prania albo czas, który został.
func waterBack(im *image.RGBA, b Back, n float64) {
	w, h := float64(im.Rect.Dx()), float64(im.Rect.Dy())
	c, ok := Color(b.Color)
	if !ok {
		c = rgb("#1C86D1")
	}
	black, white := rgb("#05080C"), rgb("#FFFFFF")
	gradient(im, mix(c, black, 0.80), mix(c, black, 0.66))
	level := h * (1 - min(max(b.Fill, 0), 1))
	if b.Fill > 0 {
		under(im, func(x float64) float64 { return level - n*0.05 + n*0.055*math.Sin(x/w*9.5+2.2) }, mix(c, black, 0.30), mix(c, black, 0.56), 0.75)
		under(im, func(x float64) float64 { return level + n*0.055*math.Sin(x/w*8.2) }, mix(c, white, 0.06), mix(c, black, 0.52), 1)
		for i := range 16 {
			x, y := float64(i*7919%499)/499*w, level+n*0.14+float64(i*104729%491)/491*(h-level)
			disc(im, x, y, n*(0.018+0.011*float64(i%4)), white, 0.16, 0, 0, 0)
		}
	}
}

// burstBack to fale rozchodzące się od ikony; przy Fill 1 są pół kroku dalej i na ciemniejszym tle, więc na zmianę migają.
func burstBack(im *image.RGBA, b Back, n float64) {
	c, ok := Color(b.Color)
	if !ok {
		c = rgb("#C25A00")
	}
	black, white := rgb("#05080C"), rgb("#FFFFFF")
	x, y := n*b.X, n*b.Y
	hot, far := mix(c, white, 0.22), mix(c, black, 0.30)
	wave := mix(c, white, 0.62)
	if b.Fill > 0 {
		hot, far, wave = mix(c, black, 0.36), mix(c, black, 0.80), mix(c, white, 0.18)
	}
	reach := math.Hypot(max(x, float64(im.Rect.Dx())-x), max(y, float64(im.Rect.Dy())-y))
	for v := range im.Rect.Dy() {
		for u := range im.Rect.Dx() {
			d := math.Hypot(float64(u)+0.5-x, float64(v)+0.5-y)
			p := mix(hot, far, math.Pow(min(d/reach, 1), 0.8))
			r := d/(n*0.62) - 0.2 - 0.5*min(b.Fill, 1) // odległość liczona w falach
			if k := 1 - math.Abs(r-math.Round(r))/0.085; r > 0.5 && k > 0 {
				p = mix(p, wave, min(k*1.6, 1)*max(0.62-d/reach*0.5, 0))
			}
			im.SetRGBA(u, v, p)
		}
	}
}

// Item to treść klawisza na tle widoku, od góry do dołu. Czego nie ma, na to nie zostaje miejsce.
type Item struct {
	Top   string  `json:"top,omitempty"`   // mały napis nad resztą, np. godzina
	Icon  string  `json:"icon,omitempty"`  // ikona; pogoda jest kolorowa
	Big   string  `json:"big,omitempty"`   // największa treść
	Text  string  `json:"text,omitempty"`  // dłuższy tekst w kilku wierszach
	Low   string  `json:"low,omitempty"`   // mały napis na dole
	Press bool    `json:"press,omitempty"` // to przycisk, więc ma płytkę
	On    bool    `json:"on,omitempty"`    // włączony przycisk ma płytkę w kolorze
	Color string  `json:"color,omitempty"` // kolor ikony albo dużej treści
	Ring  float64 `json:"ring,omitempty"`  // łuk postępu wokół ikony, 0–1
	Bar   float64 `json:"bar,omitempty"`   // pasek na dole, 0–1
	Art   string  `json:"art,omitempty"`   // okładka na cały klawisz
	Night bool    `json:"night,omitempty"` // pogoda nocna
	Badge bool    `json:"badge,omitempty"` // ikona w kolorze Color na białym kole
	Cut   Cut     `json:"cut,omitzero"`    // litery napisu rozłożonego na kilka klawiszy
}

// drawItem kładzie treść na tle klawisza o boku n.
func drawItem(im *image.RGBA, x Item, n int) {
	s := float64(n)
	white, amber, dark := rgb("#FFFFFF"), rgb("#FFB020"), rgb("#1A1300")
	ink := white
	if x.Art != "" {
		if p, ok := find(x.Art); ok {
			xdraw.CatmullRom.Scale(im, im.Rect, p.im, p.im.Bounds(), draw.Over, nil)
			if x.Low != "" || x.Top != "" {
				for y := n / 3; y < n; y++ { // napis na okładce stoi na cieniu
					k := min(float64(y-n/3)/s*1.9, 0.86)
					for u := range n {
						im.SetRGBA(u, y, mix(im.RGBAAt(u, y), rgb("#07090D"), k))
					}
				}
				paragraph(im, x.Low, true, s*0.2, s*0.165, s/2, s*0.52, s*0.97, s*wide, white)
			}
			if x.On {
				fill(im, image.Rect(0, n-max(3, n/16), n, n), amber)
			}
			return
		}
	}
	if x.Badge {
		c, ok := Color(x.Color)
		if !ok {
			c = dark
		}
		disc(im, s/2, s/2+s*0.02, s*0.42, rgb("#000000"), 0.25, 0, 0, 0)
		disc(im, s/2, s/2, s*0.41, white, 1, 0, 0, 0)
		if p, ok := find(x.Icon); ok {
			p.draw(im, image.Rect(n/4, n/4, n-n/4, n-n/4), &c)
		} else {
			strokePath(im, iconPath(x.Icon), s*0.25, s*0.25, s*0.5/24, 2.4, mix(c, rgb("#000000"), 0.12))
		}
		return
	}
	if x.Cut.Text != "" {
		shade(im, ink, func(im *image.RGBA, c color.Color) { x.Cut.draw(im, s, c) })
		return
	}
	if x.Press {
		in := s * 0.055
		c, a := white, 0.17
		if x.On {
			c, a, ink = amber, 1, dark
		}
		plate(im, in, in, s-in, s-in, s*0.2, c, a)
	}
	main := ink
	if c, ok := Color(x.Color); ok && !x.On {
		main = c
	}
	// Wysokości w częściach klawisza; wolne miejsce dzieli się po równo.
	type part struct {
		h    float64
		draw func(y, h float64)
	}
	var parts []part
	others := 0
	for _, t := range []string{x.Top, x.Low} {
		if t != "" {
			others++
		}
	}
	small := func(t string) part {
		return part{0.2, func(y, h float64) {
			shade(im, ink, func(im *image.RGBA, c color.Color) {
				text(im, t, false, s*0.19, s*0.155, s/2, y+h*0.5+s*0.066, s*wide, c)
			})
		}}
	}
	if x.Top != "" {
		parts = append(parts, small(x.Top))
	}
	// Długa nazwa pod samą ikoną zajmuje dwa wiersze, zamiast się ucinać.
	tall := x.Icon != "" && x.Big+x.Text+x.Top == "" && strings.Contains(x.Low, " ") && font.MeasureString(face(false, s*0.155), x.Low) > fixed.Int26_6(s*wide*64)
	if x.Icon != "" {
		h := 0.62
		if x.Big != "" || x.Text != "" {
			h = 0.34
		} else if others > 0 {
			h = 0.50 - 0.04*float64(others)
		}
		if tall {
			h = 0.40
		}
		parts = append(parts, part{h, func(y, h float64) {
			r := h / 2 * 0.98
			cy := y + h/2
			if x.Ring > 0 {
				ringArc(im, s/2, cy, r, s*0.05, x.Ring, main)
				r *= 0.58
			}
			if weather[x.Icon] {
				WeatherArt(im, x.Icon, s/2, cy, r, x.Night, false)
				return
			}
			shade(im, main, func(im *image.RGBA, c color.Color) { strokePath(im, iconPath(x.Icon), s/2-r, cy-r, r*2/24, 2.1, c) })
		}})
	}
	if x.Big != "" {
		size := 0.62
		switch {
		case x.Icon != "" || x.Text != "":
			size = 0.30
		case others == 2:
			size = 0.44
		case others == 1:
			size = 0.52
		}
		parts = append(parts, part{size * 0.86, func(y, h float64) {
			shade(im, main, func(im *image.RGBA, c color.Color) { middle(im, x.Big, s*size, s*0.2, s/2, y+h/2, s*wide, c) })
		}})
	}
	if x.Text != "" {
		h := 0.88 - 0.2*float64(others)
		if x.Icon != "" {
			h -= 0.34
		}
		if x.Big != "" {
			h -= 0.26
		}
		parts = append(parts, part{h, func(y, h float64) {
			shade(im, main, func(im *image.RGBA, c color.Color) {
				paragraph(im, x.Text, true, s*0.25, s*0.165, s/2, y, y+h, s*wide, c)
			})
		}})
	}
	if tall {
		parts = append(parts, part{0.42, func(y, h float64) {
			shade(im, ink, func(im *image.RGBA, c color.Color) {
				paragraph(im, x.Low, false, s*0.19, s*0.155, s/2, y, y+h, s*wide, c)
			})
		}})
	} else if x.Low != "" {
		parts = append(parts, small(x.Low))
	}
	sum := 0.0
	for _, p := range parts {
		sum += p.h
	}
	room := 0.9
	if x.Bar > 0 {
		room = 0.8
	}
	gap := max(room-sum, 0) / float64(len(parts)+1)
	y := 0.05 + gap
	if sum > room {
		y = 0.5 - sum/2
	}
	for _, p := range parts {
		p.draw(y*s, p.h*s)
		y += p.h + gap
	}
	if x.Bar > 0 {
		y, a, b := s*0.91, s*0.1, s*0.9
		plate(im, a, y-s*0.03, b, y+s*0.03, s*0.03, white, 0.28)
		plate(im, a, y-s*0.03, a+(b-a)*max(min(x.Bar, 1), 0.08), y+s*0.03, s*0.03, mix(main, white, 0), 1)
	}
}

var weather = map[string]bool{"sun": true, "moon": true, "sun-cloud": true, "moon-cloud": true, "cloud": true, "clouds": true, "fog": true, "rain": true, "drizzle": true, "downpour": true, "showers": true, "sleet": true, "snowfall": true, "storm": true}

// shade rysuje jasną treść z delikatnym cieniem pod spodem, żeby dało się ją czytać na każdym tle.
func shade(im *image.RGBA, c color.RGBA, f func(*image.RGBA, color.Color)) {
	if 299*int(c.R)+587*int(c.G)+114*int(c.B) > 110000 {
		low := *im // ten sam obraz, ale o parę punktów niżej
		low.Rect = low.Rect.Sub(image.Pt(0, max(1, im.Rect.Dx()/60)))
		f(&low, color.NRGBA{A: 105})
	}
	f(im, c)
}

// plate rysuje prostokąt z okrągłymi rogami.
func plate(im *image.RGBA, x1, y1, x2, y2, r float64, c color.RGBA, a float64) {
	r = min(r, (x2-x1)/2, (y2-y1)/2)
	b := image.Rect(int(x1), int(y1), int(x2)+1, int(y2)+1).Intersect(im.Bounds())
	for v := b.Min.Y; v < b.Max.Y; v++ {
		for u := b.Min.X; u < b.Max.X; u++ {
			px, py := float64(u)+0.5, float64(v)+0.5
			dx, dy := max(x1+r-px, px-x2+r, 0), max(y1+r-py, py-y2+r, 0)
			if k := min(max(r+0.5-math.Hypot(dx, dy), 0), 1); k > 0 {
				im.SetRGBA(u, v, mix(im.RGBAAt(u, v), c, k*a))
			}
		}
	}
}

// ringArc rysuje łuk postępu od góry, zgodnie ze wskazówkami zegara.
func ringArc(im *image.RGBA, x, y, r, w, k float64, c color.RGBA) {
	r -= w / 2
	for v := int(y - r - w); v <= int(y+r+w); v++ {
		for u := int(x - r - w); u <= int(x+r+w); u++ {
			if !image.Pt(u, v).In(im.Rect) {
				continue
			}
			dx, dy := float64(u)+0.5-x, float64(v)+0.5-y
			a := min(max(w/2+0.5-math.Abs(math.Hypot(dx, dy)-r), 0), 1)
			if a == 0 {
				continue
			}
			t := math.Atan2(dx, -dy) / (2 * math.Pi)
			if t < 0 {
				t++
			}
			if t <= k {
				im.SetRGBA(u, v, mix(im.RGBAAt(u, v), c, a))
			} else {
				im.SetRGBA(u, v, mix(im.RGBAAt(u, v), c, a*0.25))
			}
		}
	}
}
