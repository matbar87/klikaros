// Package render rysuje klawisze panelu i plansze na telewizor.
package render

import (
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

//go:embed fonts/semi-600.ttf
var ttf600 []byte

//go:embed fonts/semi-700.ttf
var ttf700 []byte

// Look to gotowy opis wyglądu jednego klawisza.
type Look struct {
	State string `json:"state,omitempty"` // on, off, info, nav, offline, empty
	Icon  string `json:"icon,omitempty"`  // nazwa z Icons albo ścieżka SVG zaczynająca się od M
	Big   string `json:"big,omitempty"`   // tekst zamiast ikony
	Label string `json:"label,omitempty"`
	Bg    string `json:"bg,omitempty"`
	Fg    string `json:"fg,omitempty"`
	Tint  string `json:"tint,omitempty"` // kolor ikony albo dużego tekstu, gdy ma być inny niż napisu
	Bar   *Bar   `json:"bar,omitempty"`
	Theme string `json:"theme,omitempty"`
	Full  bool   `json:"full,omitempty"`  // własna ikona zajmuje cały klawisz
	Mark  bool   `json:"mark,omitempty"`  // obrazek na cały klawisz dostaje bursztynowy pasek, np. playlista, która gra
	Part  int    `json:"part,omitempty"`  // 1–4: ćwiartka obrazka rozłożonego na cztery klawisze
	Text  string `json:"text,omitempty"`  // tekst w kilku wierszach zamiast ikony
	Frame bool   `json:"frame,omitempty"` // ramka wokół klawisza wybranego podczas ustawiania
	Lock  bool   `json:"lock,omitempty"`  // mała kłódka w rogu, gdy panel jest zablokowany
	Both  bool   `json:"both,omitempty"`  // ikona obok krótkiego dużego tekstu
	Cut   *Cut   `json:"cut,omitempty"`   // kawałek napisu, który zajmuje kilka klawiszy obok siebie
	View  *Spot  `json:"view,omitempty"`  // klawisz widoku na cały panel; reszta pól się nie liczy
	bare  bool   // samo tło
}

// Cut to litery na jednym klawiszu z napisu rozłożonego funkcją Spread.
type Cut struct {
	Text string  `json:"text"`
	Side int     `json:"side"` // -1: z prawej strony klawisza, 1: z lewej, żeby litery sąsiadów były blisko siebie
	Size float64 `json:"size"` // wielkość pisma jako część klawisza
}

// draw kładzie litery na klawiszu o boku s.
func (k *Cut) draw(im *image.RGBA, s float64, c color.Color) {
	size := s * min(max(k.Size, 0.1), 1)
	half := float64(font.MeasureString(face(true, size), k.Text)) / 128
	cx := s / 2
	if k.Side < 0 {
		cx = s*(1+wide)/2 - half
	} else if k.Side > 0 {
		cx = s*(1-wide)/2 + half
	}
	text(im, k.Text, true, size, size, cx, s/2+size*0.35, s, c)
}

// Spread rozkłada jedno słowo na tyle klawiszy, żeby żadna litera nie trafiła na przerwę między nimi. Zwraca nil, gdy jest za długie.
func Spread(word string, n int) []Look {
	r := []rune(strings.ToUpper(strings.TrimSpace(word)))
	out := make([]Look, n)
	if len(r) == 0 || n < 1 || strings.ContainsAny(string(r), " \t\n") {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	top := 1.0
	if b, _ := font.BoundString(face(true, 100), string(r)); b.Min.Y < fixed.I(-76) { // kropki i kreski nad literami też muszą się zmieścić
		top = 0.86
	}
	width := func(a, b int) float64 { return float64(font.MeasureString(face(true, 100), string(r[a:b]))) / 6400 }
	if len(r) < n {
		out[n/2].Cut = &Cut{string(r), 0, min(top, wide/width(0, len(r)))}
		return out
	}
	// Podział, w którym najszerszy kawałek jest jak najwęższy.
	var best []int
	most := math.Inf(1)
	var try func(at []int, from int, top float64)
	try = func(at []int, from int, high float64) {
		if len(at) == n-1 {
			if high = max(high, width(from, len(r))); high < most {
				most, best = high, append(slices.Clone(at), len(r))
			}
			return
		}
		for to := from + 1; to <= len(r)-(n-1-len(at)); to++ {
			if w := max(high, width(from, to)); w < most {
				try(append(at, to), to, w)
			}
		}
	}
	try(nil, 0, 0)
	size, from := min(top, wide/most), 0
	if size < 0.4 && n > 2 || size < 0.34 { // na dwóch klawiszach i tak są to duże litery
		return nil
	}
	for i, to := range best {
		c := &Cut{Text: string(r[from:to]), Size: size}
		if n > 1 && i == 0 {
			c.Side = -1
		} else if n > 1 && i == n-1 {
			c.Side = 1
		}
		out[i].Cut, from = c, to
	}
	return out
}

// Fits mówi, czy napis zmieści się w jednym wierszu klawisza pismem o wielkości size, liczonej w częściach klawisza.
func Fits(s string, size float64) bool {
	mu.Lock()
	defer mu.Unlock()
	return float64(font.MeasureString(face(true, 100), s))/6400*size <= wide-0.01
}

// Bar to wycinek paska poziomu, który zajmuje kilka klawiszy obok siebie.
type Bar struct {
	Fill float64 `json:"fill"` // zapełnienie tego klawisza, 0–1
}

// Panel rysuje obrazek klawisza w okienku, które pokazuje około 75 × 76 pikseli, i go nie skaluje.
// Czarne tło zlewa się z tą ramką; ciemnoszare świeciłoby jako mniejszy kwadrat.
var palette = map[string][2]string{
	"on":      {"#FFB020", "#1A1300"},
	"off":     {"#000000", "#9CA8B0"},
	"info":    {"#000000", "#EEF1F3"},
	"nav":     {"#1F5FD0", "#FFFFFF"},
	"offline": {"#000000", "#9CA8B0"},
	"empty":   {"#000000", "#7D888F"},
}

// Color czyta zapis #RRGGBB.
func Color(s string) (color.RGBA, bool) {
	if len(s) != 7 || s[0] != '#' {
		return color.RGBA{}, false
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}, err == nil
}

type faceKey struct {
	bold bool
	size int // w 1/4 piksela
}

var (
	mu    sync.Mutex // kroje pisma nie są bezpieczne współbieżnie
	faces = map[faceKey]font.Face{}
	fonts = sync.OnceValue(func() [2]*sfnt.Font {
		a, err := opentype.Parse(ttf600)
		if err != nil {
			panic(err)
		}
		b, err := opentype.Parse(ttf700)
		if err != nil {
			panic(err)
		}
		return [2]*sfnt.Font{a, b}
	})
)

func face(bold bool, size float64) font.Face {
	k := faceKey{bold, int(size*4 + 0.5)}
	if f := faces[k]; f != nil {
		return f
	}
	if len(faces) > 40 {
		clear(faces)
	}
	i := 0
	if bold {
		i = 1
	}
	f, err := opentype.NewFace(fonts()[i], &opentype.FaceOptions{Size: float64(k.size) / 4, DPI: 72})
	if err != nil {
		panic(err)
	}
	faces[k] = f
	return f
}

// fit zwraca największy rozmiar pisma, przy którym napis mieści się w maxW, ale nie mniejszy niż minSize.
func fit(s string, bold bool, size, minSize, maxW float64) float64 {
	for font.MeasureString(face(bold, size), s) > fixed.Int26_6(maxW*64) && size > minSize {
		size = max(minSize, size-0.5)
	}
	return size
}

// middle rysuje napis, którego cyfry i wielkie litery mają środek na wysokości cy, także gdy trzeba go zmniejszyć.
func middle(dst *image.RGBA, s string, size, minSize, cx, cy, maxW float64, c color.Color) {
	size = fit(s, true, size, minSize, maxW)
	text(dst, s, true, size, size, cx, cy+size*0.35, maxW, c) // wielkie litery mają 0,7 rozmiaru pisma
}

// text rysuje wyśrodkowany napis; zmniejsza go do minSize, a potem ucina wielokropkiem.
func text(dst *image.RGBA, s string, bold bool, size, minSize, cx, baseline, maxW float64, c color.Color) {
	f := face(bold, fit(s, bold, size, minSize, maxW))
	if font.MeasureString(f, s) > fixed.Int26_6(maxW*64) {
		r := []rune(s)
		for len(r) > 1 && font.MeasureString(f, strings.TrimSpace(string(r))+"…") > fixed.Int26_6(maxW*64) {
			r = r[:len(r)-1]
		}
		s = strings.TrimSpace(string(r)) + "…"
	}
	w := font.MeasureString(f, s)
	d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: f,
		Dot: fixed.Point26_6{X: fixed.Int26_6(cx*64) - w/2, Y: fixed.Int26_6(baseline * 64)}}
	d.DrawString(s)
}

// paragraph rysuje tekst w tylu wierszach, ile się zmieści, możliwie dużą czcionką.
func paragraph(dst *image.RGBA, s string, bold bool, size, minSize, cx, top, bottom, maxW float64, c color.Color) {
	var lines []string
	for ; ; size -= 1 {
		size = max(size, minSize)
		f := face(bold, size)
		fits := func(s string) bool { return font.MeasureString(f, s) <= fixed.Int26_6(maxW*64) }
		room := max(int((bottom-top)/(size*1.12)), 1)
		if size > minSize {
			words := strings.Fields(s)
			if lines = wrap(words, fits); len(lines) <= room && !slices.ContainsFunc(words, func(w string) bool { return !fits(w) }) {
				break
			}
			continue
		}
		lines = wrap(split(s, true, fits), fits) // słowo szersze niż klawisz dzieli się na wiersze
		if len(lines) > room {
			if tight := wrap(split(s, false, fits), fits); len(tight) < len(lines) { // pełniejsze wiersze mogą zmieścić całość
				lines = tight
			}
		}
		if len(lines) > room { // reszta trafia do ostatniego wiersza, który text utnie
			lines = append(lines[:room-1], strings.Join(lines[room-1:], " "))
		}
		break
	}
	h := size * 1.12
	y := top + (bottom-top-h*float64(len(lines)))/2 + size*0.9
	for i, l := range lines {
		text(dst, l, bold, size, size, cx, y+h*float64(i), maxW, c)
	}
}

// wrap układa słowa w wiersze.
func wrap(words []string, fits func(string) bool) []string {
	var lines []string
	for _, w := range words {
		if last := len(lines) - 1; last >= 0 && fits(lines[last]+" "+w) {
			lines[last] += " " + w
		} else {
			lines = append(lines, w)
		}
	}
	return lines
}

// split dzieli tekst na słowa, a te, które się nie mieszczą, na części z łącznikiem.
func split(s string, nice bool, fits func(string) bool) []string {
	words := strings.Fields(s)
	for i := 0; i < len(words); i++ {
		if n := cut(words[i], nice, fits); n > 0 {
			r := []rune(words[i])
			words[i] = hyphen(r[:n])
			words = slices.Insert(words, i+1, string(r[n:]))
		}
	}
	return words
}

func hyphen(r []rune) string { return strings.TrimSuffix(string(r), "-") + "-" }

// cut mówi, po której literze przenieść słowo, które się nie mieści. Zero oznacza, że nie trzeba albo się nie da.
// Ładny podział (nice) wypada po łączniku, który już jest w słowie, albo po samogłosce najbliżej środka, np. „Pralko-suszarka”,
// a zwykły zapełnia wiersz.
func cut(word string, nice bool, fits func(string) bool) int {
	r := []rune(word)
	if fits(word) {
		return 0
	}
	vowel := func(c rune) bool {
		switch unicode.ToLower(c) {
		case 'a', 'e', 'i', 'o', 'u', 'y', 'ą', 'ę', 'ó', 'ä', 'ö', 'ü':
			return true
		}
		return false
	}
	best, rank := 0, 0
	for n := 2; nice && n <= len(r)-2; n++ {
		far := max(2*n-len(r), len(r)-2*n)
		switch {
		case r[n-1] == '-':
			far -= len(r) // łącznik wygrywa z każdą samogłoską
		case n > len(r)-3 || !vowel(r[n-1]) || !unicode.IsLetter(r[n]) || vowel(r[n]):
			continue
		}
		if (best == 0 || far < rank) && fits(hyphen(r[:n])) && fits(string(r[n:])) {
			best, rank = n, far
		}
	}
	for n := len(r) - 1; best == 0 && n > 1; n-- { // ile się zmieści
		if fits(hyphen(r[:n])) {
			best = n
		}
	}
	return best
}

func fill(dst *image.RGBA, r image.Rectangle, c color.Color) {
	draw.Draw(dst, r, image.NewUniform(c), image.Point{}, draw.Src)
}

func iconPath(name string) string {
	if p, ok := Icons[name]; ok {
		return p
	}
	if len(name) > 1 && (name[0] == 'M' || name[0] == 'm') {
		return name
	}
	return Icons["puzzle"]
}

// Key rysuje klawisz o boku n pikseli.
func Key(l Look, n int) *image.RGBA {
	mu.Lock()
	defer mu.Unlock()
	im := drawKey(l, n)
	marks(im, l, im.Bounds(), 0)
	if l.Bar == nil && l.Part == 0 {
		round(im, float64(n)*0.14)
	}
	return im
}

// Sheet rysuje klawisze obok siebie, w rzędach po cols, tak jak leżą na panelu.
func Sheet(looks []Look, cols, n int) *image.RGBA {
	gap := n / 9
	im := image.NewRGBA(image.Rect(0, 0, cols*(n+gap)+gap, (len(looks)+cols-1)/cols*(n+gap)+gap))
	fill(im, im.Bounds(), color.RGBA{0x17, 0x1A, 0x1D, 0xFF})
	for i, l := range looks {
		at := image.Pt(gap+i%cols*(n+gap), gap+i/cols*(n+gap))
		draw.Draw(im, image.Rectangle{at, at.Add(image.Pt(n, n))}, Key(l, n), image.Point{}, draw.Over)
	}
	return im
}

// marks rysuje ramkę i pasek poziomu w widocznej części w, a przy krawędziach także w zapasie o szerokości out.
func marks(im *image.RGBA, l Look, w image.Rectangle, out int) {
	all := w.Inset(-out)
	if l.Frame {
		d := max(3, w.Dx()/15)
		c, _ := Color("#FFB020")
		if im.RGBAAt(w.Min.X+d, w.Min.Y+w.Dy()/2) == c { // na takim samym tle nie byłoby jej widać
			c, _ = Color("#FFFFFF")
		}
		in := w.Inset(d)
		for _, r := range []image.Rectangle{{all.Min, image.Pt(all.Max.X, in.Min.Y)}, {image.Pt(all.Min.X, in.Max.Y), all.Max}, {all.Min, image.Pt(in.Min.X, all.Max.Y)}, {image.Pt(in.Max.X, all.Min.Y), all.Max}} {
			fill(im, r, c)
		}
	}
	if l.Lock {
		r := float64(w.Dx()) * 0.15
		x, y := float64(w.Max.X)-r, float64(w.Min.Y)+r
		dark, _ := Color("#14181B")
		for py := int(y - r - 1); py <= int(y+r+1); py++ {
			for px := int(x - r - 1); px <= int(x+r+1); px++ {
				k := min(max(r+0.5-math.Hypot(float64(px)+0.5-x, float64(py)+0.5-y), 0), 1)
				if k > 0 && image.Pt(px, py).In(im.Rect) {
					im.SetRGBA(px, py, mix(im.RGBAAt(px, py), dark, k))
				}
			}
		}
		amber, _ := Color("#FFB020")
		theme("").icon(im, Icons["lock"], x-r*0.75, y-r*0.75, r*1.5/24, 2.6, amber)
	}
	if l.Bar != nil && l.Big != "" { // poziom, który zmienia pokrętło: wartość i cienki pasek u góry
		amber, _ := Color("#FFB020")
		grey, _ := Color("#3A434A")
		x := w.Min.X + int(min(max(l.Bar.Fill, 0), 1)*float64(w.Dx())+0.5)
		top := image.Rect(all.Min.X, all.Min.Y, all.Max.X, w.Min.Y+w.Dy()/11)
		fill(im, top, grey)
		if x > w.Min.X {
			top.Max.X = x
			fill(im, top, amber)
		}
	}
}

const bleed = 6 // tyle pikseli wokół okienka dostaje tło klawisza, bo pod kątem widać trochę więcej

// Paint rysuje klawisz na wspólnym ekranie. Tło wypełnia całe okienko win, a rysunek o boku size jest w jego środku,
// o ile mieści się w obszarze can, który da się zmienić.
func Paint(dst *image.RGBA, win, can image.Rectangle, l Look, size int) {
	mu.Lock()
	defer mu.Unlock()
	paint(dst, win, can, l, size, bleed)
}

// Tile rysuje klawisz na ekranie dotykowym: w całym polu at, z małym odstępem od sąsiadów i zaokrąglonymi rogami.
// size to wielkość rysunku w procentach, tak jak przy klawiszach panelu; 0 to domyślna.
func Tile(dst *image.RGBA, at image.Rectangle, l Look, size int) {
	mu.Lock()
	defer mu.Unlock()
	fill(dst, at, color.Black)
	win := at
	if l.View != nil { // jeden obraz na całym ekranie, bez ramek
		v := *l.View
		v.Back.Gap, v.Back.GapY = 0, float64(at.Dy()-at.Dx())/float64(at.Dx())
		l.View = &v
		side := min(at.Dx(), at.Dy())
		paint(dst.SubImage(at).(*image.RGBA), at, at, l, side-max(2, side/24), 0)
		return
	}
	if l.Part == 0 { // okładka na czterech polach nie ma odstępów
		win = at.Inset(max(1, at.Dx()/60))
	}
	side := min(win.Dx(), win.Dy())
	if size >= 40 {
		side = side * min(size, 80) / 80
	}
	part := dst.SubImage(at).(*image.RGBA)
	paint(part, win, win, l, side, 0)
	if l.Part > 0 || l.Bar != nil && l.Big == "" {
		return
	}
	edge, _ := Color("#333B41")
	corners(part, win, float64(side)*0.1, edge, l.State != "empty" || l.Big != "" || l.Icon != "")
}

// corners zaokrągla rogi pola i obrysowuje je cienką linią, bo na czarnym tle nie byłoby widać, gdzie kończy się klawisz.
func corners(im *image.RGBA, w image.Rectangle, r float64, edge color.RGBA, line bool) {
	for y := w.Min.Y; y < w.Max.Y; y++ {
		for x := w.Min.X; x < w.Max.X; x++ {
			if x == w.Min.X+int(r)+1 && y > w.Min.Y+int(r) && y < w.Max.Y-int(r)-1 {
				x = w.Max.X - int(r) - 1 // środek bez zmian
			}
			dx := max(float64(w.Min.X)+r-float64(x)-0.5, float64(x)+0.5-float64(w.Max.X)+r, 0)
			dy := max(float64(w.Min.Y)+r-float64(y)-0.5, float64(y)+0.5-float64(w.Max.Y)+r, 0)
			d := r - math.Hypot(dx, dy) // odległość od brzegu, ujemna na zewnątrz
			if d >= 1.5 {
				continue
			}
			c := im.RGBAAt(x, y)
			if k := min(max(1.5-d, 0), 1); line && d > 0 && uint(c.R)+uint(c.G)+uint(c.B) < 90 {
				c = mix(c, edge, k)
			}
			im.SetRGBA(x, y, mix(c, color.RGBA{A: 255}, min(max(0.5-d, 0), 1)))
		}
	}
}

func mix(a, b color.RGBA, k float64) color.RGBA {
	f := func(a, b uint8) uint8 { return uint8(float64(a)*(1-k) + float64(b)*k) }
	return color.RGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 255}
}

