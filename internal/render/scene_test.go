package render

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"testing"
)

// sheet rysuje widok tak, jak wygląda na panelu: klawisze w odstępach, z zaokrąglonymi rogami.
func sheet(b Back, items [6]Item, n int) *image.RGBA {
	b.Cols, b.Rows, b.Gap = 3, 2, 29.0/76
	g := int(float64(n) * b.Gap)
	out := image.NewRGBA(image.Rect(0, 0, 3*n+4*g, 2*n+3*g))
	draw.Draw(out, out.Rect, image.NewUniform(color.RGBA{24, 26, 29, 255}), image.Point{}, draw.Src)
	for i, x := range items {
		im := Key(Look{View: &Spot{b, i, x}}, n)
		draw.Draw(out, im.Rect.Add(image.Pt(g+i%3*(n+g), g+i/3*(n+g))), im, image.Point{}, draw.Src)
	}
	return out
}

func save(t *testing.T, name string, im image.Image) {
	t.Helper()
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, im); err != nil {
		t.Fatal(err)
	}
}

type view struct {
	b Back
	i [6]Item
}

func samples() []view {
	return []view{
		{Back{Kind: "sky", Sky: "sun", Hour: 2, Line: "22,24,20"}, [6]Item{{}, {Big: "21°", Low: "Warszawa"}, {Text: "Słonecznie", Low: "czuć 19°"}, {Top: "15:00", Icon: "sun", Big: "22°"}, {Top: "18:00", Icon: "sun-cloud", Big: "24°"}, {Top: "21:00", Icon: "moon", Big: "20°", Night: true}}},
		{Back{Kind: "sky", Sky: "rain", Hour: 2, Line: "12,11,9"}, [6]Item{{}, {Big: "12°", Low: "Warszawa"}, {Text: "Deszcz", Low: "czuć 9°"}, {Top: "15:00", Icon: "rain", Big: "12°"}, {Top: "18:00", Icon: "drizzle", Big: "11°"}, {Top: "21:00", Icon: "clouds", Big: "9°"}}},
		{Back{Kind: "sky", Sky: "moon-cloud", Hour: 0, Line: "3,1,-2"}, [6]Item{{}, {Big: "4°", Low: "Warszawa"}, {Text: "Małe zachmurzenie", Low: "czuć 1°"}, {Top: "0:00", Icon: "moon", Big: "3°", Night: true}, {Top: "3:00", Icon: "moon-cloud", Big: "1°", Night: true}, {Top: "6:00", Icon: "fog", Big: "−2°"}}},
		{Back{Kind: "sky", Sky: "snowfall", Hour: 1, Line: "-3,-2,-4"}, [6]Item{{}, {Big: "−3°", Low: "Warszawa"}, {Text: "Śnieg", Low: "czuć −8°"}, {Top: "15:00", Icon: "snowfall", Big: "−3°"}, {Top: "18:00", Icon: "sleet", Big: "−2°"}, {Top: "21:00", Icon: "storm", Big: "−4°"}}},
		{Back{Kind: "sky", Sky: "clear", Hour: 1}, [6]Item{{Big: "18"}, {Big: "42"}, {Top: "Sobota", Big: "2", Low: "stycznia"}, {Icon: "sun-cloud", Big: "21°"}, {Top: "19:30", Text: "Trening Zosi"}, {Icon: "thermometer", Big: "22,4°", Low: "Salon"}}},
		{Back{Kind: "tint", Color: "#2FA84F"}, [6]Item{{Icon: "leaf", Ring: 0.9}, {Text: "Dobre powietrze"}, {Text: "Można wietrzyć"}, {Top: "PM10", Big: "18", Low: "µg/m³", Bar: 0.36}, {Top: "PM2,5", Big: "9", Low: "µg/m³", Bar: 0.36}, {Top: "Dane z", Big: "14:00"}}},
		{Back{Kind: "tint", Color: "#C2410C"}, [6]Item{{Icon: "leaf", Ring: 0.3}, {Text: "Złe powietrze"}, {Text: "Nie otwieraj okien"}, {Top: "PM10", Big: "112", Low: "µg/m³", Bar: 1}, {Top: "PM2,5", Big: "74", Low: "µg/m³", Bar: 1}, {Top: "Dane z", Big: "14:00"}}},
		{Back{Kind: "cover", Art: "a:x"}, [6]Item{{Art: "a:x"}, {Text: "Nocny pociąg do Gdyni"}, {Text: "Zespół Przykład", Low: "Salon"}, {Icon: "back", Press: true}, {Icon: "pause", Press: true, On: true}, {Icon: "skip", Press: true}}},
		{Back{Kind: "cover", Art: "a:x", Big: true}, [6]Item{{}, {}, {Text: "Nocny pociąg do Gdyni", Low: "1:24"}, {}, {}, {Icon: "pause", Press: true, Ring: 0.4}}},
		{Back{Kind: "tint", Color: "#1683C4"}, [6]Item{{Top: "W pokoju", Big: "25°"}, {Top: "Ustawione", Big: "22°"}, {Icon: "snow", Low: "Chłodzenie"}, {Icon: "minus", Press: true}, {Icon: "power", Press: true, On: true}, {Icon: "plus", Press: true}}},
		{Back{Kind: "water", Color: "#1C86D1", Fill: 0.62}, [6]Item{{Icon: "washer", Low: "Pralka"}, {Top: "zostało", Big: "0:42"}, {Top: "koniec", Big: "15:20"}, {Top: "Program", Text: "Bawełna"}, {Big: "40°", Low: "1200 obr."}, {Icon: "pause", Press: true, Low: "Wstrzymaj"}}},
		{Back{Kind: "water", Color: "#D9580F", Fill: 0.35}, [6]Item{{Big: "4"}, {Big: "12"}, {Icon: "coffee", Low: "Herbata"}, {Big: "+1", Low: "minuta", Press: true}, {Icon: "pause", Press: true}, {Icon: "stop", Press: true}}},
		{Back{Kind: "tint", Color: "#8C3B4A"}, [6]Item{{Top: "Sobota", Big: "2", Low: "stycznia"}, {Text: "Dentysta, ul. Polna", Color: "#FFD9A0"}, {Top: "za", Big: "25 min", Low: "14:30"}, {Top: "17:00", Text: "Trening Zosi"}, {Top: "jutro 9:00", Text: "Przegląd auta"}, {Top: "pon. 8:15", Text: "Zebranie"}}},
		{Back{Kind: "burst", Color: "#D9580F", X: 0.5, Y: 0.5}, [6]Item{{Icon: "timer", Badge: true, Color: "#D9580F"}, {Cut: Cut{"HERB", -1, 0.44}}, {Cut: Cut{"ATA", 1, 0.44}}, {Cut: Cut{"KO", -1, 0.8}}, {Cut: Cut{"NI", 0, 0.8}}, {Cut: Cut{"EC", 1, 0.8}}}},
		{Back{Kind: "burst", Color: "#D9580F", X: 0.5, Y: 0.5, Fill: 1}, [6]Item{{Icon: "timer", Badge: true, Color: "#D9580F"}, {Cut: Cut{"HERB", -1, 0.44}}, {Cut: Cut{"ATA", 1, 0.44}}, {Cut: Cut{"KO", -1, 0.8}}, {Cut: Cut{"NI", 0, 0.8}}, {Cut: Cut{"EC", 1, 0.8}}}},
		{Back{Kind: "burst", Color: "#C4281F", X: 0.5, Y: 0.5}, [6]Item{{Icon: "alert", Badge: true, Color: "#C4281F"}, {Big: "Uwaga"}, {}, {Big: "Burza"}, {Big: "z gradem"}, {Big: "do 21:00"}}},
		{Back{Kind: "tint", Color: "#2B4C8C"}, [6]Item{{Big: "175", Low: "Centrum", Color: "#FFD23F"}, {Big: "18", Low: "Dworzec", Color: "#FFD23F"}, {Big: "S2", Low: "Lotnisko", Color: "#FFD23F"}, {Big: "3", Low: "min"}, {Big: "8", Low: "min"}, {Big: "21", Low: "min"}}},
	}
}

