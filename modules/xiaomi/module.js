// Urządzenia Xiaomi opisuje MIoT-Spec: właściwość ma adres [siid, piid], a czynność [siid, aiid].
// Polecenia idą najpierw siecią domową (miIO, UDP 54321), a gdy to się nie uda, przez chmurę.
const REGIONS = ['de', 'cn', 'sg', 'us', 'ru', 'i2', 'tw'], ACCOUNT = 'https://account.xiaomi.com';
const query = o => Object.keys(o).map(k => encodeURIComponent(k) + '=' + encodeURIComponent(o[k])).join('&');
const unwrap = s => JSON.parse(s.replace('&&&START&&&', ''));
const now = () => Date.now();
const since = (t, ms) => t > now() - ms && t < now() + 60000; // zapisany czas bywa z przyszłości, dopóki zegar po starcie nie jest ustawiony

let auth = store.get('auth');           // {userId, cUserId, passToken, ssecurity, token}
let devices = store.get('devices') || []; // [{did, name, model, region, token, ip, key, map, online}]
const maps = store.get('maps3') || {};   // model → {prop: {nazwa: [siid, piid]}, act: {...}, list: {...}, more: {siid_piid: odczyt}}
let scenes = store.get('scenes') || []; // sceny uruchamiane ręcznie w aplikacji: [{id, name, home, owner, region}]
// Urządzenie dodane w aplikacji od nowa ma inny numer i klucz. Klawisze znają ten pierwszy, więc zostaje w pamięci na stałe.
const ids = store.get('ids') || {};     // mac → numer, pod którym urządzenie jest na klawiszach
for (const d of devices) if (d.mac && !ids[d.mac]) ids[d.mac] = d.id || d.did;
const state = {};                       // did → {v: {nazwa: wartość}, seen, ble, miss}
const local = {};                       // did → {id, ts, at, dead}
let failed = '', login = 0;
// Czujniki odzywają się rzadko, więc po ponownym uruchomieniu panelu widać ich ostatni odczyt.
let last = store.get('last') || {};     // numer na klawiszach → {v, seen, ble, via}
for (const k in last) state[k] = { v: last[k].v || {}, at: last[k].at || {}, hold: {}, seen: last[k].seen || 0, ble: last[k].ble || 0, via: last[k].via, born: time.mono() };

// ---- opisy modeli wbudowane, żeby najczęstsze urządzenia działały bez pobierania ----
const MAPS = {
  'miaomiaoce.sensor_ht.t2': { prop: { temperature: [2, 1], humidity: [2, 2], battery: [3, 1] }, act: {}, list: {} },
  'viomi.vacuum.v19': {
    prop: { status: [2, 1], fault: [2, 2], fan: [2, 19], battery: [3, 1] },
    act: { start: [2, 1], stop: [2, 2], pause: [2, 3], dock: [2, 4], find: [8, 2] },
    list: { status: [[0, 'Sleep'], [1, 'Idle'], [2, 'Paused'], [3, 'Go Charging'], [4, 'Charging'], [5, 'Sweeping'], [6, 'Sweeping And Mopping'], [7, 'Mopping']], fan: [[0, 'Silent'], [1, 'Basic'], [2, 'Medium'], [3, 'Strong']] }
  }
};
function readSpec(spec) { // MIoT-Spec → nasza mapa
  const m = { prop: {}, act: {}, list: {} }, word = t => t.split(':')[3];
  const services = spec.services || [], vacuum = services.some(s => word(s.type) === 'vacuum'), camera = services.some(s => word(s.type) === 'camera-control');
  const put = (name, s, p) => { if (!m.prop[name]) { m.prop[name] = [s.iid, p.iid]; if (p['value-list']) m.list[name] = p['value-list'].map(x => [x.value, x.description]); if (p['value-range']) m.list[name + 'Range'] = p['value-range']; } };
  for (const s of services) {
    const sn = word(s.type);
    if (sn === 'device-information') continue;
    for (const p of s.properties || []) {
      const pn = word(p.type), rd = p.access.includes('read'), rw = rd && p.access.includes('write');
      if (rd && pn === 'temperature') put('temperature', s, p);
      else if (rd && pn === 'relative-humidity') put('humidity', s, p);
      else if (rd && pn === 'battery-level') put('battery', s, p);
      else if (vacuum && sn === 'vacuum' && pn === 'status') put('status', s, p);
      else if (vacuum && sn === 'vacuum' && pn === 'fault') put('fault', s, p);
      else if (vacuum && rw && (pn === 'suction-level' || pn === 'fan-level' || sn === 'vacuum' && pn === 'mode')) put('fan', s, p);
      else if (camera && sn === 'indicator-light' && pn === 'on') put('led', s, p);
      else if (camera && rw && sn === 'motion-detection' && (pn === 'motion-detection' || pn === 'on')) put('motion', s, p);
      else if (rw && pn === 'on' && !vacuum && (!camera || sn === 'camera-control')) put('on', s, p);
      else if (rw && pn === 'brightness' && sn === 'light') put('brightness', s, p);
    }
    for (const a of s.actions || []) {
      const an = word(a.type), id = [s.iid, a.iid];
      if (a.in && a.in.length) continue;
      const k = { 'start-sweep': 'start', 'stop-sweeping': 'stop', pause: 'pause', 'pause-sweeping': 'pause', 'start-charge': 'dock', 'find-device': 'find', position: 'find', identify: 'find' }[an];
      if (k && vacuum && !m.act[k]) m.act[k] = id;
    }
  }
  m.more = readMore(services, m);
  return m;
}
const alien = {}; // modele, których nie ma w spisie; jest duży, więc nie pobiera się go dla nich drugi raz
let nomap = false; // nie udało się pobrać opisu któregoś modelu, więc warto spróbować jeszcze raz
async function mapFor(d) {
  const plain = () => /\.camera\./.test(d.model) ? { prop: { on: [2, 1] }, act: {}, list: {} } : null; // kamery włączają się tak samo
  if (maps[d.model]) return maps[d.model];
  if (alien[d.model]) return plain();
  const get = async u => { const r = await http({ url: 'https://miot-spec.org/miot-spec-v2/' + u, timeout: 40000 }); if (r.status !== 200) throw new Error(tr('Serwer opisów odpowiedział ') + r.status); return r.body; };
  try {
    let urn = d.urn;
    if (!urn) { // spis wszystkich modeli jest duży, więc szukamy w tekście
      const s = await get('instances?status=released'), at = s.indexOf(`"model":"${d.model}"`);
      if (at < 0) throw Object.assign(new Error(tr('nieznany model')), { final: true });
      urn = (/"type":"([^"]+)"/.exec(s.slice(s.lastIndexOf('{', at), s.indexOf('}', at))) || [])[1];
    }
    const m = readSpec(JSON.parse(await get('instance?type=' + encodeURIComponent(urn)))), own = MAPS[d.model];
    if (own) for (const k of ['prop', 'act', 'list']) Object.assign(m[k], own[k]);
    maps[d.model] = m;
    store.set('maps3', maps); store.set('maps2', null);
    return maps[d.model];
  } catch (e) { if (MAPS[d.model]) return MAPS[d.model]; if (e.final) alien[d.model] = true; else nomap = true; log(d.model + ':', e.message); return plain(); }
}

// ---- chmura ----
async function cloud(region, path, data, again) {
  if (!auth) throw new Error(tr('Najpierw zaloguj się do Xiaomi'));
  const api = path.startsWith('/') ? path : '/' + path, sec = bytes.fromB64(auth.ssecurity);
  const nonce = bytes.concat(crypto.random(8), bytes.u32(Math.floor(now() / 60000)));
  const key = crypto.sha256(bytes.concat(sec, nonce)), signed = bytes.b64(key);
  const p = { data: JSON.stringify(data) };
  const sign = () => bytes.b64(crypto.sha1('POST&' + api + '&' + Object.keys(p).map(k => k + '=' + p[k]).join('&') + '&' + signed));
  p.rc4_hash__ = sign();
  for (const k in p) p[k] = bytes.b64(crypto.rc4(key, p[k], 1024));
  p.signature = sign(); p.ssecurity = auth.ssecurity; p._nonce = bytes.b64(nonce);
  const r = await http({
    method: 'POST', url: `https://${region === 'cn' ? '' : region + '.'}api.io.mi.com/app${api}`, body: query(p), timeout: 20000,
    headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'User-Agent': 'Android-7.1.1-1.0.0-ONEPLUS A3010-136-ABCDEFABCDEF APP/xiaomi.smarthome APPV/62830', 'x-xiaomi-protocal-flag-cli': 'PROTOCAL-HTTP2', 'MIOT-ENCRYPT-ALGORITHM': 'ENCRYPT-RC4', 'Accept-Encoding': 'identity',
      Cookie: `userId=${auth.userId}; yetAnotherServiceToken=${auth.token}; serviceToken=${auth.token}; locale=${lang === 'pl' ? 'pl_PL' : 'en_US'}; timezone=GMT+01:00; is_daylight=0; dst_offset=0; channel=MI_APP_STORE` }
  });
  let j;
  try { j = JSON.parse(r.body); } catch (e) { try { j = JSON.parse(bytes.text(crypto.rc4(key, bytes.fromB64(r.body.trim()), 1024))); } catch (x) { throw new Error(tr('Chmura Xiaomi odpowiedziała błędem ') + r.status); } }
  if (r.status === 401 || j.code === 2 || j.code === 3 || /auth err|invalid signature|SERVICETOKEN_EXPIRED/i.test(j.message || '')) {
    if (again) throw new Error(tr('Logowanie wygasło. Zaloguj się ponownie'));
    await renew();
    return cloud(region, path, data, true);
  }
  if (j.code) throw new Error(tr('Chmura Xiaomi: ') + (j.message || j.code));
  return j.result;
}
async function finish(j) { // wynik logowania → klucz dostępu do urządzeń
  const r = await http({ url: j.location, timeout: 20000 });
  if (r.status !== 200 || !r.cookies.serviceToken) throw new Error(tr('Xiaomi nie wydało klucza dostępu'));
  auth = { userId: j.userId, cUserId: j.cUserId, passToken: j.passToken, ssecurity: j.ssecurity, token: r.cookies.serviceToken };
  store.set('auth', auth);
}
let renewing = null;
const renew = () => renewing = renewing || (async () => {
  const r = await http({ url: ACCOUNT + '/pass/serviceLogin?sid=xiaomiio&_json=true', headers: { Cookie: `userId=${auth.userId}; passToken=${auth.passToken}` } });
  const j = unwrap(r.body);
  if (!j.ssecurity || !j.location) { auth = null; store.set('auth', null); throw new Error(tr('Logowanie wygasło. Zaloguj się ponownie')); }
  await finish(Object.assign({ userId: auth.userId, cUserId: auth.cUserId, passToken: auth.passToken }, j));
})().finally(() => { renewing = null; });

