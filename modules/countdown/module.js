// Dni liczymy jako numery od 1970 roku, bez godzin, żeby zmiana czasu niczego nie przesuwała.
const DAY = 86400000;
const day = (y, m, d) => { const x = new Date(Date.UTC(y, m - 1, d)); return x.getUTCMonth() === m - 1 && x.getUTCDate() === d ? x.getTime() / DAY : NaN; };
// Rocznica 29 lutego wypada w zwykłym roku 28 lutego.
const yearly = (y, m, d) => { const n = day(y, m, d); return !isNaN(n) ? n : m === 2 && d === 29 ? day(y, 2, 28) : NaN; };
const plain = s => s.toLowerCase().replace(/[ąćęłńóśźż]/g, c => 'acelnoszz'['ąćęłńóśźż'.indexOf(c)]);
const ICONS = [[/urodzin|imienin|prezent|birthday|swiet|wigili|christmas|mikolaj/, 'gift'], [/rocznic|slub|anniversar|wedding/, 'heart'], [/wakac|urlop|ferie|plaz|holiday|vacation/, 'sun'], [/szkol|egzamin|matur|school|exam/, 'calendar'], [/wyjazd|lot|podroz|trip|travel/, 'send'], [/auto|samoch|przeglad|ubezpiecz|oc\b|car|insur|inspect/, 'alert']];
const BIRTH = /urodzin|birthday/, AGAIN = /rocznic|anniversar|slub|wedding/;
const list = [], bad = [], used = {};
for (const l of String(settings.dates || '').split('\n').map(x => x.trim()).filter(Boolean)) {
  const [name, ...rest] = l.split('|').map(x => x.trim()), text = rest.join('').replace(/\s+/g, ''), iso = /^(\d{4})-(\d\d?)-(\d\d?)$/.exec(text), m = /^(\d{1,2})[./](\d{1,2})[./]?(\d{4})?$/.exec(text);
  const [y, mo, d] = iso ? [+iso[1], +iso[2], +iso[3]] : m ? [+m[3] || 0, +m[2], +m[1]] : [NaN];
  if (!name || isNaN(yearly(y || 2028, mo, d))) { bad.push(name || text); continue; }
  const p = plain(name), id = used[name] ? name + '+' : name;
  used[name] = true;
  list.push({ id, name, y, m: mo, d, birth: BIRTH.test(p), round: BIRTH.test(p) || AGAIN.test(p), icon: (ICONS.find(x => x[0].test(p)) || [0, 'calendar'])[1] });
}
const today = () => { const p = time.parts(Date.now(), ''); return { n: day(p.year, p.month, p.day), year: p.year, hour: p.hour }; };
function next(x, t) { // {at, years}: najbliższy termin i która to rocznica
  const once = x.y ? yearly(x.y, x.m, x.d) : NaN;
  if (x.y && (!x.round || once >= t.n)) return { at: once, years: 0 };
  const y = yearly(t.year, x.m, x.d) >= t.n ? t.year : t.year + 1;
  return { at: yearly(y, x.m, x.d), years: x.y ? y - x.y : 0 };
}
const days = n => n === 1 ? tr('dzień') : tr('dni');
let shown = '';
function tick() {
  const t = today(), rows = [], all = list.map(x => Object.assign({ left: 0 }, x, next(x, t))).map(x => Object.assign(x, { left: x.at - t.n })).sort((a, b) => (a.left < 0) - (b.left < 0) || a.left - b.left);
  const what = x => x.years ? x.birth ? tr`${x.years}. urodziny` : tr`${x.years}. rocznica` : '';
  const woken = t.hour >= (+settings.hour || 9); // reguły nie ruszają o północy
  const look = x => {
    const n = Math.abs(x.left), date = (d => dayMonth(d.getUTCDate(), d.getUTCMonth() + 1) + (x.left > 300 || x.left < 0 ? ' ' + d.getUTCFullYear() : ''))(new Date(x.at * DAY));
    return { icon: x.icon, label: x.name, wrap: true, kind: 'value', state: x.left === 0 || x.left === 1 ? 'on' : 'info', color: x.left < 0 ? '#A3211B' : '', big: x.left === 0 ? tr('Dziś') : x.left === 1 ? tr('Jutro') : x.left < 0 ? tr('po terminie') : `${n} ${days(n)}`,
      status: [x.left < 0 ? tr`${n} ${days(n)} po terminie` : x.left === 0 ? tr('Dziś') : x.left === 1 ? tr('Jutro') : tr`Za ${n} ${days(n)}`, date, what(x)].filter(Boolean).join(', '),
      when: [{ id: 'day', label: tr('Nadejdzie ten dzień'), on: x.left === 0 && woken }, { id: 'week', label: tr('Został tydzień'), on: x.left >= 0 && x.left <= 7 && woken }] };
  };
  const nearest = () => { // każda data osobno, także gdy poprzednia jeszcze trwa
    const near = all.filter(x => x.left >= 0 && x.left <= 7), due = near.filter(x => x.left === 0);
    return look(all[0]).when.map(w => Object.assign(w, w.id === 'day' ? { on: woken && due.length > 0, key: String(t.n) } : { on: woken && near.length > 0, key: near.length ? String(near[near.length - 1].at) : '' }));
  };
  if (all.length > 1) rows.push(Object.assign({ id: 'next', skip: true, name: tr('Najbliższa data') }, look(all[0]), { when: nearest() }));
  for (const x of all) rows.push(Object.assign({ id: 'd.' + x.id, of: all.length > 1 ? 'next' : undefined, name: x.name, part: x.name, detail: tr('odliczanie') }, look(x)));
  const s = JSON.stringify(rows);
  if (s !== shown) { shown = s; entities.set(rows); }
  status(bad.length ? tr('Nie rozumiem daty: ') + bad.join(', ') : all.length ? `${all[0].name}: ${look(all[0]).status}` : tr('Dodaj pierwszą datę'), !bad.length && all.length > 0);
  if (!settings.before || t.year < 2026 || t.hour < +settings.hour) return; // tuż po włączeniu zegar może pokazywać dawną datę
  const told = store.get('told') || {}, due = all.filter(x => x.left === +settings.before && told[x.id] !== x.at);
  if (!due.length) return;
  const keep = {}; for (const x of all) if (told[x.id] >= t.n) keep[x.id] = told[x.id];
  for (const x of due) keep[x.id] = x.at;
  store.set('told', keep);
  alert({ icon: due[0].icon, big: due[0].left === 0 ? tr('Dziś') : due[0].left === 1 ? tr('Jutro') : `${due[0].left} ${days(due[0].left)}`, text: due.map(x => x.name).join(', ') });
}
module.exports = {
  suggest(field, text) { return [tr('Wakacje'), tr('Urodziny'), tr('Rocznica ślubu'), tr('Przegląd auta'), tr('Ubezpieczenie auta'), tr('Wigilia'), tr('Ferie'), tr('Urlop')].filter(x => plain(x).includes(plain(text))).map(value => ({ value })); },
  start() { tick(); setInterval(tick, 20000); }
};
