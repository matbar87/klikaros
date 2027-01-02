package panel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUSB(t *testing.T) {
	for name, up := range map[string]string{"1-1": "usb1", "1-1.4": "1-1", "1-1.4.2": "1-1.4", "usb1": "", "": ""} {
		if got := usbParent(name); got != up {
			t.Errorf("%s: %q", name, got)
		}
	}
	dir := t.TempDir()
	for _, n := range []string{"usb1", "1-0:1.0", "1-1", "1-1:1.0", "1-1.1", "1-1.1:1.0", "1-1.2"} {
		if err := os.Mkdir(filepath.Join(dir, n), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if !aloneIn(dir, "1-1") || aloneIn(dir, "1-1.1") || !aloneIn(dir, "2-1") {
		t.Error("sąsiedzi na koncentratorze")
	}
	// Pi 3: panel obok wbudowanej karty sieciowej, w 3B+ schowanej za drugim koncentratorem.
	pi3, carrier := t.TempDir(), ""
	for n, class := range map[string]string{"usb1": "09", "1-1": "09", "1-1.1": "09", "1-1.1.1": "ff", "1-1.3": "00"} {
		_ = os.MkdirAll(filepath.Join(pi3, n), 0o700)
		_ = os.WriteFile(filepath.Join(pi3, n, "bDeviceClass"), []byte(class+"\n"), 0o600)
	}
	carrier = filepath.Join(pi3, "1-1.1.1/1-1.1.1:1.0/net/eth0/carrier")
	_ = os.MkdirAll(filepath.Dir(carrier), 0o700)
	for cable, want := range map[string]bool{"0\n": true, "1\n": false} {
		_ = os.WriteFile(carrier, []byte(cable), 0o600)
		if aloneIn(pi3, "1-1.3") != want {
			t.Errorf("kabel %q: %v", cable, !want)
		}
	}
	_ = os.Mkdir(filepath.Join(pi3, "1-1.2"), 0o700) // coś innego, na przykład drugi panel
	_ = os.WriteFile(carrier, []byte("0"), 0o600)
	if aloneIn(pi3, "1-1.3") {
		t.Error("przerwałby pracę sąsiada")
	}
	if err := replugIn(dir, "1-1.1", 0); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"unbind", "bind"} {
		if b, _ := os.ReadFile(filepath.Join(dir, f)); string(b) != "1-1" {
			t.Errorf("%s: %q", f, b)
		}
	}
	if replugIn(dir, "usb1", 0) == nil {
		t.Error("główny koncentrator nie ma nadrzędnego")
	}
	got := usbLines("<6>[ 1.0] usb 1-1: new device\n<6>[ 2.0] EXT4-fs\n<3>[ 3.0] usb 1-1: USB disconnect\n<4>[ 4.0] Under-voltage detected!\n")
	if strings.Join(got, "|") != "[ 1.0] usb 1-1: new device|[ 3.0] usb 1-1: USB disconnect|[ 4.0] Under-voltage detected!" {
		t.Errorf("%q", got)
	}
}

// Wbudowane w Pi 3 koncentrator i karta sieciowa nie mogą uchodzić za nieznany panel.
func TestDevices(t *testing.T) {
	dir := t.TempDir()
	for n, f := range map[string][3]string{"usb1": {"1d6b", "0002", "09"}, "1-1": {"0424", "9514", "09"}, "1-1.1": {"0424", "ec00", "ff"}, "1-1.2": {"0300", "3002", "00"}} {
		_ = os.Mkdir(filepath.Join(dir, n), 0o700)
		for i, k := range []string{"idVendor", "idProduct", "bDeviceClass"} {
			_ = os.WriteFile(filepath.Join(dir, n, k), []byte(f[i]+"\n"), 0o600)
		}
	}
	if d := devicesIn(dir, dir); len(d) != 1 || d[0] != "0300:3002" {
		t.Errorf("%q", d)
	}
}