func paint(dst *image.RGBA, win, can image.Rectangle, l Look, size, bleed int) {
	area := win.Inset(-bleed).Intersect(dst.Bounds())
	if l.View != nil {
		l.View.put(dst, win, area, size)
		marks(dst, l, win, bleed)
		return
	}
	put := func(src *image.RGBA, at image.Point) {
		r := src.Bounds().Add(at).Intersect(area)
		draw.Draw(dst, r, src, r.Min.Sub(at), draw.Src)
	}
	_, own := find(l.Icon)
	back := l
	back.bare, back.Bar = true, nil
	put(drawKey(back, max(area.Dx(), area.Dy())), area.Min)
	whole := own && (l.Part > 0 || l.Full && l.Big == "" && l.Text == "")
	see := win.Intersect(can)
	if whole {
		size = min(max(win.Dx(), win.Dy()), see.Dx()+bleed, see.Dy()+bleed)
	}
	if l.Frame && !whole { // napis nie może dotykać ramki
		size = min(size, win.Dx()-2*max(3, win.Dx()/15))
	}
	// Napis kończy się trochę nad dolną krawędzią rysunku, a po bokach zostaje margines.
	room := see.Inset(-size / 20)
	if whole {
		room = can
	}
	at := win.Min.Add(win.Size().Sub(image.Pt(size, size)).Div(2))
	at.X = max(at.X, room.Min.X)
	at.Y = min(at.Y, room.Max.Y-size)
	if whole && l.Part > 0 && bleed == 0 { // ćwiartki stykają się w środku, a to, co wystaje, jest na brzegach okładki
		size, at = max(win.Dx(), win.Dy()), win.Min
		if l.Part%2 == 1 {
			at.X = win.Max.X - size
		}
		if l.Part <= 2 {
			at.Y = win.Max.Y - size
		}
	}
	switch {
	case l.Bar != nil && l.Big == "":
		strip := drawKey(l, size)
		for y := range size { // pasek ciągnie się przez całą szerokość kilku klawiszy
			for x := area.Min.X; x < area.Max.X; x++ {
				sx := min(max((x-see.Min.X)*size/see.Dx(), 0), size-1)
				if p := image.Pt(x, at.Y+y); p.In(area) {
					dst.SetRGBA(p.X, p.Y, strip.RGBAAt(sx, y))
				}
			}
		}
	case whole:
		put(drawKey(l, size), at)
	default: // bez tła, bo jego wzór ma już całe okienko
		im, empty := drawKey(l, size), drawKey(back, size)
		for y := range size {
			for x := range size {
				if c, p := im.RGBAAt(x, y), at.Add(image.Pt(x, y)); c != empty.RGBAAt(x, y) && p.In(area) {
					dst.SetRGBA(p.X, p.Y, c)
				}
			}
		}
	}
	marks(dst, l, win, bleed)
}