let roll = store.get('roll') || [];     // wszystko, co podaje konto: [{did, name, model, region, online}]
async function loadDevices() {
  const mine = auth; // po wylogowaniu wynik jest już niczyj
  const found = {};
  let error = null, answered = false;
  const played = [];
  const shaky = {};  // regiony, które nie podały spisów dodatkowych; zostają urządzenia znane tylko z nich
  const silent = {}; // regiony, które nie odpowiedziały na wszystko; ich urządzenia zostają z poprzedniego razu
  await Promise.all(REGIONS.map(async region => {
    const here = {}, rooms = []; // rooms: numery urządzeń przypisanych do pokoi
    const add = (d, side) => {
      if (!d || !d.did || /^group\./.test(d.did)) return;
      const did = here[d.did] = String(d.did), was = found[did];
      // To samo urządzenie bywa w kilku regionach, a odczyty podaje tylko jeden z nich.
      const where = [...new Set((was && was.where || []).concat(region))], prev = devices.find(x => x.did === did) || {};
      if (was && was.region !== region && (prev.region === was.region || was.online && d.isOnline === false)) { was.where = where; return; }
      found[did] = Object.assign(was || {}, { where, did, name: d.name, model: d.model, region, token: d.token, ip: d.localip || d.local_ip, mac: String(d.mac || '').toLowerCase().replace(/:/g, ''), online: d.isOnline !== false, urn: d.spec_type, side: !!side && !(was && !was.side) });
    };
    const part = async work => { try { await work(); } catch (e) { error = e; silent[region] = true; if (region === 'de' || region === 'cn') log(region + ':', e.message); } };
    // Lista bywa podzielona na strony.
    const pages = async (path, data, key, next, side) => {
      for (let n = 0, from = ''; n < 10; n++) {
        const r = await cloud(region, path, Object.assign({}, data, from ? { start_did: from } : {})) || {};
        (r[key] || []).forEach(x => add(x, side));
        if (!r.has_more || !r[next] || r[next] === from) return;
        from = r[next];
      }
    };
    const page = { limit: 200, get_split_device: true, support_smart_home: true };
    await part(async () => { ((await cloud(region, 'home/device_list', { getVirtualModel: false, getHuamiDevices: 1, get_split_device: false, support_smart_home: true })).list || []).forEach(x => add(x)); answered = true; });
    if (silent[region]) return; // region, który milczy, nie odpowie też na resztę
    await part(async () => {
      const r = await cloud(region, 'v2/homeroom/gethome', { fg: true, fetch_share: true, fetch_share_dev: true, limit: 300, app_ver: 7 });
      const homes = {}, home = (id, owner) => { if (id && !homes[id]) homes[id] = { id: String(id), owner: owner || +auth.userId }; };
      for (const h of (r.homelist || []).concat(r.share_home_list || [])) { home(h.id, h.uid); rooms.push(...h.dids || [], ...(h.roomlist || []).flatMap(x => x.dids || [])); }
      // Domy, które udostępnił ktoś z rodziny, bywają tylko w tym spisie.
      const shared = await cloud(region, 'v2/user/get_device_cnt', { fetch_own: true, fetch_share: true }).catch(() => { shaky[region] = true; return null; }), main = Object.assign({}, homes);
      for (const h of shared && shared.share && shared.share.share_family || []) home(h.home_id, h.home_owner);
      for (const h of Object.values(homes)) {
        await part(() => pages('v2/home/home_device_list', Object.assign({ home_owner: h.owner, home_id: +h.id }, page), 'device_info', 'max_did', !main[h.id]));
        // Sceny uruchamiane ręcznie, np. sprzątanie wybranego pokoju. Gdy konto ich nie poda, urządzenia działają dalej.
        const list = await cloud(region, 'appgateway/miot/appsceneservice/AppSceneService/GetSimpleSceneList', { app_version: 12, get_type: 2, home_id: h.id, owner_uid: h.owner }).catch(() => { played.push(...scenes.filter(x => x.region === region && x.home === h.id)); return null; });
        for (const x of list && list.manual_scene_info_list || []) if (x.scene_id && x.name) played.push({ id: String(x.scene_id), name: String(x.name), home: h.id, owner: h.owner, region });
      }
    });
    // Czujniki Bluetooth bywają tylko na tej liście. Gdy konto jej nie poda, zostaje to, co już jest.
    const all = Object.assign({ getVirtualModel: false, getHuamiDevices: 1 }, page);
    await pages('v2/home/device_list_page', all, 'list', 'next_start_did', true).catch(e => { shaky[region] = true; log(region + ':', e.message); });
    const lost = [...new Set(rooms.map(String))].filter(x => !here[x] && !/^group\./.test(x));
    for (let i = 0; i < lost.length; i += 150) await pages('v2/home/device_list_page', Object.assign({}, all, { dids: lost.slice(i, i + 150) }), 'list', 'next_start_did', true).catch(() => { shaky[region] = true; });
    for (const did of lost) if (!here[did]) found[did] = found[did] || { did, name: '', model: '', region, online: false, mac: '' };
  }));
  if (!answered) throw error || new Error(tr('Chmura Xiaomi nie odpowiada'));
  for (const d of devices) if ((silent[d.region] || shaky[d.region] && d.side) && !(found[d.did] && found[d.did].model)) found[d.did] = d;
  const plays = played.concat(scenes.filter(x => silent[x.region] && !played.some(y => y.id === x.id)));
  const out = Object.values(found);
  nomap = false;
  const taken = {}; // różne czujniki miewają na koncie ten sam adres, więc adres nie mówi, że to ten sam czujnik
  for (const d of out) if (d.model) {
    const old = devices.find(x => x.did === d.did) || {};
    const only = d.mac && out.filter(x => x.mac === d.mac).length === 1;
    let was = old.did ? eid(old) : only && !found[ids[d.mac]] && ids[d.mac] || d.did;
    if (taken[was] || was !== d.did && found[was]) was = d.did;
    taken[was] = true;
    d.id = was === d.did ? undefined : was;
    if (only) ids[d.mac] = was; else if (d.mac) delete ids[d.mac];
    if (d.id && !old.did) log(d.name + ': ' + tr('dodane w aplikacji od nowa'));
    d.key = old.key; d.air = old.air; d.map = await mapFor(d);
    if (isBlt(d) && (!d.key || !since(st(eid(d)).ble, 3600000))) try { d.key = (await cloud(d.region, 'v2/device/blt_get_beaconkey', { did: d.did, pdid: 1 })).beaconkey || d.key; } catch (e) { log(tr('klucz czujnika:'), e.message); }
  }
  if (!auth || mine && mine.userId !== auth.userId) return;
  const fresh = out.some(d => isBlt(d) && !devices.some(x => x.did === d.did));
  devices = out.filter(d => d.map && Object.keys(d.map.prop).length + Object.keys(d.map.more || {}).length);
  roll = out.map(({ did, name, model, region, online }) => ({ did, name, model, region, online })); store.set('roll', roll);
  scenes = plays; store.set('scenes', scenes);
  store.set('devices', devices); store.set('ids', ids);
  for (const k in tried) delete tried[k];
  listen(); if (fresh) eager(20);
}

