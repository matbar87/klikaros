// Package core łączy panel, układ stron i moduły.
package core

import "context"

// Entity to wszystko, co można pokazać na klawiszu albo czym można sterować:
// gniazdko, głośnik, utwór, temperatura, strona panelu.
type Entity struct {
	ID      string   `json:"id"` // „<moduł>:<nazwa>”
	Name    string   `json:"name"`
	Orig    string   `json:"orig,omitempty"`   // nazwa z modułu, gdy użytkownik nadał własną
	Kind    string   `json:"kind"`             // light, switch, speaker, screen, player, value, button, scene, page
	Detail  string   `json:"detail,omitempty"` // np. „lampa”
	Link    string   `json:"link,omitempty"`   // np. „Lokalnie”
	State   string   `json:"state"`            // on, off, info, nav, offline
	Status  string   `json:"status,omitempty"` // stan słowami, np. „Gra, 32%”
	Icon    string   `json:"icon,omitempty"`
	Big     string   `json:"big,omitempty"`
	Label   string   `json:"label,omitempty"` // domyślny napis, gdy ma być inny niż Name
	Color   string   `json:"color,omitempty"` // tło klawisza, gdy kolor coś znaczy, np. jakość powietrza
	Plays   bool     `json:"plays,omitempty"` // moduł umie tu włączyć nagranie wskazane przez inny moduł
	Media   string   `json:"media,omitempty"` // adres takiego nagrania, dopóki gra
	Actions []Choice `json:"actions,omitempty"`
	Levels  []Level  `json:"levels,omitempty"`
	Card    *Item    `json:"card,omitempty"`   // co teraz gra; kind „cover” pokazuje okładkę na klawiszu
	Art     string   `json:"art,omitempty"`    // adres okładki, która zastępuje ikonę na klawiszu, np. playlisty
	Lists   []List   `json:"lists,omitempty"`  // listy do przeglądania pokrętłem, np. utwory i albumy
	Dial    int      `json:"dial,omitempty"`   // ustawiony czas minutnika w sekundach; polecenie „step” otwiera jego zmianę na panelu
	Swap    string   `json:"swap,omitempty"`   // drugi odczyt tego samego czujnika, np. wilgotność; naciśnięcie klawisza pokazuje je na zmianę
	Of      string   `json:"of,omitempty"`     // urządzenie, do którego należy ten odczyt albo ustawienie; listy pokazują je razem
	Part    string   `json:"part,omitempty"`   // krótka nazwa wewnątrz urządzenia, np. „Napięcie”
	Skip    bool     `json:"skip,omitempty"`   // ekran sterowania urządzenia tego nie pokazuje, bo mówi to już inna pozycja
	Wrap    bool     `json:"wrap,omitempty"`   // najważniejszy jest label, np. nazwa wydarzenia: stoi w kilku wierszach, a big pod nim
	Cover   string   `json:"cover,omitempty"`  // pobrana okładka, wpisuje ją silnik
	When    []When   `json:"when,omitempty"`   // zdarzenia, na które mogą reagować reguły, np. koniec prania
	View    *Vista   `json:"view,omitempty"`   // gotowy widok na cały panel
	Checks  []Check  `json:"checks,omitempty"` // kind „checklist”: lista do odhaczania w telefonie
}

// When to zdarzenie nazwane przez moduł. On mówi, że właśnie trwa; reguła rusza, gdy się zaczyna.
type When struct {
	ID    string `json:"id"`
	Label string `json:"label"` // np. „Skończy pranie”
	On    bool   `json:"on,omitempty"`
	Key   string `json:"key,omitempty"` // inna wartość przy On to następne takie zdarzenie, choć poprzednie jeszcze trwa
}

// Check to pozycja listy do odhaczania. Moduł dostaje polecenia check, add i clear.
type Check struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Done bool   `json:"done,omitempty"`
}

// Item to pozycja listy: utwór, album albo playlista.
type Item struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"` // np. wykonawca
	Art    string `json:"art,omitempty"`    // adres okładki
}

// List to lista, po której chodzi pokrętło. Wybraną pozycję moduł dostaje w poleceniu „pick:<id listy>”.
type List struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	At    int    `json:"at"` // numer pozycji, która gra; -1, gdy żadna z listy
	Items []Item `json:"items,omitempty"`
	Empty string `json:"empty,omitempty"` // co powiedzieć, gdy lista jest pusta
}

func (x *Entity) list(id string) *List {
	for i := range x.Lists {
		if x.Lists[i].ID == id {
			return &x.Lists[i]
		}
	}
	return nil
}

// Time to jednostka poziomu liczonego w sekundach.
const Time = "time"

type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	On    bool   `json:"on,omitempty"` // funkcja jest teraz włączona, np. tryb cichy
}

// Level to wartość, którą można kręcić: 0–100% albo we własnym zakresie, np. 16–30°.
type Level struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Value float64 `json:"value"`
	Min   float64 `json:"min,omitempty"`
	Max   float64 `json:"max,omitempty"`  // 0 oznacza zakres 0–100%
	Unit  string  `json:"unit,omitempty"` // „time” oznacza sekundy, np. miejsce w utworze
	Step  float64 `json:"step,omitempty"` // zmiana na jeden ząbek pokrętła, gdy ma być stała, np. co minutę
	At    int64   `json:"at,omitempty"`   // czas odczytu w ms; ustawiony, gdy wartość sama rośnie co sekundę
}

func (l *Level) bounds() (lo, hi float64, unit string) {
	if l != nil && l.Unit == Time {
		return 0, l.Max, Time
	}
	if l == nil || l.Max <= l.Min {
		return 0, 100, "%"
	}
	return l.Min, l.Max, l.Unit
}

func (e *Entity) level(id string) *Level {
	for i := range e.Levels {
		if e.Levels[i].ID == id {
			return &e.Levels[i]
		}
	}
	return nil
}

// Provider wykonuje polecenia dla urządzeń jednego modułu. ID jest bez przedrostka modułu.
type Provider interface {
	Action(ctx context.Context, id, action, value string) error
	Level(ctx context.Context, id, level string, value float64) error
}
