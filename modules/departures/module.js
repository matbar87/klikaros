const HEAD = { 'User-Agent': 'panel-ajazz/1.0' }, plain = s => String(s || '').toLowerCase();
const known = store.get('stops') || {};
const rows = String(settings.stops || '').split('\n').map(l => l.split('|').map(x => x.trim())).filter(l => l[0]).slice(0, 6).map((l, i) => ({
  id: 'p' + (i + 1), ask: l[0], lines: plain(l[1]).split(/[,;\s]+/).filter(Boolean), way: plain(l[2]), walk: Math.max(0, parseInt(l[3]) || 0), list: [], error: '', ok: 0
}));
let api = '/api/v6/stoptimes';

async function get(path) {
  const r = await http({ url: 'https://api.transitous.org' + path, headers: HEAD, timeout: 15000 });
  if (r.status === 429) throw Object.assign(new Error(tr('Transitous prosi o rzadsze pytania')), { slow: true });
  if (r.status !== 200) throw Object.assign(new Error(tr('Transitous nie odpowiada, kod ') + r.status), { status: r.status });
  return JSON.parse(r.body);
}
async function stop(s) {
  if (known[s.ask]) return known[s.ask];
  const list = await get('/api/v1/geocode?type=STOP&language=' + lang + '&text=' + encodeURIComponent(s.ask));
  const m = list.find(x => x.type === 'STOP' && (x.country || 'PL') === 'PL') || list.find(x => x.type === 'STOP');
  if (!m) throw Object.assign(new Error(tr('Nie znam przystanku: ') + s.ask), { final: true });
  known[s.ask] = { id: m.id, name: full(m) }; store.set('stops', known);
  return known[s.ask];
}
const full = m => { const town = (m.areas || []).find(a => a.default) || (m.areas || [])[0]; return m.name + (town && !m.name.includes(town.name) ? ', ' + town.name : ''); };
async function board(id, n) {
  const q = `?n=${n}&withAlerts=false&stopId=${encodeURIComponent(id)}`;
  try { return (await get(api + q)).stopTimes || []; } catch (e) {
    if (e.status !== 404 || api.includes('v1/')) throw e;
    api = '/api/v1/stoptimes'; return (await get(api + q)).stopTimes || [];
  }
}
let asked = {}; // linie i kierunki ostatnio podpowiadanego przystanku
async function load(s) {
  const p = await stop(s), all = await board(p.id, s.lines.length || s.way ? 60 : 20);
  s.name = p.name; s.error = ''; s.ok = Date.now(); s.live = false;
  s.list = all.filter(t => !t.cancelled && !t.tripCancelled && t.place && (t.place.departure || t.place.scheduledDeparture)).map(t => ({
    at: Date.parse(t.place.departure || t.place.scheduledDeparture), plan: Date.parse(t.place.scheduledDeparture || t.place.departure), line: t.routeShortName || t.displayName || '?', to: t.headsign || '', live: !!t.realTime
  })).filter(t => (!s.lines.length || s.lines.includes(plain(t.line))) && (!s.way || plain(t.to).includes(s.way)));
}
function publish() {
  const out = [];
  for (const s of rows) {
    const now = Date.now(), old = now - s.ok > 1800000, next = s.list.filter(t => t.at - now > s.walk * 60000 - 30000).slice(0, 5), name = s.name || s.ask;
    const say = t => { const m = Math.max(0, Math.round((t.at - now) / 60000)), p = time.parts(t.at, ''); return m < 60 ? (m < 1 ? tr('teraz') : m + ' min') : `${p.hour}:${String(p.minute).padStart(2, '0')}`; };
    for (let i = 0; i < 5; i++) {
      const t = next[i], late = t ? Math.round((t.at - t.plan) / 60000) : 0;
      const which = [tr('najbliższy odjazd'), tr('drugi odjazd'), tr('trzeci odjazd'), tr('czwarty odjazd'), tr('piąty odjazd')][i];
      out.push({ id: `${s.id}.${i}`, of: i ? `${s.id}.0` : undefined, skip: i > 0 && !t, part: which[0].toUpperCase() + which.slice(1), name: `${name}: ${which}`, label: t ? `${t.line} ${t.to}`.trim() : tr('Brak'), kind: 'value', icon: 'bus', detail: tr('odjazdy'), state: old ? 'offline' : t ? (t.at - now < (s.walk + 3) * 60000 ? 'on' : 'info') : 'info', big: t && !old ? say(t) : '',
        status: s.error && old ? s.error : t ? `${t.line} → ${t.to}: ${say(t)}${t.live ? (late > 0 ? tr`, spóźniony ${late} min` : tr(', na czas')) : tr(', według rozkładu')}` : tr('Brak odjazdów w najbliższym czasie') });
    }
    s.live = next.some(t => t.live);
    const pair = list => list.map(t => ({ big: t.line, low: t.to, color: '#FFD23F' })).concat([{}, {}, {}]).slice(0, 3).concat(list.map(t => { const late = Math.round((t.at - t.plan) / 60000); return { big: say(t), low: t.live ? late > 0 ? '+' + late + ' min' : tr('na czas') : tr('z rozkładu') }; }));
    const back = { kind: 'tint', color: '#2B4C8C' }, near = old ? [] : next, pages = [{ back, keys: near.length ? pair(near.slice(0, 3)) : [{ icon: 'bus' }, { text: name }, { text: tr('Brak odjazdów') }] }];
    if (near.length > 3) pages.push({ name: tr('Następne'), back, keys: pair(near.slice(3)) });
    out.find(x => x.id === s.id + '.0').view = { name: tr('Odjazdy: ') + name, idle: !near.length, pages };
    boards.set(s.id, name, { title: name, note: tr('Odjazdy, dane: transitous.org'), items: s.list.filter(t => t.at > now).slice(0, 6).map(t => ({ icon: 'bus', big: say(t), label: `${t.line} ${t.to}` })) });
  }
  entities.set(out);
  const bad = rows.find(s => s.error);
  status(!rows.length ? tr('Wpisz przystanek') : bad ? bad.error : tr('Przystanki: ') + rows.map(s => s.name || s.ask).join('; '), rows.length > 0 && !bad);
}