// ---- miIO w sieci domowej ----
let sock = null, seq = Math.floor(now() / 1000) % 1000000;
const calls = {}; // id polecenia → odpowiedź
const HELLO = bytes.fromHex('21310020' + 'f'.repeat(56));
function onUDP(b, ip) {
  if (b.length < 32 || b[0] !== 0x21 || b[1] !== 0x31) return;
  const d = devices.find(x => x.ip === ip && x.token);
  if (!d) return;
  const l = local[d.did] = local[d.did] || {};
  if (b.length === 32) { l.id = b.slice(8, 12); l.ts = bytes.readU32(b, 12); l.at = now(); if (l.hello) l.hello(); return; }
  const token = bytes.fromHex(d.token), key = crypto.md5(token), iv = crypto.md5(bytes.concat(key, token));
  if (!bytes.equal(crypto.md5(bytes.concat(b.slice(0, 16), token, b.slice(32))), b.slice(16, 32))) return;
  try {
    const j = JSON.parse(bytes.text(crypto.cbcDecrypt(key, iv, b.slice(32))).replace(/\0+$/, ''));
    if (calls[j.id]) calls[j.id](j);
  } catch (e) { log('miIO:', e.message); }
}
const waitFor = (ms, arm) => new Promise((ok, no) => { const t = setTimeout(() => no(new Error(tr('brak odpowiedzi'))), ms); arm(x => { clearTimeout(t); ok(x); }); });
async function lan(d, method, params) {
  const l = local[d.did] = local[d.did] || {};
  if (!sock || !d.ip || !/^[0-9a-f]{32}$/i.test(d.token || '') || l.dead > now()) throw new Error(tr('niedostępne lokalnie'));
  try {
    if (!l.id || now() - l.at > 60000) await waitFor(1500, ok => { l.hello = ok; sock.send(HELLO, d.ip, 54321); });
    const token = bytes.fromHex(d.token), key = crypto.md5(token), iv = crypto.md5(bytes.concat(key, token));
    for (let n = 0; ; n++) {
      const id = seq = seq % 9999999 + 1;
      const body = crypto.cbcEncrypt(key, iv, JSON.stringify({ id, method, params }) + '\0'), len = body.length + 32;
      const head = bytes.concat([0x21, 0x31, len >> 8, len & 255, 0, 0, 0, 0], l.id, bytes.u32(l.ts + Math.floor((now() - l.at) / 1000) + 1));
      try {
        const j = await waitFor(1500, ok => { calls[id] = ok; sock.send(bytes.concat(head, crypto.md5(bytes.concat(head, token, body)), body), d.ip, 54321); });
        l.fails = 0;
        if (j.error) throw Object.assign(new Error(tr('Urządzenie odmówiło: ') + (j.error.message || j.error.code)), { said: true });
        return j.result;
      } catch (e) { if (e.said || n) throw e; } finally { delete calls[id]; }
    }
  } catch (e) {
    if (!e.said && (l.fails = (l.fails || 0) + 1) >= 2) { l.dead = now() + 600000; l.fails = 0; l.id = null; }
    throw e;
  }
}

// ---- pozostałe odczyty i ustawienia z opisu modelu ----

