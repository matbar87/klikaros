"""Atrapy urządzeń i serwerów do testów modułów.

Kodowanie wiadomości pochodzi z niezależnych bibliotek (tinytuya, pychromecast),
więc błąd w naszym module nie ukryje się za takim samym błędem w atrapie.
Sterowanie: GET http://127.0.0.1:9900/state, POST /set {"dev": {...}}.
"""
import base64, hashlib, hmac, json, os, socket, ssl, struct, subprocess, sys, tempfile, threading, time
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from Crypto.Cipher import AES
from Crypto.Util.Padding import pad, unpad
from tinytuya.core.crypto_helper import AESCipher
from tinytuya.core.message_helper import TuyaMessage, pack_message, parse_header, unpack_message
from tinytuya.core import header as H
from tinytuya.core.udp_helper import udpkey
from pychromecast.generated import cast_channel_pb2 as pb
from zeroconf import ServiceInfo, Zeroconf
from Crypto.Cipher import ARC4
from miio.protocol import Message, Utils
from greeclimate.cipher import CipherV1, CipherV2

STATE = {"calls": []}
LOCK = threading.RLock()
note = lambda *a: (STATE["calls"].append(" ".join(map(str, a))), STATE["calls"].__delitem__(slice(0, -200)))


def serve(ip, port, handler, tls=None):
    class S(ThreadingHTTPServer):
        daemon_threads, allow_reuse_address = True, True
    s = S((ip, port), handler)
    if tls:
        s.socket = tls.wrap_socket(s.socket, server_side=True)
    threading.Thread(target=s.serve_forever, daemon=True).start()


def cover(rgb):
    import io
    from PIL import Image
    im = Image.new("RGB", (300, 300), rgb); im.paste((250, 250, 250), (0, 0, 150, 150)); b = io.BytesIO(); im.save(b, "JPEG"); return b.getvalue()


class Web(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def body(self): return self.rfile.read(int(self.headers.get("Content-Length") or 0))
    def reply(self, data=b"", code=200, ctype="application/json"):
        if not isinstance(data, bytes):
            data = (data if isinstance(data, str) else json.dumps(data)).encode()
        self.send_response(code); self.send_header("Content-Type", ctype); self.send_header("Content-Length", str(len(data)))
        self.end_headers(); self.wfile.write(data)
    def do_PUT(self): self.do_POST()
    def do_DELETE(self): self.do_POST()


# ---- Tuya ----
class Tuya:
    def __init__(self, ip, gid, key, ver, dps):
        self.ip, self.id, self.key, self.ver, self.dps, self.up, self.conns = ip, gid, key.encode(), ver, dps, True, []
        STATE[gid] = dps
        s = socket.create_server((ip, 6668)); self.srv = s
        threading.Thread(target=self.accept, daemon=True).start()
        threading.Thread(target=self.beacon, daemon=True).start()

    def beacon(self):
        u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); n = 0
        if self.ver >= 3.5: # nowe urządzenia milczą, dopóki ktoś nie zapyta tak jak aplikacja
            q = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); q.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); q.bind(("", 7000))
        while True:
            if self.ver >= 3.5:
                raw = q.recv(4096)
                if not raw.startswith(b"\0\0\x66\x99"): continue # np. pytanie o klimatyzatory Gree na tym samym porcie
                m = unpack_message(raw, hmac_key=udpkey, no_retcode=True)
                ask = json.loads(m.payload)
                if m.cmd != 0x25 or ask["from"] != "app" or not ask["ip"]: continue
            msg = json.dumps({"ip": self.ip, "gwId": self.id, "active": 2, "ability": 0, "mode": 0, "encrypt": self.ver > 3.1, "productKey": "x", "version": str(self.ver)}).encode()
            if self.ver == 3.1:
                u.sendto(pack_message(TuyaMessage(n, 0, 0, b"\0\0\0\0" + msg, 0, True, H.PREFIX_55AA_VALUE)), ("127.0.0.1", 6666))
            elif self.ver >= 3.5:
                u.sendto(pack_message(TuyaMessage(n, 0x13, 0, msg, 0, True, H.PREFIX_6699_VALUE, True), udpkey), ("127.0.0.1", 6667))
            else:
                u.sendto(pack_message(TuyaMessage(n, 0x13, 0, b"\0\0\0\0" + AESCipher(udpkey).encrypt(msg, False), 0, True, H.PREFIX_55AA_VALUE)), ("127.0.0.1", 6667))
            n += 1; time.sleep(1.5)

    def accept(self):
        while True:
            c, _ = self.srv.accept()
            if not self.up: c.close(); continue
            threading.Thread(target=self.session, args=(c,), daemon=True).start()

    def session(self, c):
        s = {"key": self.key, "c": c, "seq": 1}; self.conns.append(s)
        try:
            buf = b""
            while True:
                d = c.recv(4096)
                if not d: return
                buf += d
                while len(buf) >= 18:
                    h = parse_header(buf)
                    if len(buf) < h.total_length: break
                    raw, buf = buf[:h.total_length], buf[h.total_length:]
                    m = unpack_message(raw, hmac_key=s["key"] if self.ver >= 3.4 else None, header=h, no_retcode=True)
                    if not m.crc_good: note("tuya zła suma", self.id); return
                    self.handle(s, m)
        except Exception as e: note("tuya błąd", self.id, repr(e))
        finally: self.conns.remove(s); c.close()

    def send(self, s, cmd, payload, code=True):
        ver = str(self.ver).encode() + b"\0" * 12
        if self.ver >= 3.5:
            if cmd == 8: payload = ver + payload
            raw = pack_message(TuyaMessage(s["seq"], cmd, 0 if code else None, payload, 0, True, H.PREFIX_6699_VALUE, True), s["key"])
        else:
            if self.ver >= 3.4: payload = AESCipher(s["key"]).encrypt((ver if cmd == 8 else b"") + payload, False)
            elif self.ver == 3.3: payload = (ver if cmd == 8 else b"") + AESCipher(s["key"]).encrypt(payload, False)
            elif cmd == 8: payload = b"3.1" + b"0" * 16 + AESCipher(s["key"]).encrypt(payload)
            raw = pack_message(TuyaMessage(s["seq"], cmd, 0, (b"\0\0\0\0" if code else b"") + payload, 0, True, H.PREFIX_55AA_VALUE), s["key"] if self.ver >= 3.4 else None)
        s["seq"] += 1; s["c"].sendall(raw)

    def handle(self, s, m):
        p = m.payload; plain = m.cmd in (3, 4, 5, 9, 10, 16, 18)
        if self.ver == 3.4: p = AESCipher(s["key"]).decrypt(p, False, decode_text=False)
        elif self.ver == 3.3:
            if not plain: assert p[:3] == b"3.3"; p = p[15:]
            p = AESCipher(s["key"]).decrypt(p, False, decode_text=False)
        elif self.ver == 3.1 and m.cmd == 7:
            sig, p = p[3:19], p[19:]
            assert hashlib.md5(b"data=" + p + b"||lpv=3.1||" + s["key"]).hexdigest()[8:24].encode() == sig
            p = AESCipher(s["key"]).decrypt(p, True, decode_text=False)
        if self.ver >= 3.4 and not plain: assert p[:3] == str(self.ver).encode(), p; p = p[15:]
        if m.cmd == 3:
            s["ln"] = p; s["rn"] = os.urandom(16)
            return self.send(s, 4, s["rn"] + hmac.new(self.key, p, hashlib.sha256).digest())
        if m.cmd == 5:
            assert p == hmac.new(self.key, s["rn"], hashlib.sha256).digest(), "zły HMAC"
            x = bytes(a ^ b for a, b in zip(s["ln"], s["rn"]))
            s["key"] = AESCipher(self.key).encrypt(x, False, pad=False) if self.ver == 3.4 else AESCipher(self.key).encrypt(x, use_base64=False, pad=False, iv=s["ln"][:12])[12:28]
            return
        if m.cmd == 9: return self.send(s, 9, b"")
        if m.cmd in (10, 16): return self.send(s, m.cmd, json.dumps({"dps": self.dps}).encode())
        if m.cmd == 18: return self.send(s, 18, b"")
        j = json.loads(p); dps = j["data"]["dps"] if "data" in j else j["dps"]
        note("tuya", self.id, json.dumps(dps)); self.send(s, m.cmd, b"")
        self.change(dps)

    def change(self, dps):
        self.dps.update(dps)
        t = int(time.time())
        msg = {"protocol": 4, "t": t, "data": {"dps": dps}} if self.ver >= 3.4 else {"devId": self.id, "dps": dps, "t": t}
        for s in list(self.conns): self.send(s, 8, json.dumps(msg).encode(), code=False)


