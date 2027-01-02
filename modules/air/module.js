const API = 'https://api.gios.gov.pl/pjp-api/v1/rest', LIST = 'Lista stacji pomiarowych';
const COLORS = { 'Bardzo dobry': '#1f9d55', Dobry: '#7ab317', Umiarkowany: '#e6b800', Dostateczny: '#e67e00', 'Zły': '#c62828', 'Bardzo zły': '#7b1fa2' };
const SHORT = { 'Bardzo dobry': tr('B. dobre'), Dobry: tr('Dobre'), Umiarkowany: tr('Średnie'), Dostateczny: tr('Takie sobie'), 'Zły': tr('Złe'), 'Bardzo zły': tr('B. złe') };
// Widok na cały panel: jak pełny jest krąg, kolor tła, ocena i co z tego wynika.
const VIEW = { 'Bardzo dobry': [1, '#1F9D55', tr('Bardzo dobre powietrze'), tr('Można wietrzyć')], Dobry: [0.83, '#4E9A1E', tr('Dobre powietrze'), tr('Można wietrzyć')], Umiarkowany: [0.66, '#B58500', tr('Średnie powietrze'), tr('Wietrz krótko')],
  Dostateczny: [0.5, '#C26400', tr('Słabe powietrze'), tr('Wietrz krótko')], 'Zły': [0.33, '#B92B23', tr('Złe powietrze'), tr('Nie otwieraj okien')], 'Bardzo zły': [0.16, '#7B1FA2', tr('Bardzo złe powietrze'), tr('Nie otwieraj okien')] };
const get = async url => {
  const r = await http({ url, timeout: 20000 });
  if (r.status !== 200) throw new Error((url.startsWith(API) ? 'GIOŚ' : tr('Wyszukiwarka miejscowości')) + tr(' nie odpowiada, kod ') + r.status);
  return JSON.parse(r.body);
};
const far = (a, b) => { const r = Math.PI / 180, x = (b.lon - a.lon) * r * Math.cos((a.lat + b.lat) / 2 * r), y = (b.lat - a.lat) * r; return Math.sqrt(x * x + y * y) * 6371; };

