// Czyta pliki iCal (RFC 5545) i rozwija wydarzenia cykliczne na najbliższe tygodnie.
const DAY = 86400000, AHEAD = 60 * DAY, WD = ['SU', 'MO', 'TU', 'WE', 'TH', 'FR', 'SA'];
const SHORT = [tr('nd.'), tr('pn.'), tr('wt.'), tr('śr.'), tr('czw.'), tr('pt.'), tr('sob.')], two = n => String(n).padStart(2, '0');
// Nazwy stref, których używa Outlook.
const WINDOWS = { 'Central European Standard Time': 'Europe/Warsaw', 'W. Europe Standard Time': 'Europe/Berlin', 'Romance Standard Time': 'Europe/Paris', 'Central Europe Standard Time': 'Europe/Budapest', 'GMT Standard Time': 'Europe/London', 'FLE Standard Time': 'Europe/Kiev', 'Eastern Standard Time': 'America/New_York', 'Pacific Standard Time': 'America/Los_Angeles', UTC: 'UTC' };
const cals = ['url1', 'url2', 'url3'].map(k => ({ url: String(settings[k] || '').trim().replace(/^webcals?:/, 'https:'), events: [], error: '' })).filter(c => c.url);
const reminded = {};
// Link do udostępniania z Google prowadzi na stronę logowania. Zawiera jednak numer kalendarza, a kalendarz publiczny ma stały adres iCal.
const GOOGLE = /^https?:\/\/(www\.google\.com\/calendar|calendar\.google\.com|calendar\.app\.google|accounts\.google\.com)/i;
const SECRET = tr('Skopiuj „Tajny adres w formacie iCal” z ustawień kalendarza na komputerze');
function address(url) {
  if (!GOOGLE.test(url) || /\/ical\//.test(url)) return { url };
  const m = /[?&](?:cid|src)=([^&#]+)/.exec(url);
  let id = '';
  try { id = decodeURIComponent(m[1]); if (!id.includes('@')) { id = id.replace(/=+$/, '').replace(/-/g, '+').replace(/_/g, '/'); id = bytes.text(bytes.fromB64(id.padEnd(Math.ceil(id.length / 4) * 4, '='))); } } catch (e) { id = ''; }
  return { url: /^[^@\s\/]+@[\w.-]+$/.test(id) ? `https://calendar.google.com/calendar/ical/${encodeURIComponent(id)}/public/basic.ics` : '', shared: true };
}
let list = [];

const zoneOf = z => { z = (z || '').replace(/^"|"$/g, ''); z = WINDOWS[z] || z; try { time.parts(0, z); return z; } catch (e) { return ''; } };
// Data z iCal → {y, m, d, h, i, s, zone, day}; „day” znaczy całodniowe.
function when(value, params) {
  const m = /^(\d{4})(\d\d)(\d\d)(?:T(\d\d)(\d\d)(\d\d)(Z?))?$/.exec(value.trim());
  if (!m) return null;
  const n = m.slice(1, 7).map(x => +(x || 0));
  return { y: n[0], m: n[1], d: n[2], h: n[3], i: n[4], s: n[5], day: !m[4], zone: m[7] ? 'UTC' : m[4] ? zoneOf(params.TZID) : '' };
}
const ms = (w, y, m, d) => time.from(y || w.y, m || w.m, d === undefined ? w.d : d, w.h, w.i, w.s, w.zone);
const text = s => s.replace(/\\n/gi, ' ').replace(/\\([,;\\])/g, '$1').replace(/\s+/g, ' ').trim();
function duration(s) {
  const m = /^(-?)P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$/.exec(s);
  return m ? ((+m[2] || 0) * 7 * DAY + (+m[3] || 0) * DAY + (+m[4] || 0) * 3600000 + (+m[5] || 0) * 60000 + (+m[6] || 0) * 1000) * (m[1] ? -1 : 1) : 0;
}

function parse(body, from, to) {
  body = body.replace(/\r?\n[ \t]/g, '');
  if (body.indexOf('BEGIN:VCALENDAR') < 0) throw new Error(tr('Pod tym adresem nie ma kalendarza iCal'));
  const raw = [], moved = {};
  for (let p = body.indexOf('BEGIN:VEVENT'); p >= 0;) {
    const end = body.indexOf('END:VEVENT', p);
    if (end < 0) break;
    const block = body.slice(p, end);
    p = body.indexOf('BEGIN:VEVENT', end);
    // Dawne pojedyncze wydarzenia odpadają od razu; w dużych kalendarzach to większość.
    const y = /\nDTSTART(?:"[^"\n]*"|[^:"\n])*:(\d{8})/.exec(block);
    if (!y) continue;
    if (block.indexOf('\nRRULE') < 0 && block.indexOf('\nRECURRENCE-ID') < 0 && Date.UTC(+y[1].slice(0, 4), +y[1].slice(4, 6) - 1, +y[1].slice(6)) < from - 40 * DAY) continue;
    const e = { ex: [] };
    let nested = 0;
    for (const line of block.split('\n').slice(1)) {
      if (line.startsWith('BEGIN:')) nested++;
      if (line.startsWith('END:')) { nested--; continue; }
      const c = nested ? null : /^([A-Z-]+)((?:;[^=:;]+=(?:"[^"]*"|[^:;"]*))*):(.*)$/.exec(line.replace(/\r$/, ''));
      if (!c) continue;
      const par = {};
      for (const x of c[2].match(/;[^=:;]+=(?:"[^"]*"|[^:;"]*)/g) || []) { const i = x.indexOf('='); par[x.slice(1, i).toUpperCase()] = x.slice(i + 1); }
      const v = c[3];
      if (c[1] === 'DTSTART') e.start = when(v, par);
      else if (c[1] === 'DTEND') e.end = when(v, par);
      else if (c[1] === 'DURATION') e.dur = duration(v);
      else if (c[1] === 'SUMMARY') e.title = text(v);
      else if (c[1] === 'LOCATION') e.place = text(v);
      else if (c[1] === 'UID') e.uid = v.trim();
      else if (c[1] === 'STATUS') e.off = v.trim() === 'CANCELLED';
      else if (c[1] === 'RRULE') e.rule = Object.fromEntries(v.trim().split(';').map(x => x.split('=')));
      else if (c[1] === 'EXDATE') for (const x of v.split(',')) { const w = when(x, par); if (w) e.ex.push(ms(w)); }
      else if (c[1] === 'RECURRENCE-ID') { const w = when(v, par); if (w) e.instead = ms(w); }
    }
    if (!e.start) continue;
    e.len = e.end ? Math.max(0, ms(e.end) - ms(e.start)) : e.dur || (e.start.day ? DAY : 0);
    if (e.instead) (moved[e.uid] = moved[e.uid] || new Set()).add(e.instead);
    raw.push(e);
  }
  const out = [];
  for (const e of raw) {
    if (e.off) continue;
    const skip = e.instead ? null : moved[e.uid];
    for (const t of e.rule && !e.instead ? repeat(e, from - e.len, to) : [ms(e.start)]) {
      if (t + Math.max(e.len, 1) > from && t < to && !e.ex.includes(t) && !(skip && skip.has(t))) out.push({ at: t, end: t + e.len, day: e.start.day, title: e.title || tr('Wydarzenie'), place: e.place || '' });
    }
  }
  return out;
}

