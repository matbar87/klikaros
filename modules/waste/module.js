// Dni liczymy jako numery od 1970 roku, bez godzin, żeby zmiana czasu niczego nie przesuwała.
const WEEK = ['niedziela', 'poniedziałek', 'wtorek', 'środa', 'czwartek', 'piątek', 'sobota']; // tłumaczone przy użyciu
const WEEK_EN = ['sunday', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday'];
const DAY = 86400000, WD = ['SU', 'MO', 'TU', 'WE', 'TH', 'FR', 'SA'];
const SHORT = [tr('nd.'), tr('pn.'), tr('wt.'), tr('śr.'), tr('czw.'), tr('pt.'), tr('sob.')], plain = s => s.toLowerCase().replace(/[ąćęłńóśźż]/g, c => 'acelnoszz'['ąćęłńóśźż'.indexOf(c)]);
const day = (y, m, d) => { const t = Date.UTC(y, m - 1, d), x = new Date(t); return x.getUTCMonth() === m - 1 && x.getUTCDate() === d ? t / DAY : NaN; };
const now = () => { const p = time.parts(Date.now(), ''); return { today: day(p.year, p.month, p.day), year: p.year, hour: p.hour }; };
const wday = n => (n + 4) % 7;
// Kolory pojemników według krajowego systemu segregacji.
const COLORS = [[/papier|makulat|paper|card/, '#1565c0'], [/szkl|glass/, '#2e7d32'], [/plast|metal|tworzyw|recycl/, '#f2c200'], [/bio|kuchen|trawa|zielon|food|garden|organic/, '#6d4c2f'], [/zmiesz|komunal|resztk|pozosta|general|residual|rubbish|trash/, '#3a3f45'], [/gabaryt|wielkogab|bulk/, '#7e57c2'], [/popio|ash(es)?$/, '#8d8d8d'], [/choink|christmas/, '#2e7d32']];
const color = name => (COLORS.find(c => c[0].test(plain(name))) || [0, ''])[1];
// Na ciemnym tle widoku te same pojemniki muszą być jaśniejsze.
const LIGHT = { '#1565c0': '#6FB1F2', '#2e7d32': '#6CCB72', '#f2c200': '#FFD84A', '#6d4c2f': '#D0A376', '#3a3f45': '#C3CCD2', '#7e57c2': '#B9A0EE', '#8d8d8d': '#CFCFCF' }, bin = name => LIGHT[color(name)] || '';
const cal = { items: [], error: '' };

// Wiersz terminów → funkcja, która podaje pierwszy termin nie wcześniejszy niż dany dzień.
function rule(text) {
  // Termin → funkcja, która dla danego dnia podaje najbliższą taką datę. Rok zgadujemy przy każdym pytaniu,
  // bo tuż po włączeniu panelu zegar pokazuje jeszcze dawną datę.
  const one = s => {
    const iso = /^(\d{4})-(\d\d)-(\d\d)$/.exec(s), m = /^(\d{1,2})\.(\d{1,2})\.?(\d{4})?$/.exec(s);
    const at = iso ? day(+iso[1], +iso[2], +iso[3]) : m && m[3] ? day(+m[3], +m[2], +m[1]) : NaN;
    if (at >= 0) return { at, next: d => at >= d ? at : undefined };
    if (iso || !m || m[3] || !(day(2028, +m[2], +m[1]) >= 0)) return null;
    return { next: d => { const y = new Date(d * DAY).getUTCFullYear(); return [0, 1, 2, 3, 4].map(i => day(y + i, +m[2], +m[1])).find(x => x >= d); } };
  };
  const every = /^(?:co|every)\s+(?:(\d+)\s+)?(dni|dzień|tydzień|tygodnie|tygodni|days?|weeks?)\s+(?:od|from)\s+([\d.-]+)$/i.exec(text); // oba języki, bo terminy zostają po zmianie
  if (every) {
    const n = +(every[1] || 1) * (/^(ty|we)/i.test(every[2]) ? 7 : 1), from = (one(every[3]) || {}).at; // bez roku nie wiadomo, który to tydzień
    return n > 0 && from >= 0 ? d => d <= from ? from : from + Math.ceil((d - from) / n) * n : null;
  }
  const days = text.split(/[,;\s]+/).filter(Boolean), names = days.map(x => { const p = plain(x).replace(/^(sobot|srod|niedziel)e$/, '$1a'); return Math.max(WEEK.findIndex(w => plain(w) === p), WEEK_EN.indexOf(p)); });
  if (days.length && names.every(x => x >= 0)) return d => { while (!names.includes(wday(d))) d++; return d; };
  const list = days.map(one);
  return list.length && list.every(Boolean) ? d => list.map(x => x.next(d)).filter(x => x >= 0).sort((a, b) => a - b)[0] : null;
}
const plan = [], bad = [];
for (const l of String(settings.plan || '').split('\n').map(x => x.trim()).filter(Boolean)) {
  const [name, ...rest] = l.split('|'), f = rule(rest.join('|').trim());
  if (f && name.trim()) plan.push({ name: name.trim(), next: f }); else bad.push(name.trim());
}

async function load() {
  const url = String(settings.url || '').trim().replace(/^webcals?:/i, 'https:');
  if (!url) return;
  try {
    const r = await http({ url, timeout: 20000 });
    if (r.status !== 200 || r.body.indexOf('BEGIN:VCALENDAR') < 0) throw new Error(tr('Pod tym adresem nie ma kalendarza iCal'));
    const by = {}, today = now().today;
    for (const b of r.body.replace(/\r?\n[ \t]/g, '').split('BEGIN:VEVENT').slice(1)) {
      const f = k => { const m = new RegExp(`^${k}(?:;[^:\\n]*)?:(.*)$`, 'm').exec(b); return m ? m[1].trim() : ''; };
      const at = /^(\d{4})(\d\d)(\d\d)(?:T(\d\d)(\d\d)(\d\d)(Z?))?/.exec(f('DTSTART')), name = f('SUMMARY').replace(/\\([,;\\])/g, '$1');
      if (!at || !name) continue;
      let first = day(+at[1], +at[2], +at[3]);
      if (at[7]) { const p = time.parts(Date.UTC(+at[1], +at[2] - 1, +at[3], +at[4], +at[5]), ''); first = day(p.year, p.month, p.day); }
      const days = by[name] = by[name] || [], q = f('RRULE');
      if (!q) { days.push(first); continue; }
      const r2 = Object.fromEntries(q.split(';').map(x => x.split('='))), step = +r2.INTERVAL || 1, u = /^(\d{4})(\d\d)(\d\d)/.exec(r2.UNTIL || ''), last = u ? day(+u[1], +u[2], +u[3]) : Infinity;
      if (r2.FREQ !== 'WEEKLY' && r2.FREQ !== 'DAILY') throw new Error(tr('Kalendarz używa powtórzeń, których moduł nie zna. Wpisz terminy ręcznie'));
      const skip = (b.match(/^EXDATE.*:(.*)$/gm) || []).flatMap(x => x.match(/\d{8}/g) || []).map(x => day(+x.slice(0, 4), +x.slice(4, 6), +x.slice(6))), wd = r2.BYDAY && r2.FREQ === 'WEEKLY' ? r2.BYDAY.split(',').map(x => WD.indexOf(x)) : [wday(first)];
      let left = +r2.COUNT || Infinity;
      const monday = first - (wday(first) + 6) % 7;
      for (let d = first; d <= Math.min(last, today + 400) && left > 0; d++) {
        const hit = r2.FREQ === 'DAILY' ? (d - first) % step === 0 : Math.floor((d - monday) / 7) % step === 0 && wd.includes(wday(d));
        if (hit) { left--; if (!skip.includes(d)) days.push(d); }
      }
    }
    cal.items = Object.keys(by).map(name => { const list = by[name].sort((a, b) => a - b); return { name, next: d => list.find(x => x >= d) }; });
    cal.error = '';
  } catch (e) { cal.error = String(e.message || e); }
}

const word = (d, t) => d === t ? tr('dziś') : d === t + 1 ? tr('jutro') : d < t + 7 ? tr(WEEK[wday(d)]) : (x => `${SHORT[wday(d)]} ${dayMonth(x.getUTCDate(), x.getUTCMonth() + 1)}`)(new Date(d * DAY));
const cap = s => s[0].toUpperCase() + s.slice(1);
// Reguły mają o tym powiedzieć wieczorem i rano, a nie o północy. key odróżnia wywozy dzień po dniu.
const soon = (list, t, hour) => [{ id: 'eve', label: tr('Wieczór przed wywozem'), on: hour >= (+settings.hour || 19) && list.some(x => x.eve), key: String(t) }, { id: 'day', label: tr('Ranek w dniu wywozu'), on: hour >= 7 && list.some(x => x.at === t), key: String(t) }];
let shown = '';
function tick() {
  const { today: t, hour } = now(), list = plan.concat(cal.items.filter(c => !plan.some(p => p.name === c.name))).map(p => ({ name: p.name, at: p.next(t), eve: p.next(t + 1) === t + 1 })).filter(p => p.at !== undefined).sort((a, b) => a.at - b.at);
  const rows = [], big = d => d - t < 2 ? '' : d - t < 100 ? d - t + tr(' dni') : '';
  if (list.length) {
    const at = list[0].at, same = list.filter(x => x.at === at).map(x => x.name);
    rows.push({ id: 'next', skip: true, name: tr('Najbliższy wywóz'), label: same.join(', '), wrap: true, kind: 'value', icon: 'trash', state: at - t < 2 ? 'on' : 'info', when: soon(list, t, hour), color: color(same[0]), big: big(at) || cap(word(at, t)), status: `${cap(word(at, t))}: ${same.join(', ')}` });
  }
  for (const x of list) rows.push({ id: 'k.' + x.name, of: 'next', name: x.name, kind: 'value', icon: 'trash', detail: tr('wywóz'), state: x.at - t < 2 ? 'on' : 'info', when: soon([x], t, hour), color: color(x.name), big: big(x.at) || cap(word(x.at, t)), status: cap(word(x.at, t)) });
  if (rows.length) {
    const back = { kind: 'tint', color: '#3E5A4C' }, three = a => a.map(x => ({ icon: 'trash', low: x.name, color: bin(x.name) })).concat([{}, {}, {}]).slice(0, 3).concat(a.map(x => x.at - t < 2 ? { text: cap(word(x.at, t)) } : { top: SHORT[wday(x.at)], big: String(x.at - t), low: tr('dni') }));
    rows[0].view = { name: tr('Wywóz śmieci'), idle: list[0].at - t > 1, pages: [{ back, keys: three(list.slice(0, 3)) }] };
    if (list.length > 3) rows[0].view.pages.push({ name: tr('Następne'), back, keys: three(list.slice(3, 6)) });
  }
  const s = JSON.stringify(rows);
  if (s !== shown) { shown = s; entities.set(rows); }
  status(bad.length ? tr('Nie rozumiem terminów: ') + bad.join(', ') : cal.error || (list.length ? tr`Najbliższy wywóz: ${word(list[0].at, t)}` : tr('Wpisz terminy wywozu')), !bad.length && !cal.error && list.length > 0);
  const due = list.filter(x => x.eve).map(x => x.name);
  if (settings.hour && hour >= +settings.hour && due.length && store.get('told') !== t) { store.set('told', t); alert({ icon: 'trash', big: tr('Jutro'), text: tr('Wystaw: ') + due.join(', ') }); }
}

module.exports = {
  suggest(field, text) {
    const has = s => plain(s).includes(plain(text));
    if (field === 'plan.0') return [tr('Papier'), tr('Szkło'), tr('Plastik i metale'), tr('Bio'), tr('Zmieszane'), tr('Gabaryty'), tr('Popiół'), tr('Elektrośmieci'), tr('Choinki')].filter(has).map(value => ({ value }));
    const p = time.parts(Date.now(), ''), today = `${p.day}.${String(p.month).padStart(2, '0')}.${p.year}`;
    return [{ value: tr('co 14 dni od ') + today, note: tr('zmień datę na dzień jednego z wywozów') }, { value: tr('co 28 dni od ') + today, note: tr('zmień datę na dzień jednego z wywozów') }].concat(WEEK.slice(1).concat(WEEK[0]).map(x => ({ value: tr(x), note: tr('w każdym tygodniu') }))).filter(x => has(x.value));
  },
  async start() {
    tick(); setInterval(tick, 20000);
    for (;;) { await load(); tick(); await sleep(cal.error ? 900000 : 12 * 3600000); }
  }
};
