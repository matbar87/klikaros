package modules

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dop251/goja"

	"github.com/matbar87/klikaros/internal/ble"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/mdns"
	"github.com/matbar87/klikaros/internal/render"
)

//go:embed prelude.js
var preludeJS string

var prelude = sync.OnceValue(func() *goja.Program { return goja.MustCompile("prelude.js", preludeJS, false) })

// jobLimit to najdłuższy nieprzerwany czas pracy kodu modułu. Zero W jest wolny, a obok pracują inne moduły.
var jobLimit = 30 * time.Second

const (
	jobSlow   = 3 * time.Second // o dłuższej pracy jest wpis w dzienniku
	bodyLimit = 12 << 20
	maxConns  = 64
)

// Host to usługi systemu udostępniane modułom.
type Host struct {
	Client   *http.Client
	MDNS     *mdns.Server
	BLE      *ble.Scanner
	Entities func(module string, list []core.Entity)
	Status   func(module string, s State)
	Load     func(module string) map[string]any
	Save     func(module string, data map[string]any) error
	Boards   *Boards
	Alert    func(core.Alert)
	Zone     func() *time.Location // strefa czasowa użytkownika
	Players  Players
}

// Runtime to jeden działający moduł. Cały kod JavaScript wykonuje się w jednej goroutine.
type Runtime struct {
	pkg    Package
	host   *Host
	vm     *goja.Runtime
	jobs   chan func()
	ctx    context.Context
	cancel context.CancelCauseFunc
	invoke goja.Callable
	ready  chan struct{} // zamyka się, gdy start() modułu się skończył
	failed error         // wynik start(), ważny po zamknięciu ready
	conns  sync.Map
	nconn  int // używane tylko w pętli modułu
	timers int64
	store  map[string]any
	own    map[string]bool // serwery, które wpisał użytkownik
}

var errStopped error = lang.Err("moduł został zatrzymany")

// started i boot są wspólne dla modułów i nie zmieniają się, dopóki działa program.
var started, boot = time.Now(), sync.OnceValue(rand.Text)

// Start uruchamia moduł. Błąd zwraca tylko wtedy, gdy kod w ogóle się nie wczyta.
func Start(pkg Package, settings map[string]any, host *Host) (*Runtime, error) {
	r := &Runtime{pkg: pkg, host: host, vm: goja.New(), jobs: make(chan func(), 256), ready: make(chan struct{}), store: host.Load(pkg.Manifest.ID)}
	if r.store == nil {
		r.store = map[string]any{}
	}
	r.ctx, r.cancel = context.WithCancelCause(context.Background())
	r.vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))
	r.vm.SetMaxCallStackSize(2000)
	r.bind(settings)
	if err := r.guard(func() error {
		if _, err := r.vm.RunProgram(prelude()); err != nil {
			return err
		}
		_, err := r.vm.RunScript(pkg.Manifest.ID+".js", "(function(){'use strict';"+pkg.Code+"\n})()")
		return err
	}); err != nil {
		r.Stop()
		return nil, err
	}
	r.invoke, _ = goja.AssertFunction(r.vm.Get("__invoke"))
	go r.loop()
	go func() {
		defer close(r.ready)
		if _, r.failed = r.call(r.ctx, "start"); r.failed == nil {
			return
		}
		if err := r.failed; r.ctx.Err() == nil {
			host.Status(pkg.Manifest.ID, State{Status: lang.T("Błąd: ") + err.Error()})
			log.Printf(lang.T("moduł %s: %v"), pkg.Manifest.ID, err)
		}
	}()
	return r, nil
}

// begun czeka najwyżej d, aż moduł się uruchomi, i mówi, co się nie udało. Moduł, który startuje dłużej, uchodzi za dobry.
func (r *Runtime) begun(d time.Duration) error {
	select {
	case <-r.ready:
		return r.failed
	case <-time.After(d):
		return nil
	}
}

// turns pozwala pracować naraz tylko dwóm modułom. Zero W ma jeden rdzeń: gdy po włączeniu panelu wszystkie ruszały razem,
// praca na dwie sekundy trwała kilkanaście i wyglądała na zawieszenie.
var turns = make(chan struct{}, 2)