TUYA = {}
def tuya():
    for i, (gid, key, ver, dps) in enumerate([
            ("bfgniazdko33aaaa", "0123456789abcdef", 3.3, {"1": False, "9": 0, "17": 12, "18": 512, "19": 1234, "20": 2301, "38": "memory", "41": False}),
            ("bflampa34bbbbbbb", "k<y'34&%$#@!x+)7", 3.4, {"20": True, "21": "white", "22": 505, "23": 0, "24": "00b403e803e8"}),
            ("bflistwa35cccccc", "Zażółćgęśl"[:0] + "q[8u$Fv-3.5;lKey", 3.5, {"1": True, "2": False, "3": True, "9": 0}),
            ("20031eccccdddddd", "aaaabbbbccccdddd", 3.1, {"1": False, "2": 0}),
            ("bfsciemniaczeeee", "eeeeffff00001111", 3.3, {"1": True, "2": 505, "3": 10})]):
        TUYA[gid] = Tuya(f"127.0.0.{11 + i}", gid, key, ver, dps)


# ---- Sonoff ----
SONOFF_KEY = "11111111-2222-3333-4444-555555555555"
class Sonoff:
    def __init__(self, zc, ip, did, key, data):
        self.zc, self.ip, self.id, self.key, self.data, self.info = zc, ip, did, key, data, None
        STATE["sonoff-" + did] = data
        dev = self
        class HD(Web):
            def do_POST(self):
                j = json.loads(self.body()); d = j["data"]
                if dev.key:
                    assert j["encrypt"] is True
                    d = json.loads(unpad(dev.cipher(base64.b64decode(j["iv"])).decrypt(base64.b64decode(d)), 16))
                note("sonoff", self.path, json.dumps(d))
                if self.path == "/zeroconf/switches":
                    for x in d["switches"]: dev.data["switches"][x["outlet"]]["switch"] = x["switch"]
                else: dev.data["switch"] = d["switch"]
                self.reply({"seq": 1, "error": 0}); dev.publish()
        serve(ip, 8081, HD); self.publish()
    def cipher(self, iv): return AES.new(hashlib.md5(self.key.encode()).digest(), AES.MODE_CBC, iv=iv)
    def publish(self):
        txt, raw = {"txtvers": "1", "id": self.id, "type": "strip" if "switches" in self.data else "plug", "seq": str(int(time.time()))}, json.dumps(self.data)
        if self.key:
            iv = os.urandom(16); raw = base64.b64encode(self.cipher(iv).encrypt(pad(raw.encode(), 16))).decode()
            txt.update(encrypt="true", iv=base64.b64encode(iv).decode())
        for i in range(0, len(raw), 240): txt[f"data{i // 240 + 1}"] = raw[i:i + 240]
        n = ServiceInfo("_ewelink._tcp.local.", f"eWeLink_{self.id}._ewelink._tcp.local.", 8081, properties=txt, server=f"eWeLink_{self.id}.local.", addresses=[socket.inet_aton(self.ip)])
        self.zc.update_service(n) if self.info else self.zc.register_service(n)
        self.info = n


