package lcd

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/panel"
)

// board udaje ekran: pamięta obraz w takim układzie, w jakim widzi go sterownik, i dotyk.
type board struct {
	noise   int // tyle pierwszych odczytów dotyku jest przypadkowych
	mu      sync.Mutex
	wide    bool
	native  image.Point // ekran stojący
	mem     map[image.Point]uint16
	cmd     byte
	arg     []byte
	dir     byte
	cols    [2]int
	rows    [2]int
	at      image.Point
	on      bool
	reset   int
	down    bool
	raw     image.Point
	button  [3]bool
	wake    chan struct{}
	stop    chan struct{}
	maxRead int
}

func (b *board) Reset(on bool) error {
	if on {
		b.reset++
	}
	return nil
}

func (b *board) Write(command bool, d []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if command {
		b.cmd, b.arg = d[len(d)-1], nil
		if b.wide && (len(d) != 2 || d[0] != 0) {
			return errors.New("zły rejestr")
		}
		switch b.cmd {
		case 0x29:
			b.on = true
		case 0x2C:
			b.at = image.Pt(b.cols[0], b.rows[0])
		}
		return nil
	}
	if b.cmd == 0x2C {
		for ; len(d) > 1; d = d[2:] {
			x, y := b.at.X, b.at.Y
			if b.dir&0x20 != 0 {
				x, y = y, x
			}
			if b.dir&0x40 != 0 {
				x = b.native.X - 1 - x
			}
			if b.dir&0x80 != 0 {
				y = b.native.Y - 1 - y
			}
			b.mem[image.Pt(x, y)] = uint16(d[0])<<8 | uint16(d[1])
			if b.at.X++; b.at.X > b.cols[1] {
				b.at.X = b.cols[0]
				b.at.Y++
			}
		}
		return nil
	}
	if b.wide {
		n := make([]byte, 0, len(d)/2)
		for i := 1; i < len(d); i += 2 {
			n = append(n, d[i])
		}
		d = n
	}
	pair := func() [2]int { return [2]int{int(d[0])<<8 | int(d[1]), int(d[2])<<8 | int(d[3])} }
	switch b.cmd {
	case 0x36:
		b.dir = d[0]
	case 0x2A:
		b.cols = pair()
	case 0x2B:
		b.rows = pair()
	}
	return nil
}

func (b *board) Touch() (int, int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.noise > 0 {
		b.noise--
		return b.raw.X + 1000*(b.noise%2), b.raw.Y, nil
	}
	return b.raw.X, b.raw.Y, nil
}
func (b *board) Touched() (bool, error) { b.mu.Lock(); defer b.mu.Unlock(); return b.down, nil }
func (b *board) Button(i int) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.button[i], nil
}
func (b *board) Close() error { close(b.stop); return nil }
func (b *board) Wait(d time.Duration) error {
	select {
	case <-b.stop:
		return errors.New("zamknięty")
	case <-b.wake:
	case <-time.After(d):
	}
	return nil
}
func (b *board) set(f func()) {
	b.mu.Lock()
	f()
	b.mu.Unlock()
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *board) pixel(x, y int) uint16 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mem[image.Pt(x, y)]
}

// touchAt dotyka miejsca na leżącym ekranie, jak to widzi fabryczny układ dotyku.
func (b *board) touchAt(m Model, p point) {
	t := m.Touch
	det := t[0]*t[4] - t[1]*t[3]
	x, y := p.x-t[2], p.y-t[5]
	b.set(func() {
		b.raw = image.Pt(int((x*t[4]-y*t[1])/det+0.5), int((y*t[0]-x*t[3])/det+0.5))
		b.down = true
	})
}

func newBoard(m Model) *board {
	return &board{wide: m.Wide, native: image.Pt(m.Size.Y, m.Size.X), mem: map[image.Point]uint16{}, wake: make(chan struct{}, 1), stop: make(chan struct{})}
}

