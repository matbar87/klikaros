package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/netcfg"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/update"
)

// card zostawia na karcie plik z hasłem i opisem problemu. Bez działającego panelu
// i monitora nie ma innej drogi, żeby je poznać.
type card struct {
	boot   *update.Boot
	cfg    *config.Store
	engine *core.Engine
	net    *netcfg.Manager
	log    func() string
	pass   string
	last   string
	zero   bool          // Zero ma dwa małe gniazda i potrzebuje przejściówki OTG
	kick   chan struct{} // ustawiono hasło do konfiguratora
}

// cardFile to nazwa pliku w wybranym języku; drugi został po zmianie języka.
func cardFile() (name, other string) {
	pl, en := "HASLO.txt", "PASSWORD.txt"
	if lang.Get() == lang.EN {
		return en, pl
	}
	return pl, en
}

func (c *card) run(ctx context.Context) {
	wait := []time.Duration{40 * time.Second, 2 * time.Minute, 5 * time.Minute}
	var next <-chan time.Time
	for {
		if next == nil && len(wait) > 0 {
			next, wait = time.After(wait[0]), wait[1:]
		}
		select {
		case <-ctx.Done():
			return
		case <-next:
			next = nil
		case <-c.kick: // w pliku mogło być hasło, które właśnie przestało działać
		}
		c.update()
	}
}

// update zapisuje plik, dopóki nie ma hasła do konfiguratora albo panelu. Potem go usuwa.
func (c *card) update() {
	cardFile, old := cardFile()
	path := filepath.Join(c.boot.Dir, cardFile)
	if _, err := os.Stat(filepath.Join(c.boot.Dir, old)); err == nil {
		if err := c.boot.Drop(old); err != nil {
			log.Printf(lang.T("usuwanie %s: %v"), old, err)
		}
	}
	_, err := os.Stat(path)
	there, attached := err == nil, c.engine.USB()
	if c.cfg.Get().Password != "" && attached != "" {
		if there {
			if err := c.boot.Drop(cardFile); err != nil {
				log.Printf(lang.T("usuwanie %s: %v"), cardFile, err)
			}
		}
		return
	}
	devs := panel.Devices()
	// Po starcie sam dziennik zmienia się ciągle, więc zapis powtarzamy tylko po istotnej zmianie.
	state := strings.Join(append(devs, attached, c.net.Status().Mode, c.net.Status().IP, c.shown()), "|")
	if there && state == c.last {
		return
	}
	if err := c.boot.Write(cardFile, []byte("\uFEFF"+strings.ReplaceAll(c.text(devs, attached), "\n", "\r\n"))); err != nil {
		log.Printf(lang.T("zapis %s: %v"), cardFile, err)
		return
	}
	c.last = state
}

// blind mówi, czy panel nie może pokazać hasła przy pierwszej konfiguracji. Daje mu chwilę na zgłoszenie się.
func (c *card) blind(ctx context.Context) bool {
	for range 12 {
		if c.cfg.Get().Password != "" || c.engine.Visible() || ctx.Err() != nil {
			return false
		}
		time.Sleep(time.Second)
	}
	return true
}

// why opisuje, co jest nie tak z panelem.
func (c *card) why(devs []string, attached string) string {
	why := lang.T("Panel jest podłączony: ") + attached + "."
	if attached == "" && c.engine.Attached() {
		return lang.T("Ekran dotykowy jest włączony, ale system nie może sprawdzić, czy coś na nim widać. Jeśli nie, zmień model ekranu w konfiguratorze: System, Podpięte ekrany.")
	}
	if attached == "" {
		why = lang.T("System widzi urządzenia USB, ale żadne nie działa jako panel. Prześlij ten opis autorowi systemu.")
		if len(devs) == 0 {
			why = lang.T("Raspberry Pi nie widzi żadnego urządzenia USB. Sprawdź po kolei:\n")
			if !c.zero {
				return why + lang.T("1. Panel musi być w dużym gnieździe USB. Spróbuj też innego.\n") +
					lang.T("2. Kabel panelu musi przesyłać dane. Kable do ładowania często tego nie robią.")
			}
			why += lang.T("1. Panel musi być w porcie USB, a zasilacz w porcie PWR IN (bliżej rogu płytki).\n") +
				lang.T("   Po zamianie panel świeci logo, ale nie dostaje danych.\n") +
				lang.T("2. Przejściówka z micro USB musi być typu OTG.\n") +
				lang.T("3. Kabel panelu musi przesyłać dane. Kable do ładowania często tego nie robią.")
		}
	}
	return why
}

// shown to hasło, które teraz działa.
func (c *card) shown() string {
	if c.cfg.Get().Password == "" && !c.engine.Visible() {
		return netcfg.DefaultPass
	}
	return c.pass
}

func (c *card) text(devs []string, attached string) string {
	pass := c.shown()
	use := lang.T("Tym hasłem połączysz się z siecią ") + netcfg.APName + lang.T(", a gdy panel nie działa, wpiszesz je też zamiast kodu z klawiszy.\n")
	if !c.net.Status().Wireless {
		use = lang.T("Ta płytka nie ma Wi-Fi. Podłącz kabel sieciowy, otwórz http://klikaros.local i wpisz to hasło zamiast kodu z klawiszy.\n")
	}
	return "KlikarOS " + version + "\n\n" +
		lang.T("Hasło: ") + pass + "\n\n" +
		use + lang.T("Plik zniknie sam, gdy panel USB będzie działał i ustawisz hasło do konfiguratora.\n\n") + c.report(devs, attached)
}

// diagnosis podaje to samo na stronie konfiguratora: krótko i w całości.
func (c *card) diagnosis() (why, report string) {
	devs, attached := panel.Devices(), c.engine.USB()
	return c.why(devs, attached), "KlikarOS " + version + "\n\n" + c.report(devs, attached)
}

func (c *card) report(devs []string, attached string) string {
	st := c.net.Status()
	return "== Panel ==\n" + c.why(devs, attached) + lang.T("\n\n== Urządzenia USB ==\n") + strings.Join(devs, "\n") +
		lang.T("\n\n== Sieć ==\n") + strings.TrimSpace(strings.Join([]string{st.Mode, st.SSID, st.IP, st.Error}, " ")) +
		lang.T("\n\n== Dziennik ==\n") + strings.NewReplacer(c.pass, "********", netcfg.DefaultPass, "********").Replace(c.log()) +
		"\n== System ==\n" + kernelLog()
}

// kernelLog zwraca końcówkę dziennika jądra; są w nim błędy USB.
func kernelLog() string {
	b := make([]byte, 128<<10)
	n, err := syscall.Klogctl(3, b) // SYSLOG_ACTION_READ_ALL
	if err != nil {
		return err.Error()
	}
	s := string(b[:n])
	return s[max(0, len(s)-48<<10):]
}
