// Stan pralki z serwera aplikacji hOn. Logowanie i odczyt według otwartych integracji
// gvigroux/hon i vjt/peppina (licencja MIT). Producent nie opisuje tego serwera.
const API = 'https://api-iot.he.services', AGENT = 'Mozilla/5.0 (compatible; panel-ajazz/1.0)';
const FRESH = 600000; // tokeny tracą ważność po około 15 minutach
const b64url = b => bytes.b64(b).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
const query = o => Object.keys(o).map(k => k + '=' + encodeURIComponent(o[k])).join('&');

const KINDS = {
  WM: { name: tr('Pralka'), works: tr('Pranie'), done: tr('Pranie skończone') },
  WD: { name: tr('Pralko-suszarka'), works: tr('Pranie'), done: tr('Pranie skończone') },
  TD: { name: tr('Suszarka'), works: tr('Suszenie'), done: tr('Suszenie skończone') },
  DW: { name: tr('Zmywarka'), works: tr('Zmywanie'), done: tr('Zmywanie skończone') }
};
// Liczniki czyszczenia prowadzi serwer: po ilu praniach i ile z nich już było.
const CARE = { filterCleaning: tr('Czyszczenie filtra'), drumCleaning: tr('Czyszczenie bębna'), drawerCleaning: tr('Czyszczenie szuflady') };
const PHASES = { 1: tr('Pranie'), 2: tr('Pranie'), 3: tr('Wirowanie'), 4: tr('Płukanie'), 5: tr('Płukanie'), 6: tr('Płukanie'), 7: tr('Suszenie'), 8: tr('Suszenie'), 9: tr('Para'), 11: tr('Wirowanie'), 12: tr('Ważenie'), 13: tr('Ważenie'), 14: tr('Pranie'), 15: tr('Pranie'), 16: tr('Pranie'), 17: tr('Płukanie'), 18: tr('Płukanie'), 20: tr('Spulchnianie'), 24: tr('Odświeżanie'), 25: tr('Pranie'), 26: tr('Grzanie'), 27: tr('Pranie') };
const PROGRAMS = [[/eco/, tr('Eco')], [/autoclean|drum/, tr('Czyszczenie bębna')], [/cotton/, tr('Bawełna')], [/synth/, tr('Syntetyki')], [/wool|handwash/, tr('Wełna')], [/delic|silk/, tr('Delikatne')], [/quick|rapid|speed/, tr('Szybkie')], [/baby/, tr('Dziecięce')], [/jean/, tr('Dżins')], [/duvet|bulky|down/, tr('Kołdry')], [/bed|sheet/, tr('Pościel')], [/towel/, tr('Ręczniki')], [/shirt/, tr('Koszule')], [/sport|fitness/, tr('Sportowe')], [/hyg|allerg/, tr('Higieniczne')], [/refresh/, tr('Odświeżanie')], [/dark/, tr('Ciemne')], [/colou?r/, tr('Kolorowe')], [/mix|daily|casual/, tr('Mieszane')], [/drain|spin/, tr('Wirowanie')], [/rinse/, tr('Płukanie')]];

let tokens = null, since = 0, entering = null, list = null, listed = 0;
let refused = 0, failed = '', timer = 0, busy = false;
const seen = {}; // mac → {over, info, par, care}
const known = store.get('programs') || {}; // mac → {at, v, options, start: {program: {...}}, stop, pause, resume}
const draft = store.get('draft') || {};    // mac → {program, temp, spin}: co uruchomi przycisk startu
const later = {};                          // mac → kiedy znów zapytać o programy
const PHONE = store.get('phone') || bytes.hex(crypto.random(8));