# ---- Sonos ----
esc = lambda s: str(s).replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace('"', "&quot;")
ZONES = {"RINCON_A": ("127.0.0.21", "Salon"), "RINCON_B": ("127.0.0.22", "Kuchnia & jadalnia"), "RINCON_C": ("127.0.0.23", "Biuro")}
COORD = {"RINCON_A": "RINCON_A", "RINCON_B": "RINCON_A", "RINCON_C": "RINCON_C"}
def sonos():
    for u, (ip, name) in ZONES.items():
        STATE[u] = {"volume": 32, "mute": 0, "state": "PLAYING" if u == "RINCON_A" else "STOPPED", "title": "Żółta łódź & <inne>", "uri": "x-rincon-queue:" + u + "#0" if u == "RINCON_A" else "", "pos": 10, "len": 180, "n": 2}
        class HD(Web):
            uid = u
            def do_GET(self):
                if self.path.startswith("/getaa"): note("okladka", self.path); return self.reply(cover((200, 40, 40)), ctype="image/jpeg")
                ip, name = ZONES[self.uid]
                self.reply(f'<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device><deviceType>urn:schemas-upnp-org:device:ZonePlayer:1</deviceType><roomName>{esc(name)}</roomName><UDN>uuid:{self.uid}</UDN></device></root>', ctype="text/xml")
            def do_POST(self):
                b = self.body().decode(); act = self.headers["SOAPACTION"].strip('"'); urn, a = act.split("#"); s = STATE[self.uid]
                import xml.etree.ElementTree as ET
                args = {e.tag: e.text or "" for e in ET.fromstring(b)[0][0]}
                out, md = {}, f'<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"><item id="-1" parentID="-1"><dc:title>{esc(s["title"])}</dc:title><dc:creator>Zespół</dc:creator><upnp:albumArtURI>/getaa?s=1&amp;u={s["n"]}</upnp:albumArtURI></item></DIDL-Lite>'
                if a not in ("GetVolume", "GetMute", "GetTransportInfo", "GetPositionInfo", "GetMediaInfo", "GetZoneGroupState", "Browse"): note("sonos", self.uid, a, json.dumps(args, ensure_ascii=False))
                if a in ("Play", "Pause", "Next", "Previous", "Seek") and COORD[self.uid] != self.uid:
                    return self.reply('<s:Envelope><s:Body><s:Fault><detail><UPnPError><errorCode>800</errorCode></UPnPError></detail></s:Fault></s:Body></s:Envelope>', 500)
                if a == "GetVolume": out["CurrentVolume"] = s["volume"]
                elif a == "SetVolume": s["volume"] = int(args["DesiredVolume"])
                elif a == "GetMute": out["CurrentMute"] = s["mute"]
                elif a == "SetMute": s["mute"] = int(args["DesiredMute"])
                elif a == "GetTransportInfo": out = {"CurrentTransportState": s["state"], "CurrentTransportStatus": "OK", "CurrentSpeed": 1}
                elif a == "GetPositionInfo": out = {"Track": s["n"], "TrackDuration": f"0:{s['len'] // 60:02}:{s['len'] % 60:02}", "TrackMetaData": md, "TrackURI": s["uri"], "RelTime": f"0:{s['pos'] // 60:02}:{s['pos'] % 60:02}"}
                elif a == "Seek" and args["Unit"] == "TRACK_NR": s["n"] = int(args["Target"]); s["title"] = f"Utwór {s['n']}"; s["pos"] = 0
                elif a == "Seek": assert args["Unit"] == "REL_TIME"; h, mi, se = map(int, args["Target"].split(":")); s["pos"] = h * 3600 + mi * 60 + se
                elif a == "Play": s["state"] = "PLAYING"
                elif a == "Pause": s["state"] = "PAUSED_PLAYBACK"
                elif a == "Stop": s["state"] = "STOPPED"
                elif a == "GetMediaInfo": out = {"NrTracks": 1, "CurrentURI": s["uri"], "CurrentURIMetaData": ""}
                elif a == "SetAVTransportURI": s["uri"] = args["CurrentURI"]
                elif a == "GetZoneGroupState":
                    g = "".join(f'<ZoneGroup Coordinator="{c}" ID="{c}:1">' + "".join(f'<ZoneGroupMember UUID="{m}" Location="http://{ZONES[m][0]}:1400/xml/device_description.xml" ZoneName="{esc(ZONES[m][1])}" BootSeq="1" SoftwareVersion="79.1"/>' for m in ZONES if COORD[m] == c) + "</ZoneGroup>" for c in dict.fromkeys(COORD.values()))
                    out["ZoneGroupState"] = f"<ZoneGroupState><ZoneGroups>{g}</ZoneGroups><VanishedDevices/></ZoneGroupState>"
                elif a == "Browse" and args["ObjectID"] == "Q:0":
                    lo = int(args["StartingIndex"]); ids = range(lo + 1, min(lo + int(args["RequestedCount"]), 12) + 1)
                    out = {"Result": '<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">' + "".join(f'<item id="Q:0/{i}" parentID="Q:0"><res>x</res><upnp:albumArtURI>/getaa?s=1&amp;u={i}</upnp:albumArtURI><dc:title>Utwór {i}</dc:title><dc:creator>Zespół</dc:creator><upnp:album>{s.get("album") or ("Pierwsza" if i < 6 else "Druga")}</upnp:album></item>' for i in ids) + "</DIDL-Lite>"}
                elif a == "Browse":
                    it = lambda n, t, u, md=md: f'<item id="FV:2/{n}" parentID="FV:2" restricted="false"><dc:title>{esc(t)}</dc:title><res protocolInfo="x">{esc(u)}</res><upnp:albumArtURI>http://i.scdn.co/image/fav{n}</upnp:albumArtURI><r:description>Album: Zespół</r:description><upnp:class>object.itemobject.item.sonos-favorite</upnp:class><r:type>instantPlay</r:type><r:resMD>{esc(md)}</r:resMD></item>'
                    out = {"Result": '<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">' + it(1, "Radio Trójka", "x-sonosapi-stream:s1?sid=254&flags=32") + it(2, "Poranna playlista", "x-rincon-cpcontainer:1006206cspotify%3aplaylist%3aX") + "".join(it(n, t, "x-rincon-cpcontainer:album" + str(n), "<DIDL-Lite><item><upnp:class>object.container.album.musicAlbum</upnp:class></item></DIDL-Lite>") for n, t in ((3, "Płyta A"), (4, "Płyta B"))) + "</DIDL-Lite>", "NumberReturned": 2, "TotalMatches": 2, "UpdateID": 1}
                self.reply(f'<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:{a}Response xmlns:u="{urn}">' + "".join(f"<{k}>{esc(v)}</{k}>" for k, v in out.items()) + f"</u:{a}Response></s:Body></s:Envelope>", ctype="text/xml")
        serve(ip, 1400, HD)


# ---- Chromecast ----
class Cast:
    APPS = {"CC1AD845": "Default Media Receiver", "233637DE": "YouTube"}
    def __init__(self, zc, ip, tls):
        self.ip, self.tls = ip, tls
        self.s = STATE["cast"] = {"volume": 0.5, "muted": False, "app": None, "media": None}
        self.clients, self.n = [], 1
        srv = socket.create_server((ip, 8009))
        def loop():
            while True:
                c, _ = srv.accept(); threading.Thread(target=self.client, args=(c,), daemon=True).start()
        threading.Thread(target=loop, daemon=True).start()
        zc.register_service(ServiceInfo("_googlecast._tcp.local.", "Chromecast-abc._googlecast._tcp.local.", 8009, properties={"id": "aabbccdd00112233aabbccdd00112233", "md": "Chromecast", "fn": "TV salon", "ca": "4101", "st": "0", "ve": "05"}, server="abc.local.", addresses=[socket.inet_aton(ip)]))
    def tid(self): return "web-1"
    def rstatus(self, rid=0):
        apps = [{"appId": self.s["app"], "displayName": self.APPS[self.s["app"]], "sessionId": "ses1", "transportId": self.tid(), "statusText": "", "isIdleScreen": False, "namespaces": [{"name": "urn:x-cast:com.google.cast.media"}]}] if self.s["app"] else []
        return {"type": "RECEIVER_STATUS", "requestId": rid, "status": {"applications": apps, "volume": {"level": self.s["volume"], "muted": self.s["muted"], "controlType": "attenuation", "stepInterval": 0.05}, "isActiveInput": True}}
    def mstatus(self, rid=0): return {"type": "MEDIA_STATUS", "requestId": rid, "status": [self.s["media"]] if self.s["media"] else []}
    def send(self, f, src, dst, ns, obj):
        m = pb.CastMessage(protocol_version=0, source_id=src, destination_id=dst, namespace="urn:x-cast:com.google.cast." + ns, payload_type=0, payload_utf8=json.dumps(obj)).SerializeToString()
        with LOCK: f.sendall(struct.pack(">I", len(m)) + m)
    def cast(self, src, ns, obj):
        for f in list(self.clients):
            try: self.send(f, src, "*", ns, obj)
            except OSError: pass
    def client(self, c):
        try:
            f = self.tls.wrap_socket(c, server_side=True)
        except (ssl.SSLError, OSError): return
        self.clients.append(f); joined = set()
        rd = f.makefile("rb")
        try:
            while True:
                h = rd.read(4)
                if len(h) < 4: return
                m = pb.CastMessage(); m.ParseFromString(rd.read(struct.unpack(">I", h)[0]))
                j = json.loads(m.payload_utf8); ns = m.namespace.rsplit(".", 1)[1]; t = j["type"]; rid = j.get("requestId", 0); s = self.s
                if ns == "connection": joined.add(m.destination_id); continue
                assert m.destination_id in joined, "brak CONNECT"
                if ns == "heartbeat":
                    if t == "PING": self.send(f, m.destination_id, m.source_id, "tp.heartbeat", {"type": "PONG"})
                    continue
                if t != "GET_STATUS": note("cast", json.dumps({k: v for k, v in j.items() if k != "requestId"}))
                if ns == "receiver":
                    if t == "SET_VOLUME": s["volume"] = j["volume"].get("level", s["volume"]); s["muted"] = j["volume"].get("muted", s["muted"])
                    if t == "LAUNCH": s["app"], s["media"] = j["appId"], None; self.cast("receiver-0", "receiver", self.rstatus())
                    if t == "STOP": s["app"] = s["media"] = None; self.cast("receiver-0", "receiver", self.rstatus())
                    self.send(f, "receiver-0", m.source_id, "receiver", self.rstatus(rid))
                elif ns == "media":
                    if t == "LOAD":
                        self.n += 1; s["media"] = {"mediaSessionId": self.n, "playerState": "PLAYING", "currentTime": 0, "media": {**j["media"], **({"duration": 600.5} if j["media"]["contentType"].startswith("video/") else {})}, "volume": {"level": 1}, "supportedMediaCommands": 15}
                        import urllib.request
                        try: s["fetched"] = len(urllib.request.urlopen(j["media"]["contentId"], timeout=5).read())
                        except Exception as e: s["fetched"] = repr(e)
                    elif t in ("PLAY", "PAUSE"): s["media"]["playerState"] = "PLAYING" if t == "PLAY" else "PAUSED"
                    elif t == "SEEK": s["media"]["currentTime"] = j["currentTime"]
                    self.send(f, self.tid(), m.source_id, "media", self.mstatus(rid))
        except Exception as e: note("cast błąd", repr(e))
        finally: self.clients.remove(f); f.close()


