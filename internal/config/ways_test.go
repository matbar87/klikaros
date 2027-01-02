package config

import "testing"

// Na ekranie z samymi klawiszami nowa strona ma wejście i wyjście.
func TestWays(t *testing.T) {
	keys := Shape{Cols: 5, Rows: 3}
	l := func() Layout {
		full := Page{ID: "c", Keys: make([]*Key, 15)}
		for i := range full.Keys {
			full.Keys[i] = &Key{Entity: "m:x"}
		}
		l := Layout{Pages: []Page{{ID: "a", Keys: make([]*Key, 15)}, {ID: "b", Parent: "a", Keys: make([]*Key, 15)}, full}}
		l.Pages[0].Keys[14] = &Key{Entity: "m:x"}
		return l
	}
	a := l()
	a.Ways(keys)
	a.Ways(keys) // drugi raz już nic nie dokłada
	got := ""
	for _, p := range a.Pages {
		for i, k := range p.Keys {
			if k != nil && k.Press != nil {
				got += p.ID + string(rune('a'+i)) + k.Press.Do + " "
			}
		}
	}
	if want := "akprev amsubnext annext bkup bosubnext "; got != want {
		t.Errorf("klawisze: %s, powinno być %s", got, want)
	}
	b := l()
	keys.Rounds = 3
	if b.Ways(keys); b.Pages[1].Keys[10] != nil {
		t.Error("z przyciskami klawisze stron są zbędne")
	}
}

func TestUsed(t *testing.T) {
	if l := (Layout{Pages: []Page{{ID: "a"}}}); l.Used() {
		t.Error("pusty układ")
	}
	if l := (Layout{Pages: []Page{{ID: "a", View: "core:home"}}}); !l.Used() {
		t.Error("układ z samym widokiem")
	}
}
