package netcfg

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/matbar87/klikaros/internal/lang"
)

const ctrlDir = "/run/wpa"

// wpaCtl rozmawia z wpa_supplicant przez jego gniazdo sterujące.
type wpaCtl struct {
	c     *net.UnixConn
	local string
	log   []string // zdarzenia odebrane po drodze
}

func dialWPA(iface string) (*wpaCtl, error) {
	local := fmt.Sprintf("/run/wpa-%d-%d", os.Getpid(), time.Now().UnixNano())
	c, err := net.DialUnix("unixgram", &net.UnixAddr{Name: local, Net: "unixgram"}, &net.UnixAddr{Name: ctrlDir + "/" + iface, Net: "unixgram"})
	if err != nil {
		os.Remove(local)
		return nil, err
	}
	return &wpaCtl{c: c, local: local}, nil
}

func (w *wpaCtl) Close() { w.c.Close(); os.Remove(w.local) }

func (w *wpaCtl) cmd(s string) (string, error) {
	if _, err := w.c.Write([]byte(s)); err != nil {
		return "", err
	}
	buf := make([]byte, 64<<10)
	for {
		_ = w.c.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := w.c.Read(buf)
		if err != nil {
			return "", err
		}
		if n > 0 && buf[0] == '<' {
			w.log = append(w.log, string(buf[:n]))
			continue
		}
		return string(buf[:n]), nil
	}
}

// Network to sieć znaleziona w pobliżu.
type Network struct {
	SSID   string `json:"ssid"`
	Signal int    `json:"signal"` // dBm
	Open   bool   `json:"open"`
}

func parseScan(s string) []Network {
	best := map[string]Network{}
	for i, l := range strings.Split(s, "\n") {
		f := strings.SplitN(l, "\t", 5)
		if i == 0 || len(f) < 5 {
			continue
		}
		sig, _ := strconv.Atoi(f[2])
		ssid := unescape(f[4])
		if ssid == "" || strings.Trim(ssid, "\x00") == "" || ssid == APName {
			continue
		}
		if o, ok := best[ssid]; !ok || sig > o.Signal {
			best[ssid] = Network{ssid, sig, !strings.Contains(f[3], "WPA") && !strings.Contains(f[3], "WEP")}
		}
	}
	out := []Network{}
	for _, n := range best {
		out = append(out, n)
	}
	slices.SortFunc(out, func(a, b Network) int { return b.Signal - a.Signal })
	return out
}

// unescape odwraca zapis nazw z wpa_supplicant (\xc5\x82, \", \\).
func unescape(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b = append(b, s[i])
			continue
		}
		i++
		if s[i] == 'x' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b = append(b, byte(v))
				i += 2
				continue
			}
		}
		b = append(b, s[i])
	}
	return string(b)
}

func scan(ctx context.Context, iface string) ([]Network, error) {
	w, err := dialWPA(iface)
	if err != nil {
		return nil, err
	}
	defer w.Close()
	_, _ = w.cmd("ATTACH")
	for range 2 {
		// FAIL-BUSY znaczy, że wpa_supplicant właśnie szuka sam; jego wynik też wystarczy.
		if _, err := w.cmd("SCAN"); err != nil {
			return nil, err
		}
		// Połączona sieć jest na liście od razu, a na resztę trzeba poczekać. Karta z pasmem 5 GHz szuka dłużej.
		for i := 0; i < 24 && !slices.ContainsFunc(w.log, func(l string) bool { return strings.Contains(l, "CTRL-EVENT-SCAN-RESULTS") }); i++ {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			if _, err := w.cmd("PING"); err != nil { // przy okazji odbiera zdarzenia
				return nil, err
			}
		}
		w.log = nil
		s, err := w.cmd("SCAN_RESULTS")
		if err != nil {
			return nil, err
		}
		if n := parseScan(s); len(n) > 0 {
			return n, nil
		}
	}
	return nil, nil
}

// clientConf buduje ustawienia do połączenia z siecią domową. Nazwa jest zapisana szesnastkowo,
// więc znaki specjalne nie mogą dopisać własnych linii.
func clientConf(c Creds) (string, error) {
	if len(c.SSID) == 0 || len(c.SSID) > 32 {
		return "", errors.New(lang.T("nazwa sieci musi mieć od 1 do 32 znaków"))
	}
	auth := "key_mgmt=NONE"
	if c.Password != "" {
		if len(c.Password) < 8 || len(c.Password) > 63 || strings.ContainsFunc(c.Password, func(r rune) bool { return r < 0x20 || r == 0x7F }) {
			return "", errors.New(lang.T("hasło Wi-Fi musi mieć od 8 do 63 znaków"))
		}
		auth = "key_mgmt=WPA-PSK WPA-PSK-SHA256\n psk=" + psk(c.SSID, c.Password)
	}
	return header() + fmt.Sprintf("network={\n ssid=%x\n scan_ssid=1\n %s\n}\n", c.SSID, auth), nil
}

func apConf(password string) string {
	return header() + fmt.Sprintf("ap_scan=2\nnetwork={\n ssid=%x\n mode=2\n frequency=2437\n key_mgmt=WPA-PSK\n proto=RSN\n pairwise=CCMP\n psk=%s\n}\n",
		APName, psk(APName, password))
}

func header() string { return "ctrl_interface=" + ctrlDir + "\nupdate_config=0\ncountry=PL\n" }