# ---- serwery w internecie ----
CLOUD = ("cid123", "tajne456")
SP = STATE["spotify"] = {"playing": True, "volume": 40, "liked": False, "device": True, "track": "Pierwszy", "refresh": "R1", "pos": 60000, "down": False, "context": None}
HON = STATE["hon"] = {"logins": 0, "token": "", "challenge": "", "conn": "CONNECTED", "when": 0, "par": {"machMode": 1, "prPhase": 0, "remainingTimeMM": 0, "delayTime": 0, "onOffStatus": 1}}
_R = lambda a, b, s, d: {"typology": "range", "minimumValue": str(a), "maximumValue": str(b), "incrementValue": str(s), "defaultValue": str(d), "category": "command"}
_F = lambda v: {"typology": "fixed", "fixedValue": v, "mandatory": 1}
_W = lambda code, hi, d, **k: {"description": "x", "protocolType": "MQTT", "parameters": {"temp": _R(20, hi, 10, d), "spinSpeed": {"typology": "enum", "enumValues": [1200, 400, 800], "defaultValue": "800"}, "prCode": _F(code), "onOffStatus": _F("1"), "lang": {"typology": "data"}, **k}, "ancillaryParameters": {"remoteActionable": _F("1"), "programFamily": {"typology": "enum", "enumValues": ["dashboard"], "defaultValue": "[dashboard]"}}}
HONTREE = {"resultCode": "0", "applianceModel": {"options": {"autoSoftener": "1"}, "series": "x"}, "dictionaryId": 12, "settings": {"parameters": {"volume": _R(0, 3, 1, 1)}},
    "startProgram": {"PROGRAMS.WM_WD.HQD_COTTONS": _W("136", 90, 40), "PROGRAMS.WM_WD.IOT_WASH_COTTONS_20": _W("137", 20, 20), "PROGRAMS.WM_WD.HQD_QUICK_15": _W("61", 30, 30), "PROGRAMS.WM_WD.HQD_I_REFRESH": _W("70", 40, 30)},
    "stopProgram": {"parameters": {"onOffStatus": _F("0")}}, "pauseProgram": {"parameters": {"pause": _F("1")}}, "resumeProgram": {"parameters": {"pause": _F("0")}}}
