// Package netcfg łączy Raspberry Pi z siecią domową. Gdy nie zna sieci, tworzy własną,
// przez którą można podać hasło z telefonu.
package netcfg

import (
	"cmp"
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
)

const (
	APName = "KlikarOS-Setup"
	APIP   = "192.168.4.1"
)

type Creds struct {
	SSID     string `json:"ssid"`
	Password string `json:"password"`
}

// Status to stan sieci dla konfiguratora i panelu.
type Status struct {
	Mode     string    `json:"mode"` // connecting, online, setup, off
	SSID     string    `json:"ssid,omitempty"`
	IP       string    `json:"ip,omitempty"`
	Error    string    `json:"error,omitempty"`
	Networks []Network `json:"networks,omitempty"`
	Password string    `json:"-"`        // hasło własnej sieci, tylko na ekran panelu
	Wireless bool      `json:"wireless"` // czy jest karta Wi-Fi
}

type Manager struct {
	Dir      string // katalog ustawień
	Boot     string // partycja startowa z opcjonalnym wifi.txt
	Hostname string
	Pass     string                     // hasło własnej sieci
	Blind    func(context.Context) bool // czy hasła nie ma gdzie pokazać; wtedy sieć dostaje DefaultPass
	OnChange func(Status)

	mu     sync.Mutex
	st     Status
	cable  string // adres na karcie przewodowej
	bad    string // dlaczego nie udało się wejść do sieci podanej ostatnio przez użytkownika
	submit chan Creds
}

func psk(ssid, password string) string {
	k, err := pbkdf2.Key(sha1.New, password, []byte(ssid), 4096, 32)
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(k)
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st
	s.Wireless = wifiIface() != ""
	return s
}

func (m *Manager) set(f func(*Status)) {
	m.mu.Lock()
	old := m.st
	f(&m.st)
	if m.bad != "" {
		m.st.Error = m.bad // ważniejsze niż kłopoty ze starą siecią
	}
	s := m.st
	m.mu.Unlock()
	if m.OnChange != nil && !reflect.DeepEqual(old, s) {
		m.OnChange(s)
	}
}

func (m *Manager) wiredIP() string { m.mu.Lock(); defer m.mu.Unlock(); return m.cable }

// noWifi ustawia stan bez Wi-Fi: gdy jest kabel, panel i tak działa w sieci.
func (m *Manager) noWifi(ssid, why string) {
	ip := m.wiredIP()
	m.set(func(s *Status) {
		*s = Status{Mode: "connecting", SSID: ssid, Error: why, Networks: s.Networks}
		if ip != "" {
			s.Mode, s.IP = "online", ip
		}
	})
}

func (m *Manager) path() string { return filepath.Join(m.Dir, "wifi.json") }

func (m *Manager) load() (Creds, bool) {
	var c Creds
	b, err := os.ReadFile(m.path())
	if err != nil || json.Unmarshal(b, &c) != nil || c.SSID == "" {
		return Creds{}, false
	}
	return c, true
}

func (m *Manager) save(c Creds) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return config.WriteFile(m.path(), b)
}

// parseWifiTxt czyta plik, który można zapisać na karcie w komputerze.
func parseWifiTxt(b string) (Creds, bool) {
	var c Creds
	for l := range strings.Lines(strings.TrimPrefix(b, "\uFEFF")) {
		k, v, ok := strings.Cut(strings.TrimRight(l, "\r\n"), "=")
		if !ok || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "siec", "ssid":
			c.SSID = strings.TrimSpace(v)
		case "haslo", "password":
			c.Password = strings.TrimSpace(v)
		}
	}
	return c, c.SSID != ""
}

// Submit przekazuje sieć wybraną w konfiguratorze.
func (m *Manager) Submit(c Creds) error {
	if _, err := clientConf(c); err != nil {
		return err
	}
	select {
	case m.submit <- c:
		m.mu.Lock()
		m.bad = ""
		m.mu.Unlock()
		return nil
	default:
		return errors.New(lang.T("poprzednia próba połączenia jeszcze trwa"))
	}
}

