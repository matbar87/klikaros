package update

import (
	"os"
	"path/filepath"
	"testing"
)

// Karta z Zero przełożona do Pi 3 nie może wrócić do wersji, która nie zna tej płytki.
func TestBoard(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	b := &Boot{Dir: dir, Cmdline: write("cmdline", "quiet ajazz.slot=a\n"), Board: write("plytka", "raspberrypi,model-zero-w\x00brcm,bcm2835")}
	write("b/version.txt", "2.7.0\n")
	if v := b.Previous(); v != "2.7.0" {
		t.Errorf("Zero: %q", v)
	}
	write("plytka", "raspberrypi,3-model-b\x00brcm,bcm2837")
	if v := b.Previous(); v != "" || b.CanTry() == nil || b.Zero() {
		t.Errorf("Pi 3: %q", v)
	}
	write("b/bcm2710-rpi-3-b.dtb", "d")
	if v := b.Previous(); v != "2.7.0" {
		t.Errorf("Pi 3 z opisem: %q", v)
	}
}