HOSTS = {}  # serwery z dom.py
class Internet(Web):
    def do_GET(self):
        host, u = self.headers["Host"], urllib.parse.urlparse(self.path); q = dict(urllib.parse.parse_qsl(u.query))
        if "tuya" in host and host not in HOSTS: return self.tuya(u)
        if host in HOSTS or host.endswith(".api.radio-browser.info"): return HOSTS[host if host in HOSTS else "radio"](self, u, q)
        if host == "geocoding-api.open-meteo.com":
            if q["name"] == "Nigdzie": return self.reply({"generationtime_ms": 0.5})
            if q["name"] == "Nowa Wieś":  # ta sama nazwa w wielu miejscach
                return self.reply({"results": [{"id": i, "name": "Nowa Wieś", "latitude": la, "longitude": lo, "country_code": cc, "country": c, "admin1": a1, "admin2": a2} for i, (la, lo, cc, c, a1, a2) in enumerate([(49.1, 20.5, "SK", "Słowacja", "Kraj preszowski", "Powiat Poprad"), (52.1, 20.8, "PL", "Polska", "Mazowieckie", "Powiat pruszkowski"), (50.05, 19.92, "PL", "Polska", "Małopolskie", "Powiat krakowski"), (50.06, 19.93, "PL", "Polska", "Małopolskie", "Powiat krakowski")])]})
            return self.reply({"results": [{"id": 1, "name": q["name"], "latitude": 50.06, "longitude": 19.94, "country_code": "PL", "admin1": "Małopolskie"}]})
        if host == "api.open-meteo.com":
            n = 6
            return self.reply({"timezone": "Europe/Warsaw", "current": {"time": "2026-12-31T13:00", "temperature_2m": -4.4, "apparent_temperature": -9.6, "relative_humidity_2m": 81, "weather_code": 2, "is_day": 0, "wind_speed_10m": 17.8},
                "daily": {"time": [f"2026-12-31"] + [f"2027-01-0{i}" for i in range(1, n)], "weather_code": [71, 3, 0, 61, 95, 45], "temperature_2m_max": [-1.2, 0.3, 2, 5.5, 6, 1], "temperature_2m_min": [-8, -6, -3, 0, 1, -1], "precipitation_probability_max": [70, 10, 0, 90, 60, 20],
                    "sunrise": [f"2026-12-{d}T07:38" for d in range(31, 32)], "sunset": [f"2026-12-{d}T15:47" for d in range(31, 32)]},
                "hourly": {"time": [f"2026-12-31T{h}:00" for h in range(13, 24)], "temperature_2m": [-4.4, -4, -3.8, -3.5, -4, -5, -6.1, -6.5, -7, -7.2, -8], "weather_code": [2, 2, 3, 71, 71, 73, 3, 3, 0, 0, 0], "is_day": [1, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0]}})
        if host == "api.spotify.com": return self.spotify("GET", u, q)
        if host == "api-iot.he.services": return self.hon("GET", u, q)
        if host.endswith((".mi.com", ".xiaomi.com")): return self.mi_login(host, u, q)
        if host == "miot-spec.org":
            note("miot-spec", self.path)
            if u.path.endswith("/instances"): return self.reply('{"instances":[{"status":"released","model":"inny.model.x","version":1,"type":"urn:x","ts":1},{"status":"released","model":"isa.camera.hlc7","version":1,"type":"urn:miot-spec-v2:device:camera:0000A01C:isa-hlc7:1","ts":1580719442},{"status":"released","model":"viomi.vacuum.v19","version":1,"type":"urn:miot-spec-v2:device:vacuum:0000A006:viomi-v19:1","ts":1},{"status":"released","model":"lumi.motion.v9","version":1,"type":"urn:miot-spec-v2:device:motion-sensor:0000A014:lumi-v9:1","ts":1}]}')
            for urn, name in {"vacuum:0000A006:viomi-v19": "odkurzacz", "motion-sensor:0000A014:lumi-v9": "ruch"}.items():
                if q.get("type") == f"urn:miot-spec-v2:device:{urn}:1": return self.reply(open(os.path.join(os.path.dirname(os.path.abspath(__file__)), name + ".json"), "rb").read())
            if q.get("type") == "urn:miot-spec-v2:device:camera:0000A01C:isa-hlc7:1": return self.reply(open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "kamera.json"), "rb").read())
        if host == "i.scdn.co": note("okladka", self.path); return self.reply(cover((30, 90, 200)), ctype="image/jpeg")
        if host == "calendar.google.com" and STATE["ics"]["body"] and (STATE["ics"]["public"] or u.path != "/calendar/ical/jan.kowalski%40gmail.com/public/basic.ics"): return self.reply(STATE["ics"]["body"], ctype="text/calendar")
        self.reply({"error": "?"}, 404)
    def do_POST(self):
        host, u = self.headers["Host"], urllib.parse.urlparse(self.path); q = dict(urllib.parse.parse_qsl(u.query)); b = self.body().decode()
        if host in HOSTS: self.sent = b; return HOSTS[host](self, u, q)
        if host == "accounts.spotify.com":
            f = dict(urllib.parse.parse_qsl(b)); note("spotify token", f["grant_type"])
            if f["grant_type"] == "authorization_code":
                ch = base64.urlsafe_b64encode(hashlib.sha256(f["code_verifier"].encode()).digest()).decode().rstrip("=")
                if f["code"] != "KOD-" + ch or f["redirect_uri"] != "http://127.0.0.1:8888/callback": return self.reply({"error": "invalid_grant", "error_description": "Invalid authorization code"}, 400)
            elif f["refresh_token"] != SP["refresh"]: return self.reply({"error": "invalid_grant"}, 400)
            return self.reply({"access_token": "A", "token_type": "Bearer", "expires_in": 3600, "refresh_token": SP["refresh"]})
        if host == "api.spotify.com": return self.spotify(self.command, u, q, b)
        if host == "api-iot.he.services": return self.hon("POST", u, q, b)
        if host.endswith("api.io.mi.com"): return self.mi_api(host, u, dict(urllib.parse.parse_qsl(b)) or q)
        self.reply({"error": "?"}, 404)
    # ---- Xiaomi: konto i chmura ----
    def mi_login(self, host, u, q):
        ck = dict(x.split("=", 1) for x in (self.headers["Cookie"] or "").split("; ") if "=" in x)
        ok = {"code": 0, "ssecurity": base64.b64encode(MI["ssec"]).decode(), "userId": 777, "cUserId": "c777", "passToken": "PASS", "location": "https://sts.api.io.mi.com/sts?d=1"}
        js = lambda o: self.reply(b"&&&START&&&" + json.dumps(o).encode(), ctype="text/html")
        if u.path == "/longPolling/loginUrl": return js({"qr": "https://account.xiaomi.com/pass/qr/login?x", "loginUrl": "https://account.xiaomi.com/longPolling/login?ticket=lp_1", "lp": "https://c3.lp.account.xiaomi.com/lp/s?k=1", "timeout": 300, "code": 0})
        if u.path == "/lp/s":
            for _ in range(50):
                if MI["scanned"]: return js(ok)
                time.sleep(.1)
            return self.reply({"code": 1}, 408)
        if u.path == "/pass/serviceLogin":
            note("xiaomi renew", ck.get("passToken"))
            return js(ok if ck.get("passToken") == "PASS" and MI["session"] else {"code": 70016, "_sign": "x", "location": "https://account.xiaomi.com/x"})
        if host == "sts.api.io.mi.com":
            MI["n"] += 1; MI["token"] = f"ST/{MI['n']}+x=="
            self.send_response(200); self.send_header("Set-Cookie", f"serviceToken={MI['token']}; Domain=.mi.com; Path=/"); self.send_header("Content-Length", "2"); self.end_headers(); return self.wfile.write(b"ok")
        self.reply({}, 404)
    def mi_api(self, host, u, f):
        ck = dict(x.split("=", 1) for x in self.headers["Cookie"].split("; "))
        if ck["serviceToken"].strip('"') != MI["token"] or f["ssecurity"] != base64.b64encode(MI["ssec"]).decode(): return self.reply({"code": 3, "message": "auth err"}, 401)
        signed = hashlib.sha256(MI["ssec"] + base64.b64decode(f["_nonce"])).digest()
        def rc4(b): c = ARC4.new(signed); c.encrypt(bytes(1024)); return c.encrypt(b)
        path = u.path.removeprefix("/app"); b64 = base64.b64encode(signed).decode()
        sha = lambda d: base64.b64encode(hashlib.sha1("&".join(["POST", path] + [f"{k}={v}" for k, v in d.items()] + [b64]).encode()).digest()).decode()
        data = rc4(base64.b64decode(f["data"])).decode()
        if rc4(base64.b64decode(f["rc4_hash__"])).decode() != sha({"data": data}) or f["signature"] != sha({"data": f["data"], "rc4_hash__": f["rc4_hash__"]}): note("xiaomi zły podpis"); return self.reply({"code": 2, "message": "invalid signature"})
        r = self.mi_call(host.split("api.")[0].rstrip(".") or "cn", path, json.loads(data))
        self.reply(base64.b64encode(rc4(json.dumps({"code": 0, "message": "ok", "result": r}).encode())))
    def mi_call(self, region, path, a):
        if region == MI.get("broken") and "device_list" in path: raise ConnectionError("awaria regionu")
        if MI.get("nopage") and (path.endswith("device_list_page") or path.endswith("get_device_cnt")): raise ConnectionError("awaria spisów dodatkowych")
        if MI.get("nohome") and path.endswith("home_device_list"): raise ConnectionError("awaria spisu domu")
        if path in ("/home/device_list",): return {"list": [{k: v for k, v in d.items() if k not in ("v", "source")} for d in MI["devices"][:2]] if region == "de" else []}
        # „where”: urządzenie jest tylko w domu udostępnionym (share, cnt), na osobnej liście (page) albo tylko w spisie pokoi (room)
        some = lambda w: [{k: v for k, v in d.items() if k not in ("v", "source", "where")} for d in MI["devices"][1 if w == "" else 0:] if d.get("where", "") == w]
        if path == "/v2/homeroom/gethome": return {"homelist": [{"id": "55", "uid": 777, "name": "Dom", "roomlist": [{"id": "1", "dids": [d["did"] for d in some("room")] + ["blt.9.none"] * bool(some("room"))}]}], "share_home_list": [{"id": "66", "uid": 888, "name": "Rodzice"}] if some("share") else []} if region == "de" else {"homelist": [{"id": "77", "uid": 777, "name": "Dawny"}] if region in ("cn", "us") and some("cn") else []}
        if path == "/v2/user/get_device_cnt": return {"share": {"share_family": [{"home_id": 67, "home_owner": 889}] if region == "de" and some("cnt") else []}}
        if path == "/v2/home/home_device_list":
            l = some({(55, 777): "", (66, 888): "share", (67, 889): "cnt", (77, 777): "cn"}[a["home_id"], a["home_owner"]]); i = [d["did"] for d in l].index(a["start_did"]) + 1 if a.get("start_did") else 0
            return {"device_info": l[i:i + 2], "has_more": len(l) > i + 2, "max_did": l[i:i + 2][-1]["did"] if l[i:] else ""}
        if path == "/v2/home/device_list_page": return {"list": [d for d in some("room") if d["did"] in a["dids"]] if a.get("dids") else some("page") if region == "de" else []}
        if path == "/v2/device/blt_get_beaconkey" and a["did"] not in [d["did"] for d in MI["devices"]]: raise ConnectionError("nie ma takiego czujnika")
        if path == "/v2/device/blt_get_beaconkey": return {"beaconkey": MI.get("bkey") or "e9ea895fac7cca6d30532432a516f3a8"}
        if path == "/user/get_user_device_data": note("xiaomi historia", a["did"], a["key"]); return MI.get("hub", {}).get(a["did"], {}).get(a["key"], [])
        if path.endswith("/GetSimpleSceneList"): assert a["home_id"] != "55" or a == {"app_version": 12, "get_type": 2, "home_id": "55", "owner_uid": 777}; return {} if a["home_id"] != "55" else {"manual_scene_info_list": [{"scene_id": "9001", "name": "Odkurz kuchnię"}]}
        if path.endswith("/NewRunScene"): note("xiaomi scena", json.dumps(a)); return True
        out = []
        for p in a["params"] if isinstance(a["params"], list) else [a["params"]]:
            d = next(x for x in MI["devices"] if x["did"] == p["did"])
            if d.get("where") == "cn" and region != "us": d = dict(d, v={}, code=-704010000) # jest w dwóch regionach, a odczyty podaje jeden
            note("xiaomi chmura", path, json.dumps(p)); out.append({"did": p["did"], "siid": p["siid"], "piid": p["piid"], "code": -704042011} if d.get("source", 0) > a.get("datasource", 0) else mi_exec(d, path.split("miotspec/")[1].replace("prop/", ""), p))
        return out[0] if path.endswith("action") else out
    def song(self, t): return {"name": t, "uri": "spotify:track:" + t, "artists": [{"name": "Zespół"}], "album": {"images": [{"url": "https://i.scdn.co/image/" + urllib.parse.quote(t), "width": 300}]}}
    def spotify(self, m, u, q, b=""):
        if self.headers["Authorization"] != "Bearer A": return self.reply({"error": {"status": 401, "message": "bad token"}}, 401)
        p = u.path[3:]; uri = "spotify:track:" + SP["track"]
        if m != "GET": note("spotify", m, p, u.query, b)
        if SP["down"]: return self.reply({"error": {"status": 502, "message": "awaria"}}, 502)
        if p == "/me/player" and m == "GET":
            if not SP["device"]: return self.reply(b"", 204)
            return self.reply({"device": {"id": "D1", "name": "Laptop", "is_restricted": False, "supports_volume": True, "volume_percent": SP["volume"]}, "is_playing": SP["playing"], "progress_ms": SP["pos"], "context": SP["context"], "item": dict(self.song(SP["track"]), duration_ms=200000)})
        if p == "/me/player/queue": note("spotify kolejka"); return self.reply({"currently_playing": None, "queue": [self.song(t) for t in ("Drugi", "Trzeci", "Czwarty", "Piąty")]})
        if p in ("/me/albums", "/me/playlists") and SP.get("big"): # prawdziwa odpowiedź ma też utwory i listy krajów
            n, at = int(q.get("limit", 20)), int(q.get("offset", 0)); who = [{"external_urls": {"spotify": "https://open.spotify.com/artist/0TnOYISbd1XYRBk9myaseg"}, "href": "https://api.spotify.com/v1/artists/0TnOYISbd1XYRBk9myaseg", "id": "0TnOYISbd1XYRBk9myaseg", "name": "Zespół", "type": "artist"}]; lands = ["PL"] * 184
            pics = [{"url": "https://i.scdn.co/image/a", "width": w, "height": w} for w in (640, 300, 64)]
            if p == "/me/playlists": return self.reply({"total": 50, "items": [{"id": f"p{i}", "name": f"Lista {i}", "uri": f"spotify:playlist:p{i}", "images": pics, "owner": who[0], "tracks": {"total": 5}} for i in range(at, min(at + n, 50))]})
            return self.reply({"total": 50, "items": [{"added_at": "2024-01-01", "album": {"uri": f"spotify:album:a{i}", "name": f"Płyta {i}", "artists": who, "images": pics, "available_markets": lands, "tracks": {"items": [{"artists": who, "available_markets": lands, "duration_ms": 200000, "name": f"Utwór {k}", "uri": f"spotify:track:{i}x{k}", "external_urls": who[0]["external_urls"]} for k in range(14)]}}} for i in range(at, min(at + n, 50))]})
        if p == "/me/albums": return self.reply({"items": [{"album": {"uri": f"spotify:album:a{i}", "name": f"Płyta {i}", "artists": [{"name": "Zespół"}], "images": [{"url": f"https://i.scdn.co/image/a{i}", "width": 640}, {"url": f"https://i.scdn.co/image/b{i}", "width": 300}, {"url": f"https://i.scdn.co/image/c{i}", "width": 64}]}} for i in (1, 2, 3)]})
        if p == "/me/library/contains": return self.reply([SP["liked"]])
        if p == "/me/library": assert q["uris"] == uri; SP["liked"] = m == "PUT"; return self.reply(b"")
        if p == "/me/playlists": return self.reply({"items": [{"id": "p1", "name": "Do gotowania", "uri": "spotify:playlist:p1", "images": None}, None]})
        if p == "/me/player/devices": return self.reply({"devices": [{"id": "S", "is_restricted": True}, {"id": "D1", "is_restricted": False}]})
        if p == "/me/player/play" and not SP["device"] and "device_id" not in q: return self.reply({"error": {"status": 404, "message": "x", "reason": "NO_ACTIVE_DEVICE"}}, 404)
        if p == "/me/player/play":
            SP["playing"] = SP["device"] = True; a = json.loads(b or "{}")
            if "context_uri" in a: SP["context"] = {"uri": a["context_uri"]}
            if "offset" in a: SP["track"] = a["offset"]["uri"].split(":")[-1]
        elif p == "/me/player/pause": SP["playing"] = False
        elif p == "/me/player/next": SP["track"] = "Drugi"
        elif p == "/me/player/seek": SP["pos"] = int(q["position_ms"])
        elif p == "/me/player/volume": SP["volume"] = int(q["volume_percent"])
        else: return self.reply({"error": {"status": 404}}, 404)
        self.reply(b"", 204)
    # ---- hOn: logowanie z PKCE, lista urządzeń, stan ----
    def hon(self, m, u, q, b=""):
        if u.path == "/ciam/authorize":
            note("hon login"); HON["logins"] += 1
            if (q["username"], q["password"]) != ("ja@dom.pl", "ha&s=ło"): return self.reply({"message": "Unauthorized"}, 401)
            HON["challenge"] = q["code_challenge"]; return self.reply({"session_id": "S1"})
        if u.path == "/ciam/token":
            f = json.loads(b); ch = base64.urlsafe_b64encode(hashlib.sha256(f["code_verifier"].encode()).digest()).decode().rstrip("=")
            if f["session_id"] != "S1" or ch != HON["challenge"]: return self.reply({"message": "bad"}, 400)
            HON["token"] = f"C{HON['logins']}"; return self.reply({"tokens": {"cognito_token": HON["token"], "id_token": "I", "refresh_token": "R"}})
        if self.headers["cognito-token"] != HON["token"] or self.headers["id-token"] != "I": return self.reply({"message": "Unauthorized"}, 401)
        if u.path == "/unified-api/v1/view/appliance-list":
            return self.reply({"modules": {"applianceList": {"payload": {"appliances": [{"macAddress": "aa-bb-cc-00-11-22", "applianceTypeId": 1, "applianceTypeName": "WM", "nickName": "Pralka", "code": "31", "applianceModelId": 1234, "eepromId": "41", "fwVersion": "1.2", "series": "s"}, {"macAddress": "x", "applianceTypeId": 9, "applianceTypeName": "AC"}, {"applianceTypeId": 1}]}}}})
        if u.path == "/commands/v1/retrieve":
            assert q == {"macAddress": "aa-bb-cc-00-11-22", "applianceType": "1", "code": "31", "applianceModelId": "1234", "firmwareId": "41", "fwVersion": "1.2", "series": "s", "os": "android", "appVersion": "2.27.9"}, q
            note("hon retrieve"); return self.reply({"payload": HONTREE})
        if u.path == "/commands/v1/maintenance-cycle": return self.reply({"payload": {"resultCode": "0", "filterCleaning": {"tot": 100, "count": 44, "remaining": 56, "percentage": 44}, "drumCleaning": {"tot": 100, "count": 100}, "lastCheckup": None}})
        if u.path == "/commands/v1/send":
            f = json.loads(b); assert (f["macAddress"], f["applianceType"], f["applianceOptions"], f["transactionId"]) == ("aa-bb-cc-00-11-22", "WM", {"autoSoftener": "1"}, "aa-bb-cc-00-11-22_" + f["timestamp"]) and len(f["device"]["mobileId"]) == 16
            note("hon send", f["commandName"], f.get("programName"), f["parameters"], f["ancillaryParameters"])
            HON["par"].update({"startProgram": {"machMode": 2, "remainingTimeMM": 95, "prPhase": 2}, "stopProgram": {"machMode": 1, "remainingTimeMM": 0}, "pauseProgram": {"machMode": 3}, "resumeProgram": {"machMode": 2}}[f["commandName"]])
            return self.reply({"payload": {"resultCode": "0"}})
        if u.path == "/commands/v1/context":
            assert q == {"macAddress": "aa-bb-cc-00-11-22", "applianceType": "WM", "category": "CYCLE"}
            return self.reply({"payload": {"shadow": {"parameters": {k: {"parNewVal": str(v), "lastUpdate": "x"} for k, v in HON["par"].items()}}, "lastConnEvent": {"category": HON["conn"], "timestampEvent": HON["when"]},
                "commandHistory": {"command": {"parameters": {"program": "hqd_cottons"}}}}})
        self.reply({}, 404)
    def tuya(self, u):
        path = u.path + ("?" + u.query if u.query else ""); h = self.headers; tok = h.get("access_token", "")
        text = CLOUD[0] + tok + h["t"] + "GET\n" + hashlib.sha256(b"").hexdigest() + "\n\n" + path
        if h["client_id"] != CLOUD[0] or h["sign"] != hmac.new(CLOUD[1].encode(), text.encode(), hashlib.sha256).hexdigest().upper(): return self.reply({"success": False, "code": 1004, "msg": "sign invalid"})
        if u.path == "/v1.0/token": return self.reply({"success": True, "t": 1, "result": {"access_token": "T", "expire_time": 7200}})
        cat = {"bfgniazdko33aaaa": ("Lampka biurko", "cz"), "bflampa34bbbbbbb": ("Lampa salon", "dj"), "bflistwa35cccccc": ("Listwa TV", "pc"), "20031eccccdddddd": ("Stare gniazdko", "cz"), "bfsciemniaczeeee": ("Ściemniacz", "tgq")}
        devs = [{"id": i, "name": cat[i][0], "category": cat[i][1], "local_key": d.key.decode(), "sub": False} for i, d in TUYA.items()] + [{"id": "sub1", "name": "Czujnik", "category": "mcs", "local_key": "x" * 16, "sub": True}]
        page = devs[2:] if "last_row_key" in u.query else devs[:2]
        self.reply({"success": True, "result": {"devices": page, "has_more": page is not devs[2:] and len(page) == 2 and "last_row_key" not in u.query, "last_row_key": "abc=="}})