const NAMES = {
  'battery-level': tr('Bateria'), 'charging-state': tr('Ładowanie'), 'motion-state': tr('Ruch'), 'contact-state': tr('Otwarcie'), 'submersion-state': tr('Zalanie'), 'occupancy-status': tr('Obecność'), illumination: tr('Oświetlenie'), 'no-one-duration': tr('Czas bez ruchu'), temperature: tr('Temperatura'), 'relative-humidity': tr('Wilgotność'), 'atmospheric-pressure': tr('Ciśnienie'),
  'pm2.5-density': tr('Pył PM2,5'), 'pm10-density': tr('Pył PM10'), 'co2-density': tr('Dwutlenek węgla'), 'tvoc-density': tr('Lotne związki'), 'hcho-density': tr('Formaldehyd'), 'air-quality': tr('Jakość powietrza'),
  'electric-power': tr('Pobór mocy'), 'power-consumption': tr('Zużycie energii'), voltage: tr('Napięcie'), 'electric-current': tr('Natężenie'), 'surge-power': tr('Pobór mocy'),
  status: tr('Stan pracy'), fault: tr('Usterka'), mode: tr('Tryb'), 'fan-level': tr('Nawiew'), 'suction-level': tr('Siła ssania'), 'speed-level': tr('Prędkość'), 'target-temperature': tr('Ustawiona temperatura'), 'target-humidity': tr('Ustawiona wilgotność'), 'water-level': tr('Poziom wody'), 'sweep-type': tr('Rodzaj sprzątania'), 'sweep-mop-type': tr('Rodzaj sprzątania'), 'mop-status': tr('Mop'), 'cleaning-area': tr('Sprzątnięta powierzchnia'), 'cleaning-time': tr('Czas sprzątania'), 'clean-area': tr('Sprzątnięta powierzchnia'), 'clean-time': tr('Czas sprzątania'), 'total-clean-area': tr('Powierzchnia łącznie'), 'total-clean-time': tr('Czas łącznie'), 'total-clean-count': tr('Liczba sprzątań'),
  'filter-life-level': tr('Filtr'), 'filter-left-time': tr('Filtr wystarczy na'), 'filter-used-time': tr('Filtr pracuje już'), 'brush-life-level': tr('Szczotka'), 'brush-left-time': tr('Szczotka wystarczy na'), 'mop-life-level': tr('Mop'),
  volume: tr('Głośność'), mute: tr('Wyciszenie'), alarm: tr('Dźwięk'), anion: tr('Jonizator'), uv: tr('Lampa UV'), heater: tr('Grzanie'), eco: tr('Tryb Eco'), 'sleep-mode': tr('Tryb nocny'), 'horizontal-swing': tr('Ruch na boki'), 'vertical-swing': tr('Ruch góra–dół'), 'horizontal-angle': tr('Kąt ruchu'), 'physical-controls-locked': tr('Blokada przed dziećmi'), 'current-physical-control-lock': tr('Blokada przed dziećmi'), 'countdown-time': tr('Wyłącznik czasowy'), 'off-delay-time': tr('Wyłącznik czasowy'), 'delay-time': tr('Wyłącznik czasowy'), 'color-temperature': tr('Barwa bieli'), color: tr('Kolor'), brightness: tr('Jasność'),
  'night-shot': tr('Widzenie w nocy'), 'recording-mode': tr('Tryb nagrywania'), 'time-watermark': tr('Data na obrazie'), 'image-rollover': tr('Obrót obrazu'), 'wdr-mode': tr('Szeroki zakres światła'), 'glimmer-full-color': tr('Kolor przy słabym świetle'), 'motion-tracking': tr('Śledzenie ruchu'), 'detection-sensitivity': tr('Czułość na ruch'), 'alarm-interval': tr('Przerwa między powiadomieniami'), 'default-power-on-state': tr('Stan po zaniku prądu')
};
const PLACES = { 'indicator-light': tr('Kontrolka'), screen: tr('Ekran'), 'ambient-light': tr('Podświetlenie'), light: tr('Światło'), 'night-light': tr('Lampka nocna'), alarm: tr('Dźwięk'), anion: tr('Jonizator'), 'physical-controls-locked': tr('Blokada przed dziećmi'), 'physical-control-locked': tr('Blokada przed dziećmi'), 'no-disturb': tr('Nie przeszkadzać'), switch: tr('Włącznik'), usb: 'USB' }; // czego dotyczy zwykłe „włączone”
const WORDS = {
  off: tr('Wyłączone'), on: tr('Włączone'), auto: tr('Automatycznie'), none: tr('Brak'), low: tr('Niski'), middle: tr('Średni'), medium: tr('Średni'), high: tr('Wysoki'), hight: tr('Wysoki'), silent: tr('Cichy'), quiet: tr('Cichy'), basic: tr('Zwykły'), standard: tr('Zwykły'), normal: tr('Zwykły'), strong: tr('Mocny'), turbo: 'Turbo', max: tr('Mocny'), sleep: tr('Noc'), favorite: tr('Ulubiony'), manual: tr('Ręcznie'), idle: tr('Czeka'), paused: tr('Pauza'), heat: tr('Grzanie'), cool: tr('Chłodzenie'), dry: tr('Osuszanie'), fan: tr('Nawiew'),
  charging: tr('Ładuje się'), 'not charging': tr('Nie ładuje się'), 'not chargeable': tr('Nie ładuje się'), 'continue record': tr('Cały czas'), 'dynamic record': tr('Gdy coś się dzieje'), 'stop record': tr('Bez nagrywania'), sweep: tr('Odkurzanie'), mop: tr('Mopowanie'), 'sweep and mop': tr('Odkurzanie i mopowanie'), 'sweep mop': tr('Odkurzanie i mopowanie'), 'no faults': tr('Brak'), 'no fault': tr('Brak'), excellent: tr('Bardzo dobra'), good: tr('Dobra'), moderate: tr('Średnia'), poor: tr('Zła'), 'has one': tr('Ktoś jest'), 'no one': tr('Nikogo nie ma'), default: tr('Jak przedtem'), memory: tr('Jak przedtem')
};
const YES = { 'motion-state': [tr('Ruch'), tr('Bez ruchu')], 'contact-state': [tr('Zamknięte'), tr('Otwarte')], 'submersion-state': [tr('Zalanie!'), tr('Sucho')] };
const LOOKS = [[/temperature$/, 'thermometer'], [/humid|water|submersion|mop/, 'drop'], [/motion|occup|no-one|record|detect|alarm-int/, 'shield'], [/contact/, 'gate'], [/time|delay/, 'timer'], [/lock/, 'lock'], [/volume|mute|alarm/, 'volume'], [/density|air-q|filter|anion/, 'leaf'], [/fan|swing|angle|suction|speed/, 'fan'], [/light|bright|color|night-shot/, 'lamp'], [/image|water?mark|wdr/, 'camera'], [/fault/, 'alert'], [/batter|power|volt|current|charg/, 'power']];
const FIRST = ['contact-state', 'motion-state', 'occupancy-status', 'submersion-state', 'pm2.5-density', 'co2-density', 'illumination', 'electric-power', 'status', 'mode'];
const RANK = Object.keys(NAMES);
const tidy = s => String(s).replace(/[-_]/g, ' ').trim().replace(/^./, x => x.toUpperCase());
const soft = s => /^.[a-ząćęłńóśźż]/.test(s) ? s[0].toLowerCase() + s.slice(1) : s;
function called(x) { // nazwa odczytu; x to wpis z opisu modelu
  if (x.n === 'on') return PLACES[x.s] || tidy(x.sd || x.s);
  const brush = /brush/.test(x.n + x.s) && /side|edge/i.test(x.sd || '') ? tr(' boczna') : '';
  if (x.n === 'brush-life-level' && brush) return tr('Szczotka boczna');
  const s = NAMES[x.n] || tidy(x.d || x.n), where = ['brightness', 'mode', 'color'].includes(x.n) && PLACES[x.s];
  return (where && x.s !== 'light' ? where + ': ' + soft(s) : s) + (x.n === 'brush-left-time' && brush ? brush : '');
}
// Z opisu modelu bierze wszystko, co ma wartość do pokazania; czego moduł używa osobno, tego nie powtarza.
function readMore(services, m) {
  const used = Object.entries(m.prop).filter(([k]) => !['fan', 'led'].includes(k)).map(([, p]) => p.join('_')), names = {}, out = {};
  for (const s of services) {
    const sn = s.type.split(':')[3];
    if (sn === 'device-information') continue;
    for (const p of s.properties || []) {
      const raw = p.type.split(':')[3], told = String(p.description || '').toLowerCase().replace(/[^a-z0-9.]+/g, '-'), n = !NAMES[raw] && NAMES[told] ? told : raw, key = s.iid + '_' + p.iid, f = p.format, own = p.type.startsWith('urn:miot-spec-v2:'), list = p['value-list'];
      if (!(p.access || []).includes('read') || used.includes(key) || !/^(bool|u?int\d+|float)$/.test(f)) continue;
      const w = p.access.includes('write') ? 1 : 0;
      // Producenci dopisują też właściwości techniczne; z ich własnych zostają te, które da się nazwać albo zmierzyć.
      if (!own && !NAMES[n] && !(list && w) && !/life|left|level|area|count|volume|percent/.test(n) && p.unit !== 'percentage') continue;
      if (f !== 'bool' && !list && !p['value-range'] && !p.unit) continue;
      const x = { p: [s.iid, p.iid], s: sn, n, t: f === 'bool' ? 'B' : list ? 'E' : 'I' };
      if (w) x.w = 1;
      if (p.unit && p.unit !== 'none') x.u = p.unit;
      if (list) x.l = list.map(v => [v.value, v.description]);
      if (p['value-range']) x.r = p['value-range'];
      if (s.description) x.sd = s.description.slice(0, 40);
      if (!NAMES[n] && p.description) x.d = p.description.slice(0, 40);
      const label = called(x);
      names[label] = (names[label] || 0) + 1;
      if (names[label] > 1) x.no = names[label];
      out[key] = x;
      if (Object.keys(out).length >= 50) return out;
    }
  }
  return out;
}
const UNITS = { percentage: '%', celsius: '°', minutes: 'min', minute: 'min', hours: 'h', hour: 'h', seconds: 's', second: 's', days: 'dni', day: 'dni', watt: 'W', kelvin: 'K', lux: 'lx', arcdegrees: '°', 'μg/m3': 'µg/m³', 'ug/m3': 'µg/m³', 'm3': 'm³', square_meter: 'm²', 'square meter': 'm²' };
const unitOf = x => x.u === undefined ? '' : x.u === 'days' || x.u === 'day' ? tr('dni') : UNITS[x.u] || x.u;
const unit = (n, u) => u === '' || u === '°' || u === '%' ? n + u : n + ' ' + u;
const hue = rgb => { const r = rgb >> 16 & 255, g = rgb >> 8 & 255, b = rgb & 255, hi = Math.max(r, g, b), d = hi - Math.min(r, g, b); return !d ? 0 : Math.round(60 * (hi === r ? (g - b) / d + 6 : hi === g ? (b - r) / d + 2 : (r - g) / d + 4)) % 360; };
const rgb = h => [5, 3, 1].reduce((sum, n) => { const k = (n + h / 60) % 6; return sum * 256 + Math.round(255 * (1 - Math.max(0, Math.min(k, 4 - k, 1)))); }, 0);
const moreKey = ent => (/\.x(\d+_\d+)$/.exec(ent) || [])[1];
// Jeden odczyt albo ustawienie; whole mówi, że to samo urządzenie, a nie jego część.
function extra(d, key, x, parent, whole) {
  const v = (st(eid(d)).x || {})[key], name = called(x) + (x.no ? ' ' + x.no : '');
  if (v === undefined || v === null) return null;
  const e = { kind: 'value', state: 'info', detail: x.w ? tr('ustawienie') : tr('odczyt'), icon: (LOOKS.find(l => l[0].test(x.n === 'on' ? x.s : x.n)) || [0, parent.icon])[1] };
  if (!whole) Object.assign(e, { name: d.name + ': ' + soft(name), part: name, label: name, of: parent.id });
  const say = s => { e.status = s; if (!whole) { if (s.length < 6) e.big = s; else e.label = s; } };
  if (x.t === 'B') {
    const yes = YES[x.n], on = x.n === 'contact-state' ? !v : !!v;
    e.state = on ? 'on' : 'off';
    if (x.w) Object.assign(e, { kind: 'switch', status: v ? tr('Włączone') : tr('Wyłączone'), actions: TG });
    else say(yes ? yes[v ? 0 : 1] : v ? tr('Tak') : tr('Nie'));
  } else if (x.t === 'E') {
    const say1 = l => WORDS[String(l).toLowerCase().replace(/[-_]/g, ' ')] || tidy(l), cur = x.l.find(l => l[0] === v);
    say(cur ? say1(cur[1]) : String(v));
    if (x.w && x.l.length > 1) Object.assign(e, { kind: 'choice', actions: [{ id: 'next', label: tr('Następny') }].concat(x.l.map(l => ({ id: '=' + l[0], label: say1(l[1]), on: l[0] === v }))) });
  } else if (x.n === 'color') {
    const h = hue(v);
    Object.assign(e, { big: h + '°', status: h + '°' }, x.w ? { kind: 'number', levels: [{ id: 'set', label: name, value: h, min: 0, max: 360, unit: '°', step: 15 }] } : {});
  } else {
    const u = unitOf(x), n = typeof v === 'number' ? v : +v || 0;
    e.big = e.status = unit(num(Math.round(n * 10) / 10), u);
    if (x.w && x.r && x.r[1] > x.r[0]) {
      const [min, max, step] = x.r, d = step || 1;
      Object.assign(e, { kind: 'number', levels: [{ id: 'set', label: name, value: n, min, max, unit: u || ' ', step: d * Math.max(1, Math.round((max - min) / 100 / d)) }] });
    }
  }
  return e;
}
const mainOf = more => FIRST.map(n => Object.keys(more).find(k => more[k].n === n)).find(Boolean) || order(more)[0];
const order = m => { const r = k => { const i = RANK.indexOf(m[k].n); return (m[k].w ? 1000 : 0) + (i < 0 ? 900 : i); }; return Object.keys(m).sort((a, b) => r(a) - r(b)); };

