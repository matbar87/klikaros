package render

import (
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/matbar87/klikaros/internal/lang"
)

// Theme to motyw: kolory stanów i sposób rysowania ikon.
type Theme struct {
	ID   string `json:"id"`
	Name string `json:"name"`

	colors map[string][2]string // stan → tło i kreska
	stripe string               // paski w stanie „brak sieci”
	width  float64              // mnożnik grubości kreski
	tone   float64              // przezroczystość wypełnienia (0 = sama kreska)
	hue    string               // "": jeden kolor, "tło" albo "kreska": kolor zależy od ikony
	glow   bool
	pixel  bool
	deep   float64 // jak bardzo kolorowe tło przechodzi z jasnego w ciemne; czarne zostaje czarne
}

// Themes to motywy do wyboru; pierwszy jest domyślny.
var Themes = []Theme{
	{ID: "", Name: "Klasyczny", colors: palette, stripe: "#2C3237", width: 1, deep: 0.5},
	{ID: "glebia", Name: "Głębia", stripe: "#232C34", width: 1.1, hue: "deep", deep: 1, colors: map[string][2]string{
		"on": {"#D97706", "#FFFFFF"}, "off": {"#1C242B", "#93A1AC"}, "info": {"#24425E", "#FFFFFF"}, "nav": {"#33476B", "#FFFFFF"}, "offline": {"#171D22", "#7C8A95"}}},
	{ID: "dwatony", Name: "Dwa tony", stripe: "#22364A", width: 1, tone: 0.32, deep: 0.7, colors: map[string][2]string{
		"on": {"#2F7BF5", "#FFFFFF"}, "off": {"#000000", "#8FB2D9"}, "info": {"#000000", "#DCE9F8"}, "nav": {"#243B53", "#FFFFFF"}, "offline": {"#000000", "#8FA3B5"}}},
	{ID: "kolorowy", Name: "Kolorowy", stripe: "#2B2B31", width: 1.12, hue: "tło", deep: 0.8, colors: map[string][2]string{
		"on": {"#D97706", "#FFFFFF"}, "off": {"#000000", "#8E8E93"}, "info": {"#000000", "#FFFFFF"}, "nav": {"#3A3A3C", "#FFFFFF"}, "offline": {"#000000", "#8E8E93"}}},
	{ID: "neon", Name: "Neon", stripe: "#15101F", width: 0.85, hue: "kreska", glow: true, colors: map[string][2]string{
		"on": {"#000000", "#FF3DCB"}, "off": {"#000000", "#6E6585"}, "info": {"#000000", "#5CF2FF"}, "nav": {"#000000", "#B7FF4A"}, "offline": {"#000000", "#6E6585"}}},
	{ID: "prosty", Name: "Prosty", stripe: "#1B2024", width: 1.12, hue: "kreska", colors: map[string][2]string{
		"on": {"#000000", "#FFB020"}, "off": {"#000000", "#7C868E"}, "info": {"#000000", "#FFFFFF"}, "nav": {"#000000", "#8AB4F8"}, "offline": {"#000000", "#7C868E"}}},
	{ID: "jasny", Name: "Jasny", stripe: "#D3D8DC", width: 1.1, tone: 0.16, deep: 0.3, colors: map[string][2]string{
		"on": {"#FFC933", "#231A00"}, "off": {"#F1F3F5", "#39434B"}, "info": {"#FFFFFF", "#14181B"}, "nav": {"#CFE0FF", "#0F2F66"}, "offline": {"#E4E8EB", "#5D6870"}}},
	{ID: "piksele", Name: "Piksele", stripe: "#1B3A1B", width: 1, pixel: true, colors: map[string][2]string{
		"on": {"#9BBC0F", "#0F380F"}, "off": {"#0F380F", "#8BAC0F"}, "info": {"#0F2A0F", "#C5E04A"}, "nav": {"#306230", "#D7EE7A"}, "offline": {"#0B240B", "#5E8B2E"}}},
}

// ThemeList podaje motywy z nazwami w wybranym języku.
func ThemeList() []Theme {
	out := slices.Clone(Themes)
	for i := range out {
		out[i].Name = lang.T(out[i].Name)
	}
	return out
}

// ThemeOK mówi, czy motyw istnieje.
func ThemeOK(id string) bool { return theme(id).ID == id }

func theme(id string) *Theme {
	for i := range Themes {
		if Themes[i].ID == id {
			return &Themes[i]
		}
	}
	return &Themes[0]
}

func (t *Theme) state(s string) (bg, fg color.RGBA) {
	c, ok := t.colors[s]
	if !ok {
		c = palette["empty"]
		if s != "empty" {
			c = t.colors["off"]
		}
	}
	bg, _ = Color(c[0])
	fg, _ = Color(c[1])
	return
}

