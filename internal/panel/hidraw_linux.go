package panel

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Found to panel znaleziony w systemie.
type Found struct {
	Rev      Revision
	Known    bool   // identyfikator jest na liście obsługiwanych
	Dev      string // np. /dev/hidraw0
	USB      string // miejsce w USB, np. „1-1”
	MaxPower string // prąd deklarowany przez panel, np. „500mA”
}

// Devices opisuje podłączone urządzenia USB, bez koncentratorów i karty sieciowej wbudowanej w Pi 3.
func Devices() []string { return devicesIn("/sys/bus/usb/devices", "/sys/class/hidraw") }

func devicesIn(usb, hid string) []string {
	var out []string
	read := func(p ...string) string {
		b, _ := os.ReadFile(filepath.Join(p...))
		return strings.TrimSpace(string(b))
	}
	dirs, _ := filepath.Glob(filepath.Join(usb, "*"))
	for _, d := range dirs {
		v, p := read(d, "idVendor"), read(d, "idProduct")
		if v != "" && v != "1d6b" && read(d, "bDeviceClass") != "09" && v+p != "0424ec00" && v+p != "04247800" {
			out = append(out, strings.Join(strings.Fields(fmt.Sprintf("%s:%s %s %s %s", v, p, read(d, "manufacturer"), read(d, "product"), read(d, "bMaxPower"))), " "))
		}
	}
	dirs, _ = filepath.Glob(filepath.Join(hid, "hidraw*"))
	for _, d := range dirs {
		if vid, pid, ok := hidID(filepath.Join(d, "device", "uevent")); ok {
			b, _ := os.ReadFile(filepath.Join(d, "device", "report_descriptor"))
			out = append(out, fmt.Sprintf("%s %04x:%04x %x", filepath.Base(d), vid, pid, b[:min(len(b), 40)]))
		}
	}
	return out
}

// Find szuka paneli. Panel wystawia kilka interfejsów HID; obrazki przyjmuje ten ze stroną
// użycia 0xFFA0. Producent sprzedaje ten sam sprzęt pod różnymi numerami, więc o wyborze
// decyduje ta strona, a nie numer.
func Find() ([]Found, error) { return findIn("/sys/class/hidraw", "/dev") }

func findIn(sys, dev string) ([]Found, error) {
	dirs, err := filepath.Glob(filepath.Join(sys, "hidraw*"))
	if err != nil {
		return nil, err
	}
	var out []Found
	for _, d := range dirs {
		vid, pid, ok := hidID(filepath.Join(d, "device", "uevent"))
		if !ok {
			continue
		}
		desc, err := os.ReadFile(filepath.Join(d, "device", "report_descriptor"))
		if err != nil || !bytes.Contains(desc, []byte{0x06, 0xA0, 0xFF}) {
			continue
		}
		f := Found{Dev: filepath.Join(dev, filepath.Base(d))}
		f.Rev, f.Known = RevisionFor(vid, pid)
		f.Rev.Packet = packetFrom(desc)
		if p, err := filepath.EvalSymlinks(filepath.Join(d, "device")); err == nil {
			// …/1-1/1-1:1.0/0003:0300:3002.0001 → …/1-1
			usb := filepath.Dir(filepath.Dir(p))
			b, _ := os.ReadFile(filepath.Join(usb, "bMaxPower"))
			if f.USB = filepath.Base(usb); usbParent(f.USB) == "" {
				f.USB = ""
			}
			f.MaxPower = strings.TrimSpace(string(b))
		}
		out = append(out, f)
	}
	return out, nil
}

// packetFrom odczytuje z opisu urządzenia wielkość pakietu, którą przyjmuje panel.
func packetFrom(desc []byte) int {
	count := 0
	for i := 0; i < len(desc); {
		n := int(desc[i] & 3)
		if n == 3 {
			n = 4
		}
		if i+1+n > len(desc) {
			break
		}
		v := 0
		for k := range n {
			v |= int(desc[i+1+k]) << (8 * k)
		}
		switch desc[i] &^ 3 {
		case 0x94: // Report Count
			count = v
		case 0x90: // Output
			if count == 512 || count == 1024 {
				return count
			}
		}
		i += 1 + n
	}
	return packetSize
}

func hidID(path string) (vid, pid uint16, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	for s := bufio.NewScanner(f); s.Scan(); {
		if v, found := strings.CutPrefix(s.Text(), "HID_ID="); found {
			var bus, a, b uint32
			if _, err := fmt.Sscanf(v, "%x:%x:%x", &bus, &a, &b); err == nil {
				return uint16(a), uint16(b), true
			}
		}
	}
	return
}

// Open otwiera znaleziony panel.
func Open(f Found) (*Panel, error) {
	file, err := os.OpenFile(f.Dev, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	p := New(file, f.Rev)
	p.plug = plug(f.USB)
	p.muted.Store(Waiting(f.USB))
	return p, nil
}

// Firmware odczytuje numer oprogramowania panelu; pusty, gdy się nie uda.
func (p *Panel) Firmware() string {
	f, ok := p.rw.(*os.File)
	if !ok {
		return ""
	}
	conn, err := f.SyscallConn()
	if err != nil {
		return ""
	}
	buf := make([]byte, 20)
	buf[0] = 1
	n := uintptr(0)
	_ = conn.Control(func(fd uintptr) {
		// HIDIOCGFEATURE(len) = _IOC(READ|WRITE, 'H', 0x07, len)
		req := uintptr(3)<<30 | uintptr(len(buf))<<16 | uintptr('H')<<8 | 0x07
		r, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(&buf[0])))
		if e == 0 {
			n = min(r, uintptr(len(buf)))
		}
	})
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7E {
			return -1
		}
		return r
	}, string(buf[:n]))
}