// Kolejne powtórzenia w zakresie [from, to).
function repeat(e, from, to) {
  const r = e.rule, w = e.start, step = Math.max(1, +r.INTERVAL || 1), out = [], first = ms(w);
  let left = r.COUNT ? +r.COUNT : Infinity;
  const u = r.UNTIL && when(r.UNTIL, {}), last = Math.min(to, u ? (u.day ? ms({ ...u, zone: w.zone, h: 23, i: 59, s: 59 }) : ms(u)) + 1 : to);
  const days = r.BYDAY ? r.BYDAY.split(',').map(x => { const m = /^([+-]?\d+)?(\w\w)$/.exec(x); return m ? [+(m[1] || 0), WD.indexOf(m[2])] : [0, -1]; }) : null;
  const months = r.BYMONTH ? r.BYMONTH.split(',').map(Number) : null, mdays = r.BYMONTHDAY ? r.BYMONTHDAY.split(',').map(Number) : null;
  const base = Date.UTC(w.y, w.m - 1, w.d), wd = new Date(base).getUTCDay();
  const count = (y, m) => new Date(Date.UTC(y, m, 0)).getUTCDate(); // dni w miesiącu m (1–12)
  // Bez licznika można od razu przeskoczyć w pobliże szukanego zakresu.
  const jump = unit => r.COUNT ? 0 : Math.max(0, Math.floor((from - first) / unit / step) - 1) * step;
  const inMonth = (y, m) => {
    const n = count(y, m);
    if (mdays) return mdays.map(d => d < 0 ? n + d + 1 : d).filter(d => d >= 1 && d <= n && (!days || days.some(x => x[1] === new Date(Date.UTC(y, m - 1, d)).getUTCDay()))).sort((a, b) => a - b);
    if (!days) return w.d <= n ? [w.d] : [];
    let all = [];
    for (const [k, x] of days) {
      const f = 1 + (x - new Date(Date.UTC(y, m - 1, 1)).getUTCDay() + 7) % 7, same = [];
      for (let d = f; d <= n; d += 7) same.push(d);
      all = all.concat(k === 0 ? same : k > 0 ? same.slice(k - 1, k) : same.slice(same.length + k, same.length + k + 1));
    }
    all.sort((a, b) => a - b);
    if (r.BYSETPOS) { const p = +r.BYSETPOS; return all.slice(p > 0 ? p - 1 : all.length + p, p > 0 ? p : all.length + p + 1); }
    return all;
  };
  const push = (y, m, d) => { // false kończy szukanie
    const t = ms(w, y, m, d);
    if (t < first) return true;
    if (t >= last || left <= 0) return false;
    left--;
    if (t >= from) out.push(t);
    return true;
  };
  const byUTC = n => { const x = new Date(n); return [x.getUTCFullYear(), x.getUTCMonth() + 1, x.getUTCDate()]; };
  const okMonth = m => !months || months.includes(m);
  for (let n = 0, k; n < 20000; n++) {
    if (r.FREQ === 'DAILY') {
      k = jump(DAY) + n * step;
      const c = byUTC(base + k * DAY);
      if (ms(w, ...c) >= last) break;
      if (okMonth(c[1]) && (!days || days.some(x => x[1] === (wd + k) % 7)) && !push(...c)) break;
    } else if (r.FREQ === 'WEEKLY') {
      k = jump(7 * DAY) + n * step;
      const ws = WD.indexOf(r.WKST || 'MO'), monday = base - (wd - ws + 7) % 7 * DAY + k * 7 * DAY;
      if (monday > last + 7 * DAY) break;
      const set = (days ? days.map(x => (x[1] - ws + 7) % 7) : [(wd - ws + 7) % 7]).sort((a, b) => a - b);
      if (!set.every(x => { const c = byUTC(monday + x * DAY); return !okMonth(c[1]) || push(...c); })) break;
    } else if (r.FREQ === 'MONTHLY') {
      k = w.m - 1 + jump(31 * DAY) + n * step;
      const y = w.y + Math.floor(k / 12), m = k % 12 + 1;
      if (Date.UTC(y, m - 1, 1) > last + DAY) break;
      if (okMonth(m) && !inMonth(y, m).every(d => push(y, m, d))) break;
    } else if (r.FREQ === 'YEARLY') {
      const y = w.y + jump(366 * DAY) + n * step;
      if (Date.UTC(y, 0, 1) > last + DAY) break;
      if (!(months || [w.m]).every(m => inMonth(y, m).every(d => push(y, m, d)))) break;
    } else { push(w.y, w.m, w.d); break; }
  }
  return out;
}