// guard przerywa kod, który zajął procesor na zbyt długo.
func (r *Runtime) guard(f func() error) error {
	select {
	case turns <- struct{}{}:
	case <-r.ctx.Done():
		return context.Cause(r.ctx)
	}
	defer func() { <-turns }()
	from := time.Now()
	defer func() {
		if d := time.Since(from); d > jobSlow {
			log.Printf(lang.T("moduł %s: pracował bez przerwy %s"), r.pkg.Manifest.ID, d.Round(100*time.Millisecond))
		}
	}()
	t := time.AfterFunc(jobLimit, func() { r.vm.Interrupt(lang.T("moduł zawiesił się")) })
	err := f()
	if !t.Stop() {
		return errors.New(lang.T("moduł zawiesił się"))
	}
	return err
}

func (r *Runtime) loop() {
	for {
		select {
		case <-r.ctx.Done():
			return
		case f := <-r.jobs:
			if err := r.guard(func() (err error) {
				defer func() {
					if p := recover(); p != nil {
						err = fmt.Errorf("%v", p)
						if _, bad := p.(*goja.InterruptedError); !bad {
							log.Printf(lang.T("moduł %s: %v"), r.pkg.Manifest.ID, p)
							err = nil
						}
					}
				}()
				f()
				return nil
			}); err != nil {
				if r.ctx.Err() != nil { // zatrzymany z zewnątrz
					return
				}
				log.Printf(lang.T("moduł %s: %v"), r.pkg.Manifest.ID, err)
				r.host.Status(r.pkg.Manifest.ID, State{Status: lang.T("Moduł się zawiesił i został zatrzymany")})
				r.cancel(err)
				r.closeAll()
				return
			}
		}
	}
}

// post dodaje zadanie do pętli modułu.
func (r *Runtime) post(f func()) {
	select {
	case r.jobs <- f:
	case <-r.ctx.Done():
	}
}

func (r *Runtime) Stop() {
	r.cancel(errStopped)
	r.vm.Interrupt("stop")
	r.closeAll()
}

// Done zamyka się, gdy moduł przestał działać; powód podaje Err.
func (r *Runtime) Done() <-chan struct{} { return r.ctx.Done() }
func (r *Runtime) Crashed() bool {
	return r.ctx.Err() != nil && !errors.Is(context.Cause(r.ctx), errStopped)
}

func (r *Runtime) closeAll() {
	r.conns.Range(func(k, _ any) bool { _ = k.(io.Closer).Close(); return true })
}

// call wywołuje funkcję modułu i czeka na wynik (także obietnicę).
func (r *Runtime) call(ctx context.Context, name string, args ...any) (any, error) {
	type res struct {
		v   any
		err error
	}
	ch := make(chan res, 1)
	r.post(func() {
		vals := make([]any, len(args))
		copy(vals, args)
		_, err := r.invoke(goja.Undefined(), r.vm.ToValue(name), r.vm.NewArray(vals...),
			r.vm.ToValue(func(v goja.Value) { ch <- res{v: v.Export()} }),
			r.vm.ToValue(func(s string) { ch <- res{err: errors.New(s)} }))
		if err != nil {
			select {
			case ch <- res{err: err}:
			default:
			}
		}
	})
	select {
	case x := <-ch:
		return x.v, x.err
	case <-ctx.Done():
		return nil, errors.New(lang.T("urządzenie nie odpowiedziało na czas"))
	case <-r.ctx.Done():
		return nil, context.Cause(r.ctx)
	}
}

func (r *Runtime) Action(ctx context.Context, id, action, value string) error {
	_, err := r.call(ctx, "action", id, action, value)
	return err
}

func (r *Runtime) Level(ctx context.Context, id, level string, v float64) error {
	_, err := r.call(ctx, "level", id, level, v)
	return err
}

func (r *Runtime) Setup(ctx context.Context, step string, input map[string]any) (any, error) {
	return r.call(ctx, "setup", step, input)
}

// Suggest pyta moduł, co można wpisać w pole; form to reszta formularza.
func (r *Runtime) Suggest(ctx context.Context, field, text string, form any) (any, error) {
	return r.call(ctx, "suggest", field, text, form)
}

func (r *Runtime) u8(b []byte) goja.Value {
	v, err := r.vm.New(r.vm.Get("Uint8Array"), r.vm.ToValue(r.vm.NewArrayBuffer(b)))
	if err != nil {
		panic(err)
	}
	return v
}