// ---- odczyt i polecenia ----
const eid = d => d.id || d.did; // tak urządzenie nazywa się na klawiszach
const st = did => state[did] = state[did] || { v: {}, at: {}, hold: {}, seen: 0, ble: 0, born: time.mono() };
const good = r => r && (r.code === 0 || r.code === undefined) && r.value !== undefined;
function take(d, list, via) {
  const s = st(eid(d)), names = Object.keys(d.map.prop);
  let any = false;
  for (const r of list || []) {
    const key = r.siid + '_' + r.piid, x = s.x = s.x || {};
    if (d.map.more && d.map.more[key] && good(r)) { if (!(s.hold[key] > now())) x[key] = r.value; any = any || lean(d); }
    const n = names.find(k => d.map.prop[k][0] === r.siid && d.map.prop[k][1] === r.piid);
    if (n === 'temperature') s.code = good(r) ? 0 : r.code;
    if (!n || !good(r)) continue;
    any = true;
    if (!(s.hold[n] > now()) && !(since(s.ble, 1800000) && (n === 'temperature' || n === 'humidity'))) { s.v[n] = r.value; s.at[n] = now(); }
  }
  if (any) { s.seen = now(); s.via = via; }
  return any;
}
// Urządzenie, którego główny odczyt wynika tylko z opisu modelu; baterię może mieć osobno.
const lean = d => !['on', 'motion', 'temperature', 'humidity'].some(k => d.map.prop[k]) && !isVac(d);
const ask = (d, p) => ({ did: d.did, siid: p[0], piid: p[1] });
const reads = d => Object.values(d.map.prop).map(p => ask(d, p)).concat(lean(d) ? extras(d, mainOf(d.map.more || {})).slice(0, 8) : []);
const extras = (d, first) => order(d.map.more || {}).sort((a, b) => (b === first) - (a === first)).map(k => ask(d, d.map.more[k].p));
// Reszta odczytów zmienia się rzadko, więc panel pyta o nie co kilka minut i po małym kawałku.
async function deep(which) {
  const far = [];
  await Promise.all(devices.filter(which).map(async d => {
    const all = extras(d);
    try { for (let i = 0; i < all.length; i += 12) take(d, await lan(d, 'get_properties', all.slice(i, i + 12)), 'lan'); } catch (e) { if (all.length) far.push(d); }
  }));
  if (auth) await Promise.all([...new Set(far.map(d => d.region))].map(async region => {
    const some = far.filter(d => d.region === region), all = some.flatMap(extras);
    try {
      for (let i = 0; i < all.length; i += 60) {
        const got = await cloud(region, 'miotspec/prop/get', { params: all.slice(i, i + 60) });
        for (const d of some) take(d, (got || []).filter(x => String(x.did) === d.did), 'cloud');
      }
    } catch (e) { log(tr('odczyty Xiaomi:'), e.message || e); }
  }));
  publish();
}
async function setMore(d, key, value) {
  const [siid, piid] = d.map.more[key].p, p = [{ did: d.did, siid, piid, value }];
  await either(d, 'set_properties', 'prop/set', p, p);
  const s = st(eid(d)); (s.x = s.x || {})[key] = value; s.hold[key] = now() + 6000; publish();
}
async function play(x) {
  await cloud(x.region, 'appgateway/miot/appsceneservice/AppSceneService/NewRunScene', { scene_id: x.id, scene_type: 2, phone_id: 'null', home_id: x.home, owner_uid: x.owner });
}
const isVac = d => !!(d.map.act.start || d.map.prop.status);
async function poll(which) {
  const rest = [];
  await Promise.all(devices.filter(which).map(async d => {
    try { if (!take(d, await lan(d, 'get_properties', reads(d)), 'lan')) rest.push(d); } catch (e) { rest.push(d); }
  }));
  if (!auth) return publish();
  if (!rest.length && devices.some(which)) failed = '';
  // Regiony idą równolegle, żeby milczący nie wstrzymywał pozostałych.
  const errors = [], regions = [...new Set(rest.map(d => d.region))];
  await Promise.all(regions.map(async region => {
    const some = rest.filter(d => d.region === region), all = some.flatMap(reads), said = {}; // said: czy region podał choć jeden odczyt
    try {
      for (let i = 0; i < all.length; i += 60) {
        const got = await cloud(region, 'miotspec/prop/get', { params: all.slice(i, i + 60) });
        for (const d of some) {
          const part = (got || []).filter(x => String(x.did) === d.did);
          if (part.length) said[d.did] = take(d, part, 'cloud') || !!said[d.did];
        }
      }
      for (const d of some) if (said[d.did] === false && (d.where || []).length > 1) d.region = d.where[(d.where.indexOf(region) + 1) % d.where.length];
    } catch (e) { errors.push(String(e.message || e)); }
  }));
  if (regions.length) failed = errors.length === regions.length ? errors[0] : ''; // jeden milczący region to jeszcze nie awaria
  publish();
  const mute = () => rest.filter(d => isBlt(d) && sensor(d) && !since(st(eid(d)).at.temperature || 0, 600000)); // część czujników za bramką na zwykłe pytanie nie odpowiada
  if (!auth || !mute().length) return;
  await insist(mute());
  await Promise.all(mute().map(async d => { if (await gateway(d)) st(eid(d)).told = true; }));
  publish();
}
// Na zwykłe pytanie chmura odpowiada tylko z pamięci. Przy źródle 1 pyta w razie potrzeby bramkę.
async function insist(list) {
  const t = time.mono();
  list = list.filter(d => { const s = st(eid(d)), next = s.next = s.next || {}; return !(next.cloud > t) && !since(s.ble, 1800000) && (next.cloud = t + 300000); });
  await Promise.all([...new Set(list.map(d => d.region))].map(async region => {
    const some = list.filter(d => d.region === region);
    let got;
    const all = some.flatMap(reads);
    try { got = (await Promise.all(Array.from({ length: Math.ceil(all.length / 60) }, (_, i) => cloud(region, 'miotspec/prop/get', { datasource: 1, params: all.slice(i * 60, i * 60 + 60) })))).flatMap(x => x || []); } catch (e) { return; } // zostaje historia
    for (const d of some) {
      const s = st(eid(d)), mine = got.filter(x => String(x.did) === d.did), [siid, piid] = d.map.prop.temperature;
      const x = mine.find(r => r.siid === siid && r.piid === piid && good(r));
      if (!x) continue;
      const when = r => r.updateTime > 0 ? Math.min(r.updateTime * 1000, now()) : now(), at = when(x);
      s.last = Math.max(s.last || 0, at);
      if (!since(at, QUIET) || at <= (s.at.temperature || 0) || since(s.ble, 1800000)) continue;
      take(d, mine, 'hub');
      s.seen = at;
      for (const n in d.map.prop) { const r = mine.find(r => r.siid === d.map.prop[n][0] && r.piid === d.map.prop[n][1] && good(r)); if (r) s.at[n] = when(r); }
    }
  }));
}
async function either(d, method, path, one, params) { // jedno polecenie dwiema drogami
  let r, said = null;
  try { r = await lan(d, method, one); } catch (e) { said = e.said ? e : null; }
  if (r === undefined) { if (said && !auth) throw said; r = await cloud(d.region, 'miotspec/' + path, { params }); }
  const x = Array.isArray(r) ? r[0] : r;
  if (x && x.code < 0) throw new Error(x.code === -704042011 || x.code === -9999 ? tr('Urządzenie jest niedostępne') : tr('Urządzenie odmówiło, błąd ') + x.code);
}
async function set(d, name, value) {
  const [siid, piid] = d.map.prop[name], p = [{ did: d.did, siid, piid, value }];
  await either(d, 'set_properties', 'prop/set', p, p);
  const s = st(eid(d)); s.v[name] = value; s.hold[name] = now() + 6000; publish();
}
async function act(d, name) {
  const a = d.map.act[name];
  if (!a) throw new Error(tr('To urządzenie tego nie potrafi'));
  const p = { did: d.did, siid: a[0], aiid: a[1], in: [] };
  await either(d, 'action', 'action', p, p);
}

// ---- czujniki za bramką Bluetooth, np. w kamerze ----
// Chmura trzyma ich odczyty tak, jak nadał je czujnik: pod dziesiętnym numerem rodzaju i szesnastkowo, np. 4100 → ["d100"].
// Nowsze modele zapisują je pod numerami z opisu modelu. Który sposób działa, okazuje się za pierwszym razem.
const QUIET = 10800000; // czujnik odzywa się rzadziej, gdy temperatura stoi w miejscu
const isBlt = d => /^blt\./.test(d.did);
const KINDS = { temperature: [0x1004, 0x100D, 0x4C01, 0x4801], humidity: [0x1006, 0x100D, 0x4C02, 0x4C08, 0x4802, 0x4808], battery: [0x100A, 0x4C03, 0x4803] };
async function history(d, name, key) { // najnowszy zapis spod key: {at, v}
  const sec = Math.floor(now() / 1000);
  const list = await cloud(d.region, 'user/get_user_device_data', { did: d.did, key: String(key), type: 'prop', time_start: sec - 7 * 86400, time_end: sec + 60, limit: 5 });
  let best = null;
  for (const x of Array.isArray(list) ? list : []) {
    const at = Math.min(+x.time * 1000, now()); // zegar panelu bywa trochę spóźniony
    if (!(at > 0) || best && best.at >= at) continue;
    const text = String(x.value);
    let v;
    if (typeof key === 'number') { const hex = /^\W*((?:[0-9a-f]{2})+)\W*$/i.exec(text); if (hex) v = decode(key, bytes.fromHex(hex[1]))[name]; }
    else { const n = /^\W*?(-?\d+(?:\.\d+)?)\W*$/.exec(text); if (n) v = +n[1]; }
    if (Number.isFinite(v)) best = { at, v };
  }
  return best;
}
async function gateway(d) {
  const s = st(eid(d)), keys = s.keys = s.keys || {}, next = s.next = s.next || {}, t = time.mono();
  if (s.asking) return;
  s.asking = true;
  try {
    for (const name of ['temperature', 'humidity', 'battery']) {
      const p = d.map.prop[name], slow = name === 'battery';
      if (!p || next[name] > t) continue;
      const fresh = x => x && (slow || since(x.at, QUIET));
      let got = null, error = '';
      for (const key of keys[name] ? [keys[name]] : KINDS[name].concat(p.join('.'))) {
        let x = null;
        try { x = await history(d, name, key); } catch (e) { error = String(e.message || e); if (!auth) return; if (time.mono() > t + 30000) break; }
        if (x && !(got && got.at >= x.at)) { got = x; keys[name] = key; }
        if (fresh(got)) break;
      }
      if (!fresh(got) && !error) delete keys[name]; // następnym razem sprawdzi wszystkie
      // Bateria zmienia się powoli, a gdy bramka nie ma nic nowego, nie warto pytać co dwie minuty.
      next[name] = t + (fresh(got) ? slow ? 3600000 : 0 : error ? 300000 : 600000);
      if (!slow) { s.hub = fresh(got) ? '' : error; if (got) s.last = Math.max(s.last || 0, got.at); }
      if (!fresh(got)) continue;
      if (!slow && (got.at > s.seen || !since(s.seen, 5400000))) { s.seen = since(s.seen, QUIET) ? Math.max(s.seen, got.at) : got.at; s.via = 'hub'; }
      if (since(s.at[name] || 0, now()) && s.at[name] >= got.at) continue; // jest już nowszy, np. z Bluetooth
      s.v[name] = got.v; s.at[name] = got.at;
    }
  } finally { s.asking = false; }
  return true;
}

