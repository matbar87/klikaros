package lcd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Wyprowadzenia obsługuje interfejs /dev/gpiochip (wersja 2), a SPI sterownik spidev.

const (
	lineInput   = 1 << 2
	lineOutput  = 1 << 3
	lineRising  = 1 << 4
	lineFalling = 1 << 5
	linePullUp  = 1 << 8
)

type lineAttr struct {
	id, _ uint32
	value uint64
	mask  uint64
}

type lineRequest struct {
	offsets  [64]uint32
	consumer [32]byte
	flags    uint64
	attrs    uint32
	_        [5]uint32
	attr     [10]lineAttr
	lines    uint32
	buffer   uint32
	_        [5]uint32
	fd       int32
}

type lineValues struct{ bits, mask uint64 }

type transfer struct {
	tx, rx       uint64
	size, speed  uint32
	delay        uint16
	bits, change uint8
	_            [4]uint8
}

func ioctl(fd uintptr, dir, kind, nr uintptr, arg unsafe.Pointer, size uintptr) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, dir<<30|size<<16|kind<<8|nr, uintptr(arg))
	if e != 0 {
		return e
	}
	return nil
}

// lines zajmuje wyprowadzenia.
func lines(chip *os.File, flags uint64, pins ...int) (*os.File, error) {
	r := lineRequest{flags: flags, lines: uint32(len(pins))}
	if flags&lineInput != 0 && len(pins) > 1 { // styki przycisków drgają; dotyk ma być bez opóźnienia
		r.attrs, r.attr[0] = 1, lineAttr{id: 3, value: 8000, mask: 1<<len(pins) - 2}
	}
	copy(r.consumer[:], "klikaros")
	for i, p := range pins {
		r.offsets[i] = uint32(p)
	}
	if err := ioctl(chip.Fd(), 3, 0xB4, 0x07, unsafe.Pointer(&r), unsafe.Sizeof(r)); err != nil {
		return nil, fmt.Errorf("GPIO %v: %w", pins, err)
	}
	if err := syscall.SetNonblock(int(r.fd), true); err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(r.fd), "gpio"), nil
}

// control wykonuje ioctl bez przełączania pliku w tryb blokujący, co robi Fd.
func control(f *os.File, do func(fd uintptr) error) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var e error
	if err := c.Control(func(fd uintptr) { e = do(fd) }); err != nil {
		return err
	}
	return e
}

type pi struct {
	lcd, touch *os.File
	out, in    *os.File
	chunk      int
	rst        bool    // ekran ma linię RESET
	dc         int     // ostatni stan linii DC; -1 na początku
	tx, rx     [6]byte // bufory dla jądra; nie mogą leżeć na stosie
}

// load ładuje sterowniki SPI; są w obrazie systemu, ale potrzebne tylko temu, kto ma taki ekran.
func load() {
	rel, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return
	}
	dir := "/lib/modules/" + strings.TrimSpace(string(rel))
	list, err := os.ReadFile(dir + "/spi")
	if err != nil {
		return
	}
	for f := range strings.FieldsSeq(string(list)) {
		args := []string{dir + "/" + f}
		if f == "spidev.ko" {
			args = append(args, "bufsiz=65536")
		}
		_ = exec.Command("/bin/insmod", args...).Run() // część jest już załadowana
	}
}