func (r *Runtime) raw(v goja.Value) []byte {
	switch x := v.Export().(type) {
	case []byte:
		return bytes.Clone(x)
	case goja.ArrayBuffer:
		return bytes.Clone(x.Bytes())
	case string:
		return []byte(x)
	}
	panic(r.vm.NewTypeError(lang.T("oczekiwano danych binarnych")))
}

// async wykonuje f poza pętlą modułu i zwraca obietnicę.
func (r *Runtime) async(f func() (func() any, error)) goja.Value {
	p, resolve, reject := r.vm.NewPromise()
	go func() {
		v, err := f()
		r.post(func() {
			if err != nil {
				_ = reject(r.vm.NewGoError(err))
			} else {
				var x any
				if ex := r.vm.Try(func() { x = v() }); ex != nil {
					_ = reject(ex.Value())
				} else {
					_ = resolve(x)
				}
			}
		})
	}()
	return r.vm.ToValue(p)
}

func (r *Runtime) throw(err error) {
	if err != nil {
		panic(r.vm.NewGoError(err))
	}
}

func (r *Runtime) emit(f goja.Callable, args ...any) {
	vals := make([]goja.Value, len(args))
	for i, a := range args {
		if b, ok := a.([]byte); ok {
			vals[i] = r.u8(b)
		} else {
			vals[i] = r.vm.ToValue(a)
		}
	}
	if _, err := f(goja.Undefined(), vals...); err != nil {
		if _, bad := err.(*goja.InterruptedError); bad {
			panic(err)
		}
		log.Printf(lang.T("moduł %s: %v"), r.pkg.Manifest.ID, err)
	}
}