// ---- czujniki przez Bluetooth (MiBeacon) ----
// rodzaj odczytu i jego bajty → {nazwa: wartość}
function decode(id, x) {
  if (!(x.length >= SIZES[id])) return {};
  const u = x[0] | x[1] << 8, f32 = () => new DataView(Uint8Array.from(x).buffer).getFloat32(0, true);
  switch (id) {
    case 0x1004: return { temperature: (u << 16 >> 16) / 10 };
    case 0x1006: return { humidity: u / 10 };
    case 0x100D: return { temperature: (u << 16 >> 16) / 10, humidity: (x[2] | x[3] << 8) / 10 };
    case 0x4801: case 0x4C01: return { temperature: f32() }; // nowsze czujniki
    case 0x4808: case 0x4C08: return { humidity: f32() };
    case 0x4802: case 0x4C02: return { humidity: x[0] };
  }
  return { battery: x[0] };
}
const SIZES = { 0x1004: 2, 0x1006: 2, 0x100A: 1, 0x100D: 4, 0x4801: 4, 0x4802: 1, 0x4803: 1, 0x4808: 4, 0x4C01: 4, 0x4C02: 1, 0x4C03: 1, 0x4C08: 4 }; // rodzaj odczytu → najmniej bajtów
function newKey(d) { // czujnik słychać, ale klucz nie pasuje, bo dodano go w aplikacji od nowa
  const s = st(eid(d));
  if (!auth || s.asked > now() - (d.key ? 600000 : 3600000)) return;
  s.asked = now();
  if (d.key) log(d.name + ': ' + tr('klucz czujnika się zmienił, pobieram nowy'));
  cloud(d.region, 'v2/device/blt_get_beaconkey', { did: d.did, pdid: 1 }).then(r => {
    if (!r.beaconkey || r.beaconkey === d.key) return d.key && refresh(); // może mieć też nowy numer
    d.key = r.beaconkey; store.set('devices', devices);
  }).catch(e => { log(tr('klucz czujnika:'), e.message); if (d.key) refresh(); });
}
const near = {}; // mac → kiedy słychać go było przez Bluetooth; mówi, czy odbiornik w ogóle działa
// Adres z konta bywa nieprawdziwy, ale odczyt zaszyfrowany kluczem czujnika może pochodzić tylko od niego.
const open1 = (d, mac, b, i) => { const n = b.length; return crypto.ccmDecrypt(bytes.fromHex(d.key), bytes.concat(bytes.fromHex(mac).reverse(), b.slice(2, 5), b.slice(n - 7, n - 4)), bytes.concat(b.slice(i, n - 7), b.slice(n - 4)), bytes.from([0x11]), 4); };
const start = b => 5 + (b[0] & 0x10 ? 6 : 0) + (b[0] & 0x20 ? b[5 + (b[0] & 0x10 ? 6 : 0)] & 0x20 ? 3 : 1 : 0);
const tried = {}; // mac → kiedy znów warto sprawdzić, czyj to czujnik
function stranger(mac, b, ds) {
  const t = time.mono(), i = start(b);
  if (!(b[0] & 0x40) || !(b[0] & 8) || b.length < i + 8 || tried[mac] > t || ds.some(d => alive(d, st(eid(d))))) return null;
  const d = devices.find(x => isBlt(x) && x.key && sensor(x) && !ds.includes(x) && !alive(x, st(eid(x))) && (() => { try { open1(x, mac, b, i); return true; } catch (e) { return false; } })());
  if (!d) { if (Object.keys(tried).length > 200) for (const k in tried) delete tried[k]; tried[mac] = t + 20000; return null; }
  d.air = mac; store.set('devices', devices); log(d.name + ': ' + tr('czujnik nadaje z innego adresu, niż podaje konto'));
  return d;
}
function onBeacon(mac, b, rssi) {
  if (b.length < 5) return;
  if (!near[mac] && Object.keys(near).length >= 200) for (const k in near) if (near[k] < time.mono() - 900000) delete near[k];
  if (near[mac] || Object.keys(near).length < 200) near[mac] = time.mono();
  let ds = devices.filter(x => (x.air || x.mac) === mac && isBlt(x));
  const owner = stranger(mac, b, ds);
  if (owner) ds = [owner];
  if (!ds.length) return;
  const hear = d => { const s = st(eid(d)); s.rssi = rssi; if (!(s.heard > time.mono() - 30000)) { s.heard = time.mono(); if (!alive(d, s)) publish(); } };
  if (ds.length === 1) hear(ds[0]); // przy wspólnym adresie dopiero klucz powie, który to
  const fc = b[0] | b[1] << 8, macIn = fc & 0x10;
  let i = 5 + (macIn ? 6 : 0);
  if (!(fc & 0x40)) return; // bez danych
  if (!(fc & 8) && ds.length > 1) return; // nie wiadomo, którego z nich to odczyt
  if (fc & 0x20) i += b[i] & 0x20 ? 3 : 1;
  let d = ds[0], p = b.slice(i);
  if (fc & 8) {
    if (b.length < i + 8) return;
    d = ds.find(x => {
      if (x.key) try { p = open1(x, mac, b, i); return true; } catch (e) { /* nie ten */ }
    });
    if (!d) { for (const x of ds) { if (ds.length === 1) st(eid(x)).locked = true; newKey(x); } return; }
  }
  const s = st(eid(d));
  hear(d); s.locked = false;
  for (let k = 0; k + 3 <= p.length; k += 3 + p[k + 2]) {
    const id = p[k] | p[k + 1] << 8, x = p.slice(k + 3, k + 3 + p[k + 2]);
    if (x.length < (SIZES[id] || p[k + 2])) break;
    if (SIZES[id]) { const v = decode(id, x); Object.assign(s.v, v); for (const n in v) s.at[n] = now(); }
    if (SIZES[id]) { s.seen = s.ble = now(); s.via = 'ble'; }
  }
  publish();
}