# ---- Klimatyzator Sinclair (Gree) ----
STATE["ics"] = {"body": "", "public": False}


class Gree:
    """Szyfry pochodzą z biblioteki greeclimate, zachowanie z jej opisu protokołu."""
    def __init__(self, ip, mac, v):
        self.mac, self.v, self.key = mac, v, ("%016x" % (int(mac, 16) * 77))[:16]
        self.st = STATE[mac] = {"Pow": 0, "Mod": 1, "SetTem": 24, "TemUn": 0, "TemSen": 61 if v == 1 else 23, "WdSpd": 0, "Quiet": 0, "Tur": 0, "Lig": 1, "SwUpDn": 0, "SwhSlp": 0, "Blo": 0, "SvSt": 0, "Health": 0, "up": True, "drop": 0}
        self.s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); self.s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); self.s.bind((ip, 7000))
        threading.Thread(target=self.run, daemon=True).start()
    def send(self, to, pack, i, common):
        c = (CipherV1 if self.v == 1 else CipherV2)(*([] if common else [self.key.encode()]))
        p, tag = c.encrypt(pack)
        self.s.sendto(json.dumps({"t": "pack", "i": i, "uid": 0, "cid": self.mac, "tcid": "app", "pack": p, **({"tag": tag} if tag else {})}).encode(), to)
    def run(self):
        while True:
            b, to = self.s.recvfrom(4096); m = json.loads(b)
            if not self.st["up"]: continue
            if self.st.get("reset"): self.key = self.st.pop("reset")
            if m["t"] == "scan": self.send(to, {"t": "dev", "cid": self.mac, "bc": "gree", "brand": "gree", "mac": self.mac, "name": "Sypialnia" if self.v == 1 else "", "ver": "V1.1.13"}, 1, True); continue
            if ("tag" in m) != (self.v == 2): continue
            common = m["i"] == 1
            try: p = (CipherV1 if self.v == 1 else CipherV2)(*([] if common else [self.key.encode()])).decrypt(m["pack"], m.get("tag"))
            except Exception as e: note("gree zły pakiet", repr(e)); continue
            if p["mac"] != self.mac or m["tcid"] != self.mac: note("gree zły mac", p); continue
            if p["t"] == "bind": note("gree bind", self.v); self.st["bound"] = True; self.send(to, {"t": "bindok", "mac": self.mac, "key": self.key, "r": 200}, 1, True)
            elif p["t"] == "status": self.send(to, {"t": "dat", "mac": self.mac, "r": 200, "cols": p["cols"], "dat": [self.st.get(c, 0) for c in p["cols"]]}, 0, False)
            elif p["t"] == "cmd":
                note("gree cmd", json.dumps(dict(zip(p["opt"], p["p"]))))
                if self.st["drop"]: self.st["drop"] -= 1; continue
                self.st.update(zip(p["opt"], p["p"])); self.send(to, {"t": "res", "mac": self.mac, "r": 200, "opt": p["opt"], "p": p["p"], "val": p["p"]}, 0, False)