func (r *Runtime) bind(settings map[string]any) {
	vm, id := r.vm, r.pkg.Manifest.ID
	set := func(k string, v any) { _ = vm.Set(k, v) }
	if settings == nil {
		settings = map[string]any{}
	}
	for _, f := range r.pkg.Manifest.In(r.pkg.English).Settings {
		if _, ok := settings[f.ID]; !ok && f.Default != nil {
			settings[f.ID] = f.Default
		}
	}
	set("settings", settings)
	set("lang", lang.Get())
	dict := r.pkg.English
	if lang.Get() != lang.EN {
		dict = nil
	}
	set("__words", func(s string) string { return lang.From(dict, s) })
	set("__sys", func(s string) string { return lang.T(s) })
	r.own = ownHosts(settings)
	set("log", func(c goja.FunctionCall) goja.Value {
		var s []string
		for _, a := range c.Arguments {
			s = append(s, a.String())
		}
		log.Printf(lang.T("moduł %s: %s"), id, strings.Join(s, " "))
		return nil
	})
	set("status", func(text string, ok goja.Value) {
		s := State{Status: text, OK: ok == nil || goja.IsUndefined(ok) || ok.ToBoolean()}
		if ok != nil && ok.ExportType() != nil {
			switch ok.Export() {
			case "busy":
				s.Busy = true
			case "stop":
				s.OK, s.stop = false, true
			}
		}
		r.host.Status(id, s)
	})
	set("__host", map[string]any{
		"utf8":     func(s string) goja.Value { return r.u8([]byte(s)) },
		"fromUtf8": func(v goja.Value) string { return strings.ToValidUTF8(string(r.raw(v)), "\uFFFD") },
		"b64":      func(v goja.Value) string { return base64.StdEncoding.EncodeToString(r.raw(v)) },
		"fromB64": func(s string) goja.Value {
			b, err := base64.StdEncoding.DecodeString(s)
			r.throw(err)
			return r.u8(b)
		},
	})
	r.bindTimers()
	r.bindCrypto()
	r.bindTime()
	r.bindPlayers()
	set("alert", func(a core.Alert) { a.From = id; r.host.Alert(a) })
	set("store", map[string]any{
		"get": func(k string) any { return r.store[k] },
		"set": func(k string, v goja.Value) {
			// Kopia przez JSON odcina zapis od żywych obiektów modułu.
			b, err := json.Marshal(v.Export())
			r.throw(err)
			var x any
			r.throw(json.Unmarshal(b, &x))
			if x == nil {
				delete(r.store, k)
			} else {
				r.store[k] = x
			}
			r.throw(r.host.Save(id, r.store))
		},
	})
	set("entities", map[string]any{"set": func(v goja.Value) {
		b, err := json.Marshal(v.Export())
		r.throw(err)
		var list []core.Entity
		r.throw(json.Unmarshal(b, &list))
		if len(list) > 1000 {
			list = list[:1000]
		}
		for i := range list {
			for j := range list[i].Lists {
				l := &list[i].Lists[j]
				l.Items = l.Items[:min(len(l.Items), 100)]
			}
		}
		if r.ctx.Err() == nil {
			r.host.Entities(id, list)
		}
	}})
	set("boards", map[string]any{
		"set": func(bid, name string, v goja.Value) {
			b, err := json.Marshal(v.Export())
			r.throw(err)
			var x render.Board
			r.throw(json.Unmarshal(b, &x))
			r.host.Boards.Set(id+"."+bid, name, x)
		},
		"list":  func() any { return r.host.Boards.List() },
		"url":   func(bid, peer string) string { return r.host.Boards.URL(bid, peer) },
		"chime": func(peer string) string { return r.host.Boards.ChimeURL(peer) },
	})
	set("http", func(req struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
		Timeout int               `json:"timeout"`
		Only    map[string]any    `json:"only"` // pola odpowiedzi JSON, które mają zostać
	}) goja.Value {
		return r.async(func() (func() any, error) {
			u, err := url.Parse(req.URL)
			if err == nil {
				err = r.allowURL(u)
			}
			if err != nil {
				return nil, err
			}
			if req.Method == "" {
				req.Method = "GET"
			}
			t := time.Duration(req.Timeout) * time.Millisecond
			if t <= 0 || t > time.Minute {
				t = 10 * time.Second
			}
			ctx, cancel := context.WithTimeout(r.ctx, t)
			defer cancel()
			q, err := http.NewRequestWithContext(ctx, req.Method, req.URL, strings.NewReader(req.Body))
			if err != nil {
				return nil, err
			}
			for k, v := range req.Headers {
				q.Header.Set(k, v)
			}
			resp, b, err := r.fetch(q, bodyLimit)
			if err != nil {
				return nil, err
			}
			if req.Only != nil && resp.StatusCode < 300 {
				b = pick(b, req.Only)
			}
			h := map[string]string{}
			for k := range resp.Header {
				h[strings.ToLower(k)] = resp.Header.Get(k)
			}
			cookies := map[string]string{}
			for _, c := range resp.Cookies() {
				cookies[c.Name] = c.Value
			}
			return func() any {
				return map[string]any{"status": resp.StatusCode, "headers": h, "cookies": cookies, "body": string(b)}
			}, nil
		})
	})
	set("ble", map[string]any{"listen": func(uuid int, fn goja.Callable) func() {
		if !r.pkg.Manifest.Permissions.BLE {
			r.throw(errors.New(lang.T("moduł nie ma zgody na odbiór Bluetooth")))
		}
		stop := r.host.BLE.Listen(func(a ble.Advert) {
			if int(a.UUID) == uuid {
				r.post(func() { r.emit(fn, a.Addr, a.Data, a.RSSI) })
			}
		})
		context.AfterFunc(r.ctx, stop)
		return stop
	}, "eager": func(minutes float64) {
		if r.pkg.Manifest.Permissions.BLE && minutes > 0 {
			r.host.BLE.Eager(time.Duration(min(minutes, 30) * float64(time.Minute)))
		}
	}})
	set("net", map[string]any{"tcp": r.tcp, "udp": r.udp, "alive": r.alive, "scan": r.scan, "addresses": r.addresses, "devices": r.devices, "gateway": r.gateway, "mdns": func(typ string, fn goja.Callable) func() {
		r.throw(r.needLAN())
		stop := r.host.MDNS.Browse(typ, func(s mdns.Service) { r.post(func() { r.emit(fn, s) }) })
		context.AfterFunc(r.ctx, stop)
		return stop
	}})
}

// fetch wysyła zapytanie i pilnuje, żeby przekierowanie nie wyprowadziło go poza zgody modułu.
func (r *Runtime) fetch(q *http.Request, limit int64) (*http.Response, []byte, error) {
	c := *r.host.Client
	c.Transport = router{c.Transport}
	c.CheckRedirect = func(n *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return errors.New(lang.T("za dużo przekierowań"))
		}
		return r.allowURL(n.URL)
	}
	resp, err := c.Do(q)
	if err != nil {
		return nil, nil, simplify(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, nil, simplify(err)
	}
	if int64(len(b)) > limit {
		return nil, nil, errors.New(lang.T("odpowiedź serwera jest za duża"))
	}
	return resp, b, nil
}

