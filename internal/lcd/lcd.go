package lcd

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"sync"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// wires to połączenia ekranu z Raspberry Pi.
type wires interface {
	Reset(on bool) error
	Write(command bool, b []byte) error // command: linia DC w stanie niskim
	Touch() (x, y int, err error)
	Touched() (bool, error)
	Button(i int) (bool, error)
	Wait(time.Duration) error // czeka na zmianę dotyku albo przycisku, najwyżej tyle
	Close() error
}

// Screen to działający ekran.
type Screen struct {
	model Model
	conf  config.Screen
	size  image.Point

	mu     sync.Mutex // kolejność poleceń na SPI
	io     wires
	light  [256]uint8 // ściemnianie: te ekrany nie mają regulacji podświetlenia
	busy   bool       // na ekranie są krzyżyki, więc nikt inny nie rysuje
	taps   chan image.Point
	once   sync.Once
	closed chan struct{}
}

// Open włącza ekran z ustawień.
func Open(s config.Screen) (*Screen, error) {
	m, err := of(&s)
	if err != nil {
		return nil, err
	}
	w, err := connect(m)
	if err != nil {
		return nil, err
	}
	return start(m, s, w)
}

func start(m Model, s config.Screen, w wires) (*Screen, error) {
	l := &Screen{model: m, conf: s, size: m.Size, io: w, closed: make(chan struct{})}
	if s.Turn%180 != 0 {
		l.size = image.Pt(m.Size.Y, m.Size.X)
	}
	_ = l.SetBrightness(100)
	if err := l.init(); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func (l *Screen) init() error {
	if err := l.io.Reset(true); err != nil {
		return err
	}
	time.Sleep(20 * time.Millisecond)
	if err := l.io.Reset(false); err != nil {
		return err
	}
	time.Sleep(120 * time.Millisecond)
	for _, s := range l.model.Init {
		if s.cmd == 0x29 { // obraz włącza się na końcu, żeby nie było widać śmieci z pamięci
			if err := l.setup(); err != nil {
				return err
			}
		}
		if err := l.command(s.cmd, s.data...); err != nil {
			return err
		}
		time.Sleep(s.wait)
	}
	return nil
}

// setup ustawia kierunek i kolory, a potem czyści obraz.
func (l *Screen) setup() error {
	dir := madctl[l.conf.Turn/90%4]
	if l.model.Mirror {
		dir ^= mirror
	}
	if l.model.Swap != l.conf.Swap { // bez tego bitu kolory są dobre na prawdziwym ekranie, choć nakładki mają pole bgr
		dir |= bgr
	}
	if err := l.command(0x36, dir); err != nil {
		return err
	}
	if l.conf.Negative {
		cmd := byte(0x21)
		for _, s := range l.model.Init {
			if s.cmd == 0x21 { // ten model ma negatyw od początku
				cmd = 0x20
			}
		}
		if err := l.command(cmd); err != nil {
			return err
		}
	}
	all := image.Rectangle{Max: l.size}
	black := image.NewRGBA(all)
	return l.send(black, all)
}

// command wysyła polecenie z danymi; przy rejestrach 16-bitowych każdy bajt zajmuje dwa.
func (l *Screen) command(cmd byte, data ...byte) error {
	pad := func(b []byte) []byte {
		if !l.model.Wide {
			return b
		}
		out := make([]byte, 0, 2*len(b))
		for _, x := range b {
			out = append(out, 0, x)
		}
		return out
	}
	if err := l.io.Write(true, pad([]byte{cmd})); err != nil || len(data) == 0 {
		return err
	}
	return l.io.Write(false, pad(data))
}

func (l *Screen) Name() string       { return l.model.Name }
func (l *Screen) SendsRelease() bool { return true }
func (l *Screen) Size() image.Point  { return l.size }

// SetBrightness ściemnia obraz, bo podświetlenia nie da się zmienić. Silnik po zmianie rysuje wszystko od nowa.
func (l *Screen) SetBrightness(v int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := 0.25 + 0.75*float64(min(max(v, 0), 100))/100
	for i := range l.light {
		l.light[i] = uint8(float64(i)*k + 0.5)
	}
	return nil
}

// Draw wysyła zmienione części obrazu.
func (l *Screen) Draw(im *image.RGBA, parts []image.Rectangle) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.busy {
		return nil
	}
	for _, r := range parts {
		if err := l.send(im, r.Intersect(image.Rectangle{Max: l.size})); err != nil {
			return err
		}
	}
	return nil
}

// send przelicza fragment na kolory 16-bitowe i wysyła go; wymaga trzymania mu.
func (l *Screen) send(im *image.RGBA, r image.Rectangle) error {
	if r.Empty() {
		return nil
	}
	x1, y1 := r.Max.X-1, r.Max.Y-1
	err := errors.Join(l.command(0x2A, byte(r.Min.X>>8), byte(r.Min.X), byte(x1>>8), byte(x1)),
		l.command(0x2B, byte(r.Min.Y>>8), byte(r.Min.Y), byte(y1>>8), byte(y1)), l.command(0x2C))
	if err != nil {
		return err
	}
	out := make([]byte, 0, 2*r.Dx()*r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i := im.PixOffset(r.Min.X, y)
		for p := im.Pix[i : i+4*r.Dx()]; len(p) > 0; p = p[4:] {
			r, g, b := l.light[p[0]], l.light[p[1]], l.light[p[2]]
			out = append(out, r&0xF8|g>>5, g<<3&0xE0|b>>3)
		}
	}
	return l.io.Write(false, out)
}

func (l *Screen) Close() error {
	var err error
	l.once.Do(func() { close(l.closed); err = l.io.Close() })
	return err
}