# ---- Xiaomi: urządzenia ----
MI = STATE["mi"] = {"scanned": False, "session": True, "n": 0, "token": "", "ssec": b"0123456789abcdef", "local": True, "devices": [
    {"did": "111", "name": "Odkurzacz", "model": "viomi.vacuum.v19", "token": "00112233445566778899aabbccddeeff", "localip": "127.0.0.61", "mac": "11:22:33:44:55:66", "isOnline": True, "v": {"2.1": 4, "2.2": 0, "2.4": 0, "2.8": 1, "2.9": 27, "2.11": 3, "2.19": 1, "3.1": 88, "5.1": 64, "6.1": 210, "6.2": 58, "7.2": 31, "9.1": 50}},
    {"did": "222", "name": "Kamera", "model": "isa.camera.hlc7", "token": "ff112233445566778899aabbccddeeff", "localip": "127.0.0.62", "mac": "11:22:33:44:55:77", "isOnline": True, "v": {"2.1": True, "2.2": 0, "2.3": 2, "2.4": True, "2.7": 1, "3.1": True, "5.1": False, "5.2": 3, "5.3": 2}},
    {"did": "blt.3.1abc", "name": "Czujnik", "model": "miaomiaoce.sensor_ht.t2", "token": "", "localip": "", "mac": "A4:C1:38:02:83:F4", "isOnline": True, "v": {"2.1": -3.4, "2.2": 51.0, "3.1": 90}}]}