// Rescan odświeża listę sieci, jeśli karta Wi-Fi na to pozwala.
func (m *Manager) Rescan(ctx context.Context) {
	if w := wifiIface(); w != "" {
		if n, err := scan(ctx, w); err == nil && len(n) > 0 {
			m.set(func(s *Status) { s.Networks = n })
		}
	}
}

// DefaultPass to jawne hasło na czas pierwszej konfiguracji, gdy nie ma panelu, który pokazałby losowe.
const DefaultPass = "12345678"

// loadPass zwraca stałe hasło własnej sieci. Losowane za każdym razem nie zgadzałoby się z tym zapisanym na karcie.
func (m *Manager) loadPass() string {
	file := filepath.Join(m.Dir, "haslo-sieci")
	if b, err := os.ReadFile(file); err == nil && regexp.MustCompile(`^\d{8}$`).Match(b) {
		return string(b)
	}
	p := digits(8)
	if err := config.WriteFile(file, []byte(p)); err != nil {
		log.Printf(lang.T("zapis hasła sieci: %v"), err)
	}
	return p
}

func Init(m *Manager) *Manager {
	m.Pass = m.loadPass()
	m.submit = make(chan Creds, 1)
	m.st.Mode = "connecting"
	return m
}

// Run zarządza siecią do końca działania programu.
func (m *Manager) Run(ctx context.Context) {
	go m.wired(ctx)
	file := filepath.Join(m.Boot, "wifi.txt")
	if b, err := os.ReadFile(file); err == nil {
		if c, ok := parseWifiTxt(string(b)); ok {
			if err := m.save(c); err != nil {
				log.Printf(lang.T("zapis Wi-Fi: %v"), err)
			} else {
				m.dropWifiTxt(file) // hasło nie powinno zostać jawnie na karcie
			}
		}
	}
	iface := ""
	for i := 0; iface == "" && ctx.Err() == nil; i++ {
		if iface = wifiIface(); iface == "" {
			if m.wiredIP() != "" {
				m.noWifi("", "")
			} else if i >= 15 {
				m.set(func(s *Status) { *s = Status{Mode: "off", Error: lang.T("Nie znalazłem karty Wi-Fi")} })
			}
			wait(ctx, 2*time.Second)
		}
	}
	creds, known := m.load()
	if known {
		m.noWifi(creds.SSID, "")
	}
	fresh := false // nowe dane, jeszcze niesprawdzone
	for ctx.Err() == nil {
		if !known && m.wiredIP() != "" { // kabel wystarczy, własna sieć jest zbędna
			m.noWifi("", "")
			select {
			case c := <-m.submit:
				creds, known, fresh = c, true, true
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
			}
			continue
		}
		if !known {
			c, ok := m.setup(ctx, iface, 0)
			if !ok {
				continue
			}
			creds, known, fresh = c, true, true
		}
		err := m.client(ctx, iface, creds, &fresh)
		var n *newCreds
		switch {
		case ctx.Err() != nil:
			return
		case errors.As(err, &n):
			creds, fresh = n.Creds, true
		case fresh:
			m.mu.Lock()
			m.bad = err.Error()
			m.mu.Unlock()
			m.noWifi("", "")
			if old, ok := m.load(); ok {
				creds, fresh = old, false // nowe hasło było złe, wracamy do działającej sieci
			} else {
				known, fresh = false, false
			}
		default:
			// Znana sieć zniknęła: przez 5 minut pozwól podać inną, potem próbuj dalej.
			m.noWifi(creds.SSID, err.Error())
			if m.wiredIP() != "" {
				wait(ctx, 5*time.Second)
				continue
			}
			if c, ok := m.setup(ctx, iface, 5*time.Minute); ok {
				creds, fresh = c, true
			}
		}
	}
}

// dropWifiTxt usuwa plik z hasłem z partycji startowej, która na co dzień jest tylko do odczytu.
func (m *Manager) dropWifiTxt(file string) {
	_ = syscall.Mount("", m.Boot, "", syscall.MS_REMOUNT, "")
	if err := os.Remove(file); err != nil {
		log.Printf(lang.T("usuwanie wifi.txt: %v"), err)
	}
	syscall.Sync()
	_ = syscall.Mount("", m.Boot, "", syscall.MS_REMOUNT|syscall.MS_RDONLY, "")
}

type newCreds struct{ Creds }

