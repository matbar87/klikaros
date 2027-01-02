// Package update pobiera podpisane wydania i moduły z GitHuba oraz zarządza dwiema kopiami systemu.
package update

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/modules"

	"golang.org/x/sys/unix"
)

// Repo to publiczne repozytorium z wydaniami i sklepem.
// Repo to adres repozytorium. Do wersji 1.5 nazywało się OldRepo; panel szuka pod obiema nazwami,
// a odnośniki prowadzą do starej, bo GitHub przekierowuje z niej także po zmianie.
const Repo, OldRepo = "matbar87/klikaros", "matbar87/ajazz-control-pi"

// Rodzaje podpisów. Podpis katalogu nie pasuje do obrazu systemu i odwrotnie.
const (
	KindSystem = "ajazz-system"
	KindStore  = "ajazz-sklep"
)

//go:embed klucz-publiczny.txt
var publicKey string

type Client struct {
	HTTP *http.Client
	API  string // domyślnie https://api.github.com
	Web  string // domyślnie https://github.com
	Key  ed25519.PublicKey
}

func NewClient(h *http.Client) (*Client, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if err != nil || len(k) != ed25519.PublicKeySize {
		return nil, errors.New(lang.T("zły klucz publiczny aktualizacji"))
	}
	return &Client{HTTP: h, API: "https://api.github.com", Web: "https://github.com", Key: k}, nil
}

// Message to treść, którą się podpisuje.
func Message(kind string, data []byte) []byte { return append([]byte(kind+"\n"), data...) }

func (c *Client) open(ctx context.Context, url string) (io.ReadCloser, int64, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		log.Printf("GitHub: %v", err)
		var c x509.CertificateInvalidError
		if errors.As(err, &c) && c.Reason == x509.Expired {
			return nil, 0, errors.New(lang.T("zegar nie jest jeszcze ustawiony, spróbuj za chwilę"))
		}
		return nil, 0, errors.New(lang.T("nie udało się połączyć z GitHubem"))
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		if resp.StatusCode == 404 {
			if old := strings.Replace(url, "/"+Repo+"/", "/"+OldRepo+"/", 1); old != url {
				return c.open(ctx, old)
			}
			return nil, 0, errNone
		}
		return nil, 0, fmt.Errorf(lang.T("GitHub odpowiedział błędem %d"), resp.StatusCode)
	}
	return resp.Body, resp.ContentLength, nil
}

var errNone error = lang.Err("w repozytorium nie ma jeszcze wydań albo repozytorium jest prywatne")

func (c *Client) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	r, _, err := c.open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New(lang.T("plik z GitHuba jest za duży"))
	}
	return b, err
}

// signed pobiera plik i sprawdza podpis leżący obok niego.
func (c *Client) signed(ctx context.Context, kind, url string, limit int64) ([]byte, error) {
	b, err := c.get(ctx, url, limit)
	if err != nil {
		return nil, err
	}
	s, err := c.get(ctx, url+".sig", 1000)
	if err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(s)))
	if err != nil || !ed25519.Verify(c.Key, Message(kind, b), sig) {
		return nil, errors.New(lang.T("podpis pliku jest nieprawidłowy"))
	}
	return b, nil
}

// Release to wydanie systemu.
type Release struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	base    string
	file    systemFile
}