def mi_exec(d, what, p):
    v = d["v"]
    if what == "action":
        new = {(2, 1): 5, (2, 2): 1, (2, 3): 2, (2, 4): 3, (8, 2): None}[(p["siid"], p["aiid"])]
        if new is not None: v["2.1"] = new
        return {"code": 0, "did": p["did"], "siid": p["siid"], "aiid": p["aiid"], "out": []}
    k, r = f"{p['siid']}.{p['piid']}", {"did": p["did"], "siid": p["siid"], "piid": p["piid"]}
    if k not in v: return {**r, "code": d.get("code", -704040003)}
    if what in ("set", "set_properties"): v[k] = p["value"]; return {**r, "code": 0}
    return {**r, "value": v[k], "code": 0, "updateTime": int(time.time())}


class MiIO:
    """Koduje i dekoduje biblioteka python-miio."""
    def __init__(self, d):
        self.d, self.token, self.id = d, bytes.fromhex(d["token"]), bytes.fromhex("0a0b0c0d")
        self.s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); self.s.bind((d["localip"], 54321)); self.t0 = time.time()
        threading.Thread(target=self.run, daemon=True).start()
    def run(self):
        while True:
            b, to = self.s.recvfrom(4096); ts = int(time.time() - self.t0) + 5000
            if not MI["local"]: continue
            if len(b) == 32: self.s.sendto(bytes.fromhex("2131002000000000") + self.id + struct.pack(">I", ts) + b"\xff" * 16, to); continue
            try: m = Message.parse(b, token=self.token)
            except Exception as e: note("miio zły pakiet", repr(e)[:200]); continue
            q, sent = m.data.value, struct.unpack(">I", b[12:16])[0]
            if b[8:12] != self.id or not ts - 5 <= sent <= ts + 5: note("miio zły czas", sent, ts); continue
            note("miio", q["method"], json.dumps(q["params"]))
            r = mi_exec(self.d, "action", q["params"]) if q["method"] == "action" else [mi_exec(self.d, q["method"], p) for p in q["params"]]
            body = Utils.encrypt(json.dumps({"id": q["id"], "result": r}).encode() + b"\0", self.token)
            head = struct.pack(">HHI", 0x2131, len(body) + 32, 0) + self.id + struct.pack(">I", ts)
            self.s.sendto(head + Utils.md5(head + self.token + body) + body, to)


class Control(Web):
    def do_GET(self): self.reply(json.dumps(STATE, default=str))
    def do_POST(self):
        for k, v in json.loads(self.body()).items():
            if k in TUYA:
                if "up" in v:
                    TUYA[k].up = v["up"]
                    if not v["up"]: [s["c"].shutdown(2) for s in list(TUYA[k].conns)]
                else: TUYA[k].change(v)
            elif k == "mi" and "v" in v:
                for did, new in v["v"].items(): next(d for d in MI["devices"] if d["did"] == did)["v"].update(new)
            elif k == "mi" and "sensor" in v: MI["devices"][2].update(v["sensor"])
            elif k == "mi" and "twin" in v: MI["devices"][3:] = v["twin"]
            elif k == "calls": STATE["calls"].clear()
            else: STATE[k].update(v)
        self.reply({})


if __name__ == "__main__":
    d = tempfile.mkdtemp()
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=atrapa", "-keyout", d + "/k", "-out", d + "/c"], check=True, capture_output=True)
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); tls.load_cert_chain(d + "/c", d + "/k")
    zc = Zeroconf(interfaces=["127.0.0.1"])
    tuya(); sonos()
    Sonoff(zc, "127.0.0.31", "1000aaaa01", SONOFF_KEY, {"switch": "off", "startup": "off", "rssi": -50})
    Sonoff(zc, "127.0.0.32", "1000bbbb02", "", {"switches": [{"switch": "on", "outlet": 0}, {"switch": "off", "outlet": 1}]})
    Cast(zc, "127.0.0.41", tls)
    MiIO(MI["devices"][0])
    Gree("127.0.0.51", "f4911e0a3f2a", 1); Gree("127.0.0.52", "f4911e0a77bb", 2)
    import dom; dom.start(sys.modules[__name__], zc, tls)
    serve("127.0.0.1", 9443, Internet, tls); serve("127.0.0.1", 9900, Control)
    print("gotowe", flush=True)
    threading.Event().wait()