// Miejscowość zapisujemy jako „nazwa, powiat, województwo”, bo wiele nazw się powtarza. Sama nazwa też działa.
const low = s => String(s || '').toLowerCase(), split = s => String(s || '').split(',').map(x => x.trim()).filter(Boolean);
async function places(text) {
  const [name, ...rest] = split(text);
  if (!name || name.length < 2) return [];
  for (const l of lang === 'pl' ? ['pl', 'en'] : ['en', 'pl']) { // miejscowość mogła zostać zapisana w drugim języku
    const list = ((await get(`https://geocoding-api.open-meteo.com/v1/search?count=50&language=${l}&name=` + encodeURIComponent(name))).results || [])
      .filter(g => g.country_code === 'PL' && rest.every(p => [g.admin1, g.admin2, g.admin3, g.admin4].some(a => low(a).startsWith(low(p)))));
    if (list.length || !rest.length) return list;
  }
  return [];
}
let known = null; // wszystkie stacje; lista zmienia się bardzo rzadko
async function near(city) {
  const p = (await places(city))[0];
  if (!p) throw Object.assign(new Error(tr('Nie znam takiej miejscowości w Polsce')), { final: true });
  const here = { lat: p.latitude, lon: p.longitude };
  if (!known) {
    let all = [], pages = 1;
    for (let i = 0; i < pages && i < 10; i++) { const j = await get(`${API}/station/findAll?page=${i}&size=500`); all = all.concat(j[LIST] || []); pages = +j.totalPages || 1; }
    known = all;
  }
  return known.map(s => ({ id: s['Identyfikator stacji'], name: s['Nazwa stacji'], km: far(here, { lat: +s['WGS84 φ N'], lon: +s['WGS84 λ E'] }) })).filter(s => s.km >= 0).sort((a, b) => a.km - b.km);
}
async function nearest() {
  const want = low(settings.station).trim(), all = await near(settings.city);
  if (want) {
    const s = all.find(x => x.name.toLowerCase().includes(want));
    if (!s) throw Object.assign(new Error(tr('Nie ma stacji o takiej nazwie. Najbliższe: ') + all.slice(0, 3).map(x => x.name).join('; ')), { final: true });
    return [s];
  }
  return all.slice(0, 6);
}
async function read(s) {
  const q = (await get(`${API}/aqindex/getIndex/${s.id}`)).AqIndex || {}, out = { index: q['Status indeksu ogólnego dla stacji pomiarowej'] ? q['Nazwa kategorii indeksu'] : '', values: {} };
  s.sensors = s.sensors || (await get(`${API}/station/sensors/${s.id}`))['Lista stanowisk pomiarowych dla podanej stacji'] || [];
  for (const k of ['PM10', 'PM2.5']) {
    for (const x of s.sensors.filter(y => y['Wskaźnik - wzór'] === k)) {
      try {
        const d = ((await get(`${API}/data/getData/${x['Identyfikator stanowiska']}`))['Lista danych pomiarowych'] || []).slice(0, 6).find(y => y['Wartość'] != null);
        if (d) { out.values[k] = { v: d['Wartość'], index: q['Nazwa kategorii indeksu dla wskażnika ' + k] || '' }; break; }
      } catch (e) { /* stanowisko ręczne nie ma bieżących danych */ }
    }
  }
  return out;
}
function publish(s, d) {
  const rows = [{ id: 'index', part: tr('Indeks'), name: tr('Jakość powietrza'), label: SHORT[d.index] || tr('Powietrze'), kind: 'value', icon: 'leaf', detail: s.name, state: 'info', color: COLORS[d.index] || '', status: d.index ? d.index.toLowerCase() : tr('Stacja nie podaje indeksu') }];
  for (const k in d.values) { const x = d.values[k], v = String(Math.round(x.v)); rows.push({ id: k.toLowerCase().replace('.', ''), of: 'index', part: k.replace('.', ','), name: tr('Pył ') + k.replace('.', ','), label: k.replace('.', ','), kind: 'value', icon: 'leaf', detail: s.name, state: 'info', color: COLORS[x.index] || '', big: v, status: `${v} µg/m³${x.index ? ', ' + x.index.toLowerCase() : ''}` }); }
  const pm = (k, max) => { const x = d.values[k]; return x ? { top: k.replace('.', ','), big: String(Math.round(x.v)), low: 'µg/m³', bar: Math.max(Math.min(x.v / max, 1), 0.02) } : { top: k.replace('.', ','), big: '–' }; };
  const [ring, color, name, advice] = VIEW[d.index] || [0, '#3B5B7A', tr('Brak indeksu'), ''];
  rows[0].view = { name: tr('Powietrze'), pages: [{ back: { kind: 'tint', color }, keys: [{ icon: 'leaf', ring }, { text: name }, { text: advice }, pm('PM10', 50), pm('PM2.5', 25), { top: tr('Stacja'), text: s.name }] }] };
  entities.set(rows);
}

module.exports = {
  async suggest(field, text, form) {
    if (field === 'station') {
      const city = String(form.city || '').trim();
      if (!city) return null;
      return (await near(city)).filter(s => low(s.name).includes(low(text))).slice(0, 12).map(s => ({ value: s.name, note: `${Math.round(s.km)} km` }));
    }
    if (text.length < 2) return null;
    return [...new Set((await places(text)).map(g => [g.name].concat([g.admin2, g.admin1].filter(Boolean)).join(', ')))].slice(0, 12).map(v => { const [name, ...rest] = split(v); return { value: v, label: name, note: rest.join(', ') }; });
  },
  async start() {
    if (!settings.city) return status(tr('Wpisz miejscowość'), false);
    let list = null, good = 0;
    for (;;) {
      let wait = 30;
      try {
        list = list || await nearest();
        let done = false;
        for (const s of list) { // najbliższa stacja może mierzyć tylko jeden składnik albo mieć awarię
          const d = await read(s);
          if (!d.index && !Object.keys(d.values).length) continue;
          publish(s, d); status(tr`Stacja: ${s.name}, ${Math.round(s.km)} km`); good = time.mono(); done = true; list = [s].concat(list.filter(x => x !== s));
          break;
        }
        if (!done) throw new Error(tr('Stacje w pobliżu nie podają teraz danych'));
      } catch (e) {
        status(String(e.message || e), false);
        if (e.final) return;
        if (!good || time.mono() - good > 3 * 3600000) entities.set([{ id: 'index', name: tr('Jakość powietrza'), kind: 'value', icon: 'leaf', state: 'offline', status: tr('Brak danych') }]);
        wait = good ? 5 : 0.5; // po włączeniu panelu sieć i zegar dopiero wstają
      }
      await sleep(wait * 60000);
    }
  }
};