// simplify skraca błędy sieciowe do zdań, które zobaczy użytkownik.
func simplify(err error) error {
	var dns *net.DNSError
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH):
		return errors.New(lang.T("brak odpowiedzi"))
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New(lang.T("urządzenie odrzuciło połączenie"))
	case errors.As(err, &dns):
		return fmt.Errorf(lang.T("nie znaleziono adresu %s"), dns.Name)
	}
	var ue *url.Error
	if errors.As(err, &ue) { // adres zapytania może zawierać hasło albo klucz
		return ue.Err
	}
	return err
}

// bindTime daje modułom strefy czasowe, których nie ma w samym JavaScripcie.
func (r *Runtime) bindTime() {
	zone := func(name string) *time.Location {
		if name == "" {
			return r.host.Zone()
		}
		l, err := time.LoadLocation(name)
		if err != nil || name == "Local" {
			r.throw(fmt.Errorf(lang.T("nieznana strefa czasowa %s"), name))
		}
		return l
	}
	_ = r.vm.Set("time", map[string]any{
		// mono odmierza czas równo, także gdy zegar zostanie przestawiony.
		"mono": func() int64 { return time.Since(started).Milliseconds() },
		"boot": boot(), // inny po każdym uruchomieniu programu, czyli gdy mono liczy od nowa
		"parts": func(ms int64, z string) map[string]int {
			t := time.UnixMilli(ms).In(zone(z))
			return map[string]int{"year": t.Year(), "month": int(t.Month()), "day": t.Day(), "hour": t.Hour(), "minute": t.Minute(), "second": t.Second(), "weekday": int(t.Weekday())}
		},
		"from": func(y, mo, d, h, mi, s int, z string) int64 {
			return time.Date(y, time.Month(mo), d, h, mi, s, 0, zone(z)).UnixMilli()
		},
	})
}

func (r *Runtime) bindTimers() {
	timers := map[int64]*time.Timer{}
	add := func(repeat bool) func(goja.Callable, float64) int64 {
		return func(f goja.Callable, ms float64) int64 {
			r.timers++
			n := r.timers
			d := max(time.Duration(ms)*time.Millisecond, time.Millisecond)
			if repeat {
				d = max(d, 20*time.Millisecond)
			}
			var arm func()
			arm = func() {
				timers[n] = time.AfterFunc(d, func() {
					r.post(func() {
						if _, live := timers[n]; !live {
							return
						}
						delete(timers, n)
						if repeat {
							arm()
						}
						r.emit(f)
					})
				})
			}
			arm()
			return n
		}
	}
	clear := func(n int64) {
		if t := timers[n]; t != nil {
			t.Stop()
			delete(timers, n)
		}
	}
	_ = r.vm.Set("setTimeout", add(false))
	_ = r.vm.Set("setInterval", add(true))
	_ = r.vm.Set("clearTimeout", clear)
	_ = r.vm.Set("clearInterval", clear)
}

