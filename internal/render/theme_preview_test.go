package render

import (
	"image"
	"image/color"
	"image/draw"
	"os"
	"testing"
)

func TestThemePreview(t *testing.T) {
	to := os.Getenv("MOTYWY")
	if to == "" {
		t.Skip()
	}
	ks := []Look{{State: "on", Icon: "lamp", Label: "Salon"}, {State: "off", Icon: "plug", Label: "Biurko"}, {State: "info", Icon: "sun-cloud", Big: "", Label: "Jutro"}, {State: "info", Icon: "thermometer", Big: "22,4°", Label: "Sypialnia"}, {State: "nav", Icon: "home", Label: "Dom"}, {State: "on", Icon: "note", Label: "Spotify"}, {State: "offline", Icon: "speaker", Label: "Kuchnia"}, {State: "info", Text: "Trening Zosi", Label: "17:00"}, {State: "off", Icon: "heater", Label: "Grzejnik"}, {State: "on", Icon: "ac", Big: "21°", Label: "Klima"}}
	n, g := 152, 20
	out := image.NewRGBA(image.Rect(0, 0, len(ks)*(n+g)+g, len(Themes)*(n+g)+g))
	draw.Draw(out, out.Rect, image.NewUniform(color.RGBA{24, 26, 29, 255}), image.Point{}, draw.Src)
	for i, th := range Themes {
		for j, l := range ks {
			l.Theme = th.ID
			im := Key(l, n)
			draw.Draw(out, im.Rect.Add(image.Pt(g+j*(n+g), g+i*(n+g))), im, image.Point{}, draw.Src)
		}
	}
	save(t, to, out)
}