func fake(t *testing.T, id string, s config.Screen) (*Screen, *board, Model) {
	t.Helper()
	m, ok := find(id)
	if !ok {
		t.Fatal(id)
	}
	b := newBoard(m)
	s.Kind, s.Model = config.GPIO, id
	l, err := start(m, s, b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l, b, m
}

func TestModels(t *testing.T) {
	if len(Models) != len(config.Models) {
		t.Fatal("listy modeli się różnią")
	}
	var wg sync.WaitGroup
	for _, m := range Models {
		if n, ok := config.Models[m.ID]; !ok || n != len(m.Buttons) {
			t.Errorf("%s: %d przycisków", m.ID, n)
		}
		wg.Go(func() {
			_, b, _ := fake(t, m.ID, config.Screen{})
			if b.reset != 1 || !b.on || b.dir != 0x28 || len(b.mem) != m.Size.X*m.Size.Y {
				t.Errorf("%s: %d %v %x %d", m.ID, b.reset, b.on, b.dir, len(b.mem))
			}
		})
	}
	wg.Wait()
}

// Obraz obraca się zgodnie z ruchem wskazówek, a dotyk razem z nim.
func TestTurn(t *testing.T) {
	// Lewy górny róg obrazu leży kolejno w tych miejscach stojącego ekranu.
	corner := map[int]image.Point{0: {0, 0}, 90: {319, 0}, 180: {319, 479}, 270: {0, 479}}
	var wg sync.WaitGroup
	for turn, want := range corner {
		wg.Go(func() {
			l, b, m := fake(t, "ws35a", config.Screen{Turn: turn, Grid: "4x3"})
			im := image.NewRGBA(image.Rectangle{Max: l.Size()})
			for i := 3; i < len(im.Pix); i += 4 {
				im.Pix[i] = 255
			}
			im.Set(0, 0, color.RGBA{255, 0, 0, 255})
			im.Set(1, 0, color.RGBA{0, 255, 0, 255})
			if err := l.Draw(im, []image.Rectangle{im.Rect}); err != nil {
				t.Error(err)
			}
			if c := b.pixel(want.X, want.Y); c != 0xF800 {
				t.Errorf("%d: róg %04x", turn, c)
			}
			// To samo miejsce w układzie dotyku: leżący ekran ma szerokość wzdłuż dłuższego boku stojącego.
			ev := l.Events()
			b.touchAt(m, point{(float64(want.Y) + 0.5) / 480, (float64(want.X) + 0.5) / 320})
			time.Sleep(60 * time.Millisecond)
			b.set(func() { b.down = false })
			if e := <-ev; e.Kind != panel.Key || e.Index != 0 || !e.Down {
				t.Errorf("%d: dotyk %+v", turn, e)
			}
			if e := <-ev; e.Down {
				t.Errorf("%d: brak puszczenia", turn)
			}
		})
	}
	wg.Wait()
}

func TestButtonsAndDim(t *testing.T) {
	l, b, _ := fake(t, "ws32b", config.Screen{})
	ev := l.Events()
	b.set(func() { b.button[2] = true })
	if e := <-ev; e.Kind != panel.Round || e.Index != 2 || !e.Down {
		t.Errorf("%+v", e)
	}
	b.set(func() { b.button[2] = false })
	if e := <-ev; e.Kind != panel.Round || e.Down {
		t.Errorf("%+v", e)
	}
	im := image.NewRGBA(image.Rect(0, 0, 320, 240))
	im.Set(10, 20, color.White)
	_ = l.SetBrightness(0)
	_ = l.Draw(im, []image.Rectangle{image.Rect(8, 16, 16, 24)})
	if c := b.pixel(20, 10); c == 0 || c == 0xFFFF {
		t.Errorf("ściemnienie: %04x", c)
	}
	l.Close()
	if _, ok := <-ev; ok {
		t.Error("zdarzenia po zamknięciu")
	}
}

func TestFinger(t *testing.T) {
	now := time.Now()
	f := finger{shape: config.Shape{Cols: 4, Rows: 3}}
	at := func(ms int, x, y float64) []panel.Event {
		return f.move(point{x, y}, now.Add(time.Duration(ms)*time.Millisecond))
	}
	// przytrzymanie
	at(0, 0.6, 0.5)
	if e := at(100, 0.6, 0.5); e != nil {
		t.Errorf("za wcześnie: %+v", e)
	}
	if e := at(200, 0.61, 0.5); len(e) != 1 || !e[0].Down || e[0].Index != 6 {
		t.Errorf("przytrzymanie: %+v", e)
	}
	if e := at(300, 0.1, 0.5); e != nil {
		t.Errorf("ruch po naciśnięciu: %+v", e)
	}
	if e := f.up(); len(e) != 1 || e[0].Down || e[0].Index != 6 {
		t.Errorf("puszczenie: %+v", e)
	}
	// przesunięcia
	for _, c := range []struct {
		x, y         float64
		index, delta int
	}{{0.3, 0.5, 0, 1}, {0.9, 0.55, 0, -1}, {0.55, 0.1, 1, 1}, {0.5, 0.9, 1, -1}} {
		at(0, 0.6, 0.5)
		if e := at(50, c.x, c.y); len(e) != 1 || e[0].Kind != panel.Swipe || e[0].Index != c.index || e[0].Delta != c.delta {
			t.Errorf("%+v: %+v", c, e)
		}
		if e := append(at(80, 0, 0), f.up()...); e != nil {
			t.Errorf("po przesunięciu: %+v", e)
		}
	}
	if f.up() != nil {
		t.Error("puszczenie bez dotknięcia")
	}
}

func TestCalibrate(t *testing.T) {
	l, b, m := fake(t, "ws35a", config.Screen{Turn: 90})
	go func() {
		for range l.Events() {
		}
	}()
	// Ten egzemplarz ma dotyk przesunięty względem fabrycznego.
	odd := m
	odd.Touch[2] += 0.07
	odd.Touch[5] -= 0.05
	tap := func(i int, p point) {
		b.touchAt(odd, p.back(90))
		time.Sleep(80 * time.Millisecond)
		b.set(func() { b.down = false })
		time.Sleep(60 * time.Millisecond)
	}
	done := make(chan [6]float64, 1)
	go func() {
		c, err := l.Calibrate(context.Background())
		if err != nil {
			t.Error(err)
		}
		done <- c
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := l.Calibrate(context.Background()); err == nil {
		t.Error("dwa ustawiania naraz")
	}
	for i, p := range []point{{0.1, 0.12}, {0.9, 0.12}, {0.9, 0.88}, {0.1, 0.88}} {
		tap(i, p)
	}
	c := <-done
	for i := range c {
		if math.Abs(c[i]-odd.Touch[i]) > 0.01 {
			t.Errorf("%d: %v zamiast %v", i, c[i], odd.Touch[i])
		}
	}
	// Cztery razy to samo miejsce to nie jest ustawienie.
	if _, err := solve([]image.Point{{100, 100}, {100, 100}, {100, 100}, {100, 100}}, []point{{0, 0}, {1, 0}, {1, 1}, {0, 1}}); err == nil {
		t.Error("przyjęto jedno miejsce")
	}
	if _, err := solve([]image.Point{{100, 100}, {3000, 100}, {100, 3000}, {3000, 3000}}, []point{{0, 0}, {1, 0}, {1, 1}, {0, 1}}); err == nil {
		t.Error("przyjęto pomieszane rogi")
	}
}

// Ekran budzi tylko początek dotknięcia, więc po nieudanym pierwszym odczycie trzeba czytać dalej.
func TestNoisyTouch(t *testing.T) {
	l, b, m := fake(t, "ws35a", config.Screen{})
	ev := l.Events()
	time.Sleep(30 * time.Millisecond)
	b.mu.Lock()
	b.noise = 3
	b.mu.Unlock()
	b.touchAt(m, point{0.5, 0.5})
	select {
	case e := <-ev:
		if e.Kind != panel.Key || !e.Down {
			t.Errorf("%+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Error("dotknięcie zginęło")
	}
}