func connect(m Model) (wires, error) {
	if _, err := os.Stat("/dev/spidev0.0"); err != nil {
		load()
		for range 20 {
			if _, err = os.Stat("/dev/spidev0.1"); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	p := &pi{chunk: 4096, dc: -1}
	ok := false
	defer func() {
		if !ok {
			p.Close()
		}
	}()
	if b, err := os.ReadFile("/sys/module/spidev/parameters/bufsiz"); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n >= 2 {
			p.chunk = n &^ 1
		}
	}
	var err error
	if p.lcd, err = spi("/dev/spidev0.0", m.Speed, m.Mode); err != nil {
		return nil, err
	}
	if p.touch, err = spi("/dev/spidev0.1", 2e6, 0); err != nil {
		return nil, err
	}
	chip, err := os.OpenFile("/dev/gpiochip0", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer chip.Close()
	out := []int{m.DC}
	if p.rst = m.RST > 0; p.rst {
		out = append(out, m.RST)
	}
	if m.Light > 0 {
		out = append(out, m.Light)
	}
	if p.out, err = lines(chip, lineOutput, out...); err != nil {
		return nil, err
	}
	if m.Light > 0 {
		if err := p.set(len(out)-1, true); err != nil {
			return nil, err
		}
	}
	pen := irq
	if m.IRQ > 0 {
		pen = m.IRQ
	}
	if p.in, err = lines(chip, lineInput|lineRising|lineFalling|linePullUp, append([]int{pen}, m.Buttons...)...); err != nil {
		return nil, err
	}
	ok = true
	return p, nil
}

func spi(path string, speed uint32, spiMode int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	mode := uint8(spiMode)
	err = control(f, func(fd uintptr) error {
		return errors.Join(ioctl(fd, 1, 'k', 1, unsafe.Pointer(&mode), 1), ioctl(fd, 1, 'k', 4, unsafe.Pointer(&speed), 4))
	})
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (p *pi) set(bit int, on bool) error {
	v := lineValues{mask: 1 << bit}
	if on {
		v.bits = v.mask
	}
	return control(p.out, func(fd uintptr) error { return ioctl(fd, 3, 0xB4, 0x0F, unsafe.Pointer(&v), unsafe.Sizeof(v)) })
}

func (p *pi) get(bit int) (bool, error) { // wszystkie wejścia są aktywne w stanie niskim
	v := lineValues{mask: 1 << bit}
	err := control(p.in, func(fd uintptr) error { return ioctl(fd, 3, 0xB4, 0x0E, unsafe.Pointer(&v), unsafe.Sizeof(v)) })
	return err == nil && v.bits&v.mask == 0, err
}

func (p *pi) Reset(on bool) error {
	if !p.rst {
		return nil
	}
	return p.set(1, !on)
}
func (p *pi) Touched() (bool, error)     { return p.get(0) }
func (p *pi) Button(i int) (bool, error) { return p.get(1 + i) }

func (p *pi) Write(command bool, b []byte) error {
	dc := 1
	if command {
		dc = 0
	}
	if dc != p.dc {
		if err := p.set(0, !command); err != nil {
			return err
		}
		p.dc = dc
	}
	for len(b) > 0 {
		n := min(len(b), p.chunk)
		if _, err := p.lcd.Write(b[:n]); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

// Touch czyta oba położenia. Polecenia zostawiają włączoną linię „ktoś dotyka”.
func (p *pi) Touch() (x, y int, err error) {
	p.tx = [6]byte{0xD0, 0, 0, 0x90, 0, 0}
	rx := &p.rx
	t := transfer{tx: uint64(uintptr(unsafe.Pointer(&p.tx))), rx: uint64(uintptr(unsafe.Pointer(rx))), size: 6, speed: 2e6, bits: 8}
	err = control(p.touch, func(fd uintptr) error { return ioctl(fd, 1, 'k', 0, unsafe.Pointer(&t), unsafe.Sizeof(t)) })
	return (int(rx[1])<<8 | int(rx[2])) >> 3 & 0xFFF, (int(rx[4])<<8 | int(rx[5])) >> 3 & 0xFFF, err
}

func (p *pi) Wait(d time.Duration) error {
	if err := p.in.SetReadDeadline(time.Now().Add(d)); err != nil {
		return err
	}
	var b [48 * 16]byte
	if _, err := p.in.Read(b[:]); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
		return err
	}
	return nil
}

func (p *pi) Close() error {
	var err error
	for _, f := range []*os.File{p.in, p.out, p.touch, p.lcd} {
		if f != nil {
			err = errors.Join(err, f.Close())
		}
	}
	return err
}