func (r *Runtime) bindCrypto() {
	block := func(k []byte) cipher.Block {
		b, err := aes.NewCipher(k)
		r.throw(err)
		return b
	}
	full := func(b []byte) []byte {
		if len(b) == 0 || len(b)%16 != 0 {
			r.throw(errors.New(lang.T("zaszyfrowane dane mają złą długość")))
		}
		return b
	}
	pad := func(b []byte) []byte {
		n := 16 - len(b)%16
		return append(b, bytes.Repeat([]byte{byte(n)}, n)...)
	}
	unpad := func(b []byte) []byte {
		n := int(b[len(b)-1])
		if n < 1 || n > 16 || !bytes.Equal(b[len(b)-n:], bytes.Repeat([]byte{byte(n)}, n)) {
			r.throw(errors.New(lang.T("nie udało się odszyfrować danych, klucz jest zły")))
		}
		return b[:len(b)-n]
	}
	ecb := func(in []byte, f func(dst, src []byte)) []byte {
		for i := 0; i < len(in); i += 16 {
			f(in[i:], in[i:i+16])
		}
		return in
	}
	type V = goja.Value
	_ = r.vm.Set("crypto", map[string]any{
		"random": func(n int) V {
			b := make([]byte, min(max(n, 0), 1<<16))
			_, _ = rand.Read(b)
			return r.u8(b)
		},
		"md5":  func(d V) V { h := md5.Sum(r.raw(d)); return r.u8(h[:]) },
		"sha1": func(d V) V { h := sha1.Sum(r.raw(d)); return r.u8(h[:]) },
		// rc4 pomija pierwsze skip bajtów strumienia. Używa go tylko chmura Xiaomi.
		"rc4": func(k, d V, skip int) V {
			c, err := rc4.NewCipher(r.raw(k))
			r.throw(err)
			x := make([]byte, min(max(skip, 0), 1<<16))
			c.XORKeyStream(x, x)
			b := bytes.Clone(r.raw(d))
			c.XORKeyStream(b, b)
			return r.u8(b)
		},
		"ccmDecrypt": func(k, nonce, d, aad V, tag int) V {
			b, err := ccmOpen(block(r.raw(k)), r.raw(nonce), r.raw(d), r.raw(aad), tag)
			r.throw(err)
			return r.u8(b)
		},
		"sha256": func(d V) V { h := sha256.Sum256(r.raw(d)); return r.u8(h[:]) },
		"hmac": func(k, d V) V {
			h := hmac.New(sha256.New, r.raw(k))
			h.Write(r.raw(d))
			return r.u8(h.Sum(nil))
		},
		// Trzeci argument false wyłącza dopełnianie PKCS#7.
		"ecbEncrypt": func(k, d V, p V) V {
			b := r.raw(d)
			if p == nil || goja.IsUndefined(p) || p.ToBoolean() {
				b = pad(b)
			}
			return r.u8(ecb(full(b), block(r.raw(k)).Encrypt))
		},
		"ecbDecrypt": func(k, d V, p V) V {
			b := ecb(full(r.raw(d)), block(r.raw(k)).Decrypt)
			if p == nil || goja.IsUndefined(p) || p.ToBoolean() {
				b = unpad(b)
			}
			return r.u8(b)
		},
		"cbcEncrypt": func(k, iv, d V) V {
			b := pad(r.raw(d))
			cipher.NewCBCEncrypter(block(r.raw(k)), full(r.raw(iv))[:16]).CryptBlocks(b, b)
			return r.u8(b)
		},
		"cbcDecrypt": func(k, iv, d V) V {
			b := full(r.raw(d))
			cipher.NewCBCDecrypter(block(r.raw(k)), full(r.raw(iv))[:16]).CryptBlocks(b, b)
			return r.u8(unpad(b))
		},
		"gcmEncrypt": func(k, iv, d, aad V) V {
			g, err := cipher.NewGCM(block(r.raw(k)))
			r.throw(err)
			n := r.raw(iv)
			if len(n) != 12 {
				r.throw(errors.New(lang.T("zła długość wektora")))
			}
			return r.u8(g.Seal(nil, n, r.raw(d), r.raw(aad)))
		},
		"gcmDecrypt": func(k, iv, d, aad V) V {
			g, err := cipher.NewGCM(block(r.raw(k)))
			r.throw(err)
			n := r.raw(iv)
			if len(n) != 12 {
				r.throw(errors.New(lang.T("zła długość wektora")))
			}
			b, err := g.Open(nil, n, r.raw(d), r.raw(aad))
			if err != nil {
				r.throw(errors.New(lang.T("nie udało się odszyfrować danych, klucz jest zły")))
			}
			return r.u8(b)
		},
	})
}

func (r *Runtime) needLAN() error {
	if !r.pkg.Manifest.Permissions.LAN {
		return errors.New(lang.T("moduł nie ma zgody na łączenie się z siecią domową"))
	}
	return nil
}

// allowLAN przepuszcza tylko adresy sieci domowej.
func (r *Runtime) allowLAN(host string) error {
	if err := r.needLAN(); err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf(lang.T("%q nie jest adresem IP"), host)
	}
	if atHome(ip) {
		return nil
	}
	return fmt.Errorf(lang.T("adres %s nie należy do sieci domowej"), host)
}

