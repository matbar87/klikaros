package config

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/matbar87/klikaros/internal/lang"
)

// Rule to reguła: gdy z urządzeniem coś się stanie, panel o tym powie i wykona polecenia.
type Rule struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"` // pusta nazwa układa się sama w konfiguratorze
	Off   bool     `json:"off,omitempty"`
	When  When     `json:"when"`
	Alert bool     `json:"alert,omitempty"` // komunikat na całym panelu
	Text  string   `json:"text,omitempty"`  // jego treść
	Blink bool     `json:"blink,omitempty"` // klawisz urządzenia miga, aż ktoś go naciśnie
	Sound string   `json:"sound,omitempty"` // głośnik, który zagra sygnał
	Night bool     `json:"night,omitempty"` // sygnał także w nocy
	Again int      `json:"again,omitempty"` // powtarzaj go co tyle minut, aż ktoś zareaguje
	Steps []Action `json:"steps"`
}

// When to warunek reguły. Is to on, off, offline, above, below, text albo „@<zdarzenie>” z modułu.
type When struct {
	Entity  string `json:"entity"`
	Is      string `json:"is"`
	Value   string `json:"value,omitempty"`   // liczba dla above i below albo napis dla text
	Minutes int    `json:"minutes,omitempty"` // tyle to musi trwać
}

// Number czyta liczbę wpisaną z kropką albo przecinkiem.
func Number(s string) (float64, error) {
	return strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
}

// CheckRules sprawdza reguły przed zapisem.
func CheckRules(list []Rule) error {
	if len(list) > 100 {
		return errors.New(lang.T("za dużo reguł"))
	}
	seen := map[string]bool{}
	for i := range list {
		r := &list[i]
		r.Name, r.Text, r.When.Value = strings.TrimSpace(r.Name), strings.TrimSpace(r.Text), strings.TrimSpace(r.When.Value)
		if r.ID == "" || seen[r.ID] {
			r.ID = NewID()
		}
		seen[r.ID] = true
		if r.Steps == nil {
			r.Steps = []Action{}
		}
		if r.When.Entity == "" {
			return errors.New(lang.T("wybierz urządzenie, na które reguła ma reagować"))
		}
		switch is := r.When.Is; {
		case is == "above" || is == "below":
			if _, err := Number(r.When.Value); err != nil {
				return errors.New(lang.T("wpisz liczbę, z którą reguła ma porównywać"))
			}
		case is == "text":
			if r.When.Value == "" {
				return errors.New(lang.T("wpisz napis, na który reguła ma czekać"))
			}
		case !slices.Contains([]string{"on", "off", "offline"}, is) && (len(is) < 2 || is[0] != '@'):
			return errors.New(lang.T("wybierz, na co reguła ma reagować"))
		}
		if r.When.Minutes < 0 || r.When.Minutes > 24*60 {
			return errors.New(lang.T("warunek może czekać najwyżej dobę"))
		}
		if r.Again < 0 || r.Again > 60 {
			return errors.New(lang.T("niedozwolona wartość"))
		}
		if len(r.Steps) > 50 || len([]rune(r.Text)) > 60 || len([]rune(r.Name)) > 60 {
			return errors.New(lang.T("reguła jest za długa"))
		}
	}
	return nil
}
