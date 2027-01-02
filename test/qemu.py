"""Uruchamia gotowy obraz karty SD w emulatorze Raspberry Pi i sprawdza go od początku do końca.

Emulator nie ma oprogramowania startowego Raspberry Pi, więc skrypt robi jego pracę: czyta config.txt
albo tryboot.txt i ładuje wskazaną kopię systemu. Do pamięci dokleja atrapę panelu i sterowniki
potrzebne tylko w teście. Sam obraz karty pozostaje taki, jaki dostaje użytkownik.

Użycie: python test/qemu.py <scenariusz> [...]; bez argumentów wypisuje listę. Najpierw os/build.sh 1.0.0 i 1.0.1.
"""
import codecs, base64, ctypes, hashlib, http.cookiejar, json, os, re, shutil, signal, socket, ssl, struct, subprocess, sys, tarfile, threading, time, io, zipfile
import urllib.error, urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import fdt

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WORK = os.environ.get("QEMU_WORK", ROOT + "/build/qemu")
FW = os.environ.get("FIRMWARE_GIT", ROOT + "/build/firmware")
OFF = 4 << 20  # początek partycji startowej
KVER = re.search(r"KERNEL_VERSION=(\S+)", open(ROOT + "/os/versions.sh").read())[1]
FWREV = re.search(r"RPI_FIRMWARE_REV=(\S+)", open(ROOT + "/os/versions.sh").read())[1]
T0 = time.time()
REPO = "matbar87/klikaros"
EN = json.load(open(f"{ROOT}/internal/lang/en.json"))
def said(text, where): return text in where or EN[text] in where  # świeży system mówi po angielsku, po zalogowaniu test włącza polski


def say(*a): print(f"[{time.time() - T0:5.1f}s]", *a, flush=True)
def run(*a, **k): return subprocess.run(a, check=True, stdout=subprocess.PIPE, **k).stdout


def cpio(files):  # {ścieżka: (tryb, treść)}
    out = b""
    def rec(name, mode, data, ino):
        n = name.encode() + b"\0"
        h = b"070701" + b"".join(b"%08X" % x for x in (ino, mode, 0, 0, 1, 0, len(data), 0, 0, 0, 0, len(n), 0)) + n
        h += b"\0" * (-len(h) % 4)
        return h + data + b"\0" * (-len(data) % 4)
    for i, (p, (m, d)) in enumerate(files.items()):
        out += rec(p, m, d, i + 1000)
    return out + rec("TRAILER!!!", 0, b"", 0)


def overlay(pid, eth, arm7, tty, wd):
    v = KVER + ("-v7+" if arm7 else "+")
    mods = "uhid" + (" ccm ctr gcm mac80211_hwsim" if eth is False else "")
    dep = os.path.join(wd, "modules.dep")
    open(dep, "wb").write(run("git", "-C", FW, "show", f"{FWREV}:modules/{v}/modules.dep"))
    lst = run(sys.executable, "-I", ROOT + "/os/moduly.py", dep, *mods.split()).decode().split()
    f = {"test": (0o40755, b"")}
    for p in lst:
        f["test/" + os.path.basename(p)[:-3]] = (0o100644, subprocess.run(["xz", "-d"], input=run("git", "-C", FW, "show", f"{FWREV}:modules/{v}/{p}"), stdout=subprocess.PIPE, check=True).stdout)
    p = run(sys.executable, "-I", ROOT + "/os/moduly.py", dep, "hci_vhci").decode().split()[-1]  # ładuje go dopiero scenariusz bluetooth
    f["test/hci_vhci.ko"] = (0o100644, subprocess.run(["xz", "-d"], input=run("git", "-C", FW, "show", f"{FWREV}:modules/{v}/{p}"), stdout=subprocess.PIPE, check=True).stdout)
    f["test/atrapa"] = (0o100755, open(WORK + "/atrapa", "rb").read())
    f["test/rc"] = (0o100755, ("#!/bin/sh\nexport PATH=/bin\n" + "".join(("/test/atrapa modul /test/mac80211_hwsim.ko radios=3\n" if "hwsim" in p else f"insmod /test/{os.path.basename(p)[:-3]} 2>/dev/null\n") for p in lst) + "rm /dev/watchdog*  # emulator nie odlicza czasu, tylko od razu wyłącza komputer\n" + (HOME if eth is False else "") + "exit 0\n").encode())
    tab = open(ROOT + "/os/rootfs/etc/inittab").read().replace("::sysinit:/etc/rcS\n", "::sysinit:/etc/rcS\n::sysinit:/test/rc\n")
    f["etc/inittab"] = (0o100644, (tab + (f"::respawn:/test/atrapa {pid}\n" if pid else "") + f"{tty}::respawn:-/bin/sh\n").encode())
    if eth:
        names = "api.github.com github.com release-assets.githubusercontent.com pool.ntp.org"
        f["etc/hosts"] = (0o100644, ("127.0.0.1 localhost\n10.0.2.2 " + names + "\n").encode())
    f["etc/ssl"] = f["etc/ssl/certs"] = (0o40755, b"")
    f["etc/ssl/certs/ca-certificates.crt"] = (0o100644, open(WORK + "/ca.pem", "rb").read())
    return cpio(f)