// round zaokrągla rogi czernią, żeby kolorowy kafel wyglądał w większym okienku na zamierzony.
func round(im *image.RGBA, r float64) {
	n := im.Rect.Dx()
	for y := range int(r) + 1 {
		for x := range int(r) + 1 {
			k := min(max(r+0.5-math.Hypot(r-float64(x)-0.5, r-float64(y)-0.5), 0), 1)
			if float64(x)+0.5 > r || float64(y)+0.5 > r || k == 1 {
				continue
			}
			for _, p := range [4][2]int{{x, y}, {n - 1 - x, y}, {x, n - 1 - y}, {n - 1 - x, n - 1 - y}} {
				c := im.RGBAAt(p[0], p[1])
				im.SetRGBA(p[0], p[1], color.RGBA{uint8(float64(c.R) * k), uint8(float64(c.G) * k), uint8(float64(c.B) * k), 255})
			}
		}
	}
}

// wide to największa szerokość napisu. Pod kątem widać o parę pikseli mniej z jednej strony klawisza.
const wide = 0.9

func drawKey(l Look, n int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, n, n))
	if l.View != nil {
		l.View.put(im, im.Rect, im.Rect, n)
		return im
	}
	t := theme(l.Theme)
	bg, fg := t.state(l.State)
	pic, own := find(l.Icon)
	if h, ok := Color(hues[l.Icon]); ok && l.State != "off" && l.State != "offline" && l.Bg == "" {
		switch {
		case t.hue == "tło" && l.State == "on":
			bg = h
		case t.hue == "deep" && (l.State == "on" || l.State == "info"):
			if weather[l.Icon] {
				h = rgb("#1C7ED6")
			}
			if bg = mix(h, rgb("#FFFFFF"), 0.08); l.State == "info" {
				bg = mix(h, rgb("#14202B"), 0.55)
			}
		case t.hue == "tło" && l.State == "info", t.hue == "kreska":
			fg = bright(h)
		}
	}
	if c, ok := Color(l.Bg); ok {
		bg = c
	}
	if c, ok := Color(l.Fg); ok {
		fg = c
	}
	ink := fg
	if c, ok := Color(l.Tint); ok {
		ink = c
	}
	t.ground(im, bg)
	s := float64(n)
	if l.Bar != nil && l.Big == "" {
		amber, dark := t.state("on")
		if t.hue == "kreska" { // tło jest czarne w każdym stanie
			amber = dark
		}
		x := int(min(max(l.Bar.Fill, 0), 1)*s + 0.5)
		fill(im, image.Rect(0, n/3, x, n-n/3), amber)
		grey, _ := Color("#3A434A")
		fill(im, image.Rect(x, n/3, n, n-n/3), grey)
		return im
	}
	if l.State == "offline" && l.Bg == "" {
		stripe, _ := Color(t.stripe)
		w := max(4, n/7)
		for y := range n {
			for x := range n {
				if (x+y)/w%2 == 1 {
					im.SetRGBA(x, y, stripe)
				}
			}
		}
	}
	if l.bare {
		return im
	}
	if own && l.Part > 0 {
		b := pic.im.Bounds()
		h, i := b.Dx()/2, (l.Part-1)&3
		xdraw.CatmullRom.Scale(im, im.Bounds(), pic.im, image.Rect(0, 0, h, h).Add(image.Pt(i%2*h, i/2*h)), draw.Over, nil)
		return im
	}
	if l.Cut != nil {
		l.Cut.draw(im, s, ink)
		return im
	}
	if l.Text != "" {
		bottom := s * 0.93
		if l.Label != "" {
			bottom = s * 0.71
			text(im, l.Label, false, s*0.2, s*0.17, s/2, s*0.88, s*wide, fg)
		}
		paragraph(im, l.Text, true, s*0.27, s*0.17, s/2, s*0.07, bottom, s*wide, ink)
		return im
	}
	icon := l.Icon != "" && l.Big == ""
	var tint *color.RGBA
	if own && pic.mono {
		tint = &ink
	}
	if own && icon && l.Full {
		pic.draw(im, im.Bounds(), tint)
		shade, pen := color.Color(color.NRGBA{0, 0, 0, 165}), color.Color(color.White)
		if l.Mark {
			shade, pen = color.RGBA{0xFF, 0xB0, 0x20, 255}, color.RGBA{0x1A, 0x13, 0, 255}
		}
		if l.Label == "" && l.Mark {
			fill(im, image.Rect(0, n-n/8, n, n), shade)
		}
		if l.Label != "" { // napis na półprzezroczystym pasku
			// Tytuł, który się nie mieści, dostaje drugi wiersz.
			long := strings.Contains(strings.TrimSpace(l.Label), " ") && fit(l.Label, false, s*0.235, s*0.185, s*wide) <= s*0.185
			strip := n * 30 / 100
			if long {
				strip = n * 46 / 100
			}
			draw.Draw(im, image.Rect(0, n-strip, n, n), image.NewUniform(shade), image.Point{}, draw.Over)
			if long {
				paragraph(im, l.Label, false, s*0.2, s*0.175, s/2, s*0.55, s*0.97, s*wide, pen)
			} else {
				text(im, l.Label, false, s*0.235, s*0.19, s/2, s*0.91, s*wide, pen)
			}
		}
		return im
	}
	glyph := func(x, y, size, width float64) {
		if !own {
			name := l.Icon
			if Icons[name] == "" && iconPath(name) == Icons["puzzle"] {
				name = "puzzle"
			}
			if rows := pixels[name]; t.pixel && rows != nil {
				sprite(im, rows, x, y, size, ink)
				return
			}
			if t.deep >= 1 {
				if weather[l.Icon] && l.Tint == "" && l.Fg == "" && l.State != "off" && l.State != "offline" { // pogoda w swoich kolorach
					WeatherArt(im, l.Icon, x+size/2, y+size/2, size*0.52, false, false)
					return
				}
				shade(im, ink, func(im *image.RGBA, c color.Color) {
					r, g, b, a := c.RGBA()
					strokePath(im, iconPath(l.Icon), x, y, size/24, width*t.width, color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)})
				})
				return
			}
			t.icon(im, iconPath(l.Icon), x, y, size/24, width, ink)
			return
		}
		pic.draw(im, image.Rect(int(x+0.5), int(y+0.5), int(x+size+0.5), int(y+size+0.5)), tint)
	}
	switch {
	case l.Label == "" && icon:
		glyph(s*0.18, s*0.18, s*0.64, 1.9)
	case l.Label == "":
		middle(im, l.Big, s*0.62, s*0.24, s/2, s*0.5, s*wide, ink)
	case font.MeasureString(face(false, s*0.17), l.Label) > fixed.Int26_6(s*wide*64): // długa nazwa dostaje drugi wiersz kosztem ikony
		switch {
		case l.Both && l.Icon != "" && l.Big != "":
			glyph(s*0.08, s*0.05, s*0.37, 2)
			middle(im, l.Big, s*0.32, s*0.18, s*0.72, s*0.24, s*0.48, ink)
		case icon:
			glyph(s*0.3, s*0.05, s*0.4, 2.2)
		default:
			middle(im, l.Big, s*0.38, s*0.22, s/2, s*0.25, s*wide, ink)
		}
		paragraph(im, l.Label, false, s*0.2, s*0.17, s/2, s*0.48, s*0.97, s*wide, fg)
	default:
		if l.Both && l.Icon != "" && l.Big != "" {
			glyph(s*0.05, s*0.14, s*0.42, 2)
			middle(im, l.Big, s*0.34, s*0.18, s*0.73, s*0.36, s*0.48, ink)
		} else if icon {
			glyph(s*0.235, s*0.085, s*0.53, 2)
		} else {
			middle(im, l.Big, s*0.46, s*0.22, s/2, s*0.35, s*wide, ink)
		}
		text(im, l.Label, false, s*0.235, s*0.17, s/2, s*0.86, s*wide, fg)
	}
	return im
}