// Events czyta dotyk i przyciski aż do zamknięcia ekranu.
func (l *Screen) Events() <-chan panel.Event {
	ch := make(chan panel.Event, 16)
	go func() {
		defer close(ch)
		f := finger{shape: l.conf.Shape()}
		buttons := make([]bool, len(l.model.Buttons))
		var raw []image.Point
		off, hot := 0, false // hot: palec leży na ekranie, choćby odczyt jeszcze się nie udał
		send := func(list []panel.Event) bool {
			for _, e := range list {
				e.At = time.Now()
				select {
				case ch <- e:
				case <-l.closed:
					return false
				}
			}
			return true
		}
		for {
			d := time.Minute
			if hot || f.down || off > 0 || len(raw) > 0 { // dotknięty ekran trzeba odczytywać cały czas
				d = 12 * time.Millisecond
			}
			if l.io.Wait(d) != nil {
				return
			}
			for i := range buttons {
				on, err := l.io.Button(i)
				if err != nil {
					return
				}
				if on != buttons[i] {
					buttons[i] = on
					if !send([]panel.Event{{Kind: panel.Round, Index: i, Down: on}}) {
						return
					}
				}
			}
			on, err := l.io.Touched()
			if err != nil {
				return
			}
			if hot = on; !on {
				if off++; off < 2 && len(raw) > 0 {
					continue // pojedyncze odskoczenie palca
				}
				tap := raw
				raw, off = nil, 0
				if c := l.tapping(); c != nil {
					f.down = false
					if len(tap) > 2 {
						select {
						case c <- middle(tap):
						default:
						}
					}
				} else if !send(f.up()) {
					return
				}
				continue
			}
			off = 0
			p, ok, err := l.read()
			if err != nil {
				return
			}
			if !ok {
				continue
			}
			raw = append(raw, p)
			if len(raw) < 2 || l.tapping() != nil { // pierwszy odczyt bywa przypadkowy
				if len(raw) > 400 {
					raw = raw[200:]
				}
				continue
			}
			if len(raw) > 3 {
				raw = raw[len(raw)-3:]
			}
			cal := l.model.Touch
			if l.conf.Touch != nil {
				cal = *l.conf.Touch
			}
			q := middle(raw)
			if !send(f.move(apply(cal, q.X, q.Y).turned(l.conf.Turn), time.Now())) {
				return
			}
		}
	}()
	return ch
}

func middle(p []image.Point) image.Point {
	x, y := make([]int, len(p)), make([]int, len(p))
	for i, q := range p {
		x[i], y[i] = q.X, q.Y
	}
	return image.Pt(median(x), median(y))
}

// read czyta miejsce dotknięcia trzy razy i odrzuca odczyt, w którym palec akurat się odrywał.
func (l *Screen) read() (image.Point, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var p [3]image.Point
	for i := range p {
		x, y, err := l.io.Touch()
		if err != nil {
			return image.Point{}, false, err
		}
		p[i] = image.Pt(x, y)
	}
	m := middle(p[:])
	for _, q := range p {
		if d := q.Sub(m); max(d.X, -d.X) > 150 || max(d.Y, -d.Y) > 150 {
			return m, false, nil
		}
	}
	return m, m.X > 20 && m.X < 4075 && m.Y > 20 && m.Y < 4075, nil
}

func (l *Screen) tapping() chan image.Point { l.mu.Lock(); defer l.mu.Unlock(); return l.taps }

const tapTime = 40 * time.Second // tyle czeka na dotknięcie jednego krzyżyka

// Calibrate pokazuje po kolei cztery krzyżyki i z dotknięć wylicza położenie dotyku.
func (l *Screen) Calibrate(ctx context.Context) ([6]float64, error) {
	var none [6]float64
	l.mu.Lock()
	if l.busy {
		l.mu.Unlock()
		return none, errors.New(lang.T("dotyk jest już ustawiany"))
	}
	l.busy, l.taps = true, make(chan image.Point, 1)
	taps := l.taps
	l.mu.Unlock()
	defer func() { l.mu.Lock(); l.busy, l.taps = false, nil; l.mu.Unlock() }()
	var raw []image.Point
	var want []point
	for i, p := range []point{{0.1, 0.12}, {0.9, 0.12}, {0.9, 0.88}, {0.1, 0.88}} {
		l.mu.Lock()
		err := l.send(cross(l.size, p, i), image.Rectangle{Max: l.size})
		l.mu.Unlock()
		if err != nil {
			return none, err
		}
		select {
		case r := <-taps:
			raw, want = append(raw, r), append(want, p.back(l.conf.Turn))
		case <-time.After(tapTime):
			return none, errors.New(lang.T("nikt nie dotknął krzyżyka"))
		case <-l.closed:
			return none, errors.New(lang.T("ekran został odłączony"))
		case <-ctx.Done():
			return none, ctx.Err()
		}
	}
	return solve(raw, want)
}

// cross rysuje krzyżyk i napis, co z nim zrobić.
func cross(size image.Point, p point, n int) *image.RGBA {
	im := image.NewRGBA(image.Rectangle{Max: size})
	draw.Draw(im, im.Rect, image.Black, image.Point{}, draw.Src)
	side := min(size.X, size.Y) * 2 / 3
	at := image.Rect(0, 0, side, side).Add(size.Sub(image.Pt(side, side)).Div(2))
	render.Tile(im, at, render.Look{State: "empty", Text: lang.T("Dotknij środka krzyżyka"), Label: string(rune('1'+n)) + " / 4"}, 50)
	x, y := int(p.x*float64(size.X)), int(p.y*float64(size.Y))
	for d := -14; d <= 14; d++ {
		for w := range 2 {
			im.Set(x+d, y+w, color.White)
			im.Set(x+w, y+d, color.White)
		}
	}
	return im
}