const int = v => { const n = parseInt(v, 10); return n > 0 ? n : 0; };
const real = v => { const n = parseFloat(String(v).replace(',', '.')); return n > 0 ? n : 0; };
const unit = (n, u, d = 10) => num(Math.round(n * d) / d) + (u === '°' || u === '%' ? '' : ' ') + u;
const soft = s => /^.[a-ząćęłńóśźż]/.test(s) ? s[0].toLowerCase() + s.slice(1) : s;
const span = m => Math.floor(m / 60) + ':' + String(m % 60).padStart(2, '0');
const clock = ms => { const t = time.parts(ms); return t.hour + ':' + String(t.minute).padStart(2, '0'); };
const json = r => { try { return JSON.parse(r.body); } catch (e) { return null; } };

async function login() {
  if (Date.now() < refused) throw new Error(tr('hOn odrzuciło logowanie. Sprawdź e-mail i hasło'));
  const verifier = b64url(crypto.random(64));
  // Aplikacja też przesyła hasło w adresie, więc adres nie może trafić do dziennika ani na ekran.
  const a = await http({ url: `${API}/ciam/authorize?` + query({ username: settings.email, password: settings.password, code_challenge: b64url(crypto.sha256(verifier)) }), headers: { 'User-Agent': AGENT }, timeout: 20000 });
  if (a.status === 429 || a.status >= 500) throw new Error(tr('Serwer hOn jest zajęty, spróbuję ponownie'));
  const id = (json(a) || {}).session_id;
  if (!id) { refused = Date.now() + 3600000; throw new Error(tr('hOn odrzuciło logowanie. Sprawdź e-mail i hasło')); }
  const t = await http({ method: 'POST', url: `${API}/ciam/token`, headers: { 'User-Agent': AGENT, 'Content-Type': 'application/json' }, body: JSON.stringify({ session_id: id, code_verifier: verifier }), timeout: 20000 });
  const k = (json(t) || {}).tokens;
  if (!k || !k.cognito_token || !k.id_token) throw new Error(tr('hOn nie dokończyło logowania, kod ') + t.status);
  tokens = { 'cognito-token': k.cognito_token, 'id-token': k.id_token }; since = Date.now();
}
async function call(method, path, body, again, only) {
  if (!tokens || Date.now() - since > FRESH) { entering = entering || login().finally(() => { entering = null; }); await entering; }
  const r = await http({ method, url: API + path, headers: Object.assign({ 'User-Agent': AGENT, 'Content-Type': 'application/json' }, tokens), body: body ? JSON.stringify(body) : '', timeout: 20000, only });
  if ((r.status === 401 || r.status === 403) && !again) { tokens = null; return call(method, path, body, true, only); }
  if (r.status !== 200) throw new Error(tr('Serwer hOn odpowiedział błędem ') + r.status);
  const j = json(r);
  if (!j) throw new Error(tr('Serwer hOn odpowiedział niezrozumiale'));
  return j;
}

async function appliances() {
  const j = await call('POST', '/unified-api/v1/view/appliance-list', { deviceId: 'panel-ajazz' });
  const all = (((j.modules || {}).applianceList || {}).payload || {}).appliances;
  if (!Array.isArray(all)) throw new Error(tr('hOn podało listę urządzeń w nieznanej postaci'));
  list = all.filter(a => a.macAddress && KINDS[a.applianceTypeName]).map(a => ({ mac: a.macAddress, id: String(a.macAddress).replace(/[^0-9a-z]/gi, '').toLowerCase(), type: a.applianceTypeName, name: a.nickName && !/^[xX1\s-]+$/.test(a.nickName) ? a.nickName : KINDS[a.applianceTypeName].name,
    model: { applianceType: a.applianceTypeId, code: a.code, applianceModelId: a.applianceModelId, firmwareId: a.eepromId, fwVersion: a.fwVersion, series: a.series } }));
  listed = Date.now();
}