// Board to plansza wyświetlana na telewizorze.
type Board struct {
	Title string      `json:"title"`
	Note  string      `json:"note"`
	Items []BoardItem `json:"items"`
}

type BoardItem struct {
	Icon  string `json:"icon"`
	Big   string `json:"big"`
	Label string `json:"label"`
}

// DrawBoard rysuje planszę 1280 × 720.
func DrawBoard(b Board) *image.RGBA {
	mu.Lock()
	defer mu.Unlock()
	const w, h = 1280, 720
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	bg, _ := Color("#14181B")
	fg, _ := Color("#EEF1F3")
	dim, _ := Color("#C3CCD2")
	amber, _ := Color("#FFB020")
	fill(im, im.Bounds(), bg)
	text(im, b.Title, true, 64, 30, w/2, 110, w-120, fg)
	items := b.Items[:min(len(b.Items), 6)]
	if n := len(items); n > 0 {
		cols := min(n, 3)
		rows := (n + cols - 1) / cols
		cw, ch := float64(w-160)/float64(cols), 480/float64(rows)
		for i, it := range items {
			cx := 80 + cw*(float64(i%cols)+0.5)
			y := 150 + ch*float64(i/cols)
			size := min(ch*0.36, 130)
			if it.Icon != "" {
				strokePath(im, iconPath(it.Icon), cx-size/2, y+ch*0.04, size/24, 1.6, amber)
			}
			text(im, it.Big, true, min(ch*0.30, 100), 24, cx, y+ch*0.70, cw-24, fg)
			text(im, it.Label, false, 32, 18, cx, y+ch*0.90, cw-24, dim)
		}
	}
	text(im, b.Note, false, 28, 18, w/2, 684, w-120, dim)
	return im
}