// Bluetooth włącza się dopiero, gdy na koncie jest czujnik.
let ears = null;
const quiet = () => devices.some(d => sensor(d) && !alive(d, st(eid(d))));
const eager = min => { if (ears && ble.eager) ble.eager(min); }; // starszy system tego nie umie
function listen() {
  if (ears || settings.ble === false || !devices.some(d => isBlt(d))) return;
  ears = ble.listen(0xFE95, onBeacon); eager(20);
}
const ago = t => { const m = Math.max(1, Math.round((now() - t) / 60000)); return m < 120 ? tr`${m} min temu` : m < 2880 ? tr`${Math.round(m / 60)} godz. temu` : tr`${Math.round(m / 1440)} dni temu`; };
// Konto potrafi latami trzymać wpis czujnika, do którego nie ma już dostępu, na przykład w regionie używanym dawniej.
const gone = d => isBlt(d) && st(eid(d)).code === -704010000 && !alive(d, st(eid(d)));
function current(d) { // działający czujnik o podobnej nazwie: „Teo” przy „Czujnik Teo”
  const words = x => String(x.name).toLowerCase().split(/[\s:,.-]+/).filter(Boolean), mine = words(d);
  return devices.find(x => { const w = words(x); return x !== d && sensor(x) && !gone(x) && w.length && (w.every(y => mine.includes(y)) || mine.every(y => w.includes(y))); });
}
function silence(d, s) { // dlaczego nie ma odczytu
  if (isBlt(d) && ears && s.heard > time.mono() - 900000) return s.locked ? tr('Słychać czujnik, ale klucz od Xiaomi nie pasuje') : tr`Słychać czujnik, czekam na odczyt. Sygnał ${s.rssi} dBm`;
  if (gone(d)) { const x = current(d); return (x ? tr`Nieaktualny wpis. Działający czujnik na koncie to „${x.name}”, wybierz go dla klawisza` : tr('Nieaktualny wpis. Konto Xiaomi nie ma już dostępu do tego czujnika')) + tr` (region ${d.region})`; }
  if (isBlt(d) && s.last) return tr`Ostatni odczyt przez bramkę Xiaomi był ${ago(s.last)}. Sprawdź baterię czujnika i bramkę`;
  if (isBlt(d) && s.hub) return tr`Chmura Xiaomi nie podaje odczytów czujnika: ${s.hub}`;
  if (isBlt(d) && s.told) { // szczegóły w nawiasie są po to, żeby ze zrzutu ekranu było wiadomo, co się dzieje
    const n = Object.values(near).filter(t => t > time.mono() - 900000).length;
    return tr`Konto Xiaomi nie ma odczytu tego czujnika (kod ${s.code || 0}, ${d.online ? 'online' : 'offline'}, region ${d.region}). Czujniki Xiaomi w zasięgu Bluetooth: ${ears ? n : 0}` + ((twin => twin ? tr`. Konto podaje dla niego ten sam adres co dla: ${twin.name}` : '')(d.mac && devices.find(x => x !== d && x.mac === d.mac))) + (ears && s.born > time.mono() - 1800000 ? tr('. Nasłuchuję dalej') : '');
  }
  if (!isBlt(d) || !ears) return tr('Nie słychać czujnika ani przez Bluetooth, ani przez bramkę Xiaomi');
  return s.born > time.mono() - 1800000 ? tr('Nasłuchuję czujnika. Pierwszy odczyt może przyjść po kilkunastu minutach') : tr('Nie słychać czujnika ani przez Bluetooth, ani przez bramkę Xiaomi');
}
function remember() {
  const out = {};
  for (const d of devices) { const s = st(eid(d)); if (sensor(d) && s.seen) out[eid(d)] = { v: s.v, at: s.at, seen: s.seen, ble: s.ble, via: s.via }; }
  if (Object.keys(out).some(k => Math.abs(out[k].seen - ((last[k] || {}).seen || 0)) > 1200000)) { last = JSON.parse(JSON.stringify(out)); store.set('last', last); }
}

// ---- co widać na panelu ----
const FAULTS = { 501: tr('zablokowane koła'), 502: tr('słaba bateria'), 503: tr('brak pojemnika na kurz'), 508: tr('nierówna podłoga'), 509: tr('czujnik krawędzi'), 510: tr('czujnik zderzenia'), 511: tr('nie wrócił do stacji'), 512: tr('nie wrócił do stacji'), 513: tr('nie może przejechać'), 514: tr('utknął'), 515: tr('błąd ładowania'), 521: tr('brak zbiornika wody'), 522: tr('brak mopa'), 525: tr('mało wody'), 528: tr('brak pojemnika na kurz') };
const VACUUM = [[/sweep.*mop/i, tr('Sprząta i mopuje'), 'on'], [/pause/i, tr('Pauza'), 'info'], [/go ?charging|back|return/i, tr('Wraca do stacji'), 'info'], [/charg/i, tr('Ładuje się'), 'off'], [/mopping/i, tr('Mopuje'), 'on'], [/sweep|clean/i, tr('Sprząta'), 'on'], [/error|fault/i, tr('Błąd'), 'info']];
const FANS = [[/silent|quiet/i, tr('cicha')], [/basic|standard/i, tr('zwykła')], [/medium/i, tr('średnia')], [/strong|turbo|max/i, tr('mocna')]];
const word = (d, name) => ((d.map.list[name] || []).find(x => x[0] === st(eid(d)).v[name]) || [])[1] || '';
const vacState = d => { const w = word(d, 'status'); return w ? VACUUM.find(x => x[0].test(w)) || [0, tr('Czeka'), 'off'] : [0, tr('Czeka'), 'off']; };
const shown = v => num(Math.round(v * 10) / 10).replace('-', '−');
const sensor = d => !!d.map.prop.temperature && !d.map.prop.on && !isVac(d); // rzadko się odzywa, bo oszczędza baterię
const alive = (d, s) => since(s.seen, sensor(d) ? s.via === 'hub' ? QUIET : 5400000 : 300000);

const TG = [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }];
const pct = (m, v) => { const [lo, hi] = m.list.brightnessRange || [1, 100]; return Math.round(Math.max(0, (v || 0) - lo) * 100 / (hi - lo)); };
function publish() {
  const out = [];
  let ok = 0;
  for (const d of devices) {
    const s = st(eid(d)), v = s.v, up = alive(d, s), m = d.map;
    if (up) ok++;
    const id = eid(d), base = { name: d.name, link: up ? { lan: tr('Lokalnie'), ble: 'Bluetooth', hub: tr('Przez bramkę Xiaomi'), cloud: tr('Przez internet') }[s.via] : tr('Brak połączenia') }, off = { state: 'offline', status: sensor(d) ? silence(d, s) : tr('Brak odpowiedzi'), big: '' };
    const first = out.length, add = (id, x) => out.push(Object.assign({ id }, base, x, up ? {} : off));
    const more = m.more || {}, rest = skip => { // odczyty należą do pierwszego wpisu tego urządzenia
      const parent = out[first]; if (!parent) return;
      if (v.battery !== undefined) add(id + '.b', { name: d.name + tr(': bateria'), part: tr('Bateria'), of: parent.id, label: d.name, kind: 'value', icon: 'power', detail: tr('odczyt'), state: 'info', big: v.battery + '%', status: tr`Bateria ${v.battery}%` });
      for (const k of order(more)) { const e = k !== skip && extra(d, k, more[k], parent); if (e) add(id + '.x' + k, k === (m.prop.led || []).join('_') ? { ...e, skip: true } : e); } // diodę przełącza już polecenie kamery
    };
    const inside = (e, part) => out.length > first ? Object.assign(e, { of: out[first].id, part }) : e;
    const bat = v.battery !== undefined ? tr`bateria ${v.battery}%` : '';
    if (isVac(d)) {
      const [, text, on] = vacState(d), bad = v.fault >= 500 && v.fault < 600 && on !== 'on' ? FAULTS[v.fault] || tr('błąd ') + v.fault : '', fan = (FANS.find(x => x[0].test(word(d, 'fan'))) || [])[1];
      if (up) { if (on === 'on') { s.sweeps = true; s.swept = false; } else if (on === 'off' && s.sweeps) { s.sweeps = false; s.swept = true; } } // pauza i powrót do stacji to jeszcze to samo sprzątanie
      add(id, { kind: 'vacuum', detail: tr('odkurzacz'), icon: 'vacuum', state: on, when: [{ id: 'done', label: tr('Skończy sprzątać'), on: !!s.swept }, { id: 'start', label: tr('Zacznie sprzątać'), on: !!s.sweeps }, { id: 'error', label: tr('Zgłosi błąd'), on: !!bad || text === tr('Błąd') }], status: [bad ? tr('Uwaga: ') + bad : text, bat, on === 'on' && fan ? tr('moc ') + fan : ''].filter(Boolean).join(', '),
        actions: [{ id: 'toggle', label: tr('Sprzątaj lub wstrzymaj') }, { id: 'start', label: tr('Sprzątaj') }, { id: 'pause', label: tr('Wstrzymaj') }, { id: 'dock', label: tr('Wróć do stacji') }].concat(m.act.find ? [{ id: 'find', label: tr('Odezwij się') }] : [], m.prop.fan ? [{ id: 'fan', label: tr('Następna moc ssania') }] : []) });
      rest();
      continue;
    }
    if (m.prop.on) {
      const cam = /\.camera\./.test(d.model), on = !!v.on;
      add(id, { kind: cam ? 'camera' : m.prop.brightness ? 'light' : 'switch', detail: cam ? tr('kamera') : m.prop.brightness ? tr('lampa') : tr('urządzenie'), icon: cam ? 'camera' : m.prop.brightness ? 'lamp' : 'power', state: on ? 'on' : 'off', status: cam ? on ? tr('Nagrywa i czuwa') : tr('Uśpiona') : on ? tr('Włączone') : tr('Wyłączone'),
        actions: (cam ? [{ id: 'toggle', label: tr('Obudź lub uśpij') }, { id: 'on', label: tr('Obudź') }, { id: 'off', label: tr('Uśpij') }] : TG).concat(m.prop.motion ? [{ id: 'motion', label: tr('Włącz lub wyłącz monitoring'), on: !!v.motion }] : [], m.prop.led ? [{ id: 'led', label: tr('Włącz lub wyłącz diodę'), on: !!v.led }] : []),
        levels: m.prop.brightness ? [{ id: 'brightness', label: tr('Jasność'), value: pct(m, v.brightness) }] : [] });
    }
    if (m.prop.motion) add(id + '.m', inside({ skip: !!m.prop.on, name: d.name + tr(': monitoring'), label: 'Monitoring', kind: 'camera', detail: 'monitoring', icon: 'shield', state: v.motion ? 'on' : 'off', status: v.motion ? tr('Monitoring włączony') : tr('Monitoring wyłączony'), actions: TG }, 'Monitoring'));
    if (m.prop.temperature) add(id + '.t', inside({ swap: m.prop.humidity ? id + '.h' : '', name: d.name + tr(': temperatura'), label: d.name, kind: 'value', icon: 'thermometer', detail: tr('odczyt'), state: 'info', big: v.temperature === undefined ? '' : shown(v.temperature) + '°', status: v.temperature === undefined ? tr('Czeka na odczyt') : [shown(v.temperature) + '°C', bat].filter(Boolean).join(', ') }, tr('Temperatura')));
    if (m.prop.humidity) add(id + '.h', inside({ swap: m.prop.temperature ? id + '.t' : '', name: d.name + tr(': wilgotność'), label: d.name, kind: 'value', icon: 'drop', detail: tr('odczyt'), state: 'info', big: v.humidity === undefined ? '' : Math.round(v.humidity) + '%', status: v.humidity === undefined ? tr('Czeka na odczyt') : [shown(v.humidity) + tr('% wilgotności'), bat].filter(Boolean).join(', ') }, tr('Wilgotność')));
    let main;
    if (out.length === first) { // czujnik albo urządzenie znane tylko z opisu modelu
      main = mainOf(more);
      const e = main && extra(d, main, more[main], base, true);
      add(id, e || { kind: 'value', icon: 'power', detail: tr('urządzenie'), state: up && bat ? 'info' : 'offline', status: up ? bat || tr('Czeka na odczyt') : tr('Brak odpowiedzi') });
    }
    rest(main);
  }
  for (const x of auth ? scenes : []) out.push({ id: 'scene.' + x.id, name: x.name, kind: 'button', detail: tr('scena z Xiaomi Home'), icon: 'scene', link: tr('Przez internet'), state: 'info', status: tr('Scena z Xiaomi Home'), actions: [{ id: 'run', label: tr('Uruchom') }] });
  entities.set(out);
  if (login > now()) return status(tr('Czekam, aż zalogujesz się na stronie Xiaomi'), 'busy');
  if (!auth) return status(failed || tr('Zaloguj się do Xiaomi'), false);
  status(failed || (devices.length ? tr`Połączone urządzenia: ${ok} z ${devices.filter(d => !gone(d)).length}` : tr('Na koncie nie ma urządzeń, które potrafię obsłużyć')), !failed && ok > 0);
}