// ---- programy i zdalny start, tak jak w aplikacji hOn ----
// Opis poleceń modelu ma setki kilobajtów, więc zostaje z niego tylko to, co trzeba wysłać, i możliwe wartości temperatury i wirowania.
const APP = '2.27.9', RULES = { '*': { typology: 1, fixedValue: 1, defaultValue: 1, enumValues: 1, minimumValue: 1, maximumValue: 1, incrementValue: 1 } }, ONE = { parameters: RULES, ancillaryParameters: RULES };
const TREE = { payload: { resultCode: 1, applianceModel: { options: 1 }, startProgram: { '*': ONE }, stopProgram: ONE, pauseProgram: ONE, resumeProgram: ONE } };
const first = p => { const v = p.typology === 'fixed' ? p.fixedValue : p.defaultValue !== undefined ? p.defaultValue : p.minimumValue; return v === undefined || v === null || v === '' ? '0' : p.typology === 'range' ? real(v) : v; };
function options(p) {
  if (!p) return [];
  if (p.typology === 'enum') return (p.enumValues || []).map(String).sort((a, b) => real(a) - real(b));
  if (p.typology !== 'range') return [String(first(p))];
  const a = real(p.minimumValue), b = real(p.maximumValue), step = real(p.incrementValue) || 1, out = [];
  for (let n = a; n <= b && out.length < 30; n += step) out.push(String(n));
  return out;
}
function command(c) {
  const pack = o => { const r = {}; for (const k in o || {}) if (o[k] && /^(fixed|enum|range)$/.test(o[k].typology)) r[k] = first(o[k]); return r; };
  const p = c.parameters || {};
  return { par: pack(p), extra: pack(c.ancillaryParameters), temp: options(p.temp), spin: options(p.spinSpeed) };
}
async function study(a) {
  const was = known[a.id], m = a.model;
  if (was && Date.now() - was.at < (was.start ? 604800000 : 86400000)) return;
  if (!m.code || !m.applianceModelId || Date.now() < (later[a.id] || 0)) return;
  later[a.id] = Date.now() + 7200000; // po nieudanej próbie czekamy, bo każda odmowa to też nowe logowanie
  const given = {};
  for (const k in m) if (m[k] !== undefined && m[k] !== null && m[k] !== '') given[k] = m[k];
  const j = (await call('GET', '/commands/v1/retrieve?' + query(Object.assign({ macAddress: a.mac, os: 'android', appVersion: APP }, given)), null, false, TREE)).payload || {};
  const one = { at: Date.now() };
  if (String(j.resultCode) === '0' && j.applianceModel) {
    one.options = j.applianceModel.options || {};
    const all = j.startProgram || {};
    for (const key of Object.keys(all)) if (all[key] && all[key].parameters) (one.start = one.start || {})[key.split('.').pop().toLowerCase()] = Object.assign({ key }, command(all[key]));
    for (const k of ['stop', 'pause', 'resume']) if (j[k + 'Program'] && j[k + 'Program'].parameters) one[k] = command(j[k + 'Program']);
  }
  known[a.id] = one; store.set('programs', known);
}
async function order(a, name, c, program) {
  const at = new Date().toISOString(), body = {
    macAddress: a.mac, timestamp: at, commandName: name, transactionId: a.mac + '_' + at, applianceOptions: known[a.id].options || {},
    device: { mobileId: PHONE, mobileOs: 'android', osVersion: 31, appVersion: APP, deviceModel: 'exynos9820' },
    attributes: { channel: 'mobileApp', origin: 'standardProgram', energyLabel: '0' }, ancillaryParameters: c.extra, parameters: c.par, applianceType: a.type
  };
  if (program) body.programName = c.key.toUpperCase();
  store.set('phone', PHONE);
  const r = await call('POST', '/commands/v1/send', body);
  if (String((r.payload || {}).resultCode) !== '0') throw new Error(tr('hOn nie przyjęło polecenia'));
  setTimeout(poll, 5000);
}
// Nazwy programów pralki podaje tylko słownik aplikacji, który ma kilka megabajtów, więc nazywamy je sami.
const pretty = k => { const s = k.replace(/^(hqd|iot|wash|pr)_+/g, '').replace(/^(iot|wash)_+/, '').replace(/_/g, ' '); return s[0].toUpperCase() + s.slice(1); };
const title = k => (PROGRAMS.find(p => p[0].test(k)) || [])[1] || pretty(k);
function menu(k) { // dwa programy o tej samej nazwie dostają w nawiasie nazwę z aplikacji
  const ids = Object.keys(k.start), count = {};
  for (const id of ids) count[title(id)] = (count[title(id)] || 0) + 1;
  return ids.map(id => [id, count[title(id)] > 1 ? `${title(id)} (${pretty(id).toLowerCase()})` : title(id)]).sort((a, b) => a[1].localeCompare(b[1]));
}
function plan(a) {
  const k = known[a.id];
  if (!k || !k.start) return null;
  const d = draft[a.id] || {}, last = ((seen[a.id] || {}).info || {}).raw, id = k.start[d.program] ? d.program : k.start[last] ? last : Object.keys(k.start)[0], c = k.start[id];
  const pickOne = (v, l, own) => l.includes(String(v)) ? String(v) : String(own);
  return { id, c, temp: pickOne(d.temp, c.temp, c.par.temp), spin: pickOne(d.spin, c.spin, c.par.spinSpeed) };
}
const values = ctx => { const p = (ctx.shadow || {}).parameters || {}, r = {}; for (const k in p) if (p[k] && p[k].parNewVal !== undefined) r[k] = String(p[k].parNewVal); return r; };
function care(j) {
  const r = {};
  for (const k in CARE) { const c = (j.payload || {})[k]; if (c && int(c.tot)) r[k] = { tot: int(c.tot), count: int(c.count) }; }
  return r;
}
async function steer(id, what) {
  const [mac, k] = id.split('.'), a = (list || []).find(x => x.id === mac), s = seen[mac] || {}, c = known[mac], p = a && plan(a);
  if (!a || !p) throw new Error(tr('To tylko odczyt'));
  if (k === 'program' || k === 'temp' || k === 'spin') {
    if (working(s.info)) throw new Error(tr('Zmienisz to, gdy skończy'));
    const all = k === 'program' ? menu(c).map(x => x[0]) : p.c[k], cur = k === 'program' ? p.id : p[k], v = what === 'next' ? all[(all.indexOf(cur) + 1) % all.length] : all.find(x => '=' + x === what);
    if (v === undefined) throw new Error(tr('Nieznane polecenie ') + what);
    draft[mac] = k === 'program' ? { program: v } : Object.assign({}, draft[mac], { program: p.id, [k]: v });
    store.set('draft', draft);
    return publish();
  }
  if (k === 'start') {
    if (working(s.info)) throw new Error(tr('Już pracuje'));
    if ((s.par || {}).remoteCtrValid !== '1') throw new Error(tr('Włącz zdalne sterowanie na urządzeniu'));
    const par = Object.assign({}, p.c.par, { program: p.id }), as = (own, v) => typeof own === 'number' ? +v : v;
    if (p.c.temp.length) par.temp = as(par.temp, p.temp);
    if (p.c.spin.length) par.spinSpeed = as(par.spinSpeed, p.spin);
    return order(a, 'startProgram', Object.assign({}, p.c, { par }), p.id);
  }
  if (!/^(stop|pause|resume)$/.test(k) || !c[k]) throw new Error(tr('To tylko odczyt'));
  if (!working(s.info)) throw new Error(tr('Nie pracuje'));
  return order(a, k + 'Program', c[k]);
}
const working = i => !!i && (i.mode === 'run' || i.mode === 'pause' || i.mode === 'wait');

