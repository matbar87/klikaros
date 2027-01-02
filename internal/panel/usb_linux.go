package panel

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Zawieszony panel zwykle trzeba by wyjąć z gniazda i włożyć. Poniższe funkcje robią to samo programowo.

const (
	usbDriver = "/sys/bus/usb/drivers/usb"
)

var usbDevices = "/sys/bus/usb/devices" // testy podstawiają własny katalog

// ResetUSB każe urządzeniu, np. „1-1”, zacząć od nowa. Musi być widoczne w systemie.
func ResetUSB(name string) error {
	num := func(f string) (n int) {
		b, _ := os.ReadFile(filepath.Join(usbDevices, name, f))
		_, _ = fmt.Sscan(string(b), &n)
		return
	}
	f, err := os.OpenFile(fmt.Sprintf("/dev/bus/usb/%03d/%03d", num("busnum"), num("devnum")), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	const usbdevfsReset = 'U'<<8 | 20
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), usbdevfsReset, 0); e != 0 {
		return e
	}
	return nil
}

// ReplugUSB uruchamia od nowa koncentrator, do którego urządzenie jest albo było podłączone, więc system szuka go od początku.
func ReplugUSB(name string) error { return replugIn(usbDriver, name, time.Second) }

func replugIn(driver, name string, pause time.Duration) error {
	up := usbParent(name)
	if up == "" {
		return fmt.Errorf("usb: %q", name)
	}
	off := os.WriteFile(filepath.Join(driver, "unbind"), []byte(up), 0o600)
	time.Sleep(pause)
	if err := os.WriteFile(filepath.Join(driver, "bind"), []byte(up), 0o600); err != nil {
		return err
	}
	return off
}

// usbParent: „1-1.4” jest podłączone do „1-1”, a „1-1” do głównego koncentratora „usb1”.
func usbParent(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	if bus, _, ok := strings.Cut(name, "-"); ok {
		return "usb" + bus
	}
	return ""
}

// AloneUSB mówi, czy na tym samym koncentratorze nie ma niczego, czego nie wolno przerwać. Karta sieciowa bez kabla nie przeszkadza:
// Pi 3 ma ją wbudowaną zawsze.
func AloneUSB(name string) bool { return aloneIn(usbDevices, name) }

func aloneIn(dir, name string) bool {
	all, _ := os.ReadDir(dir)
	under := usbParent(name) + "."
	if bus, ok := strings.CutPrefix(under, "usb"); ok {
		under = strings.TrimSuffix(bus, ".") + "-"
	}
	for _, d := range all {
		n := d.Name()
		if n == name || strings.Contains(n, ":") || !strings.HasPrefix(n, under) || strings.HasPrefix(n, name+".") {
			continue
		}
		if b, _ := os.ReadFile(filepath.Join(dir, n, "bDeviceClass")); strings.TrimSpace(string(b)) == "09" {
			continue // koncentrator; to, co jest do niego podłączone, też jest na tej liście
		}
		cards, _ := filepath.Glob(filepath.Join(dir, n, n+":*", "net", "*"))
		for _, c := range cards {
			if b, _ := os.ReadFile(filepath.Join(c, "carrier")); strings.TrimSpace(string(b)) == "1" {
				return false
			}
		}
		if len(cards) == 0 {
			return false
		}
	}
	return true
}

// KernelUSB to ostatnie komunikaty jądra o USB i zasilaniu, do dziennika.
func KernelUSB() []string {
	const readAll = 3
	buf := make([]byte, 256<<10)
	n, err := syscall.Klogctl(readAll, buf)
	if err != nil {
		return nil
	}
	return usbLines(string(buf[:n]))
}

func usbLines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if s := strings.ToLower(l); strings.Contains(s, "usb") || strings.Contains(s, "hid") || strings.Contains(s, "dwc") || strings.Contains(s, "voltage") {
			_, l, _ = strings.Cut(l, ">") // numer ważności
			out = append(out, l)
		}
	}
	return out[max(len(out)-8, 0):]
}