func (*newCreds) Error() string { return lang.T("zmiana sieci") }

func wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func wifiIface() string {
	l, _ := filepath.Glob("/sys/class/net/*/phy80211")
	if len(l) == 0 {
		return ""
	}
	return filepath.Base(filepath.Dir(l[0]))
}

func ipv4(iface string) string {
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return ""
	}
	addrs, _ := ifi.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	return ""
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// spawn uruchamia program i zatrzymuje go po zakończeniu ctx; zwrócony kanał zamyka się po jego wyjściu.
// Pdeathsig kończy go także wtedy, gdy ajazz nagle zginie: init uruchomi ajazz i jego pomocników na nowo.
func spawn(ctx context.Context, name string, args ...string) (<-chan struct{}, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Cancel = func() error { return c.Process.Signal(syscall.SIGTERM) }
	c.WaitDelay = 3 * time.Second
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() { _ = c.Wait(); close(done) }()
	return done, nil
}

func (m *Manager) supplicant(ctx context.Context, iface, conf string) (<-chan struct{}, error) {
	if err := os.MkdirAll(ctrlDir, 0o700); err != nil {
		return nil, err
	}
	os.Remove(ctrlDir + "/" + iface)
	file := "/run/wpa.conf"
	if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
		return nil, err
	}
	_ = run("ip", "addr", "flush", "dev", iface)
	if err := run("ip", "link", "set", iface, "up"); err != nil {
		return nil, err
	}
	done, err := spawn(ctx, "wpa_supplicant", "-i", iface, "-D", "nl80211", "-c", file, "-q")
	if err != nil {
		return nil, err
	}
	for range 50 {
		if _, err := os.Stat(ctrlDir + "/" + iface); err == nil {
			return done, nil
		}
		select {
		case <-done:
			return nil, errors.New(lang.T("wpa_supplicant się nie uruchomił"))
		case <-time.After(100 * time.Millisecond):
		}
	}
	return done, nil
}

// client trzyma połączenie z siecią domową. Wraca z błędem, gdy sieci długo nie ma.
// fresh oznacza dane jeszcze niesprawdzone; client zeruje go, gdy zadziałają.
func (m *Manager) client(parent context.Context, iface string, c Creds, fresh *bool) error {
	conf, err := clientConf(c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	why := "" // z kablem próbujemy w kółko, więc opis kłopotu nie może migać
	if m.wiredIP() != "" {
		why = m.Status().Error
	}
	m.noWifi(c.SSID, why)
	sup, err := m.supplicant(ctx, iface, conf)
	if err != nil {
		cancel()
		wait(parent, 5*time.Second)
		return err
	}
	dhcp, err := m.dhcp(ctx, iface)
	defer func() {
		cancel()
		<-sup
		if dhcp != nil {
			<-dhcp
		}
		_ = m.release(iface) // martwe Wi-Fi nie może zabierać ruchu kablowi z tej samej sieci
	}()
	if err != nil {
		return err
	}
	ctl, err := dialWPA(iface)
	if err != nil {
		return err
	}
	defer ctl.Close()
	_, _ = ctl.cmd("ATTACH")
	limit := 3 * time.Minute
	if *fresh {
		limit = 45 * time.Second
	}
	awake := false // po każdym ponownym połączeniu karta mogła wrócić do oszczędzania energii
	down := time.Now()
	reason := lang.T("Nie widzę sieci ") + c.SSID
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-sup:
			return errors.New(lang.T("wpa_supplicant zakończył działanie"))
		case n := <-m.submit:
			return &newCreds{n}
		case <-time.After(time.Second):
		}
		st, err := ctl.cmd("STATUS")
		if err != nil {
			st = ""
		}
		for _, l := range ctl.log {
			if strings.Contains(l, "WRONG_KEY") {
				reason = lang.T("Hasło do sieci ") + c.SSID + lang.T(" jest nieprawidłowe")
			}
		}
		ctl.log = nil
		ip := ""
		if strings.Contains(st, "wpa_state=COMPLETED") {
			if ip = ipv4(iface); ip == "" && !strings.Contains(reason, lang.T("nieprawidłowe")) {
				reason = lang.T("Router nie przydzielił adresu")
			}
		}
		if ip == "" {
			awake = false
		} else if !awake {
			awake = true
			if err := stayAwake(iface); err != nil {
				log.Printf(lang.T("sieć: oszczędzanie energii Wi-Fi zostało włączone: %v"), err)
			} else {
				log.Print(lang.T("sieć: oszczędzanie energii Wi-Fi wyłączone"))
			}
		}
		if ip != "" {
			down = time.Now()
			if *fresh {
				if err := m.save(c); err != nil {
					log.Printf(lang.T("zapis Wi-Fi: %v"), err)
				}
				*fresh = false
				limit = 3 * time.Minute
			}
			m.set(func(s *Status) { s.Mode, s.SSID, s.IP, s.Error = "online", c.SSID, ip, "" })
			continue
		}
		if m.wiredIP() != "" && !*fresh {
			if time.Since(down) > time.Minute {
				return errors.New(reason)
			}
			m.noWifi(c.SSID, why)
		} else {
			m.noWifi(c.SSID, "")
		}
		if time.Since(down) > limit || *fresh && strings.Contains(reason, lang.T("nieprawidłowe")) {
			return errors.New(reason)
		}
	}
}