func TestScenePreview(t *testing.T) {
	to := os.Getenv("WIDOKI")
	if to == "" {
		t.Skip("bez WIDOKI")
	}
	art := image.NewRGBA(image.Rect(0, 0, 160, 160))
	gradient(art, rgb("#F2545B"), rgb("#F7B267"), rgb("#2D1E4F"))
	disc(art, 104, 62, 34, rgb("#FFF1C9"), 1, 0, 0, 0)
	shape(art, rgb("#2D1E4F"), 0, 160, 0, 110, 44, 74, 84, 118, 120, 92, 160, 128, 160, 160)
	Covers.mu.Lock()
	Covers.m["a:x"] = &cover{picture{im: art}, 1}
	Covers.mu.Unlock()
	n := 152
	all := samples()
	one := sheet(all[0].b, all[0].i, n).Rect
	cols := 3
	out := image.NewRGBA(image.Rect(0, 0, one.Dx()*cols+30*(cols+1), (one.Dy()+30)*((len(all)+cols-1)/cols)+30))
	draw.Draw(out, out.Rect, image.NewUniform(color.RGBA{70, 74, 80, 255}), image.Point{}, draw.Src)
	for i, v := range all {
		im := sheet(v.b, v.i, n)
		draw.Draw(out, im.Rect.Add(image.Pt(30+i%cols*(one.Dx()+30), 30+i/cols*(one.Dy()+30))), im, image.Point{}, draw.Src)
	}
	save(t, to, out)
}

// BenchmarkSheet rysuje od nowa sześć klawiszy widoku; tło jest za każdym razem inne.
func BenchmarkSheet(b *testing.B) {
	for _, v := range samples() {
		b.Run(v.b.Kind, func(b *testing.B) {
			for n := range b.N {
				v.b.X += float64(n+1) / 1e9
				sheet(v.b, v.i, 76)
			}
		})
	}
}

// Długa nazwa pod ikoną ma zmieścić się cała, w dwóch wierszach.
func TestLongLow(t *testing.T) {
	b := Back{Kind: "tint", Color: "#1683C4", Cols: 3, Rows: 2}
	ink := func(low string) (rows int) {
		im := Key(Look{View: &Spot{b, 0, Item{Icon: "ac", Low: low}}}, 76)
		for y := 40; y < 76; y++ {
			for x := range 76 {
				if c := im.RGBAAt(x, y); c.R > 200 && c.G > 200 {
					rows++
					break
				}
			}
		}
		return
	}
	if one, two := ink("Klima"), ink("Klimatyzator w sypialni"); two < one+6 {
		t.Errorf("wiersze z pismem: krótka nazwa %d, długa %d", one, two)
	}
}

// Księżyc zostaje księżycem, także gdy nikt nie powiedział, że jest noc.
func TestMoon(t *testing.T) {
	for _, sky := range []string{"moon", "moon-cloud"} {
		a, b := image.NewRGBA(image.Rect(0, 0, 60, 60)), image.NewRGBA(image.Rect(0, 0, 60, 60))
		WeatherArt(a, sky, 30, 30, 28, false, false)
		WeatherArt(b, sky, 30, 30, 28, true, false)
		if !bytes.Equal(a.Pix, b.Pix) {
			t.Error(sky)
		}
	}
}