# Domowy router "Dom" na drugiej symulowanej karcie Wi-Fi; trzecia udaje telefon.
def wpa(iface, net): return f"printf 'ctrl_interface=/run/w-{iface}\\n{'ap_scan=2' + chr(92) + 'n' if 'mode=2' in net else ''}network={{\\n{net}}}\\n' >/run/{iface}.conf; ip link set {iface} up; wpa_supplicant -B -i {iface} -D nl80211 -c /run/{iface}.conf\n"
HOME = wpa("wlan1", "ssid=\"Dom\"\\nmode=2\\nfrequency=2412\\nkey_mgmt=WPA-PSK\\nproto=RSN\\npairwise=CCMP\\npsk=\"tajne-haslo\"\\n") + "ip addr add 192.168.50.1/24 dev wlan1; touch /run/l1; printf 'start 192.168.50.20\\nend 192.168.50.30\\ninterface wlan1\\nlease_file /run/l1\\npidfile /run/p1\\noption subnet 255.255.255.0\\noption router 192.168.50.1\\n' >/run/d1; udhcpd /run/d1\n"


# płytka: (sekcja config.txt, opis sprzętu, jądro v7, port szeregowy)
BOARDS = {"zero": ("pi0", "bcm2708-rpi-zero-w", False, "ttyAMA1"), "zero2": ("pi02", "bcm2710-rpi-zero-2-w", True, "ttyAMA0"),
          "pi1": ("pi1", "bcm2708-rpi-b", False, "ttyAMA0"), "pi1plus": ("pi1", "bcm2708-rpi-b-plus", False, "ttyAMA0"), "pi2": ("pi2", "bcm2709-rpi-2-b", True, "ttyAMA0"),
          "pi3": ("pi3", "bcm2710-rpi-3-b", True, "ttyAMA1"), "pi3plus": ("pi3", "bcm2710-rpi-3-b-plus", True, "ttyAMA1")}