func (m *Manager) dhcp(ctx context.Context, iface string) (<-chan struct{}, error) {
	return spawn(ctx, "udhcpc", "-i", iface, "-f", "-t", "5", "-T", "2", "-A", "5", "-s", "/etc/udhcpc.sh", "-x", "hostname:"+m.Hostname)
}

// wired obsługuje kartę sieciową USB, jeśli jest podłączona.
func (m *Manager) wired(ctx context.Context) {
	type job struct {
		stop context.CancelFunc
		done <-chan struct{}
		card string
	}
	cards, jobs := map[string]string{}, map[string]job{} // numer karty odróżnia nową od wyjętej, która miała tę samą nazwę
	number := func(n string) string { b, _ := os.ReadFile("/sys/class/net/" + n + "/ifindex"); return string(b) }
	for ; ctx.Err() == nil; wait(ctx, 3*time.Second) {
		for n, was := range cards {
			if number(n) != was {
				log.Printf(lang.T("sieć: karta przewodowa %s zniknęła"), n)
				delete(cards, n)
			}
		}
		list, _ := filepath.Glob("/sys/class/net/*")
		for _, p := range list {
			n := filepath.Base(p)
			if n == "lo" || cards[n] != "" {
				continue
			}
			if _, err := os.Stat(p + "/phy80211"); err == nil {
				continue
			}
			if _, err := os.Stat(p + "/device"); err != nil {
				continue
			}
			if cards[n] = number(n); cards[n] == "" { // właśnie zniknęła
				delete(cards, n)
				continue
			}
			log.Printf(lang.T("sieć: karta przewodowa %s"), n)
			if err := run("ip", "link", "set", n, "up"); err != nil {
				log.Print(err)
			}
		}
		for n, j := range jobs {
			b, _ := os.ReadFile("/sys/class/net/" + n + "/carrier")
			ended := false
			select {
			case <-j.done:
				ended = true
			default:
			}
			if ended || cards[n] == "" || cards[n] != j.card || strings.TrimSpace(string(b)) != "1" {
				j.stop()
				<-j.done
				delete(jobs, n)
				_ = m.release(n) // bez kabla adres, trasa i serwery DNS są nieaktualne
			}
		}
		ip := ""
		for n := range cards {
			if b, _ := os.ReadFile("/sys/class/net/" + n + "/carrier"); strings.TrimSpace(string(b)) != "1" {
				continue
			}
			if _, ok := jobs[n]; !ok {
				c, stop := context.WithCancel(ctx)
				done, err := m.dhcp(c, n)
				if err != nil {
					stop()
					log.Print(err)
					continue
				}
				jobs[n] = job{stop, done, cards[n]}
			}
			ip = cmp.Or(ip, ipv4(n))
		}
		m.mu.Lock()
		m.cable = ip
		m.mu.Unlock()
	}
}

// release usuwa adres, trasę i serwery DNS karty, która straciła połączenie.
func (m *Manager) release(iface string) error {
	c := exec.Command("/etc/udhcpc.sh", "deconfig")
	c.Env = append(os.Environ(), "interface="+iface)
	return c.Run()
}