// read tłumaczy odpowiedź serwera na to, co widać na klawiszu.
function read(a, ctx) {
  const par = (ctx.shadow || {}).parameters || {}, get = k => par[k] && par[k].parNewVal;
  const conn = ctx.lastConnEvent || {}, gone = conn.category === 'DISCONNECTED' ? Date.now() - int(conn.timestampEvent) : 0;
  const k = KINDS[a.type], left = int(get('remainingTimeMM')), delay = int(get('delayTime'));
  let mode = { 0: 'ready', 1: 'ready', 2: 'run', 3: 'pause', 4: 'wait', 5: 'wait', 6: 'error', 7: 'done', 8: 'run', 9: 'run' }[int(get('machMode'))] || 'ready';
  if (a.type === 'DW') mode = { 3: 'wait', 5: 'ready' }[int(get('machMode'))] || mode;
  if (gone > 900000) mode = mode === 'run' || mode === 'pause' || mode === 'wait' ? 'lost' : 'off'; // krótkie przerwy w Wi-Fi zdarzają się w trakcie prania
  else if (get('onOffStatus') === '0' && mode === 'ready') mode = 'off';
  const hist = ((ctx.commandHistory || {}).command || {}), raw = String(((ctx.activity || {}).attributes || {}).programName || ctx.programName || hist.programName || (hist.parameters || {}).program || '').toLowerCase().split('.').pop();
  const end = left && (mode === 'run' || mode === 'wait') ? Date.now() + (left + (mode === 'wait' ? delay : 0)) * 60000 : 0;
  return { mode, left, delay, end, raw, phase: a.type === 'WM' || a.type === 'WD' ? PHASES[int(get('prPhase'))] || k.works : k.works, program: (PROGRAMS.find(p => p[0].test(raw)) || [])[1] || '' };
}