module.exports = {
  async suggest(field, text, form) {
    if (field === 'stops.0') {
      if (text.length < 3) return null;
      const list = (await get('/api/v1/geocode?type=STOP&language=' + lang + '&text=' + encodeURIComponent(text))).filter(m => m.type === 'STOP'), out = {};
      for (const m of list.filter(m => (m.country || 'PL') === 'PL').concat(list.filter(m => (m.country || 'PL') !== 'PL'))) {
        const name = full(m).replace(/\|/g, ' ');
        if (!out[name]) { out[name] = { value: name, note: (m.country || 'PL') === 'PL' ? '' : m.country }; known[name] = { id: m.id, name }; }
      }
      store.set('stops', known); // po wybraniu z listy ma zostać dokładnie ten przystanek
      return Object.values(out).slice(0, 10);
    }
    const ask = String(form.row[0] || '').trim();
    if (!ask) return null;
    if (asked.name !== ask) asked = { name: ask, list: (await board((await stop({ ask })).id, 60)).map(t => ({ line: t.routeShortName || t.displayName || '', to: t.headsign || '' })) };
    if (field === 'stops.2') {
      const out = {};
      for (const t of asked.list) if (t.to && plain(t.to).includes(plain(text))) (out[t.to] = out[t.to] || new Set()).add(t.line);
      return Object.keys(out).map(to => ({ value: to, note: tr('linie: ') + [...out[to]].join(', ') }));
    }
    const parts = text.split(/[,;]\s*/), last = plain(parts.pop()), lines = [...new Set(asked.list.map(t => t.line))].filter(l => l && !parts.includes(l) && plain(l).startsWith(last));
    return lines.sort((a, b) => a.localeCompare(b, 'pl', { numeric: true })).map(l => ({ value: parts.concat(l).join(', '), label: l, note: [...new Set(asked.list.filter(t => t.line === l).map(t => t.to))].slice(0, 2).join(' / ') }));
  },
  async start() {
    for (const k in known) if (!rows.some(s => s.ask === k)) delete known[k];
    publish();
    if (!rows.length) return;
    setInterval(publish, 10000);
    let early = 10; // po włączeniu panelu sieć i zegar dopiero wstają, więc pierwsze próby są częstsze
    for (;;) { // serwis utrzymują wolontariusze, więc pytamy tylko tak często, jak to coś zmienia
      let slow = false;
      for (const s of rows) {
        if (s.dead) continue;
        try { await load(s); } catch (e) { s.error = String(e.message || e); s.dead = e.final; slow = slow || e.slow; }
        publish();
      }
      await sleep(!slow && early-- > 0 && rows.some(s => s.error && !s.dead) ? 30000 : slow ? 900000 : rows.some(s => s.live) ? 60000 : 300000);
    }
  }
};