class Pi:
    """Jedna karta SD i komputer, do którego jest włożona."""
    def __init__(self, name, version=os.environ.get("QEMU_WERSJA", "1.0.0"), pid="3002", eth=True, board="zero"):
        self.name, self.pid, self.eth, self.board = name, pid, eth, board; self.filter, self.dtb, self.arm7, self.tty = BOARDS[board]
        self.dir = f"{WORK}/{name}"; shutil.rmtree(self.dir, ignore_errors=True); os.makedirs(self.dir)
        self.card, self.q, self.tryboot = self.dir + "/karta.img", None, False
        with zipfile.ZipFile(next(n for n in (f"{ROOT}/dist/{x}-{version}.img.zip" for x in ("klikaros", "ajazz-control-pi")) if os.path.exists(n))) as z: z.extract(z.namelist()[0], self.dir); os.rename(f"{self.dir}/{z.namelist()[0]}", self.card)
        os.truncate(self.card, 512 << 20)
        n = 1 + sum(map(ord, name)) % 60
        self.web, self.panel, self.log = 20000 + n * 10, 20001 + n * 10, ""
        self.jar = http.cookiejar.CookieJar()
    def fat(self, *a, **k): return run(a[0], "-i", f"{self.card}@@{OFF}", *a[1:], env={**os.environ, "MTOOLS_SKIP_CHECK": "1"}, **k)
    def read(self, p): return self.fat("mtype", "::/" + p)
    def write(self, p, data): open(self.dir + "/x", "wb").write(data); self.fat("mcopy", "-o", self.dir + "/x", "::/" + p)
    def ls(self, p=""): return self.fat("mdir", "-b", "::/" + p).decode().split()

    def boot(self, extra=""):  # praca oprogramowania startowego
        cfg = "config.txt"
        if self.tryboot and "::/tryboot.txt" in self.ls(): cfg = "tryboot.txt"
        self.tryboot, ok, kv = False, True, {}
        for l in self.read(cfg).decode().splitlines():
            l = l.split("#")[0].strip()
            if l.startswith("["): ok = l in ("[all]", f"[{self.filter}]")
            elif ok and "=" in l: kv.update([l.split("=", 1)])
            elif ok and l.startswith("initramfs "): kv["initramfs"] = l.split()[1]
        pre = kv["os_prefix"]; self.slot = pre
        say(f"{self.name}: start z {cfg}, kopia {pre}, {kv['kernel']}")
        for f in (kv["kernel"], kv["initramfs"], "cmdline.txt"): open(f"{self.dir}/{f}", "wb").write(self.read(pre + f))
        d = fdt.parse_dtb(self.read(pre + f"{self.dtb}.dtb"))
        if self.filter == "pi3":  # emulator Pi 3 nie uruchamia 32-bitowego jądra, więc opis Pi 3 trafia do Pi 2, które ma inne numery rdzeni
            d.remove_node("bluetooth", "/soc/serial@7e201000"); d.get_node("/soc/mmcnr@7e300000").set_property("status", "disabled")
            for c in d.get_node("/cpus").nodes:
                if c.name.startswith("cpu@"): c.set_property("reg", [0xf00 + int(c.name[4:])]); c.remove_property("enable-method")
        elif not self.arm7:  # czego emulator nie ma: Bluetooth na porcie szeregowym, blok zasilania ASB i DMA dla SPI
            for x in ("dmas", "dma-names"): d.remove_property(x, "/soc/spi@7e204000")
            if self.board == "zero": d.remove_node("bluetooth", "/soc/serial@7e201000")
            w = d.get_node("/soc/watchdog@7e100000"); w.set_property("reg", w.get_property("reg").data[:2])
        if self.board == "zero2": d = fdt.parse_dtb(run("git", "-C", FW, "show", FWREV + ":boot/bcm2709-rpi-2-b.dtb"))
        open(self.dir + "/dtb", "wb").write(d.to_dtb())
        with open(f"{self.dir}/{kv['initramfs']}", "ab") as f: f.write(b"\0" * (-f.tell() % 4)); f.write(overlay(self.pid, self.eth, self.arm7, self.tty, self.dir))
        cmd = open(self.dir + "/cmdline.txt").read().strip() + f" console={self.tty} dwc_otg.fiq_enable=0 dwc_otg.fiq_fsm_enable=0 dwc_otg.lpm_enable=0 " + extra
        a = ["qemu-system-aarch64" if self.arm7 else "qemu-system-arm", "-M", "raspi2b" if self.arm7 else "raspi1ap" if self.filter == "pi1" else "raspi0", "-kernel", f"{self.dir}/{kv['kernel']}", "-initrd", f"{self.dir}/{kv['initramfs']}", "-dtb", self.dir + "/dtb",
             "-append", cmd, "-drive", f"file={self.card},if=sd,format=raw", "-display", "none", "-serial", "stdio", "-monitor", "none", "-no-reboot"]
        if self.eth: a += ["-netdev", f"user,id=n,hostfwd=tcp:127.0.0.1:{self.web}-:80,hostfwd=tcp:127.0.0.1:{self.panel}-:9000", "-device", "usb-net,netdev=n"]
        self.start, self.log = time.time(), ""
        self.q = subprocess.Popen(a, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, bufsize=0, preexec_fn=lambda: ctypes.CDLL(None).prctl(1, 9))  # emulator kończy się razem ze skryptem
        threading.Thread(target=self.pump, args=(self.q,), daemon=True).start()
    def pump(self, q):
        with open(self.dir + "/konsola.log", "ab") as f:
            text = codecs.getincrementaldecoder("utf-8")("replace")  # litera może się podzielić między odczyty
            while b := q.stdout.read(4096): f.write(b); f.flush(); self.log += text.decode(b)
    def off(self):  # nagłe odcięcie zasilania
        if self.q: self.q.kill(); self.q.wait(); self.q = None
    def wait(self, what, ok, limit=90):
        t = time.time()
        while time.time() - t < limit:
            try:
                if r := ok(): say(f"{self.name}: {what} po {time.time() - t:.1f} s (od włączenia {time.time() - self.start:.1f} s)"); return r
            except (OSError, urllib.error.URLError, ValueError, KeyError): pass
            if self.q and self.q.poll() is not None and what != "ponowne uruchomienie": break
            time.sleep(.3)
        print(self.log[-3500:]); raise SystemExit(f"BŁĄD {self.name}: nie doczekałem się: {what}")
    def reboot(self, limit=60, extra=""):  # czeka, aż system sam się zrestartuje, i uruchamia go jak prawdziwe Pi
        self.wait("ponowne uruchomienie", lambda: self.q.poll() is not None, limit)
        self.tryboot = "Restarting system with command '0 tryboot'" in self.log
        self.boot(extra)

    def api(self, method, path, data=None, want=200, raw=False, limit=20):
        q = urllib.request.Request(f"http://127.0.0.1:{self.web}{path}", method=method, data=None if data is None else data if isinstance(data, bytes) else json.dumps(data).encode(), headers={"X-Ajazz": "1", "Content-Type": "application/json"})
        o = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(self.jar))
        try: r = o.open(q, timeout=limit); code, b = r.status, r.read()
        except urllib.error.HTTPError as e: code, b = e.code, e.read()
        if code != want: raise ValueError(f"{method} {path}: {code} {b[:300]!r}")
        return b if raw else json.loads(b or b"null")
    def dev(self, path, data=None):
        o = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        return o.open(f"http://127.0.0.1:{self.panel}{path}", data=data, timeout=20).read()
    def sh(self, cmd): return self.dev("/sh", cmd.encode()).decode()
    def screen(self): s = json.loads(self.dev("/state")); assert not s["errors"], s["errors"]; return s
    def serial(self, cmd, limit=40):  # polecenie przez konsolę, gdy nie ma sieci
        tag = f"KONIEC{time.time_ns()}"; at = len(self.log)
        self.q.stdin.write(f"{cmd}\necho {tag[:6]}''{tag[6:]}\n".encode())
        t = time.time()
        while tag not in self.log[at:]:
            if time.time() - t > limit: raise SystemExit(f"BŁĄD: konsola milczy po {cmd!r}\n" + self.log[at:][-1500:])
            time.sleep(.1)
        return self.log[at:].split(tag)[0].split("\n", 1)[-1].replace("\r", "")
    def inner(self, method, path, data=None, want=200, host="127.0.0.1"):  # konfigurator od środka, gdy nie ma kabla
        out = self.serial(f"/test/atrapa api {method} http://{host}{path} '{'' if data is None else json.dumps(data)}'")
        m = re.search(r"^(\d{3}) ?(.*)$", out, re.M)
        if not m or int(m[1]) != want: raise ValueError(out)
        return json.loads(m[2] or "null")
    def up(self, limit=100): return self.wait("konfigurator odpowiada", lambda: self.api("GET", "/api/session", limit=2), limit) and self.wait("zegar ustawiony", lambda: said("zegar ustawiony", self.log), 40)
    def login(self):
        self.api("POST", "/api/code")
        code = self.wait("kod na ekranie", lambda: re.search(r"configuration access code: +(\d{6})", self.sh("cat /dev/vcs1").replace("\n", " "), re.I), 15)[1]
        self.api("POST", "/api/password", {"code": code, "password": "haslo-testowe", "timeZone": "Europe/Warsaw"}); self.api("PUT", "/api/lang", {"lang": "pl"})