let again = false; // lista się nie pobrała, np. tuż po starcie, gdy nie ma jeszcze sieci
async function refresh() {
  if (!auth) return publish();
  try { await loadDevices(); failed = ''; again = false; } catch (e) { failed = String(e.message || e); again = true; }
  await poll(() => true);
  deep(() => true);
}
async function awaitLogin(j, mine) {
  while (now() < mine && login === mine) {
    let r; try { r = await http({ url: j.lp, timeout: 55000 }); } catch (e) { await sleep(1000); continue; }
    if (login !== mine) return;
    if (r.status !== 200) { await sleep(1000); continue; }
    login = 0;
    try { await finish(unwrap(r.body)); failed = ''; } catch (e) { failed = String(e.message || e); return publish(); }
    return refresh();
  }
  if (login === mine) { login = 0; failed = tr('Logowanie nie zostało dokończone'); publish(); }
}

module.exports = {
  start() {
    sock = net.udp(0, onUDP);
    listen(); publish(); refresh();
    let n = 0;
    setInterval(() => { n++; poll(d => isVac(d) && vacState(d)[2] === 'on' || n % 3 === 0 && !sensor(d) || n % 12 === 0); if (n % 6 === 0) deep(d => n % 30 === 0 || isVac(d) && vacState(d)[2] === 'on'); }, 10000);
    setInterval(refresh, 6 * 3600000);
    setInterval(() => { if (again || nomap && n % 60 < 6) refresh(); }, 60000);
    // Milczący czujnik mógł zostać dodany w aplikacji od nowa.
    setInterval(() => { if (!quiet()) return; eager(10); if (auth) refresh(); }, 1800000);
    setInterval(remember, 60000); // zapisuje najwyżej co 20 minut, żeby oszczędzać kartę
  },
  async action(ent, what) {
    const scene = scenes.find(x => 'scene.' + x.id === ent);
    if (scene) return play(scene);
    const watch = /\.m$/.test(ent), at = moreKey(ent), d = devices.find(x => eid(x) === ent.replace(/\.(m|x\d+_\d+)$/, ''));
    if (!d) throw new Error(tr('Urządzenie jest niedostępne'));
    const key = at || lean(d) && mainOf(d.map.more || {}), x = key && (d.map.more || {})[key];
    if (key) {
      const was = (st(eid(d)).x || {})[key];
      if (!x || !x.w || x.t === 'I') throw new Error(tr('To urządzenie tylko podaje odczyt'));
      if (x.t === 'B') return setMore(d, key, what === 'toggle' ? !was : what === 'on');
      const i = what === 'next' ? (x.l.findIndex(l => l[0] === was) + 1) % x.l.length : x.l.findIndex(l => '=' + l[0] === what);
      if (i < 0) throw new Error(tr('To urządzenie tego nie potrafi'));
      return setMore(d, key, x.l[i][0]);
    }
    const v = st(eid(d)).v;
    if (isVac(d)) {
      const on = vacState(d)[2] === 'on';
      if (what === 'fan') {
        const l = d.map.list.fan || [];
        if (!l.length) throw new Error(tr('To urządzenie tego nie potrafi'));
        await set(d, 'fan', l[(l.findIndex(x => x[0] === v.fan) + 1) % l.length][0]);
      } else await act(d, what === 'toggle' ? on ? d.map.act.pause ? 'pause' : 'stop' : 'start' : what);
      if (what !== 'find') for (const t of [1500, 5000]) setTimeout(() => poll(x => x === d), t);
      return;
    }
    if (watch) return set(d, 'motion', what === 'toggle' ? !v.motion : what === 'on');
    if (what === 'motion' || what === 'led') return set(d, what, !v[what]);
    if (!d.map.prop.on) throw new Error(tr('To urządzenie tylko podaje odczyt'));
    await set(d, 'on', what === 'toggle' ? !v.on : what === 'on');
  },
  suggest(field) { // spis wszystkiego, co podaje konto, także tego, czego panel nie pokazuje
    if (field !== 'account') return null;
    return roll.slice().sort((a, b) => (a.name || '~').localeCompare(b.name || '~')).map(x => {
      const d = devices.find(y => y.did === x.did), s = d && st(eid(d));
      const how = !d ? x.model ? tr('panel go nie obsługuje') : tr('konto nie podaje, co to jest') : alive(d, s) ? tr('działa') : gone(d) ? tr('nieaktualny wpis') : tr('brak odczytu');
      return { value: x.did, label: x.name || tr('Bez nazwy'), note: [how, x.model, 'region ' + x.region, x.did].filter(Boolean).join(', '), fixed: true };
    });
  },
  level(ent, id, value) {
    const at = moreKey(ent), d = devices.find(x => eid(x) === (at ? ent.slice(0, -at.length - 2) : ent));
    const key = at || d && lean(d) && mainOf(d.map.more || {}), x = key && (d && d.map.more || {})[key];
    if (x && x.w) {
      if (x.n === 'color') return setMore(d, key, rgb(value % 360));
      if (!x.r) throw new Error(tr('To urządzenie tego nie potrafi'));
      const [lo, hi, step] = x.r, k = step || 1;
      return setMore(d, key, +Math.max(lo, Math.min(hi, lo + Math.round((value - lo) / k) * k)).toFixed(3));
    }
    if (!d || !d.map.prop[id]) throw new Error(tr('Urządzenie jest niedostępne'));
    const [lo, hi] = d.map.list[id + 'Range'] || [1, 100];
    return set(d, id, Math.max(lo, Math.round(lo + (hi - lo) * value / 100)));
  },
  async setup(step) {
    if (step === 'logout') { auth = null; devices = []; login = 0; failed = ''; for (const k in state) delete state[k]; last = {}; scenes = []; roll = []; store.set('roll', roll); if (ears) { ears(); ears = null; } for (const k of ['auth', 'devices', 'last', 'scenes']) store.set(k, null); publish(); return { message: tr('Wylogowano. Klucze zostały usunięte z panelu.') }; }
    if (step === 'refresh') { if (!auth) throw new Error(tr('Najpierw zaloguj się do Xiaomi')); await loadDevices(); eager(10); for (const k in state) state[k].next = {}; poll(() => true); deep(() => true); return { message: tr`Znalezione urządzenia: ${devices.length}` }; }
    if (step !== 'login') return {};
    const r = await http({ url: ACCOUNT + '/longPolling/loginUrl?' + query({ _qrsize: 480, qs: '%3Fsid%3Dxiaomiio%26_json%3Dtrue', callback: 'https://sts.api.io.mi.com/sts', _hasLogo: 'false', sid: 'xiaomiio', serviceParam: '', _locale: 'pl_PL', _dc: now() }) });
    const j = r.status === 200 ? unwrap(r.body) : {};
    if (!j.loginUrl || !j.lp) throw new Error(tr('Xiaomi nie otworzyło logowania, spróbuj za chwilę'));
    login = now() + Math.min(j.timeout || 300, 600) * 1000;
    awaitLogin(j, login); publish();
    return { open: j.loginUrl, message: tr('Zaloguj się w nowej karcie. Po zalogowaniu urządzenia pojawią się tu same.') };
  }
};