let busy = false, tries = 0, again = 0; // again: kiedy ponowić nieudane pobranie
async function load(failed) {
  if (busy) return;
  busy = true;
  try { await fetchAll(failed); } finally { busy = false; }
}
async function fetchAll(failed) {
  if (!cals.length) { entities.set([]); return status(tr('Wpisz adres kalendarza'), false); }
  const now = Date.now();
  await Promise.all(cals.filter(c => !failed || c.error).map(async c => {
    try {
      const a = address(c.url);
      if (!a.url) throw new Error(tr('To nie jest adres iCal. ') + SECRET);
      const r = await http({ url: a.url, timeout: 40000 });
      if (a.shared && r.status !== 200) throw new Error(tr('To link do udostępniania, a ten kalendarz jest prywatny. ') + SECRET);
      if (r.status !== 200) throw new Error(r.status === 404 ? tr('Adres kalendarza jest nieprawidłowy') : tr('Serwer kalendarza odpowiedział błędem ') + r.status);
      if (!/BEGIN:VCALENDAR/i.test(r.body)) throw new Error(tr('Pod tym adresem nie ma kalendarza iCal'));
      c.events = parse(r.body, now - DAY, now + AHEAD); c.error = '';
    } catch (e) { c.error = String(e.message || e); }
  }));
  list = cals.flatMap(c => c.events).sort((a, b) => a.at - b.at || b.day - a.day);
  const bad = cals.find(c => c.error);
  tries = bad ? tries + 1 : 0;
  again = Date.now() + Math.min(15000 * 2 ** tries, 900000);
  status(bad ? bad.error : tr`Wydarzenia na 60 dni: ${list.length}`, !bad);
  show();
}