// Kolory ikon w motywach kolorowych.
var hues = map[string]string{
	"lamp": "#CC7A00", "strip": "#D9480F", "sun": "#CC7A00", "scene": "#C2410C", "key": "#B7791F", "alert": "#D9480F",
	"plug": "#2B8A3E", "power": "#2B8A3E", "check": "#2B8A3E", "play": "#1E9E4A", "note": "#1E9E4A", "playlist": "#1E9E4A",
	"heart": "#D6336C", "heater": "#C92A2A", "kettle": "#C92A2A", "stop": "#C92A2A", "storm": "#7048E8",
	"cloud": "#1C7ED6", "rain": "#1C7ED6", "drop": "#1C7ED6", "snow": "#1098AD", "sun-cloud": "#CC7A00", "moon-cloud": "#4C51BF", "clouds": "#1C7ED6", "drizzle": "#1C7ED6", "downpour": "#1C7ED6",
	"showers": "#1C7ED6", "sleet": "#1098AD", "snowfall": "#1098AD", "wind": "#1098AD", "fan": "#1098AD", "fog": "#4C6E8A",
	"cast": "#7048E8", "tv": "#7048E8", "film": "#9C36B5", "image": "#9C36B5", "moon": "#4C51BF", "speaker": "#AE3EC9", "volume": "#AE3EC9",
	"mute": "#AE3EC9", "coffee": "#8A5A2B", "gate": "#5F6B75", "clock": "#0B7285", "timer": "#0B7285", "calendar": "#C92A2A", "thermometer": "#D9480F", "ac": "#1098AD", "vacuum": "#2B8A3E", "camera": "#4C6E8A", "wifi": "#1C7ED6",
	"trash": "#5F6B75", "bus": "#1C7ED6", "computer": "#4C51BF", "shield": "#2B8A3E", "radio": "#AE3EC9", "leaf": "#2B8A3E", "send": "#C2410C",
	"pill": "#D6336C", "tooth": "#1098AD", "paw": "#8A5A2B", "cart": "#C2410C", "bell": "#CC7A00", "people": "#1C7ED6", "user": "#1C7ED6", "globe": "#1C7ED6", "coins": "#B7791F", "gift": "#D6336C", "list": "#0B7285", "bolt": "#CC7A00",
}

// Ink dobiera do tła czytelny kolor napisu.
func Ink(bg color.RGBA) string {
	if 299*int(bg.R)+587*int(bg.G)+114*int(bg.B) > 140000 {
		return "#14181B"
	}
	return "#FFFFFF"
}

// bright rozjaśnia kolor, żeby świecił na czarnym tle.
func bright(c color.RGBA) color.RGBA {
	m := float64(max(c.R, c.G, c.B))
	f := func(v uint8) uint8 { return uint8(min(255, float64(v)/m*235+45)) }
	return color.RGBA{f(c.R), f(c.G), f(c.B), 255}
}

// Hue to barwa ikony albo pusty tekst.
func Hue(icon string) string { return hues[icon] }

// ground maluje tło klawisza.
func (t *Theme) ground(im *image.RGBA, bg color.RGBA) {
	if t.deep == 0 || max(bg.R, bg.G, bg.B) < 20 {
		fill(im, im.Bounds(), bg)
		return
	}
	white, black, n := rgb("#FFFFFF"), rgb("#05080C"), float64(im.Rect.Dx())
	gradient(im, mix(bg, white, 0.16*t.deep), bg, mix(bg, black, 0.34*t.deep))
	if t.deep >= 1 {
		glow(im, n*0.22, n*0.06, n*0.95, mix(bg, white, 0.5), 0.38)
	}
}

// sprite rysuje ikonę z pixels w kwadracie o boku size. Kratka ma całą liczbę punktów, więc wszystkie są równe.
func sprite(im *image.RGBA, rows []string, x, y, size float64, fg color.RGBA) {
	cell := max(1, int(size/16+0.5))
	ox, oy := int(x+size/2)-len(rows[0])*cell/2, int(y+size/2)-len(rows)*cell/2
	for j, row := range rows {
		for i, c := range row {
			r := image.Rect(ox+i*cell, oy+j*cell, ox+(i+1)*cell, oy+(j+1)*cell).Intersect(im.Bounds())
			switch {
			case r.Empty():
			case c == '#':
				fill(im, r, fg)
			case c == 'o':
				fill(im, r, mix(im.RGBAAt(r.Min.X, r.Min.Y), fg, 0.4))
			}
		}
	}
}

func (t *Theme) icon(im *image.RGBA, d string, x, y, scale, width float64, fg color.RGBA) {
	width *= t.width
	if t.pixel { // własna ścieżka modułu: siatka 17 × 17, potem powiększona bez wygładzania
		const n = 17
		cell := max(1, int(24*scale/n+0.5))
		small := image.NewRGBA(image.Rect(0, 0, n, n))
		strokePath(small, d, 0, 0, float64(n)/24, 1.75, color.RGBA{255, 255, 255, 255})
		ox, oy := int(x+12*scale)-n*cell/2, int(y+12*scale)-n*cell/2
		for j := range n {
			for i := range n {
				if small.RGBAAt(i, j).A > 105 {
					fill(im, image.Rect(ox+i*cell, oy+j*cell, ox+(i+1)*cell, oy+(j+1)*cell).Intersect(im.Bounds()), fg)
				}
			}
		}
		return
	}
	if t.tone > 0 {
		fillPath(im, d, x, y, scale, color.NRGBA{fg.R, fg.G, fg.B, uint8(t.tone * 255)})
	}
	if t.glow {
		for _, g := range []struct {
			w float64
			a uint8
		}{{6.5, 22}, {4.8, 34}, {3.4, 60}} {
			strokePath(im, d, x, y, scale, g.w, color.NRGBA{fg.R, fg.G, fg.B, g.a})
		}
	}
	strokePath(im, d, x, y, scale, width, fg)
	if t.glow { // jasny środek rurki
		mix := func(v uint8) uint8 { return uint8(math.Round(float64(v)*0.35 + 255*0.65)) }
		strokePath(im, d, x, y, scale, width*0.42, color.RGBA{mix(fg.R), mix(fg.G), mix(fg.B), 255})
	}
}