function look(a) {
  const k = KINDS[a.type], i = (seen[a.id] || {}).info;
  if (!i) return { state: 'offline', status: failed || tr('Czekam na odpowiedź') };
  const more = (i.end ? tr(', koniec o ') + clock(i.end) : '') + (i.program ? tr(', program: ') + i.program : '');
  switch (i.mode) {
    case 'run': return { state: 'on', big: i.left ? span(i.left) : '', label: i.phase, status: i.phase + (i.left ? tr(', zostało ') + span(i.left) : '') + more };
    case 'pause': return { state: 'info', big: i.left ? span(i.left) : '', label: tr('Pauza'), status: tr('Pauza') + (i.left ? tr(', zostało ') + span(i.left) : '') };
    case 'wait': return { state: 'info', big: i.delay ? span(i.delay) : '', label: tr('Start za'), status: tr('Opóźniony start') + (i.delay ? tr(' za ') + span(i.delay) : '') + more };
    case 'done': return { state: 'info', icon: 'check', label: tr('Gotowe'), color: '#1E7B34', status: k.done };
    case 'error': return { state: 'info', icon: 'alert', label: tr('Błąd'), color: '#A3211B', status: tr('Zgłasza błąd, sprawdź wyświetlacz urządzenia') };
    case 'lost': return { state: 'offline', status: tr('Brak połączenia z urządzeniem') };
    case 'off': return { state: 'off', status: tr('Wyłączone') };
  }
  return { state: 'off', status: tr('Gotowe do pracy') };
}
// Reszta odczytów: pokazujemy tylko to, co dany model przysyła.
function details(a, out) {
  const s = seen[a.id] || {}, i = s.info, par = s.par || {}, get = k => par[k], has = k => get(k) !== undefined && get(k) !== null && get(k) !== '';
  const piece = (k, part, icon, o) => out.push(Object.assign({ id: a.id + '.' + k, of: a.id, part, kind: 'value', link: tr('Przez internet'), name: a.name + ': ' + soft(part), icon, label: part, detail: '', state: i ? 'info' : 'offline' }, typeof o === 'string' ? { [o.length < 9 ? 'big' : 'label']: o, status: o } : o));
  const end = i && i.end;
  piece('end', tr('Koniec'), 'clock', { state: !i ? 'offline' : end ? 'info' : 'off', big: end ? clock(end) : '', status: end ? tr('Skończy o ') + clock(end) : tr('Nie pracuje') });
  if (!i) return;
  const busy = working(i), p = plan(a), rpm = v => int(v) ? int(v) + ' ' + tr('obr./min') : tr('Bez wirowania');
  piece('left', tr('Pozostały czas'), 'timer', busy && i.left ? span(i.left) : { label: tr('Nie pracuje'), status: tr('Nie pracuje'), state: 'off' });
  const list = (k, part, icon, cur, all) => piece(k, part, icon, { kind: 'choice', [cur.length < 9 ? 'big' : 'label']: cur, status: cur, actions: [{ id: 'next', label: tr('Następny') }].concat(all) });
  if (p) {
    const k = known[a.id], names = menu(k), name = (names.find(x => x[0] === p.id) || [])[1];
    list('program', tr('Program'), 'washer', busy ? i.program || name : name, names.map(([id, label]) => ({ id: '=' + id, label, on: id === p.id })));
    if (p.c.temp.length > 1) list('temp', tr('Temperatura prania'), 'thermometer', unit(real(busy ? get('temp') : p.temp), '°'), p.c.temp.map(v => ({ id: '=' + v, label: unit(real(v), '°'), on: v === p.temp })));
    if (p.c.spin.length > 1) list('spin', tr('Wirowanie'), 'scene', rpm(busy ? get('spinSpeed') : p.spin), p.c.spin.map(v => ({ id: '=' + v, label: rpm(v), on: v === p.spin })));
    const ready = get('remoteCtrValid') === '1', button = (id, part, icon, status, on) => piece(id, part, icon, { kind: 'button', state: on ? 'on' : 'off', status, label: part, actions: [{ id: 'run', label: part }] });
    button('start', tr('Uruchom program'), 'play', busy ? tr('Już pracuje') : ready ? name : tr('Włącz zdalne sterowanie na urządzeniu'), !busy && ready);
    if (k.stop) button('stop', tr('Zatrzymaj program'), 'stop', busy ? tr('Przerywa program') : tr('Nie pracuje'), busy);
    if (k.pause) button('pause', tr('Wstrzymaj'), 'pause', i.mode === 'pause' ? tr('Pauza') : busy ? tr('Wstrzymuje program') : tr('Nie pracuje'), i.mode === 'run');
    if (k.resume) button('resume', tr('Wznów'), 'play', i.mode === 'pause' ? tr('Wznawia program') : tr('Nie pracuje'), i.mode === 'pause');
  } else {
    if (i.program) piece('program', tr('Program'), 'washer', { label: i.program, status: i.program });
    if (int(get('temp'))) piece('temp', tr('Temperatura prania'), 'thermometer', unit(real(get('temp')), '°'));
    if (has('spinSpeed')) piece('spin', tr('Wirowanie'), 'scene', rpm(get('spinSpeed')));
  }
  const two = (k, key, part, icon, yes, no, on = '1') => { if (has(key)) { const t = get(key) === on ? yes : no; piece(k, part, icon, { label: t, status: t, state: get(key) === on ? 'info' : 'off', when: [{ id: 'yes', label: tr('Zmiana na: ') + yes, on: t === yes }, { id: 'no', label: tr('Zmiana na: ') + no, on: t === no }] }); } };
  two('door', 'doorStatus', tr('Drzwi'), 'gate', tr('Otwarte'), tr('Zamknięte'));
  two('lock', 'doorLockStatus', tr('Blokada drzwi'), 'lock', tr('Zablokowane'), tr('Odblokowane'));
  two('child', 'lockStatus', tr('Blokada rodzicielska'), 'lock', tr('Włączona'), tr('Wyłączona'));
  two('remote', 'remoteCtrValid', tr('Zdalne sterowanie'), 'wifi', tr('Włączone'), tr('Wyłączone'));
  const fault = has('errors') ? get('errors') : get('error');
  if (fault !== undefined) { const ok = /^[0]*$/.test(String(fault)); piece('error', tr('Błąd'), 'alert', ok ? { label: tr('Brak błędów'), status: tr('Brak') } : { big: String(fault).slice(0, 8), status: tr('Kod ') + fault, color: '#A3211B' }); }
  // Licznik prań dolicza z góry następne, tak jak w aplikacji odejmujemy je.
  if (int(get('totalWashCycle'))) piece('cycles', tr('Liczba prań'), 'note', String(int(get('totalWashCycle')) - 1));
  for (const [k, key, part, icon, u, d] of [
    ['kwh', 'currentElectricityUsed', tr('Prąd w tym programie'), 'bolt', 'kWh', 100], ['water', 'currentWaterUsed', tr('Woda w tym programie'), 'drop', 'l', 1],
    ['kwh-all', 'totalElectricityUsed', tr('Prąd łącznie'), 'bolt', 'kWh', 10], ['water-all', 'totalWaterUsed', tr('Woda łącznie'), 'drop', 'l', 1],
    ['load', 'actualWeight', tr('Waga prania'), 'washer', 'kg', 10], ['soap', 'detergentPercent', tr('Płyn do prania'), 'drop', '%', 1]
  ]) if (real(get(key)) || has(key) && /^current|^deterg/.test(key)) piece(k, part, icon, unit(real(get(key)), u, d));
  for (const k in CARE) { const c = (s.care || {})[k]; if (c) { const left = Math.max(0, c.tot - c.count), t = left ? tr('Zostało prań: ') + left : tr('Czas wyczyścić'); piece(k.replace('Cleaning', ''), CARE[k], 'drop', { big: Math.round(100 * c.count / c.tot) + '%', status: t, color: left ? undefined : '#A3211B' }); } }
}
// Widok na cały panel: woda podnosi się razem z postępem programu.
function view(a) {
  const s = seen[a.id] || {}, i = s.info, par = s.par || {}, k = known[a.id] || {}, run = !!i && i.mode === 'run', pause = !!i && i.mode === 'pause', on = run || pause, keys = [{ icon: 'washer', low: a.name }];
  if (run && i.left) s.len = Math.max(s.len || 0, i.left); else if (!on) s.len = 0;
  const key = (icon, low, id) => ({ icon, low, press: true, entity: a.id + '.' + id, do: 'run' }), deg = int(par.temp) ? unit(real(par.temp), '°') : '', rpm = int(par.spinSpeed);
  if (!i) keys.push({ text: tr('Brak połączenia') });
  else if (on) keys.push({ top: tr('zostało'), big: i.left ? span(i.left) : '–' }, i.end ? { top: tr('koniec'), big: clock(i.end) } : pause ? { text: tr('Pauza') } : {});
  else keys.push({ text: s.done ? tr('Gotowe') : tr('Nie pracuje') }, {});
  if (on) {
    keys.push(i.program ? { top: tr('Program'), text: i.program } : {}, deg || rpm ? { big: deg || String(rpm), low: deg && rpm ? rpm + ' ' + tr('obr.') : deg ? '' : tr('obr.') } : {});
    if (pause && k.resume) keys.push(key('play', tr('Wznów'), 'resume')); else if (run && k.pause) keys.push(key('pause', tr('Wstrzymaj'), 'pause')); else if (k.stop) keys.push(key('stop', tr('Zatrzymaj'), 'stop'));
  }
  return { name: a.name, idle: !on && !s.done, pages: [{ back: { kind: 'water', color: s.done ? '#1F9D55' : '#1C86D1', fill: on && s.len ? Math.round(Math.min(Math.max(1 - i.left / s.len, 0.05), 0.95) * 20) / 20 : s.done ? 0.95 : 0.15 }, keys }] };
}
function publish() {
  const out = [], act = [{ id: 'refresh', label: tr('Odśwież') }];
  for (const a of list || []) {
    const base = { kind: 'value', link: tr('Przez internet'), detail: KINDS[a.type].name.toLowerCase(), icon: 'washer', actions: act }, mode = ((seen[a.id] || {}).info || {}).mode;
    const event = (id, label) => ({ id, label, on: mode === id });
    out.push(Object.assign({}, base, { id: a.id, name: a.name, view: view(a), when: [{ id: 'done', label: tr('Skończy program'), on: !!(seen[a.id] || {}).done }, { id: 'run', label: tr('Zacznie program'), on: !!(seen[a.id] || {}).on }, event('pause', tr('Stanie na pauzie')), event('error', tr('Zgłosi błąd'))] }, look(a)));
    details(a, out);
  }
  entities.set(out);
  if (!settings.email || !settings.password) return status(tr('Wpisz e-mail i hasło z aplikacji hOn'), false);
  if (failed) return status(failed, Date.now() < refused ? 'stop' : false);
  if (!list) return status(tr('Łączę się z hOn'), 'busy');
  status(list.length ? tr('Połączono: ') + list.map(a => a.name).join(', ') : tr('Na tym koncie nie ma pralki, suszarki ani zmywarki'), list.length > 0);
}