# ---- GitHub i serwer czasu ----
class Hub(BaseHTTPRequestHandler):
    files, slow = {}, 0
    def log_message(self, *a): pass
    def do_GET(self):
        host, p = self.headers["Host"], self.path
        if p.startswith(f"/{REPO}/releases/download/") and host == "github.com" and p in self.files:
            self.send_response(302); self.send_header("Location", "https://release-assets.githubusercontent.com" + p); self.send_header("Content-Length", "0"); self.end_headers(); return
        b = self.files.get(p)
        self.send_response(200 if b is not None else 404); self.send_header("Content-Length", str(len(b or b""))); self.end_headers()
        for i in range(0, len(b or b""), 1 << 18): self.wfile.write(b[i:i + (1 << 18)]); time.sleep(self.slow)


def hub():
    os.makedirs(WORK, exist_ok=True)
    if not os.path.exists(WORK + "/ca.pem"):
        names = ["api.github.com", "github.com", "release-assets.githubusercontent.com"]
        run("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "3650", "-subj", "/CN=test", "-addext", "subjectAltName=" + ",".join("DNS:" + n for n in names), "-keyout", WORK + "/key.pem", "-out", WORK + "/ca.pem", stderr=subprocess.DEVNULL)
    if not os.environ.get("QEMU_GOTOWE"): subprocess.run(["go", "build", "-trimpath", "-ldflags", "-s -w", "-o", WORK + "/atrapa", "./test/panel"], cwd=ROOT, check=True, env={**os.environ, "GOARCH": "arm", "GOARM": "6", "CGO_ENABLED": "0"})
    try:
        s = ThreadingHTTPServer(("127.0.0.1", 443), Hub)
    except OSError: raise SystemExit("port 443 jest zajęty; scenariusze uruchamiaj w jednym procesie")
    c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); c.load_cert_chain(WORK + "/ca.pem", WORK + "/key.pem")
    s.socket = c.wrap_socket(s.socket, server_side=True, do_handshake_on_connect=False)
    threading.Thread(target=s.serve_forever, daemon=True).start()
    u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); u.bind(("127.0.0.1", 123))
    def ntp():
        while True:
            b, a = u.recvfrom(100); t = time.time() + 2208988800
            u.sendto(b"\x24\x02\0\0" + b"\0" * 36 + struct.pack(">II", int(t), int(t % 1 * 2**32)), a)
    threading.Thread(target=ntp, daemon=True).start()


def release(version, change=None, base="1.0.1"):
    """Podpisane wydanie. change(nazwa, treść) może je popsuć, zanim zostanie podpisane."""
    d = f"{WORK}/wyd-{os.getpid()}-{version}"; shutil.rmtree(d, ignore_errors=True); os.makedirs(d)
    out = f"{d}/system-{version}.tar"
    with tarfile.open(f"{ROOT}/dist/system-{base}.tar") as src, tarfile.open(out, "w") as dst:
        for m in src:
            b = src.extractfile(m).read()
            if m.name == "version.txt": b = version.encode() + b"\n"
            if change: b = change(m.name, b)
            m.size = len(b); dst.addfile(m, io.BytesIO(b))
    with open(f"{d}/WERSJA", "w") as f: f.write(f"{version}\n- Nowość\n\n1.0.0\n- Dawne\n")
    with open(f"{d}/WERSJA.en", "w") as f: f.write(f"{version}\n- News\n\n1.0.0\n- Old\n")
    subprocess.run(["go", "run", "./cmd/wydanie", "system", f"{d}/WERSJA", out, d], cwd=ROOT, check=True, stdout=subprocess.DEVNULL)
    p = f"/{REPO}/releases/download/v{version}/"
    for f in os.listdir(d): Hub.files[p + f] = open(f"{d}/{f}", "rb").read()
    Hub.files[f"/repos/{REPO}/releases/latest"] = json.dumps({"tag_name": "v" + version, "body": "- Opis z GitHuba"}).encode()