const dayNo = p => Math.round(Date.UTC(p.year, p.month - 1, p.day) / DAY);
function label(e, now) { // „14:30”, „jutro”, „pt.”, „12.01”
  const p = time.parts(e.at, ''), away = dayNo(p) - dayNo(time.parts(now, '')), hour = `${p.hour}:${two(p.minute)}`;
  const day = away <= 0 ? tr('dziś') : away === 1 ? tr('jutro') : away < 7 ? SHORT[p.weekday] : dayMonth(p.day, p.month);
  return { big: away <= 0 && !e.day ? hour : day, long: e.day ? day : `${day} ${hour}`, away };
}

const MONTHS = [tr('stycznia'), tr('lutego'), tr('marca'), tr('kwietnia'), tr('maja'), tr('czerwca'), tr('lipca'), tr('sierpnia'), tr('września'), tr('paźdz.'), tr('listopada'), tr('grudnia')];
// Widok na cały panel: data, najbliższe wydarzenie i trzy następne.
function view(next, first, now) {
  const p = time.parts(now, ''), rest = next.filter(e => e !== first), key = e => ({ top: e.at <= now && !e.day ? tr('teraz') : label(e, now).long, text: e.title });
  const back = { kind: 'tint', color: '#8C3B4A' }, keys = [{ top: SHORT[p.weekday], big: String(p.day), low: MONTHS[p.month - 1] }];
  if (first) {
    const l = label(first, now), left = Math.ceil((first.at - now) / 60000), live = left <= 0 && !first.day;
    keys.push({ text: first.title, color: '#FFD9A0' }, live ? { big: tr('teraz') } : first.day || left >= 720 ? { text: l.long } : { top: tr('za'), big: left < 60 ? left + ' min' : Math.round(left / 60) + ' h', low: l.big });
  } else keys.push({ text: tr('Brak wydarzeń') }, {});
  const pages = [{ back, keys: keys.concat(rest.slice(0, 3).map(key)) }];
  if (rest.length > 3) pages.push({ name: tr('Następne'), back, keys: rest.slice(3, 9).map(key) });
  return { name: tr('Kalendarz'), idle: !first, pages };
}

function show() {
  if (!cals.length) return;
  const now = Date.now(), next = list.filter(e => e.end > now || e.at > now), out = [], old = cals.every(c => c.error) && !list.length;
  const ent = (id, name, x) => out.push({ id, name, kind: 'value', icon: 'calendar', detail: tr('kalendarz'), link: tr('Przez internet'), state: old ? 'offline' : 'info', actions: [{ id: 'refresh', label: tr('Odśwież') }], ...x });
  const timed = next.filter(e => !e.day);
  const one = (id, name, e, more) => { if (!e) return ent(id, name, { ...more, big: '–', label: tr('Nic'), status: tr('Brak wydarzeń') }); const l = label(e, now), live = e.at <= now && !e.day; ent(id, name, { ...more, wrap: true, big: live ? tr('teraz') : l.long, label: e.title, status: `${live ? tr('Teraz') : l.long}: ${e.title}`, state: old ? 'offline' : live ? 'on' : 'info' }); };
  const first = timed[0] || next[0];
  one('next', tr('Następne wydarzenie'), first, { skip: !first || next.indexOf(first) < 5 }); // ekran sterowania pokazuje je zwykle na liście
  const today = next.filter(e => label(e, now).away <= 0).length;
  ent('today', tr('Wydarzenia dziś'), { of: 'next', skip: true, big: String(today), label: tr('dziś'), status: today ? tr`Dziś jeszcze: ${today}` : tr('Dziś nic więcej') });
  for (let i = 0; i < 5; i++) one('e' + i, tr`Wydarzenie ${i + 1}`, next[i], { of: 'next', skip: i > 0 && !next[i] });
  out[0].view = view(next, first, now);
  entities.set(out);
  boards.set('plan', tr('Kalendarz'), { title: tr('Najbliższe wydarzenia'), note: '', items: next.slice(0, 6).map(e => ({ icon: 'calendar', big: label(e, now).long, label: e.title })) });
  const min = +settings.remind || 0;
  for (const e of min ? timed : []) {
    const key = e.at + e.title;
    if (e.at > now && e.at - now <= min * 60000 && !reminded[key]) { reminded[key] = true; alert({ icon: 'calendar', big: label(e, now).big, text: e.title }); }
  }
}

module.exports = {
  async start() {
    await load(); setInterval(() => load(), 15 * 60000);
    // Tuż po włączeniu panelu nie ma jeszcze sieci, więc po nieudanym pobraniu próbujemy częściej.
    setInterval(() => { if (tries && Date.now() > again) load(true); }, 10000);
    setInterval(show, 20000);
  },
  action: () => load()
};