async function poll() {
  if (busy || !settings.email || !settings.password) return publish();
  busy = true; clearTimeout(timer);
  let quick = false;
  try {
    if (!list || !list.length || Date.now() - listed > 21600000) await appliances();
    failed = '';
    for (const a of list) {
      try {
        const ctx = (await call('GET', '/commands/v1/context?' + query({ macAddress: a.mac, applianceType: a.type, category: 'CYCLE' }))).payload || {}, info = read(a, ctx);
        const s = seen[a.id] = seen[a.id] || { over: 0 }, worked = s.on;
        s.miss = 0; s.info = info; s.par = values(ctx); quick = quick || info.mode === 'run' || info.mode === 'pause';
        // Po końcu serwer czasem na chwilę wraca do poprzedniego stanu; drugi raz nie powiadamiamy.
        if (info.mode === 'run' && Date.now() - s.over > 600000) s.done = false;
        if (worked && (info.mode === 'done' || info.mode === 'ready' && s.left <= 5) && Date.now() - s.over > 600000) {
          s.over = Date.now(); s.done = true;
          if (settings.alert !== false) alert({ icon: 'washer', big: tr('Koniec'), text: KINDS[a.type].done });
        }
        // Pauza i przerwa w Wi-Fi nie kończą prania.
        if (info.mode === 'run') { s.on = true; s.left = info.left; } else if (/^(done|ready|off)$/.test(info.mode)) s.on = false;
        // Dodatki nie mogą zepsuć odczytu stanu.
        try { await study(a); } catch (e) { log(String(e.message || e)); }
        if (!(Date.now() - s.cared < 21600000)) try { s.care = care(await call('GET', '/commands/v1/maintenance-cycle?' + query({ macAddress: a.mac }))); s.cared = Date.now(); } catch (e) { s.cared = Date.now() - 18000000; }
      } catch (e) {
        failed = String(e.message || e);
        const s = seen[a.id];
        if (s && ++s.miss > 3) s.info = null; // po dłuższej ciszy stary czas wprowadzałby w błąd
      }
    }
  } catch (e) { failed = String(e.message || e); for (const id in seen) if (++seen[id].miss > 3) seen[id].info = null; }
  busy = false;
  publish();
  timer = setTimeout(poll, quick ? 60000 : failed ? 90000 : 120000);
}

module.exports = {
  start() { publish(); poll(); },
  async action(id, what) { if (what !== 'refresh') return steer(id, what); refused = 0; await poll(); if (failed) throw new Error(failed); }
};