# ---- scenariusze ----
def save_screens(p, name):
    from PIL import Image
    s = p.screen(); im = Image.new("RGB", (3 * 80, 2 * 80), "gray")
    for i, k in enumerate(s["keys"]):
        if k: im.paste(Image.open(io.BytesIO(base64.b64decode(k))).rotate(90 if p.pid.startswith("3") else 0), (i % 3 * 80 + 1, i // 3 * 80 + 1))
    im.resize((720, 480)).save(f"{WORK}/{name}.png"); return s


def podstawy(board="zero"):
    """Pierwszy start, panel, kod, logowanie, zmiana strony przyciskiem, pamięć i czas."""
    p = Pi("podstawy-" + board, board=board, pid="1001" if board == "zero2" else "3002"); p.boot(); p.up()
    p.wait("panel podłączony", lambda: p.api("GET", "/api/session") and p.screen()["shows"] > 0 and all(p.screen()["keys"]), 40)
    save_screens(p, p.name + "-start"); p.login()
    v = p.wait("panel w konfiguratorze", lambda: (x := p.api("GET", "/api/state")["view"]).get("panel") and x, 20); say("panel:", v["panel"], "przytrzymanie:", v["hold"])
    l = p.api("GET", "/api/config")["layout"]; l["pages"].append({"id": "druga", "name": "Druga", "keys": [None] * 6, "rounds": [None] * 3, "knobs": [None] * 3}); l["pages"][0]["keys"][0] = {"entity": "core:clock", "name": "Zegar"}
    empty = p.screen()["keys"][0]; p.api("PUT", "/api/layout", l); p.wait("nowy układ na ekranie", lambda: p.screen()["keys"][0] not in (empty, None), 15)
    s = save_screens(p, p.name + "-uklad"); assert not s["errors"], s["errors"]; page = p.api("GET", "/api/state")["view"]["page"]
    t = time.time(); p.dev("/press?code=31&ms=60"); p.wait("inna strona po naciśnięciu", lambda: p.api("GET", "/api/state")["view"]["page"] != page, 10)
    p.dev("/press?code=91&ms=0"); p.dev("/press?code=1&ms=60")
    print(p.sh("uname -r; uptime; free; ps -o pid,rss,args 2>/dev/null | grep -E 'ajazz|wpa' || ps | grep ajazz; date; mount | grep mmc; dmesg | grep -iE 'oops|panic|call trace|error' | head"))
    print("\n".join(l for l in p.sh("wget -qO- http://127.0.0.1/api/session; echo; cat /dev/vcs1").splitlines() if l.strip())[:900])
    log = lambda: p.api("GET", "/api/log", raw=True).decode()
    p.sh("echo '<3>mmc0: card 0001 removed' > /dev/kmsg"); p.wait("błąd karty w dzienniku", lambda: "card 0001 removed" in log(), 20); assert not p.api("GET", "/api/state")["cardFailed"]
    p.sh("mount -o remount,ro /data; echo '<3>I/O error, dev mmcblk0, sector 1' > /dev/kmsg"); p.wait("konfigurator wie o awarii karty", lambda: p.api("GET", "/api/state")["cardFailed"], 20)
    p.sh("mount -o remount,rw /data"); p.wait("karta znów działa", lambda: not p.api("GET", "/api/state")["cardFailed"], 20)
    p.off(); return p


def bezdanych():
    """Partycja z ustawieniami jest nieczytelna: system i tak wstaje, a konfigurator o tym mówi."""
    p = Pi("bezdanych")
    with open(p.card, "r+b") as f: f.seek(446 + 16 + 8); start = int.from_bytes(f.read(4), "little"); f.seek(start * 512); f.write(b"\0" * 65536)
    p.boot(); p.up(); p.wait("panel podłączony", lambda: p.api("GET", "/api/session") and p.screen()["shows"] > 0 and all(p.screen()["keys"]), 40); p.login()
    assert p.api("GET", "/api/state")["cardFailed"]; p.off()


def zero2():
    """To samo na Raspberry Pi Zero 2 W (jądro v7) i starszym panelu bez zdarzeń puszczenia."""
    podstawy("zero2")


def pi1(): """To samo na Raspberry Pi 1B."""; podstawy("pi1")
def pi1plus(): """To samo na Raspberry Pi 1B+."""; podstawy("pi1plus")
def pi2(): """To samo na Raspberry Pi 2B."""; podstawy("pi2")
def pi3(): """To samo z opisem sprzętu Raspberry Pi 3B."""; podstawy("pi3")
def pi3plus(): """To samo z opisem sprzętu Raspberry Pi 3B+ i 3A+."""; podstawy("pi3plus")


def bezsieci():
    """Płytka bez Wi-Fi i bez kabla: panel prosi o kabel."""
    p = Pi("bezsieci", board="pi1", eth=None); p.boot(); p.wait("brak karty Wi-Fi", lambda: "No Wi-Fi adapter" in p.log, 90); p.wait("prośba o kabel", lambda: "Connect a network cable" in p.serial("cat /dev/vcs1"), 20)
    p.wait("plik z hasłem mówi o kablu", lambda: "This board has no Wi-Fi" in p.serial("cat /boot/PASSWORD.txt"), 60); p.off()


def state(p): return p.api("GET", "/api/system")["update"]
def install(p, version):
    u = p.api("POST", "/api/update/check"); assert u["latest"] == version, u
    p.api("POST", "/api/update/install")
    t = time.time()
    while p.q.poll() is None:
        try: u = state(p); assert not u["error"], u
        except (OSError, urllib.error.URLError, ValueError): pass
        assert time.time() - t < 300, u; time.sleep(.5)
    assert "command '0 tryboot'" in p.log, p.log[-1500:]
    say(f"pobrane i zapisane w {time.time() - t:.0f} s")
def rename(p, name): l = p.api("GET", "/api/config")["layout"]; l["pages"][0]["name"] = name; p.api("PUT", "/api/layout", l)
def page(p): return p.api("GET", "/api/config")["layout"]["pages"][0]["name"]


def aktualizacja():
    """Aktualizacja z GitHuba, zatwierdzenie po sprawdzeniu, powrót do poprzedniej wersji na życzenie."""
    release("1.0.1"); p = Pi("aktualizacja"); p.boot(); p.up(); p.login(); rename(p, "Salon")
    assert p.api("POST", "/api/update/check")["notes"] == "- Nowość"
    install(p, "1.0.1"); p.reboot(5); assert p.slot == "b/"
    p.wait("wersja zatwierdzona", lambda: "wersja 1.0.1 zatwierdzona" in p.log, 90)
    u = state(p); say(u); assert (u["running"], u["previous"], u["trial"]) == ("1.0.1", "1.0.0", False) and page(p) == "Salon"
    assert "::/tryboot.txt" not in p.ls() and b"os_prefix=b/" in p.read("config.txt")
    p.api("POST", "/api/update/previous"); p.reboot(20); assert p.slot == "a/"; p.wait("poprzednia wersja zatwierdzona", lambda: "wersja 1.0.0 zatwierdzona" in p.log, 90)
    u = state(p); assert u["previous"] == "1.0.1" and "failed" not in u and page(p) == "Salon"; p.off()


def panika():
    """Nowa wersja w ogóle nie startuje: po panice jądra wraca poprzednia."""
    release("1.0.2", lambda n, b: b"zepsute" * 1000 if n == "initramfs" else b); p = Pi("panika"); p.boot(); p.up(); p.login(); rename(p, "Salon")
    install(p, "1.0.2"); p.reboot(5); assert p.slot == "b/"
    p.wait("panika jądra", lambda: "Kernel panic" in p.log, 40); p.reboot(30); assert p.slot == "a/"; p.up()
    u = state(p); say(u); assert u["running"] == "1.0.0" and not u["trial"] and u["failed"] == "1.0.2" and page(p) == "Salon"; p.off()


def petla():
    """Program nowej wersji ciągle się wywraca: po 6 minutach bezpiecznik wraca do poprzedniej."""
    def zla(n, b):
        if n != "initramfs": return b
        return b + b"\0" * (-len(b) % 4) + cpio({"bin/ajazz": (0o100755, b"#!/bin/sh\necho PADAM\nsleep 5\nexit 1\n")})
    release("1.0.3", zla); p = Pi("petla"); p.boot(); p.up(); p.login()
    install(p, "1.0.3"); p.reboot(5); p.wait("program pada", lambda: "PADAM" in p.log, 40); p.reboot(400); assert p.slot == "a/"; p.up()
    assert state(p)["running"] == "1.0.0"; p.off()


def slepa():
    """Nowa wersja działa, ale nie widzi panelu, który był wcześniej: po 4 minutach wraca poprzednia."""
    release("1.0.1"); p = Pi("slepa"); p.boot(); p.up(); p.login(); p.wait("panel", lambda: p.api("GET", "/api/state")["view"].get("panel"), 20)
    install(p, "1.0.1"); p.pid = ""; p.tryboot = True; p.boot(); p.pid = "3002"; p.reboot(330); assert p.slot == "a/"; p.up()
    assert state(p)["running"] == "1.0.0"; p.off()


def zasilanie():
    """Nagłe odcięcia prądu podczas zapisu ustawień i w połowie pobierania aktualizacji."""
    import random
    p = Pi("zasilanie"); p.boot(); p.up(); p.login(); rename(p, "n0"); n, sure = 0, 0
    for k in range(4):
        end = time.time() + random.uniform(1.5, 4)
        try:
            while time.time() < end: rename(p, f"n{n + 1}"); n += 1
        except (OSError, ValueError): pass
        p.off(); p.boot(); p.up(); got = int(page(p)[1:]); say(f"zapisano {n}, po zaniku jest {got}")
        assert got in (n, n + 1), "zatwierdzona zmiana zginęła"; n = got
    Hub.slow = .12; release("1.0.1"); p.api("POST", "/api/update/check"); p.api("POST", "/api/update/install")
    p.wait("pobieranie w toku", lambda: state(p)["percent"] > 40, 60); p.off(); Hub.slow = 0
    p.boot(); assert p.slot == "a/"; p.up(); assert state(p)["running"] == "1.0.0" and page(p) == f"n{n}"
    install(p, "1.0.1"); p.reboot(5); p.wait("wersja zatwierdzona", lambda: "wersja 1.0.1 zatwierdzona" in p.log, 90); p.off()


def wifi():
    """Bez kabla: własna sieć panelu, telefon, złe hasło, dobre hasło, ponowny start, wifi.txt."""
    p = Pi("wifi", eth=False); p.boot()
    m = p.wait("własna sieć", lambda: re.search(r"on network (\S+), password (\d+)", p.log), 90)
    assert not p.inner("GET", "/api/session")["wifiSetup"]; p.inner("POST", "/api/wifi", {"ssid": "Obca", "password": "12345678"}, want=401)  # spoza własnej sieci panelu
    s = p.inner("GET", "/api/session", host="192.168.4.1"); say(s); assert s["wifiSetup"] and any(x["ssid"] == "Dom" for x in s["networks"])
    p.serial(wpa("wlan2", f'ssid="{m[1]}"\\nkey_mgmt=WPA-PSK\\npsk="{m[2]}"\\n').strip())
    out = p.wait("telefon ma adres", lambda: (o := p.serial("udhcpc -i wlan2 -n -q -t 3 -s /bin/true")) and "lease of 192.168.4." in o and o, 40); p.serial("killall -q nic")
    p.inner("POST", "/api/wifi", {"ssid": "Dom", "password": "zle-haslo-1"}, host="192.168.4.1")
    p.wait("komunikat o złym haśle", lambda: said("nieprawidłowe", p.inner("GET", "/api/session", host="192.168.4.1").get("error", "")), 90)
    p.inner("POST", "/api/wifi", {"ssid": "Dom", "password": "tajne-haslo"}, host="192.168.4.1")
    p.wait("połączenie z siecią Dom", lambda: re.search(r"(?:sieć|network): online Dom 192\.168\.50\.\d+", p.log), 60); time.sleep(1); p.off()
    p.boot(); p.wait("samodzielne połączenie", lambda: re.search(r"(?:sieć|network): online Dom 192\.168\.50\.\d+", p.log), 60); p.off()
def slepawifi():
    """Własna sieć, gdy nie ma panelu: jawne hasło i opis problemu na stronie."""
    p = Pi("slepawifi", eth=False, pid=""); p.boot(); m = p.wait("własna sieć", lambda: re.search(r"on network (\S+), password (\d+)", p.log), 90); assert m[2] == "12345678", m[2]
    p.serial(wpa("wlan2", f'ssid="{m[1]}"\\nkey_mgmt=WPA-PSK\\npsk="{m[2]}"\\n').strip())
    p.wait("telefon ma adres", lambda: "lease of 192.168.4." in (p.serial("udhcpc -i wlan2 -n -q -t 3 -s /bin/true") or ""), 40); p.serial("killall -q nic")
    s = p.inner("GET", "/api/session", host="192.168.4.1"); say(s["why"]); assert s["wifiSetup"] and "sees no USB" in s["why"]; p.off()


def wifitxt():
    """Sieć podana w pliku wifi.txt na karcie."""
    p = Pi("wifitxt", eth=False); p.write("wifi.txt", "\ufeffsiec=Dom\r\nhaslo=tajne-haslo\r\n".encode()); p.boot()
    p.wait("połączenie z siecią Dom", lambda: re.search(r"(?:sieć|network): online Dom 192\.168\.50\.\d+", p.log), 60); p.serial("sync"); p.off(); assert "::/wifi.txt" not in p.ls(), p.ls()


def bezpanelu():
    """Panel się nie odzywa: hasło i diagnoza w pliku na karcie, wejście do konfiguratora tym hasłem, zniknięcie pliku."""
    p = Pi("bezpanelu", pid=""); p.boot(); p.up(); time.sleep(50); p.off()
    t = p.read("PASSWORD.txt").decode("utf-8-sig"); code = re.search(r"Password: (\d{8})", t)[1]; print(t[:1800]); assert t.count(code) == 1 and "== System ==" in t
    p.boot(); p.up(); s = p.api("GET", "/api/session"); assert not s["panel"] and "USB" in s["why"] and code not in s["report"] and code == "12345678"; time.sleep(12)  # jawne hasło działa dopiero, gdy panel miał czas się zgłosić
    p.api("POST", "/api/password", {"code": "00000000", "password": "haslo-testowe"}, want=400)
    p.api("POST", "/api/password", {"code": code, "password": "haslo-testowe", "timeZone": "Europe/Warsaw"}); assert "why" not in p.api("GET", "/api/session"); time.sleep(50); p.off()
    code = re.search(r"Password: (\d{8})", p.read("PASSWORD.txt").decode("utf-8-sig"))[1]; assert code != "12345678"
    p.pid = "3002"; p.boot(); p.up(); p.wait("panel", lambda: p.api("GET", "/api/session")["panel"], 30); time.sleep(50); p.off(); assert "::/PASSWORD.txt" not in p.ls(), p.ls()


def gpio():
    """Bez panelu USB, z ekranem na złączu GPIO wybranym z listy: sterownik działa, a układ i zmiany zostają po restarcie. Wymaga QEMU 9."""
    p = Pi("gpio", pid=""); p.boot(); p.up(); time.sleep(13); assert not p.api("GET", "/api/session")["panel"]
    p.api("POST", "/api/password", {"code": "12345678", "password": "haslo-testowe", "timeZone": "Europe/Warsaw"}); v = p.api("GET", "/api/system"); assert re.fullmatch(r"\d{8}", v["setupPass"]) and v["setupPass"] != "12345678", v
    i = p.api("POST", "/api/screens", {"model": "ws35a", "grid": "4x3"})["id"]; one = lambda: next(x for x in p.api("GET", "/api/screens")["screens"] if x["id"] == i)
    try: p.wait("ekran włączony", lambda: one()["on"], 25)
    except SystemExit: print(one(), p.api("GET", "/api/log", raw=True).decode()[-800:]); raise
    assert not one().get("error") and len(p.api("GET", "/api/config?screen=" + i)["layout"]["pages"][0]["keys"]) == 12
    p.api("PUT", "/api/screen?screen=" + i, {"model": "ws32b", "turn": 90, "seen": True}); p.wait("po zmianie modelu", lambda: one()["on"], 25); time.sleep(3)
    own = p.api("POST", "/api/screens/read", {"klikarosScreen": 1, "name": "Z pliku", "width": 320, "height": 240, "speed": 20, "pins": {"dc": 25, "touch": 5, "backlight": 18, "buttons": [6]}, "init": ["C0 23", "3A 55"]})
    p.api("PUT", "/api/screen?screen=" + i, {"own": own}); time.sleep(2); p.wait("ekran z pliku", lambda: one()["on"] and one()["trial"] and "Z pliku" in p.api("GET", "/api/log", raw=True).decode(), 25); assert not one().get("error"), one(); time.sleep(3)
    p.off(); p.boot(); p.up(); p.api("POST", "/api/login", {"password": "haslo-testowe"}); p.wait("ekran po restarcie", lambda: one()["on"], 30); x = one(); assert x["model"] == "ws32b" and x["turn"] == 90 and not x.get("error"), x


def bluetooth():
    """Moduł prosi o czujniki: system sam ładuje sterowniki Bluetooth i podaje ogłoszenia, a po wyłączeniu modułu przestaje."""
    p = Pi("bluetooth"); p.boot(); p.up(); p.login()
    m = {"manifest": {"id": "proba", "name": "Próba", "version": "1.0.0", "api": 1, "permissions": {"ble": True}},
         "code": "module.exports={start(){let n=0;ble.listen(0xFE95,(m,d,r)=>{if(!n++)ble.eager(.1);status(m+' '+bytes.hex(d)+' '+r)})}}"}
    p.sh("mkdir -p /data/moduly/proba; cat >/data/moduly/proba/package.json <<'X'\n" + json.dumps(m) + "\nX\nsync"); p.off(); p.boot(); p.up()
    p.wait("sterowniki Bluetooth", lambda: "hci_uart" in p.sh("cat /proc/modules"), 20)
    p.sh("insmod /test/hci_vhci.ko; mknod /dev/vhci c 10 137 2>/dev/null; /test/atrapa bt 0201060716 95fe58585b05 >/run/bt 2>&1 &".replace("0716 95fe58585b05", "0916" + "95fe" + "58585b0550f4"[:12]))
    st = lambda: next(x["status"] for x in p.api("GET", "/api/modules") if x["id"] == "proba")
    try: p.wait("ogłoszenie w module", lambda: "a4c1383c4d5e 58585b0550f4 -60" in st(), 25)
    except SystemExit: print(st(), p.sh('cat /run/bt; dmesg | tail -n 5'), p.api('GET', '/api/log', raw=True).decode()[-600:]); raise
    long, short = "00 00 02 00 01 00 00", "00 00 02 60 00 00 00"; heard = lambda: [w for w in re.findall(r"00 00 02 .. .. 00 00", p.sh("cat /run/bt"))]
    try: p.wait("dłuższy nasłuch i powrót", lambda: heard() == [short, long, short], 20)
    except SystemExit: print(p.sh("cat /run/bt")); raise
    p.api("POST", "/api/modules/proba/enable", {"on": False}); time.sleep(2); p.off()


ALL = {f.__name__: f for f in (podstawy, zero2, pi1, pi1plus, pi2, pi3, pi3plus, bezsieci, bezdanych, aktualizacja, panika, petla, slepa, zasilanie, wifi, bezpanelu, slepawifi, wifitxt, gpio, bluetooth)}
if __name__ == "__main__":
    if len(sys.argv) < 2: raise SystemExit("\n".join(f"{n:12} {(f.__doc__ or '').strip()}" for n, f in ALL.items()))
    hub()
    for n in sys.argv[1:]: say("==", n); ALL[n](); say("OK", n)
    os._exit(0)