type systemFile struct {
	Version string `json:"version"`
	File    string `json:"file"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Changes string `json:"changes"` // treść pliku WERSJA
	English string `json:"changes_en"`
}

var versionRE = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// Changes wybiera z treści pliku WERSJA opisy wersji nowszych od since. Numery zostają tylko wtedy, gdy wersji jest kilka.
func Changes(text, since string) string {
	var heads, notes []string
	skip := true
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case versionRE.MatchString(l):
			if skip = !modules.Newer(l, since); !skip {
				heads, notes = append(heads, l), append(notes, "")
			}
		case l != "" && !skip:
			notes[len(notes)-1] += l + "\n"
		}
	}
	for i := range notes {
		if notes[i] = strings.TrimSpace(notes[i]); len(notes) > 1 {
			notes[i] = lang.T("Wersja ") + heads[i] + "\n" + notes[i]
		}
	}
	return strings.Join(notes, "\n\n")
}

// NotesSince opisuje, co się zmieniło od wersji since. Wydania sprzed 1.4.7 mają tylko wspólny opis.
func (r *Release) NotesSince(since string) string {
	if lang.Get() == lang.EN {
		if s := Changes(r.file.English, since); s != "" {
			return s
		}
	}
	return cmp.Or(Changes(r.file.Changes, since), r.Notes)
}

// Latest zwraca najnowsze wydanie.
func (c *Client) Latest(ctx context.Context) (*Release, error) {
	b, err := c.get(ctx, c.API+"/repos/"+Repo+"/releases/latest", 4<<20)
	if err != nil {
		return nil, err
	}
	var g struct {
		Tag  string `json:"tag_name"`
		Body string `json:"body"`
	}
	if err := json.Unmarshal(b, &g); err != nil {
		return nil, err
	}
	if _, err := modules.ParseVersion(g.Tag); err != nil {
		return nil, err
	}
	r := &Release{Notes: g.Body, base: c.Web + "/" + Repo + "/releases/download/" + g.Tag + "/"}
	b, err = c.signed(ctx, KindSystem, r.base+"system.json", 1<<16)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &r.file); err != nil {
		return nil, err
	}
	if r.file.Version != strings.TrimPrefix(g.Tag, "v") || filepath.Base(r.file.File) != r.file.File || r.file.Size <= 0 || r.file.Size > 200<<20 {
		return nil, errors.New(lang.T("opis wydania jest niespójny"))
	}
	r.Version = r.file.Version
	return r, nil
}

// Item to moduł w sklepie.
type Item struct {
	modules.Manifest
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	// English to angielskie teksty manifestu.
	English map[string]string `json:"en,omitempty"`
}

func (c *Client) storeURL() string { return c.Web + "/" + Repo + "/releases/download/sklep/" }

// Store pobiera katalog sklepu.
func (c *Client) Store(ctx context.Context) ([]Item, error) {
	b, err := c.signed(ctx, KindStore, c.storeURL()+"katalog.json", 4<<20)
	if err != nil {
		return nil, err
	}
	var k struct {
		Modules []Item `json:"modules"`
	}
	if err := json.Unmarshal(b, &k); err != nil {
		return nil, err
	}
	for i := range k.Modules {
		it := &k.Modules[i]
		it.Manifest, it.English = it.Manifest.In(it.English), nil
	}
	return k.Modules, nil
}

// Module pobiera moduł i porównuje go z katalogiem.
func (c *Client) Module(ctx context.Context, it Item) ([]byte, error) {
	if filepath.Base(it.File) != it.File {
		return nil, errors.New(lang.T("zła nazwa pliku w katalogu"))
	}
	b, err := c.get(ctx, c.storeURL()+it.File, 4<<20)
	if err != nil {
		return nil, err
	}
	if h := sha256.Sum256(b); hex.EncodeToString(h[:]) != it.SHA256 {
		return nil, errors.New(lang.T("plik modułu różni się od katalogu"))
	}
	p, err := modules.ParsePackage(b)
	if err != nil {
		return nil, err
	}
	if p.Manifest.ID != it.ID || p.Manifest.Version != it.Version {
		return nil, errors.New(lang.T("plik modułu różni się od katalogu"))
	}
	return b, nil
}

// Boot to partycja startowa z kopiami systemu w katalogach a/ i b/.
type Boot struct {
	Dir     string
	Cmdline string // domyślnie /proc/cmdline
	Board   string // opis płytki, domyślnie /proc/device-tree/compatible
	Remount func(rw bool) error
	Reboot  func(arg string) error

	mu sync.Mutex // jeden zapis na partycję naraz
}

func NewBoot(dir string) *Boot {
	return &Boot{Dir: dir, Cmdline: "/proc/cmdline", Board: "/proc/device-tree/compatible",
		Remount: func(rw bool) error {
			f := uintptr(syscall.MS_REMOUNT)
			if !rw {
				syscall.Sync()
				f |= syscall.MS_RDONLY
			}
			return syscall.Mount("", dir, "", f, "")
		},
		Reboot: reboot}
}

var slotRE = regexp.MustCompile(`(?m)^os_prefix=([ab])/\r?$`)
var runningRE = regexp.MustCompile(`(?:^| )ajazz\.slot=([ab])(?: |\n|$)`)

func find(path string, re *regexp.Regexp) string {
	b, _ := os.ReadFile(path)
	if m := re.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

// Running to kopia, z której działa system; pusta poza Raspberry Pi.
func (b *Boot) Running() string { return find(b.Cmdline, runningRE) }

// Default to kopia, która uruchomi się po zwykłym włączeniu zasilania.
func (b *Boot) Default() string { return find(filepath.Join(b.Dir, "config.txt"), slotRE) }

// Trial mówi, że działa wersja próbna, jeszcze niezatwierdzona.
func (b *Boot) Trial() bool { r := b.Running(); return r != "" && r != b.Default() }

func other(s string) string {
	if s == "a" {
		return "b"
	}
	return "a"
}

// Zero mówi, czy to Raspberry Pi Zero; tak samo traktuje nieznaną płytkę.
func (b *Boot) Zero() bool {
	c, _ := os.ReadFile(b.Board)
	return len(c) == 0 || strings.Contains(string(c), "raspberrypi,model-zero")
}

// Previous zwraca wersję w drugiej kopii albo pusty tekst.
func (b *Boot) Previous() string {
	r := b.Running()
	if r == "" {
		return ""
	}
	if !b.Zero() {
		if _, err := os.Stat(filepath.Join(b.Dir, other(r), "bcm2710-rpi-3-b.dtb")); err != nil {
			return "" // wersje sprzed 2.8.0 uruchomią się tylko na Zero, a karta mogła wcześniej w nim pracować
		}
	}
	v, _ := os.ReadFile(filepath.Join(b.Dir, other(r), "version.txt"))
	return strings.TrimSpace(string(v))
}

// Write zapisuje plik na partycji startowej, a Drop go usuwa.
func (b *Boot) Write(name string, data []byte) error {
	return b.writable(func() error { return writeSync(filepath.Join(b.Dir, name), data) })
}

func (b *Boot) Drop(name string) error {
	return b.writable(func() error { return os.Remove(filepath.Join(b.Dir, name)) })
}

func (b *Boot) writable(f func() error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.Remount(true); err != nil {
		return fmt.Errorf(lang.T("karta SD jest tylko do odczytu: %w"), err)
	}
	return errors.Join(f(), b.Remount(false))
}

func writeSync(path string, data []byte) error {
	f, err := os.Create(path + ".new")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// point zapisuje plik startowy wskazujący podaną kopię.
func (b *Boot) point(file, slot string) error {
	c, err := os.ReadFile(filepath.Join(b.Dir, "config.txt"))
	if err != nil {
		return err
	}
	if !slotRE.Match(c) {
		return errors.New(lang.T("config.txt nie wskazuje kopii systemu"))
	}
	return writeSync(filepath.Join(b.Dir, file), slotRE.ReplaceAll(c, []byte("os_prefix="+slot+"/")))
}

// Commit zatwierdza działającą wersję próbną.
func (b *Boot) Commit() error {
	r := b.Running()
	if r == "" {
		return errors.New(lang.T("nie znam działającej kopii systemu"))
	}
	return b.writable(func() error {
		if err := b.point("config.txt", r); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(b.Dir, "tryboot.txt")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
}

// CanTry mówi, czy da się uruchomić drugą kopię.
func (b *Boot) CanTry() error {
	if b.Running() == "" || b.Previous() == "" {
		return errors.New(lang.T("nie ma drugiej wersji systemu"))
	}
	if b.Trial() {
		return errors.New(lang.T("poprzednia aktualizacja czeka jeszcze na zatwierdzenie"))
	}
	return nil
}

// Try uruchamia drugą kopię próbnie. Bez zatwierdzenia kolejny start wróci do obecnej.
func (b *Boot) Try() error {
	if err := b.CanTry(); err != nil {
		return err
	}
	r := b.Running()
	if err := b.writable(func() error { return b.point("tryboot.txt", other(r)) }); err != nil {
		return err
	}
	return b.Reboot("0 tryboot")
}

var fileRE = regexp.MustCompile(`^(kernel7?\.img|initramfs|cmdline\.txt|version\.txt|bcm27[0-9a-z-]+\.dtb)$`)

const unfinished = "nowa"

// Clean usuwa kopię, której pobieranie przerwał zanik zasilania.
func (b *Boot) Clean() error {
	dir := filepath.Join(b.Dir, unfinished)
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	return b.writable(func() error { return os.RemoveAll(dir) })
}

// Install pobiera wydanie do nieużywanej kopii i sprawdza je. Nie uruchamia go jeszcze.
func (b *Boot) Install(ctx context.Context, c *Client, r *Release, progress func(done, total int64)) error {
	run := b.Running()
	if run == "" {
		return errors.New(lang.T("aktualizacja działa tylko na Raspberry Pi"))
	}
	if b.Trial() {
		return errors.New(lang.T("poprzednia aktualizacja czeka jeszcze na zatwierdzenie"))
	}
	slot := other(run)
	dir := filepath.Join(b.Dir, slot)
	return b.writable(func() (err error) {
		// Kopia dostaje właściwą nazwę dopiero po sprawdzeniu, więc niepełna nie udaje poprzedniej wersji.
		tmp := filepath.Join(b.Dir, unfinished)
		if err := errors.Join(os.RemoveAll(tmp), os.RemoveAll(dir), os.MkdirAll(tmp, 0o755)); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, os.RemoveAll(tmp))
			}
		}()
		body, _, err := c.open(ctx, r.base+r.file.File)
		if err != nil {
			return err
		}
		defer body.Close()
		h := sha256.New()
		var done int64
		last := time.Now()
		src := io.TeeReader(io.LimitReader(body, r.file.Size+1), writerFunc(func(p []byte) (int, error) {
			h.Write(p)
			done += int64(len(p))
			if time.Since(last) > 300*time.Millisecond {
				last = time.Now()
				progress(done, r.file.Size)
			}
			return len(p), nil
		}))
		sums, err := unpack(src, tmp, slot)
		if err != nil {
			return fmt.Errorf(lang.T("pobieranie: %w"), err)
		}
		if _, err := io.Copy(io.Discard, src); err != nil {
			return fmt.Errorf(lang.T("pobieranie: %w"), err)
		}
		if done != r.file.Size || hex.EncodeToString(h.Sum(nil)) != r.file.SHA256 {
			return errors.New(lang.T("pobrany plik jest uszkodzony, spróbuj ponownie"))
		}
		progress(done, done)
		if err := verify(tmp, sums); err != nil {
			return err
		}
		return os.Rename(tmp, dir)
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func unpack(src io.Reader, dir, slot string) (map[string][32]byte, error) {
	sums := map[string][32]byte{}
	t := tar.NewReader(src)
	for {
		hd, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if hd.Typeflag != tar.TypeReg || !fileRE.MatchString(hd.Name) {
			return nil, fmt.Errorf(lang.T("niedozwolony plik %q"), hd.Name)
		}
		var in io.Reader = t
		if hd.Name == "cmdline.txt" {
			b, err := io.ReadAll(io.LimitReader(t, 4096))
			if err != nil {
				return nil, err
			}
			in = bytes.NewReader([]byte(strings.TrimSpace(string(b)) + " ajazz.slot=" + slot + "\n"))
		}
		f, err := os.Create(filepath.Join(dir, hd.Name))
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		_, err = io.Copy(io.MultiWriter(f, h), in)
		if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
			return nil, err
		}
		sums[hd.Name] = [32]byte(h.Sum(nil))
	}
	for _, n := range []string{"kernel.img", "kernel7.img", "initramfs", "cmdline.txt", "version.txt", "bcm2708-rpi-zero-w.dtb", "bcm2710-rpi-zero-2-w.dtb"} {
		if _, ok := sums[n]; !ok {
			return nil, fmt.Errorf(lang.T("w paczce brakuje pliku %s"), n)
		}
	}
	return sums, nil
}

// verify czyta pliki z karty jeszcze raz, żeby nie uruchomić źle zapisanej kopii.
func verify(dir string, sums map[string][32]byte) error {
	for n, want := range sums {
		f, err := os.Open(filepath.Join(dir, n))
		if err != nil {
			return err
		}
		// Bez tego jądro oddałoby kopię z pamięci zamiast danych z karty.
		if err := unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
			f.Close()
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return err
		}
		if [32]byte(h.Sum(nil)) != want {
			return fmt.Errorf(lang.T("karta SD źle zapisała plik %s"), n)
		}
	}
	return nil
}

func reboot(arg string) error {
	syscall.Sync()
	if arg == "" {
		return syscall.Reboot(syscall.LINUX_REBOOT_CMD_RESTART)
	}
	p, err := syscall.BytePtrFromString(arg)
	if err != nil {
		return err
	}
	return reboot2(p)
}