func (r *Runtime) allowURL(u *url.URL) error {
	h := strings.ToLower(u.Hostname())
	if r.pkg.Manifest.Permissions.Own && r.own[h] && (u.Scheme == "http" || u.Scheme == "https") {
		return nil
	}
	for _, p := range r.pkg.Manifest.Permissions.HTTP {
		if suffix, ok := strings.CutPrefix(p, "*"); u.Scheme == "https" && (h == p || ok && strings.HasSuffix(h, suffix)) {
			return nil
		}
	}
	if _, err := netip.ParseAddr(h); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		return r.allowLAN(h)
	}
	return fmt.Errorf(lang.T("moduł nie ma zgody na łączenie się z %s"), h)
}

func (r *Runtime) track(c io.Closer) error {
	if r.nconn >= maxConns {
		c.Close()
		return errors.New(lang.T("moduł otworzył za dużo połączeń"))
	}
	r.nconn++
	r.conns.Store(c, true)
	if r.ctx.Err() != nil {
		c.Close()
	}
	return nil
}

func (r *Runtime) untrack(c io.Closer) {
	if _, ok := r.conns.LoadAndDelete(c); ok {
		r.nconn--
	}
}

func (r *Runtime) tcp(o struct {
	Host    string `json:"host"`
	Port    int    `json:"port"`
	TLS     bool   `json:"tls"`
	Timeout int    `json:"timeout"`
}) goja.Value {
	r.throw(r.allowLAN(o.Host))
	return r.async(func() (func() any, error) {
		t := time.Duration(o.Timeout) * time.Millisecond
		if t <= 0 || t > 30*time.Second {
			t = 5 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.ctx, t)
		defer cancel()
		addr := net.JoinHostPort(o.Host, strconv.Itoa(o.Port))
		var c net.Conn
		var err error
		if o.TLS {
			c, err = (&tls.Dialer{Config: lanTLS}).DialContext(ctx, "tcp", addr)
		} else {
			c, err = (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		}
		if err != nil {
			return nil, simplify(err)
		}
		return func() any {
			r.throw(r.track(c))
			out := make(chan []byte, 64)
			done := make(chan struct{})
			go func() {
				for {
					select {
					case b := <-out:
						_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
						if _, err := c.Write(b); err != nil {
							c.Close()
							return
						}
					case <-done:
						return
					}
				}
			}()
			obj := r.vm.NewObject()
			_ = obj.Set("write", func(v goja.Value) {
				select {
				case out <- r.raw(v):
				default:
					c.Close()
					r.throw(errors.New(lang.T("urządzenie nie odbiera danych")))
				}
			})
			_ = obj.Set("close", func() { c.Close() })
			_ = obj.Set("localIP", c.LocalAddr().(*net.TCPAddr).IP.String())
			go func() {
				buf := make([]byte, 16<<10)
				for {
					n, err := c.Read(buf)
					if n > 0 {
						b := bytes.Clone(buf[:n])
						r.post(func() {
							if f, ok := goja.AssertFunction(obj.Get("onData")); ok {
								r.emit(f, b)
							}
						})
					}
					if err != nil {
						c.Close()
						close(done)
						r.post(func() {
							r.untrack(c)
							if f, ok := goja.AssertFunction(obj.Get("onClose")); ok {
								r.emit(f)
							}
						})
						return
					}
				}
			}()
			return obj
		}, nil
	})
}

func (r *Runtime) udp(port int, fn goja.Callable) goja.Value {
	r.throw(r.needLAN())
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		return c.Control(func(fd uintptr) {
			_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
			_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
		})
	}}
	pc, err := lc.ListenPacket(r.ctx, "udp4", ":"+strconv.Itoa(port))
	r.throw(err)
	r.throw(r.track(pc))
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, src, err := pc.ReadFrom(buf)
			if err != nil {
				pc.Close()
				r.post(func() { r.untrack(pc) })
				return
			}
			b, a := bytes.Clone(buf[:n]), src.(*net.UDPAddr)
			r.post(func() { r.emit(fn, b, a.IP.String(), a.Port) })
		}
	}()
	obj := r.vm.NewObject()
	_ = obj.Set("send", func(v goja.Value, host string, port int) {
		r.throw(r.allowLAN(host))
		_, _ = pc.WriteTo(r.raw(v), &net.UDPAddr{IP: net.ParseIP(host), Port: port})
	})
	_ = obj.Set("close", func() { pc.Close() })
	return obj
}