func digits(n int) string {
	var b strings.Builder
	for range n {
		d, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			panic(err)
		}
		b.WriteString(d.String())
	}
	return b.String()
}

// setup tworzy własną sieć i czeka na dane sieci domowej; limit 0 znaczy bez końca.
func (m *Manager) setup(parent context.Context, iface string, limit time.Duration) (Creds, bool) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	// Lista sieci musi powstać wcześniej: karta w Zero W nie szuka sieci, gdy sama jest punktem dostępu.
	sctx, stop := context.WithCancel(ctx)
	if sup, err := m.supplicant(sctx, iface, header()); err == nil {
		if n, err := scan(sctx, iface); err == nil {
			m.set(func(s *Status) { s.Networks = n })
		}
		stop()
		<-sup
	}
	stop()
	pass := m.Pass
	if m.Blind != nil && m.Blind(ctx) {
		pass = DefaultPass
	}
	sup, err := m.supplicant(ctx, iface, apConf(pass))
	if err != nil {
		log.Printf(lang.T("własna sieć Wi-Fi: %v"), err)
		wait(ctx, 10*time.Second)
		return Creds{}, false
	}
	defer func() { cancel(); <-sup }()
	if err := run("ip", "addr", "add", APIP+"/24", "dev", iface); err != nil {
		log.Print(err)
	}
	const lease = "/run/udhcpd.leases"
	_ = os.WriteFile(lease, nil, 0o600)
	conf := fmt.Sprintf("start 192.168.4.10\nend 192.168.4.60\ninterface %s\nmax_leases 50\nlease_file %s\npidfile /run/udhcpd.pid\noption subnet 255.255.255.0\noption router %s\noption dns %s\noption lease 600\n", iface, lease, APIP, APIP)
	_ = os.WriteFile("/run/udhcpd.conf", []byte(conf), 0o600)
	if done, err := spawn(ctx, "udhcpd", "-f", "/run/udhcpd.conf"); err != nil {
		log.Print(err)
	} else {
		defer func() { cancel(); <-done }()
	}
	go captiveDNS(ctx)
	m.set(func(s *Status) { s.Mode, s.SSID, s.IP, s.Password = "setup", APName, APIP, pass })
	log.Printf(lang.T("sieć: czekam na konfigurację w sieci %s, hasło %s"), APName, pass)
	for start := time.Now(); limit == 0 || time.Since(start) < limit; {
		select {
		case c := <-m.submit:
			wait(ctx, time.Second) // telefon musi zdążyć dostać odpowiedź
			m.set(func(s *Status) { s.Error = "" })
			return c, true
		case <-sup:
			return Creds{}, false
		case <-ctx.Done():
			return Creds{}, false
		case <-time.After(3 * time.Second):
			if m.wiredIP() != "" { // ktoś podłączył kabel
				return Creds{}, false
			}
		}
	}
	return Creds{}, false
}

// captiveDNS odpowiada na każde pytanie adresem panelu, dzięki czemu telefon sam otwiera stronę.
func captiveDNS(ctx context.Context) {
	pc, err := net.ListenPacket("udp4", APIP+":53")
	if err != nil {
		log.Printf("dns: %v", err)
		return
	}
	go func() { <-ctx.Done(); pc.Close() }()
	buf := make([]byte, 1500)
	for {
		n, src, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		if b := dnsReply(buf[:n]); b != nil {
			_, _ = pc.WriteTo(b, src)
		}
	}
}

func dnsReply(q []byte) []byte {
	var m dnsmessage.Message
	if m.Unpack(q) != nil || m.Response || len(m.Questions) != 1 {
		return nil
	}
	out := dnsmessage.Message{Header: dnsmessage.Header{ID: m.ID, Response: true, Authoritative: true, RecursionDesired: m.RecursionDesired, RecursionAvailable: true}, Questions: m.Questions}
	if x := m.Questions[0]; x.Type == dnsmessage.TypeA {
		out.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: x.Name, Class: x.Class, TTL: 5},
			Body: &dnsmessage.AResource{A: [4]byte(net.ParseIP(APIP).To4())}}}
	}
	b, err := out.Pack()
	if err != nil {
		return nil
	}
	return b
}
