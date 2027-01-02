// Konfigurator bez bibliotek i bez kroku budowania.
import english from './en.js';

// Teksty w kodzie są polskie. tr('tekst') i tr`tekst ${x}` podają je w języku systemu, który serwer wpisuje w <html lang>.
const lang = document.documentElement.lang;
function tr(s, ...v) {
  const key = typeof s === 'string' ? s : s.reduce((a, x, i) => a + '{' + i + '}' + x);
  const text = lang === 'en' && Object.hasOwn(english, key) ? english[key] : key;
  return v.length ? text.replace(/\{(\d)\}/g, (m, i) => v[i - 1]) : text;
}
const $ = s => document.querySelector(s);
const app = $('#app');
const clone = x => JSON.parse(JSON.stringify(x));

// h('div.klasa', {onclick}, ...dzieci) tworzy element. Tekst zawsze trafia jako tekst, nigdy jako HTML.
function h(tag, props, ...kids) {
  const [name, ...cls] = tag.split('.');
  const el = document.createElement(name);
  if (cls.length) el.className = cls.join(' ');
  for (const [k, v] of Object.entries(props || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'class') el.className += ' ' + v;
    else if (['value', 'checked', 'selected', 'disabled'].includes(k)) el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  el.append(...nodes(kids));
  return el;
}
const nodes = kids => kids.flat(9).filter(x => x !== null && x !== undefined && x !== false);
const put = (el, ...kids) => el.replaceChildren(...nodes(kids));

// Do Raspberry Pi może być podpiętych kilka ekranów; każde zapytanie mówi, o który chodzi.
let screen = sessionStorage.getItem('ekran') || '';
const at = path => screen ? path + (path.includes('?') ? '&' : '?') + 'screen=' + encodeURIComponent(screen) : path;
function pickScreen(id) { screen = id; if (id) sessionStorage.setItem('ekran', id); else sessionStorage.removeItem('ekran'); }

async function api(method, path, data) {
  let r;
  try {
    r = await fetch('/api/' + at(path), { method, headers: { 'X-Ajazz': '1', 'Content-Type': 'application/json' }, body: data === undefined ? undefined : typeof data === 'string' || data instanceof Blob ? data : JSON.stringify(data) });
  } catch (e) { throw Object.assign(new Error(tr('Brak połączenia z panelem')), { lost: true }); }
  const j = await r.json().catch(() => ({ error: tr('Błąd ') + r.status }));
  if (r.status === 401) { boot(); throw new Error(tr('Zaloguj się ponownie')); }
  if (!r.ok) throw new Error(cap(j.error));
  return j;
}
const cap = s => s ? s[0].toUpperCase() + s.slice(1) : s;

let toastTimer;
function toast(text, bad) {
  const t = $('#toast');
  t.textContent = text; t.className = 'show' + (bad ? ' bad' : '');
  clearTimeout(toastTimer); toastTimer = setTimeout(() => t.className = '', bad ? 6000 : 3000);
}
// Przycisk, który blokuje się na czas pracy, pokazuje, że coś się dzieje, i zgłasza błąd.
function act(label, cls, fn, props) {
  const b = h('button.btn', { type: 'button', class: cls, ...props, onclick: async () => {
    b.disabled = true; b.classList.add('busy'); b.setAttribute('aria-busy', 'true');
    try { await fn(); } catch (e) { toast(e.message, true); } finally { b.disabled = false; b.classList.remove('busy'); b.removeAttribute('aria-busy'); }
  } }, label);
  return b;
}
const field = (label, input, help) => h('label.f', null, h('span', null, label), input, help && h('small', null, help));
const options = (list, value) => list.map(o => h('option', { value: o[0], selected: String(o[0]) === String(value) }, o[1]));
const reveal = (...inputs) => h('label.check', null, h('input', { type: 'checkbox', onchange: e => inputs.forEach(i => { i.type = e.target.checked ? 'text' : 'password'; }) }), tr('Pokaż hasło'));
const select = (list, value, onchange) => h('select', { onchange: e => onchange && onchange(e.target.value) }, options(list, value));

// ---- stan ----
let cfg, view, ents = [], byId = {}, layout, dirty = false, page = 0, sel = { t: 'k', i: 0 }, look = 'on', mods = [], views = [];
let live = [], events, lost = false, tab = 'uklad';

const MODULE = id => id.split(':')[0];
const modName = id => MODULE(id) === 'core' ? 'Panel' : (mods.find(m => m.id === MODULE(id)) || { name: MODULE(id) }).name;

async function loadState() {
  const s = await api('GET', 'state'), rev = view && view.layout;
  if (layout && rev !== undefined && rev !== s.view.layout) await panelEdited();
  view = s.view; view.cardFailed = s.cardFailed; ents = s.entities; byId = Object.fromEntries(ents.map(e => [e.id, e]));
  const now = s.modules || {};
  if (mods.length !== Object.keys(now).length || mods.some(m => !now[m.id])) mods = await api('GET', 'modules'); // coś doszło albo ubyło
  else for (const m of mods) Object.assign(m, { busy: false }, now[m.id]);
  for (const f of live) f();
}
// Klawisze zmieniono na samym panelu.
async function panelEdited() {
  const now = await api('GET', 'config');
  if (JSON.stringify(now.shape) !== JSON.stringify(cfg.shape)) { // klawiszy jest teraz inna liczba
    cfg = now; layout = clone(cfg.layout); dirty = false; page = 0; sel = { t: 'k', i: 0 }; look = null;
    return setTimeout(draw);
  }
  cfg.layout = now.layout; cfg.screens = now.screens;
  if (dirty) return toast(tr('Klawisze zmieniono na panelu. Zapis w przeglądarce zastąpi te zmiany.'), true);
  const open = page !== SAVER && layout.pages[page] && layout.pages[page].id; // strony też mogły się zmienić
  layout = clone(cfg.layout);
  if (open) { page = layout.pages.findIndex(p => p.id === open); if (page < 0) { page = 0; sel = { t: 'k', i: 0 }; } }
  setTimeout(() => { if (tab === 'uklad' && !dirty) draw(); });
}
let loading = false, again = false;
async function onEvent() {
  if (loading) { again = true; return; }
  loading = true;
  try { do { again = false; await loadState(); } while (again); } catch (e) { /* ponowi się przy następnym zdarzeniu */ } finally { loading = false; }
}

// ---- wejście ----
async function boot(forgot) {
  if (events) { events.close(); events = null; }
  let s;
  try { s = await (await fetch('/api/session')).json(); } catch (e) {
    put(app, h('div.gate', null, h('h1', null, tr('Czekam na panel')), h('p.dim', null, tr('Strona połączy się sama, gdy panel będzie gotowy.'))));
    return setTimeout(boot, 2000);
  }
  if (s.lang && s.lang !== lang && sessionStorage.getItem('lang') !== s.lang) { // ktoś zmienił język na innym urządzeniu
    sessionStorage.setItem('lang', s.lang);
    return location.reload();
  }
  if (s.wifiSetup) return wifiGate(s);
  if (s.first || forgot === true) return codeGate(s);
  if (!s.auth) return loginGate();
  await loadConfig();
  listen();
  route();
}
// keep zostawia niezapisane zmiany układu, jeśli ekran ma nadal te same klawisze.
async function loadConfig(keep) {
  const mine = keep && dirty && { layout, view, shape: JSON.stringify(cfg.shape), screen };
  const get = () => Promise.all([api('GET', 'config'), api('GET', 'modules'), api('GET', 'views')]);
  try { [cfg, mods, views] = await get(); } catch (e) { if (!screen || e.lost) throw e; pickScreen(''); [cfg, mods, views] = await get(); } // ten ekran ktoś usunął
  if (!cfg.screens.some(x => x.id === screen)) { pickScreen(cfg.screens[0].id); [cfg, mods, views] = await get(); }
  if (mine && mine.screen === screen && mine.shape === JSON.stringify(cfg.shape)) ({ layout, view } = mine);
  else { layout = clone(cfg.layout); dirty = false; view = null; }
  await loadState();
}
// Przejście do innego ekranu podpiętego do tego samego Raspberry Pi.
async function openScreen(id, to) {
  if (id !== screen) {
    if (dirty && !confirm(tr('Porzucić niezapisane zmiany tego ekranu?'))) return;
    pickScreen(id); page = 0; sel = { t: 'k', i: 0 }; look = null;
    await loadConfig();
  }
  if (to && location.hash !== '#' + to) location.hash = '#' + to; else route();
}
function listen() {
  if (events) events.close();
  events = new EventSource('/api/events');
  const say = gone => { if (lost !== gone) { lost = gone; for (const f of live) f(); } };
  events.onopen = () => say(false); events.onerror = () => say(true);
  events.onmessage = onEvent; // przychodzi też zaraz po połączeniu
}
// Telefon usypia stronę w tle, a po powrocie ma być widać, co się w tym czasie zmieniło.
document.addEventListener('visibilitychange', () => { if (!document.hidden && events) { if (events.readyState === 2) listen(); else onEvent(); } });

function gate(title, ...kids) { put(app, h('form.gate', { onsubmit: e => e.preventDefault() }, h('img.logo', { src: 'icon.svg', alt: '', width: 64, height: 64 }), h('h1', null, title), ...kids)); }

const LANGS = [['en', 'English'], ['pl', 'Polski']];
async function setLang(code) { await api('PUT', 'lang', { lang: code }); location.reload(); }
// Przed ustawieniem hasła język wybiera się na pierwszej stronie, potem w zakładce System.
const langPick = s => s.first && h('div.seg', { role: 'group', 'aria-label': 'Language / Język' }, LANGS.map(([id, name]) =>
  h('button', { type: 'button', lang: id, 'aria-pressed': String(id === lang), onclick: () => id !== lang && setLang(id).catch(e => toast(e.message, true)) }, name)));

function wifiGate(s) {
  const nets = s.networks || [];
  const ssid = h('input', { value: nets.length ? nets[0].ssid : '', autocapitalize: 'none' }), pass = h('input', { type: 'password', autocomplete: 'off' });
  gate(tr('Podłącz panel do Wi‑Fi'),
    langPick(s),
    s.error && h('p.err', null, s.error),
    trouble(s),
    h('p.dim', null, tr('Telefon jest teraz połączony z siecią panelu. Wybierz swoją sieć domową. Raspberry Pi Zero i 3B widzą tylko sieci 2,4 GHz.')),
    nets.length ? field(tr('Sieć'), select(nets.map(n => [n.ssid, n.ssid]).concat([['', tr('Inna sieć…')]]), nets[0].ssid, v => { ssid.value = v; ssid.parentNode.hidden = !!v; })) : null,
    (() => { const f = field(tr('Nazwa sieci'), ssid); f.hidden = nets.length > 0; return f; })(),
    field(tr('Hasło do Wi‑Fi'), pass), reveal(pass),
    act(tr('Połącz'), 'main', async () => {
      await api('POST', 'wifi', { ssid: ssid.value, password: pass.value });
      gate(tr('Panel łączy się z siecią'), h('p', null, tr`Połącz telefon z siecią ${ssid.value} i otwórz `, h('a', { href: 'http://klikaros.local' }, 'http://klikaros.local'), '.'),
        h('p.dim', null, tr('Jeśli hasło było złe, po chwili na panelu znowu pojawi się sieć KlikarOS-Setup.')));
    }));
}

// Gdy panel milczy, tylko ta strona może powiedzieć dlaczego.
function trouble(s) {
  if (!s.why) return null;
  const text = h('textarea', { rows: 8, readonly: true, 'aria-label': tr('Diagnoza') }); text.value = s.report;
  return h('div.sec', null, h('b', null, tr('Panel nie odpowiada')), h('p', { style: 'white-space:pre-line' }, s.why),
    h('details', null, h('summary', null, tr('Pełna diagnoza')), h('div.f', null, text),
      act(tr('Zaznacz i skopiuj'), 'small', () => { text.focus(); text.select(); if (document.execCommand('copy')) toast(tr('Skopiowano')); })));
}

function codeGate(s) {
  const first = s.first === true, panel = s.panel, homes = first && s.homes || [];
  const code = h('input.code', { inputmode: 'numeric', maxlength: 8, autocomplete: 'off' });
  const pass = h('input', { type: 'password', autocomplete: 'new-password' }), name = h('input', { maxlength: 30, placeholder: tr('np. Kuchnia') });
  let to = homes.length ? homes[0].id : '';
  const title = p => p.name || p.addr, role = (id, head, text) => h('label.pick', null, h('input', { type: 'radio', name: 'rola', checked: to === id, onchange: () => { to = id; show(); } }), h('span', null, h('b', null, head), h('small', null, text)));
  const own = field('', pass, ''), label = own.firstChild, help = own.lastChild, where = h('small'), named = h('div.f', null, field(tr('Nazwa tego panelu'), name), where);
  const show = () => {
    const p = homes.find(x => x.id === to), slug = name.value.trim() && address(name.value);
    label.textContent = p ? tr`Hasło do konfiguratora panelu ${title(p)}` : tr('Nowe hasło do konfiguratora');
    help.textContent = p ? tr('To samo hasło będzie działać na obu panelach.') : tr('Co najmniej 8 znaków.');
    pass.autocomplete = p ? 'current-password' : 'new-password'; named.hidden = !homes.length;
    where.textContent = slug ? tr`Otworzysz go pod adresem ${slug}` : '';
  };
  name.addEventListener('input', show);
  gate(!panel ? first ? tr('Ustaw ten panel') : tr('Ustaw hasło') : first ? tr('Przepisz kod z panelu') : tr('Ustaw nowe hasło'),
    langPick(s),
    h('p.dim', null, panel ? tr('Kod świeci na sześciu klawiszach. Jeśli go nie widzisz, wpisz hasło z pliku HASLO.txt na karcie.')
      : first ? tr('Kodu nie ma gdzie pokazać, więc wpisz 12345678 i ustaw własne hasło. Ekran na złączu GPIO wybierzesz w następnym kroku.') : tr('Wpisz osiem cyfr z pliku HASLO.txt na karcie.')),
    trouble(s),
    field(tr('Kod'), code),
    homes.length > 0 && h('fieldset', null, h('legend', null, tr('Jak ma działać ten panel?')),
      homes.map(p => role(p.id, tr`Dołącz do panelu ${title(p)}`, tr('Od razu ma wszystkie jego urządzenia. Nie logujesz się drugi raz.'))),
      role('', tr('Działaj samodzielnie'), tr('Własne moduły i logowania. Działa też, gdy tamten panel jest wyłączony.'))),
    named, own, reveal(pass),
    act(tr('Dalej'), 'main', async () => {
      const q = { code: code.value.trim(), password: pass.value, timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone };
      if (to) { await api('POST', 'join', { ...q, id: to, name: name.value.trim() }); location.hash = panel ? '#uklad' : '#system/ekrany'; return waitForReboot(); }
      await api('POST', 'password', q);
      if (homes.length && name.value.trim()) await api('PUT', 'home', { name: name.value.trim() }).catch(e => toast(e.message, true));
      location.hash = !first ? '#uklad' : panel ? '#sklep' : '#system/ekrany'; boot();
    }), panel && act(tr('Pokaż kod jeszcze raz'), '', () => api('POST', 'code')));
  show();
  api('POST', 'code').catch(e => toast(e.message, true));
  code.focus();
}
// Tak samo jak home.Slug na serwerze.
const address = n => 'klikaros-' + n.trim().toLowerCase().replace(/[ąćęłńóśźżäöüéè]/g, c => 'acelnoszzaouee'['ąćęłńóśźżäöüéè'.indexOf(c)]).replace(/[^a-z0-9]+/g, '-').slice(0, 30).replace(/^-+|-+$/g, '') + '.local';

function loginGate() {
  const pass = h('input', { type: 'password', autocomplete: 'current-password' });
  const go = act(tr('Zaloguj'), 'main', async () => { await api('POST', 'login', { password: pass.value }); boot(); }, { type: 'submit' });
  gate('KlikarOS', field(tr('Hasło'), pass, tr('To hasło do konfiguratora ustawione przy pierwszym uruchomieniu panelu. Jeśli go nie pamiętasz, panel pokaże kod i ustawisz nowe.')), go, h('button.btn', { type: 'button', onclick: () => boot(true) }, tr('Nie pamiętam hasła')));
  pass.focus();
}

// ---- rama ----
const TABS = [['uklad', tr('Układ')], ['urzadzenia', tr('Urządzenia')], ['reguly', tr('Reguły')], ['sklep', tr('Sklep')], ['system', 'System']];
// Na telefonie i tablecie ustawienia otwierają się jako arkusz nad stroną; przycisk Wstecz go zamyka.
const small = matchMedia('(max-width:1180px)'), touchy = matchMedia('(pointer:coarse)');
let part = ''; // otwarty dział zakładki System
let sheet = false, wantSheet = location.hash === '#sklep' && !!sessionStorage.getItem('modul'); // telefon mógł wyładować stronę w tle
function setSheet(on) { sheet = on; document.body.classList.toggle('sheet', on); }
function openSheet(root) {
  if (!small.matches) return;
  if (!sheet) { setSheet(true); history.pushState({ sheet: 1 }, ''); }
  const el = (root || document).querySelector('.pane'); if (el) el.scrollTop = 0;
}
const sheetBar = text => h('div.bar', null, h('button.btn.small', { type: 'button', onclick: () => sheet && history.back() }, text));
window.addEventListener('popstate', () => { if (sheet) { setSheet(false); sessionStorage.removeItem('modul'); if (tab === 'uklad') soft(); } });

function route() {
  const [to, sub] = location.hash.slice(1).split('/');
  tab = to === 'lista' || TABS.some(t => t[0] === to) ? to : 'uklad'; part = sub ? decodeURIComponent(sub) : '';
  if (tab !== 'reguly' && part !== 'noc') rule = null; // z reguły można zajrzeć do godzin nocnych i wrócić
  setSheet(false);
  draw();
  scrollTo(0, 0);
  if (wantSheet) openSheet();
  wantSheet = false;
}
function draw() {
  live = [];
  const old = document.querySelector('.pane'), top = old ? old.scrollTop : 0;
  const dot = h('span.dot', { 'aria-hidden': 'true' }), st = h('span');
  live.push(() => { dot.className = 'dot' + (view.panel && !lost ? ' on' : ''); st.textContent = lost ? tr('Brak połączenia z panelem') : view.replug ? tr('Wyjmij i włóż wtyczkę panelu') : view.panel ? tr('Panel podłączony') : view.stuck ? tr('Panel zawieszony') : tr('Panel odłączony'); });
  const cardBar = h('div.locked.cardbar', { role: 'alert' }, h('span', null, tr('Karta pamięci przestała działać, więc nic się teraz nie zapisuje. Odłącz zasilacz Raspberry Pi, sprawdź, czy karta jest włożona do końca, i podłącz go ponownie.')), h('p.hint', null, tr('Jeśli to się powtarza, użyj mocniejszego zasilacza i innego kabla. Gdy to nie pomoże, wymień kartę.')));
  live.push(() => { cardBar.hidden = !view.cardFailed; });
  const ringBar = h('div.locked.cardbar', { role: 'alert' }, h('div.row.between', null, h('span', null, tr('Sygnał gra, aż ktoś zareaguje.')), act(tr('Ucisz'), 'small', () => api('POST', 'hush', {}))));
  live.push(() => { ringBar.hidden = !view.ring; });
  const main = { uklad: drawLayout, urzadzenia: drawDevices, reguly: drawRules, lista: drawList, sklep: drawShop, system: drawSystem }[tab]();
  put(app, h('header', null, h('b', null, h('img', { src: 'icon.svg', alt: '', width: 32, height: 32 }), 'KlikarOS' + (cfg.home.name ? ' · ' + cfg.home.name : '')),
    h('nav', { 'aria-label': tr('Główna') }, TABS.map(t => h('a', { href: '#' + t[0], 'aria-current': t[0] === tab || t[0] === 'urzadzenia' && tab === 'lista' ? 'page' : undefined }, t[1]))),
    h('span.st', null, dot, st)), cardBar, ringBar, (tab === 'uklad' || tab === 'urzadzenia') && screenBar(), main);
  for (const f of live) f();
  const pane = document.querySelector('.pane'); if (pane) pane.scrollTop = top;
}
// Wybór ekranu, gdy jest ich kilka. Moduły, reguły i listy są wspólne dla wszystkich.
function screenBar() {
  if (cfg.screens.length < 2) return null;
  return h('div.screens', { role: 'group', 'aria-label': tr('Ekran') }, cfg.screens.map(x => h('button', { type: 'button', 'aria-pressed': String(x.id === screen), onclick: () => x.id !== screen && openScreen(x.id).catch(e => toast(e.message, true)) }, x.name)));
}
window.addEventListener('hashchange', () => cfg && route());
window.addEventListener('beforeunload', e => { if (dirty) e.preventDefault(); });

// ---- układ ----
const change = f => { f(); dirty = true; draw(); };
// Zmiana tekstu nie przebudowuje formularza, bo dotknięcie kolejnego pola lub przycisku trafiłoby w próżnię.
const typed = f => { f(); dirty = true; soft(); };
let pressed = false, later = false;
window.addEventListener('mousedown', () => { pressed = true; }, true);
window.addEventListener('mouseup', () => setTimeout(() => { pressed = false; if (later) soft(); }, 50), true);
// Odświeża strony i podgląd panelu, a formularz zostawia.
function soft() {
  later = pressed;
  const main = $('main.edit');
  if (!main) return;
  if (!pressed) {
    live = live.filter(f => !f.stage);
    main.querySelector('.side').replaceWith(drawSide()); main.querySelector('.stage').replaceWith(drawStage());
  }
  for (const f of live) f();
}
const DEVICE = ['on', 'off', 'offline'], STATES = { on: tr('Włączone'), off: tr('Wyłączone'), offline: tr('Brak sieci') };
const ROUNDS = [tr('Lewy przycisk'), tr('Środkowy przycisk'), tr('Prawy przycisk')], KNOBS = [tr('Lewe pokrętło'), tr('Duże pokrętło'), tr('Prawe pokrętło')];

function keyURL(k, state, size) {
  const e = byId[k.entity] || {};
  return '/api/key.png?' + new URLSearchParams({ key: JSON.stringify(k), ...(screen && { screen }), state: state || '', size: size || 184, v: [e.state, e.big, e.label, e.name, e.icon, e.cover, cfg.panel.theme].join('|') });
}
// Klawisz gotowego widoku; adres zmienia się razem z urządzeniem i co kwadrans minuty, więc obrazek nadąża za panelem.
let viewSub = {}; // podstrona widoku na podglądzie strony
function viewURL(id, o) {
  const e = byId[id] || {};
  return '/api/view.png?' + new URLSearchParams({ id, ...(screen && { screen }), ...o, v: [e.state, e.big, e.label, e.status, Math.floor(Date.now() / 15000)].join('|') });
}
const viewName = id => { const v = views.find(x => x.id === id); return v ? v.name : (byId[id] || {}).name || tr('Widok'); };
const mainKeys = () => cfg.shape.cols * cfg.shape.rows, allKeys = () => mainKeys() + cfg.shape.side;
// Małe ekraniki z boku AKP153E tylko pokazują, więc nie mają poleceń.
const isSide = i => i >= mainKeys();
const keyNo = i => isSide(i) ? tr`Mały ekranik ${i - mainKeys() + 1}` : tr`Klawisz ${i + 1}`;
const usb = () => cfg.screens.find(x => x.id === screen) || {};
const SAVER = -1; // numer wygaszacza wśród stron
const pageAt = i => i === SAVER ? layout.saver : layout.pages[i];
// Podstrony leżą w układzie zaraz za swoją stroną i przejmują jej przyciski i pokrętła.
const parentOf = p => p.parent ? layout.pages.find(x => x.id === p.parent) : null, subsOf = p => layout.pages.filter(x => x.parent === p.id);
const pageName = p => (parentOf(p) ? parentOf(p).name + ' › ' : '') + p.name;
function control(kind, i) { const p = pageAt(page), up = parentOf(p); return p[kind][i] || up && up[kind][i] || layout[kind][i]; }
// Pokrętło, którego nikt na tej stronie nie ustawił, należy do widoku. To samo robi viewKnob na panelu.
function viewKnob(i) {
  const p = pageAt(page), up = parentOf(p);
  if (!p.view || p.knobs[i] || up && up.knobs[i]) return null;
  if (i === 1) return { name: tr('Widoki') };
  const id = p.view === 'core:home' ? 'core:playing' : p.view, e = byId[id] || {}, can = d => (e.actions || []).some(a => a.id === d), act = d => can(d) ? { entity: id, do: d } : undefined, l = (e.levels || []).filter(x => x.unit !== 'time' && x.id[0] !== '@');
  if (i === 0) return l[0] && { turn: { entity: id, level: l[0].id }, press: act('mute') || act('toggle') };
  if (can('next') && can('prev')) return { turn: { level: '@do', left: act('prev'), right: act('next') }, press: act('toggle') };
  return l[1] && { turn: { entity: id, level: l[1].id } };
}
const pageKnob = i => viewKnob(i) || control('knobs', i);
// Własna nazwa przycisku albo to, co robi.
const roundName = c => (c && c.name) || actionName(c && c.press) || tr('Wolny');
function actionName(a) {
  if (!a) return '';
  const e = byId[a.entity];
  if (a.entity === 'core:nav') return { next: tr('Następna'), prev: tr('Poprzednia'), home: layout.pages[0].name, subnext: tr('Podstrona ›'), subprev: tr('‹ Podstrona'), up: tr('O poziom wyżej') }[a.do] || '';
  return e ? e.name : tr('Niedostępne');
}
// Dwa polecenia na obrót: w lewo i w prawo. track to najczęstszy przypadek, czyli zmiana utworu.
const track = t => t && t.level === '@do' && t.left && t.right && t.left.do === 'prev' && t.right.do === 'next' && t.left.entity === t.right.entity;
const actionLabel = a => { const e = a && byId[a.entity], x = e && (e.actions || []).find(y => y.id === a.do); return x ? x.label : actionName(a); };
function knobName(c) {
  if (!c) return tr('Wolne');
  if (c.name) return c.name;
  if (c.turn && c.turn.level === '@do') return track(c.turn) ? tr('Utwory: ') + actionName(c.turn.right) : actionLabel(c.turn.right || c.turn.left) || tr('Wolne');
  if (c.turn) {
    const { entity, level } = c.turn, e = byId[entity], l = e && ((e.levels || []).find(x => x.id === level) || (e.lists || []).find(x => 'list:' + x.id === level));
    return level === '@page' ? tr('Strony') : level === '@sub' ? tr('Podstrony') : entity === 'core:panel' ? tr('Jasność') : l ? `${l.label}: ${e.name}` : tr('Niedostępne');
  }
  return actionName(c.press) || tr('Wolne');
}

// Miejsce klawisza to para [strona, numer]. Kopia zastępuje to, co było w nowym miejscu, a przeniesienie zamienia klawisze.
function moveKey([fp, fi], [tp, ti], copy) {
  const from = pageAt(fp), to = pageAt(tp);
  if (!from || !to || !from.keys[fi] || fp === tp && fi === ti) return;
  change(() => {
    if (copy) to.keys[ti] = clone(from.keys[fi]);
    else [from.keys[fi], to.keys[ti]] = [to.keys[ti], from.keys[fi]];
    page = tp; sel = { t: 'k', i: ti }; look = null;
  });
}
// Przeciąganie myszą albo palcem po przytrzymaniu. Wbudowane w przeglądarkę nie działa na telefonach.
let drag = null;
const dragKey = i => ({
  onpointerdown: e => { if (!e.button && !drag) startDrag(e, [page, i]); },
  oncontextmenu: e => { if (touchy.matches || drag) e.preventDefault(); },
  ontouchmove: e => { if (drag && drag.on && e.cancelable) e.preventDefault(); } // inaczej strona przewijałaby się pod palcem
});
function startDrag(e, from) {
  const d = drag = { from, on: false, x: e.clientX, y: e.clientY }, touch = e.pointerType !== 'mouse', x0 = d.x, y0 = d.y, src = keyURL(pageAt(from[0]).keys[from[1]]);
  let ghost, over = null, turn, raf;
  const hold = touch && setTimeout(() => begin(), 350);
  const begin = () => {
    d.on = true;
    if (navigator.vibrate) navigator.vibrate(15);
    ghost = h('img.ghost', { alt: '', src }); document.body.append(ghost); document.body.classList.add('dragging');
    const edge = () => { if (d.y < 70) scrollBy(0, -7); else if (d.y > innerHeight - 70) scrollBy(0, 7); aim(); raf = requestAnimationFrame(edge); };
    edge();
  };
  const aim = () => {
    ghost.style.transform = `translate(${d.x - 46}px,${d.y - (touch ? 80 : 46)}px)`;
    const hit = document.elementFromPoint(d.x, d.y), at = hit && hit.closest('[data-drop]');
    if (at === over) return;
    clearTimeout(turn);
    if (over) over.classList.remove('over');
    if (over = at) {
      at.classList.add('over');
      const p = +at.dataset.drop.slice(1); // zatrzymanie nad nazwą strony otwiera ją
      if (at.dataset.drop[0] === 'p' && p !== page) turn = setTimeout(() => { page = p; look = null; sel = { t: 'k', i: 0 }; draw(); }, 600);
    }
  };
  const move = ev => {
    if (ev.pointerId !== e.pointerId) return;
    d.x = ev.clientX; d.y = ev.clientY;
    if (d.on) return;
    if (Math.hypot(d.x - x0, d.y - y0) > 8) { if (touch) stop(); else begin(); }
  };
  const up = ev => {
    if (ev.pointerId !== e.pointerId) return;
    const to = d.on && over && over.dataset.drop, copy = ev.ctrlKey || ev.altKey;
    if (d.on) { // to było przeciągnięcie, a nie kliknięcie
      const eat = c => { c.stopPropagation(); c.preventDefault(); };
      window.addEventListener('click', eat, true); setTimeout(() => window.removeEventListener('click', eat, true), 80);
    }
    stop();
    if (!to) return;
    const n = +to.slice(1);
    if (to[0] === 'k') return moveKey(from, [page, n], copy);
    if (n === from[0]) return;
    const free = pageAt(n).keys.findIndex(k => !k);
    if (free < 0) toast(tr`Na stronie ${pageAt(n).name} nie ma wolnego klawisza`, true); else moveKey(from, [n, free], copy);
  };
  const cancel = ev => { if (ev.pointerId === e.pointerId) stop(); }, esc = ev => { if (ev.key === 'Escape') stop(); };
  const on = [['pointermove', move], ['pointerup', up], ['pointercancel', cancel], ['keydown', esc]];
  const stop = () => {
    clearTimeout(hold); clearTimeout(turn); cancelAnimationFrame(raf);
    for (const [n, f] of on) window.removeEventListener(n, f);
    if (ghost) ghost.remove();
    if (over) over.classList.remove('over');
    document.body.classList.remove('dragging'); drag = null;
  };
  for (const [n, f] of on) window.addEventListener(n, f);
}
const keyName = k => k.label || (byId[k.entity] || k).name || tr('bez nazwy');
const spots = f => layout.pages.map((p, n) => [p, n]).concat([[layout.saver, SAVER]]).flatMap(([p, n]) => p.keys.map((k, i) => f(k, n, i) ? [n + '.' + i, `${pageName(p)}, ${keyNo(i).toLowerCase()}: ${k ? keyName(k) : tr('wolny')}`] : null)).filter(Boolean);
const spot = v => v.split('.').map(Number);
// Wybór listą działa też na telefonie, gdzie nie da się przeciągać.
function copyFrom() {
  const list = spots((k, n, i) => k && !(n === page && i === sel.i));
  return list.length > 0 && field(tr('Skopiuj gotowy klawisz'), select([['', tr('Wybierz klawisz')]].concat(list), '', v => v && moveKey(spot(v), [page, sel.i], true)));
}
function moveForm() {
  const list = spots((k, n, i) => !(n === page && i === sel.i)), free = (n, i) => !pageAt(n).keys[i];
  let to = (list.find(o => free(...spot(o[0])) && spot(o[0])[0] === page) || list.find(o => free(...spot(o[0]))) || list[0])[0];
  return h('details', null, h('summary', null, tr('Przenieś lub skopiuj')), h('div.col', null, field(tr('Dokąd'), select(list, to, v => { to = v; }), tr('Zajęty klawisz przy przenoszeniu zamieni się miejscem, a przy kopiowaniu zostanie zastąpiony.')),
    h('div.row', null, h('button.btn.small', { type: 'button', onclick: () => moveKey([page, sel.i], spot(to), false) }, tr('Przenieś')), h('button.btn.small', { type: 'button', onclick: () => moveKey([page, sel.i], spot(to), true) }, tr('Skopiuj'))), copyFrom()));
}

function drawPanel() {
  const pg = pageAt(page), is = (t, i) => sel.t === t && sel.i === i ? 'sel' : '';
  const pick = (t, i) => () => { sel = { t, i }; look = null; draw(); openSheet(); };
  const keys = pg.keys.map((k, i) => {
    const spot = { 'data-drop': 'k' + i };
    if (!k && pg.view && !isSide(i)) {
      const img = h('img', { alt: '', width: 92, height: 92, draggable: 'false', onerror: () => { img.hidden = true; }, onload: () => { img.hidden = false; } }), show = () => { const u = viewURL(pg.view, { key: i, sub: viewSub[pg.id] || 0, size: 184 }); if (img.getAttribute('src') !== u) img.src = u; };
      show.stage = true; live.push(show);
      return h('button.key', { type: 'button', class: is('k', i), 'aria-label': tr`${keyNo(i)}: część widoku ${viewName(pg.view)}`, onclick: pick('k', i), ...spot }, img);
    }
    if (!k) return h('button.key.free', { type: 'button', class: is('k', i), 'aria-label': tr`${keyNo(i)}, wolny`, onclick: pick('k', i), ...spot }, '+');
    const img = h('img', { alt: '', width: 92, height: 92, draggable: 'false' });
    const show = () => { const u = keyURL(k); if (img.getAttribute('src') !== u) img.src = u; };
    show.stage = true; live.push(show);
    return h('button.key', { type: 'button', class: is('k', i), 'aria-label': `${keyNo(i)}: ${(byId[k.entity] || k).name || ''}`, onclick: pick('k', i), ...spot, ...dragKey(i) }, img);
  });
  const knob = (i, big) => {
    const c = pageKnob(i), click = c && c.press && (c.turn || c.name) ? actionLabel(c.press) : '', name = knobName(c);
    return h('button.ctl', { type: 'button', class: big ? '' : 'wide', onclick: pick('n', i), title: tr`Obrót: ${name}${click ? tr('\nNaciśnięcie: ') + click : ''}`, 'aria-label': `${KNOBS[i]}: ${name}${click ? tr(', naciśnięcie: ') + click : ''}` },
      h('span.knob', { class: (big ? 'big ' : '') + is('n', i) }), h('span', null, c && c.name ? name : name.split(': ')[0]), click && h('span.click', { 'data-k': tr('klik: ') }, click.split(tr(' lub '))[0]));
  };
  const rounds = () => h('div.rounds', null, [0, 1, 2].map(i => {
    const c = control('rounds', i);
    return h('button.ctl', { type: 'button', onclick: pick('r', i), 'aria-label': `${ROUNDS[i]}: ${roundName(c)}` }, h('span.round', { class: is('r', i) }), h('span', null, roundName(c)));
  }));
  if (!cfg.shape.knobs) return h('div.panel', { class: cfg.shape.touch ? 'any touch' : 'any', style: `--cols:${cfg.shape.cols}` },
    h('div.lcd', null, h('div.keys', null, keys.slice(0, mainKeys())), page !== SAVER && cfg.shape.rounds > 0 && rounds()), cfg.shape.side > 0 && h('div.aside', null, keys.slice(mainKeys())));
  if (page === SAVER) return h('div.panel', null, h('div.lcd', null, h('div.keys', null, keys)));
  return h('div.panel', null,
    h('div.lcd', null, h('div.keys', null, keys), rounds()),
    h('div.knobs', null, knob(1, true), h('div', null, knob(0), knob(2))));
}

// Scena, motyw i zmienianie widoków nie należą do otwartej strony, chyba że widoki pokazuje właśnie wygaszacz.
const aside = () => 'st'.includes(sel.t) || sel.t === 'v' && !(page === SAVER && saverViews());
const blankPage = () => ({ id: rid(), name: tr('Nowa strona'), keys: Array(allKeys()).fill(null), rounds: [null, null, null], knobs: [null, null, null] });
function drawSide() {
  const open = s => { sel = s; draw(); openSheet(); };
  return h('section.side', { 'aria-label': tr('Strony i sceny') },
    h('div.pages', null, h('h2', null, tr('Strony')),
      layout.pages.map((p, i) => h('button.item', { type: 'button', class: p.parent ? 'sub' : '', 'data-drop': 'p' + i, 'aria-pressed': String(i === page && !aside()), onclick: () => { page = i; sel = { t: 'k', i: 0 }; look = null; draw(); } }, p.name)),
      h('button.item', { type: 'button', 'data-drop': 'p' + SAVER, 'aria-pressed': String(page === SAVER && !aside()), onclick: () => { page = SAVER; sel = { t: 'k', i: 0 }; look = null; draw(); } }, tr('Wygaszacz')),
      h('button.add', { type: 'button', onclick: () => { change(() => { layout.pages.push(blankPage()); page = layout.pages.length - 1; sel = { t: 'p' }; }); openSheet(); } }, tr('Dodaj stronę')),
      page !== SAVER && h('button.add', { type: 'button', onclick: () => { addSub(); openSheet(); } }, tr('Dodaj podstronę')),
      h('button.add', { type: 'button', onclick: () => gallery() }, tr('Dodaj gotowe widoki'))),
    h('div.more', null, h('h2', null, tr('Sceny')),
      (layout.scenes || []).map((s, i) => h('button.item', { type: 'button', 'aria-pressed': String(sel.t === 's' && sel.i === i), onclick: () => open({ t: 's', i }) }, s.name)),
      h('button.add', { type: 'button', onclick: () => { change(() => { layout.scenes = layout.scenes || []; layout.scenes.push({ id: rid(), name: tr('Nowa scena'), steps: [] }); sel = { t: 's', i: layout.scenes.length - 1 }; }); openSheet(); } }, tr('Dodaj scenę')),
      h('h2', null, tr('Wygląd')), h('button.item', { type: 'button', 'aria-pressed': String(sel.t === 't'), onclick: () => open({ t: 't' }) }, tr('Motyw ikon')),
      layout.pages.some(p => p.view) && h('button.item', { type: 'button', 'aria-pressed': String(sel.t === 'v' && aside()), onclick: () => open({ t: 'v' }) }, tr('Zmienianie widoków'))));
}
// Podstrony widoku pod podglądem; na panelu przełącza je duże pokrętło.
function viewDots(pg) {
  const v = pg.view && views.find(x => x.id === pg.view);
  if (!v || v.pages < 2) return null;
  const at = Math.min(viewSub[pg.id] || 0, v.pages - 1);
  return h('div.seg.dots', { role: 'group', 'aria-label': tr('Podstrony widoku') }, Array.from({ length: v.pages }, (_, i) => h('button', { type: 'button', 'aria-pressed': String(i === at), onclick: () => { viewSub[pg.id] = i; draw(); } }, i + 1)));
}
function addViews(list) {
  page = layout.pages.length; sel = { t: 'p' }; look = null; dirty = true;
  for (const v of list) layout.pages.push({ ...blankPage(), name: v.name.slice(0, 20), view: v.id });
}
// Galeria gotowych widoków. Bez pg dodaje strony, a z pg zmienia widok tej strony.
async function gallery(pg) {
  try { views = await api('GET', 'views'); } catch (x) { return toast(x.message, true); }
  const have = new Set(layout.pages.map(p => p.view).filter(Boolean)), picked = new Set(), from = { 'core:home': 'Panel', 'core:playing': 'Panel' };
  const q = h('input', { type: 'search', placeholder: tr('Szukaj'), 'aria-label': tr('Szukaj'), autocomplete: 'off', enterkeyhint: 'search', oninput: () => fill() }), list = h('div.views'), none = h('p.dim', { role: 'status' });
  const add = h('button.btn.main', { type: 'button', onclick: () => {
    box.close();
    addViews(views.filter(x => picked.has(x.id))); draw();
  } });
  const count = () => { add.disabled = !picked.size; add.textContent = picked.size ? tr`Dodaj: ${picked.size}` : tr('Wybierz widoki'); };
  const card = v => {
    const b = h('button.view', { type: 'button', 'aria-pressed': String(pg ? pg.view === v.id : picked.has(v.id)), onclick: () => {
      if (pg) { box.close(); return change(() => { pg.view = v.id; delete viewSub[pg.id]; }); }
      picked.has(v.id) ? picked.delete(v.id) : picked.add(v.id); b.setAttribute('aria-pressed', String(picked.has(v.id))); count();
    } }, h('img', { alt: '', loading: 'lazy', src: viewURL(v.id, { size: 84 }) }), h('b', null, v.name), h('small', null, [from[v.id] || modName(v.id), v.pages > 1 && tr`podstrony: ${v.pages}`, !pg && have.has(v.id) && tr('już dodany')].filter(Boolean).join(', ')));
    return b;
  };
  const own = pg && pg.keys.slice(0, mainKeys()).some(Boolean);
  const fill = () => { const words = plain(q.value).split(/\s+/).filter(Boolean), l = views.filter(v => words.every(w => plain(v.name + ' ' + modName(v.id)).includes(w))); put(list, l.map(card)); none.textContent = l.length ? '' : tr('Nic nie pasuje'); };
  const box = h('dialog.pickbox.gallery', { 'aria-label': tr('Gotowe widoki'), onclose: () => box.remove(), onclick: e => { if (e.target === box) box.close(); } },
    h('div.row.between', null, h('h2', null, tr('Gotowe widoki')), h('button.btn.small', { type: 'button', onclick: () => box.close() }, tr('Zamknij'))),
    own && h('p.hint', null, tr('Klawisze, które masz na tej stronie, zostaną na widoku.')), views.length > 8 && q, none, list, !pg && h('div.foot', null, add));
  count(); fill(); document.body.append(box); box.showModal();
}
// Zmienianie widoków co jakiś czas: jedno miejsce dla wygaszacza i zwykłych stron. Wszystko działa od razu, bez „Zapisz na panelu”.
const turnsOn = () => layout.pages.filter(p => p.view && !p.still), saverViews = () => cfg.panel.saverViews && turnsOn().length > 0;
const EVERY = [[10, tr('10 sekundach')], [20, tr('20 sekundach')], [30, tr('30 sekundach')], [60, tr('minucie')], [120, tr('2 minutach')], [300, tr('5 minutach')], [-1, tr('nie zmieniaj')]];
function viewsForm() {
  const p = cfg.panel, save = async v => { await savePanel(v); draw(); }, list = layout.pages.filter(x => x.view);
  const check = (on, text, f) => h('label.check', null, h('input', { type: 'checkbox', checked: on, onchange: e => f(e.target.checked) }), text);
  return [h('h2', null, tr('Zmienianie widoków')), list.length ? h('p.hint', null, tr('Widoki mogą pokazywać się na zmianę. Te ustawienia działają od razu.')) : h('p.hint', null, tr('Nie masz jeszcze żadnego widoku.')),
    !list.length && h('button.btn.small', { type: 'button', onclick: () => gallery() }, tr('Dodaj gotowe widoki')),
    list.length > 0 && [h('fieldset', null, h('legend', null, tr('Kiedy')), check(!!p.saverViews, tr('W wygaszaczu'), v => save({ saverViews: v })), check(!!p.viewAuto, tr('Na stronach, gdy otwarty jest widok'), v => save({ viewAuto: v }))),
      h('fieldset', null, h('legend', null, tr('Które')), list.map(x => check(!x.still, x.name, on => still(x, !on)))),
      (p.saverViews || p.viewAuto) && [field(tr('Następny widok po'), select(EVERY, p.viewSec || 20, v => save({ viewSec: +v }))),
        field(tr('Po dotknięciu panelu poczekaj'), select([[15, tr('15 sekund')], [30, tr('30 sekund')], [60, tr('minutę')], [180, tr('3 minuty')], [600, tr('10 minut')]], p.viewWait || 60, v => save({ viewWait: +v })), tr('Dopóki ktoś używa panelu, widok się nie zmienia. Pomijane są widoki, na których nic się nie dzieje, np. gdy nic nie gra.'))]]];
}
// Zapisuje od razu tylko to, czy widok bierze udział w zmienianiu; inne niezapisane zmiany układu czekają dalej.
async function still(pg, off) {
  const set = p => { if (off) p.still = true; else delete p.still; }, now = clone(cfg.layout), same = now.pages.find(p => p.id === pg.id && p.view);
  try { if (same) { set(same); cfg.layout = (await api('PUT', 'layout', now)).layout; } } catch (x) { toast(x.message, true); return draw(); }
  if (!layout.pages.includes(pg)) pg = layout.pages.find(p => p.id === pg.id) || pg;
  set(pg); draw();
}
const turnText = () => { const p = cfg.panel, at = [p.saverViews && tr('w wygaszaczu'), p.viewAuto && tr('na stronach')].filter(Boolean); return !at.length || p.viewSec < 0 ? tr('Widoki same się nie zmieniają.') : tr`Widoki zmieniają się po ${(EVERY.find(x => x[0] === (p.viewSec || 20)) || [0, p.viewSec + ' s'])[1]}, ${at.join(tr(' i '))}.`; };
const openTurns = () => { sel = { t: 'v' }; draw(); openSheet(); };
// Wygaszacz z widokami zamiast klawiszy ma na podglądzie to, co będzie pokazywał.
const saverCards = () => h('div.views.turns', null, turnsOn().map(x => { const v = views.find(y => y.id === x.view); return h('button.view', { type: 'button', onclick: () => { page = layout.pages.indexOf(x); sel = { t: 'p' }; look = null; draw(); } }, h('img', { alt: '', src: viewURL(x.view, { size: 84 }) }), h('b', null, x.name), v && v.idle && h('small', null, tr('teraz pomijany'))); }));
function drawStage() {
  const pg = pageAt(page);
  return h('section.stage', { 'aria-label': tr('Podgląd panelu') },
    h('div.row.between', null, h('h1', null, page === SAVER ? tr('Wygaszacz ekranu') : tr('Strona ') + pageName(pg)), page === SAVER ? act(tr('Pokaż na panelu'), 'small', () => api('POST', 'do', { entity: 'core:panel', do: 'saver' }), { disabled: dirty, title: dirty ? tr('Najpierw zapisz zmiany') : undefined }) : h('div.row', null,
      h('button.btn.small', { type: 'button', onclick: () => { sel = { t: 'p' }; draw(); openSheet(); } }, pg.view ? tr('Ustawienia widoku') : tr('Nazwa i kolejność')),
      act(tr('Pokaż na panelu'), 'small', () => api('POST', 'do', { entity: 'core:page.' + pg.id, do: 'open' }), { disabled: dirty, title: dirty ? tr('Najpierw zapisz zmiany') : undefined }))),
    lockBand(), page === SAVER && saverViews() ? saverCards() : h('div.scroll', null, drawPanel()), viewDots(pg),
    page === SAVER && saverSettings(),
    page !== SAVER && stuck() && h('div.locked', null, h('span', null, tr('Ten panel nie ma przycisków ani pokręteł, a stąd nie ma jak przejść na inną stronę.')), h('button.btn.small', { type: 'button', onclick: addTurners }, tr('Dodaj klawisze stron'))),
    page !== SAVER && cfg.shape.touch && h('p.dim', { style: 'text-align:center' }, tr('Przesunięcie palcem w lewo lub w prawo zmienia stronę, a w górę lub w dół podstronę.')),
    page !== SAVER && h('p.dim', { style: 'text-align:center' }, pg.view && !pg.keys.some(Boolean) ? touchy.matches ? tr('Dotknij klawisza, aby położyć na widoku coś własnego.') : tr('Kliknij klawisz, aby położyć na widoku coś własnego.') : touchy.matches ? tr('Dotknij elementu panelu, aby go ustawić. Przytrzymaj klawisz, żeby przeciągnąć go w inne miejsce lub na inną stronę.')
      : tr('Kliknij element panelu, aby go ustawić. Klawisz możesz przeciągnąć w inne miejsce lub na nazwę strony, a z wciśniętym Ctrl skopiować.')));
}
// Na panelu z samymi klawiszami strony zmieniają tylko klawisze.
const stuck = () => layout.pages.length > 1 && !cfg.shape.rounds && !cfg.shape.knobs && !cfg.shape.touch && !pageAt(page).keys.some(k => k && k.press && (k.press.entity === 'core:nav' || k.press.entity.startsWith('core:page.')));
function addTurners() {
  change(() => {
    for (const p of layout.pages) for (const [i, d] of [[mainKeys() - cfg.shape.cols, 'prev'], [mainKeys() - 1, 'next']]) {
      if (p.keys.some(k => k && k.press && k.press.entity === 'core:nav' && k.press.do === d)) continue;
      const free = p.keys[i] ? p.keys.slice(0, mainKeys()).findLastIndex(k => !k) : i;
      if (free >= 0) p.keys[free] = { entity: 'core:nav', name: tr('Zmiana strony'), icon: d, press: { entity: 'core:nav', do: d }, looks: {} };
    }
  });
}
// Kto zapomniał kodu, widzi na górze układu, że panel jest zablokowany, i odblokuje go stąd.
function lockBand() {
  const band = h('div.locked', { role: 'status' }, h('span', null, tr('Panel jest zablokowany.')), act(tr('Odblokuj panel'), 'small', () => api('POST', 'do', { entity: 'core:lock', do: 'unlock' })));
  const show = () => { band.hidden = !view.locked; };
  show.stage = true; live.push(show); show();
  return band;
}
function lockSettings(stage) {
  const p = cfg.panel, save = savePanel, own = !!p.lockCode;
  const code = h('input', { type: 'text', inputmode: 'numeric', autocomplete: 'off', maxlength: 4, value: p.lockCode || '', placeholder: 'np. 1346', oninput: async e => { // zapisuje się po czwartej cyfrze
    const v = e.target.value.trim();
    if (/^[1-6]{4}$/.test(v)) { if (await save({ lockCode: v })) toast(tr('Kod zapisany')); } else if (v.length > 3 || /[^1-6]/.test(v)) toast(tr('Kod to cztery cyfry od 1 do 6.'), true);
  } });
  const box = field(tr('Kod'), code, tr('Cztery cyfry od 1 do 6, czyli numery klawiszy: 1, 2, 3 w pierwszym rzędzie i 4, 5, 6 w drugim. Jeśli zapomnisz kodu, odblokujesz panel na tej stronie.'));
  box.hidden = !own;
  const placed = JSON.stringify(layout.pages.concat({ rounds: layout.rounds, knobs: layout.knobs })).includes('"entity":"core:lock"');
  const now = act(tr('Zablokuj teraz'), 'small', () => api('POST', 'do', { entity: 'core:lock', do: 'lock' }));
  const show = () => { now.hidden = view.locked; };
  show.stage = stage; live.push(show); show();
  return [tab !== 'system' && h('h2', null, tr('Blokada panelu')),
    h('p.dim', null, tr('Zablokowany panel pokazuje wygaszacz z małą kłódką, a klawisze i pokrętła nic nie robią. Działa tylko powiększanie okładki, a po naciśnięciu czegokolwiek innego pojawia się klawisz Odblokuj. Przypomnienia, np. koniec odliczania, nadal widać.')),
    field(tr('Odblokowanie'), select([['', tr('Numery widoczne na panelu')], ['1', tr('Własny kod (PIN)')]], own ? '1' : '', async v => {
      box.hidden = !v;
      if (v) code.focus(); else if (p.lockCode) { code.value = ''; await save({ lockCode: '' }); }
    }), tr('Zawsze naciskasz cztery klawisze po kolei. Numery na panelu chronią przed przypadkowym naciśnięciem i małymi dziećmi, a własny kod zna tylko ten, komu go podasz.')),
    box,
    h('label.check', null, h('input', { type: 'checkbox', checked: !!p.lockAuto, onchange: e => save({ lockAuto: e.target.checked }) }), tr('Blokuj sam, gdy włącza się wygaszacz lub gasną ekrany')),
    h('div.col', null, now, !placed && h('button.btn.small', { type: 'button', onclick: () => { const here = tab === 'uklad'; place(byId['core:lock']); if (here) { wantSheet = false; draw(); openSheet(); } } }, tr('Dodaj klawisz z kłódką')))];
}
// Działa od razu, bez „Zapisz na panelu”.
const savePanel = v => api('PUT', 'panel', v).then(() => Object.assign(cfg.panel, v)).catch(x => toast(x.message, true));
const percent = (label, id, min = 1) => {
  const text = v => `${label}: ${v}%`, out = h('span', null, text(cfg.panel[id]));
  return h('label.f', null, out, h('input', { type: 'range', min, max: 100, value: cfg.panel[id], oninput: e => { out.textContent = text(e.target.value); }, onchange: e => savePanel({ [id]: +e.target.value }) }));
};
function saverSettings() {
  const p = cfg.panel, save = savePanel;
  const some = layout.pages.some(x => x.view && !x.still), pickKind = on => async () => { await save({ saverViews: on }); if (sel.t === 'v') sel = { t: 'k', i: 0 }; draw(); };
  return h('div.saver.col', null,
    h('div.f', null, h('span', null, tr('Co pokazuje')), h('div.seg', null, h('button', { type: 'button', 'aria-pressed': String(!p.saverViews), onclick: pickKind(false) }, tr('Klawisze')), h('button', { type: 'button', 'aria-pressed': String(!!p.saverViews), onclick: pickKind(true) }, tr('Gotowe widoki')))),
    p.saverViews && (some ? [h('p.dim', null, turnText() + ' ' + tr('Gdy na żadnym nic się nie dzieje, widać zwykłe klawisze wygaszacza.')), h('button.btn.small.narrow', { type: 'button', onclick: openTurns }, tr('Zmienianie widoków')),
      h('p.dim', null, tr('Przyciski i pokrętła widoku działają od razu, bez wyłączania wygaszacza. Naciśnięcie czegokolwiek innego wraca do zwykłych stron.'))]
      : [h('p.hint', null, tr('Nie masz widoków do pokazania, więc widać klawisze.')), h('button.btn.small', { type: 'button', onclick: layout.pages.some(x => x.view) ? openTurns : () => gallery() }, layout.pages.some(x => x.view) ? tr('Zmienianie widoków') : tr('Dodaj gotowe widoki'))]),
    !(p.saverViews && some) && h('p.dim', null, tr('Naciśnięcie czegokolwiek tylko wyłącza wygaszacz i pokazuje ostatnio używaną stronę. Pokrętło działa od razu.')),
    !(p.saverViews && some) && h('p.dim', null, tr('Klawisz z okładką jest wyjątkiem: powiększa ją i pokazuje tytuł. Następne naciśnięcie czegokolwiek wraca do wygaszacza.')),
    h('label.check', null, h('input', { type: 'checkbox', checked: !!p.saverCover, onchange: e => save({ saverCover: e.target.checked }) }), tr('Pokazuj dużą okładkę sam, gdy gra muzyka')),
    field(tr('Włącz wygaszacz po'), select([[1, tr('minucie')], [2, tr('2 minutach')], [5, tr('5 minutach')], [10, tr('10 minutach')], [20, tr('20 minutach')], [0, tr('nigdy')]], p.saverMin, v => save({ saverMin: +v }))),
    percent(tr('Jasność w dzień'), 'saverDay'), h('div.f', null, h('span', null, tr`Jasność w nocy: ${p.saverNight}%`), h('a', { href: '#system/noc' }, tr('Ustawienia nocy'))), lockSettings(true));
}
// ---- noc: jedno miejsce dla panelu, wygaszacza i sygnałów ----
const nightHours = () => { const p = cfg.panel; return p.nightFrom === p.nightTo ? '' : `${p.nightFrom}:00–${p.nightTo}:00`; };
function nightCards() {
  const p = cfg.panel, none = h('p.hint', null, tr('Obie godziny są takie same, więc nocy nie ma.')), look = () => { none.hidden = !!nightHours(); };
  const hour = (label, id) => field(label, select(Array.from({ length: 24 }, (_, i) => [i, i + ':00']), p[id], async v => { await savePanel({ [id]: +v }); look(); }));
  const dim = h('div.col'), show = () => put(dim, h('label.check', null, h('input', { type: 'checkbox', checked: !!p.brightnessNight, onchange: async x => { await savePanel({ brightnessNight: x.target.checked ? 20 : 0 }); show(); } }), tr('Ściemniaj panel')), p.brightnessNight > 0 && percent(tr('Jasność panelu'), 'brightnessNight', 5));
  p.brightnessNight = view.dark || 0; // mogło ją zmienić pokrętło
  show(); look();
  return [rule && h('div', null, h('a.btn.small.up', { href: '#reguly' }, tr('Wróć do reguły'))), h('section.card', null, h('div.row', null, hour(tr('Noc od'), 'nightFrom'), hour(tr('Noc do'), 'nightTo')), none),
    screenBar(), h('section.card', null, h('h2', null, tr('W nocy')), dim, percent(tr('Jasność wygaszacza'), 'saverNight'),
      h('p.dim', null, tr('Sygnały z reguł milczą, chyba że w regule zaznaczysz „Sygnał także w nocy”.')))];
}
function drawLayout() {
  page = Math.min(page, layout.pages.length - 1);
  if (page === SAVER && 'rnp'.includes(sel.t)) sel = { t: 'k', i: 0 };
  if (page === SAVER && sel.t === 'k' && saverViews()) sel = { t: 'v' };
  const insp = { v: viewsForm, k: keyForm, r: roundForm, n: knobForm, p: pageForm, s: sceneForm, t: themeForm }[sel.t]();
  const save = act(tr('Zapisz na panelu'), 'main', saveLayout), undo = h('button.btn', { type: 'button', onclick: () => { if (confirm(tr('Cofnąć wszystkie niezapisane zmiany?'))) { layout = clone(cfg.layout); dirty = false; draw(); } } }, tr('Cofnij zmiany'));
  const foot = h('div.save', null, undo, save);
  live.push(() => { foot.classList.toggle('dirty', dirty); undo.hidden = !dirty; save.disabled = !dirty; save.textContent = dirty ? tr('Zapisz na panelu') : tr('Zapisano'); });
  // Zapis staje się możliwy już podczas pisania, a nie dopiero po wyjściu z pola.
  const pane = h('section.insp.pane', { 'aria-label': tr('Ustawienia'), oninput: e => { if (e.target.matches('input:not([type]),input[type=number]') && !dirty) { dirty = true; for (const f of live) f(); } } }, sheetBar(tr('Wróć do układu')), insp);
  return h('main.edit', null, drawSide(), drawStage(), h('div.right', null, pane, foot));
}
const rid = () => Math.random().toString(36).slice(2, 10);
async function saveLayout() {
  const r = await api('PUT', 'layout', layout);
  cfg.layout = r.layout; layout = clone(r.layout); dirty = false;
  if (sheet) history.back(); // po zapisaniu widać efekt na układzie
  await loadState(); draw(); toast(tr('Zapisano na panelu'));
}

const usable = () => ents.filter(e => e.id !== 'core:nav');
// ---- okno wyboru ----
// Zastępuje długą listę rozwijaną: szukanie, filtry i pozycje w grupach. Pozycja: { v, name, note, icon, state, group, cat, kids };
// bez v służy tylko do rozwinięcia. kids to odczyty i ustawienia urządzenia, widoczne po rozwinięciu albo gdy pasują do szukania.
const CATS = [['light', tr('Światła')], ['switch', tr('Gniazdka')], ['music', tr('Muzyka')], ['screen', tr('Telewizory')], ['climate', tr('Klimat')], ['value', tr('Odczyty')], ['set', tr('Ustawienia')], ['other', tr('Inne')], ['core', tr('Panel')]];
const catOf = e => MODULE(e.id) === 'core' ? 'core' : { light: 'light', switch: 'switch', speaker: 'music', player: 'music', cover: 'music', screen: 'screen', climate: 'climate', value: 'value', number: 'set', choice: 'set' }[e.kind] || 'other';
let cats = ''; // ostatni filtr zostaje, bo zwykle ustawia się kilka podobnych klawiszy
function choose({ title, value, items, empty, pick }) {
  const many = items.length + items.reduce((n, x) => n + (x.kids || []).length, 0) > 8, open = new Set(items.filter(x => (x.kids || []).some(k => k.v === value)));
  const used = CATS.filter(c => items.some(x => x.cat === c[0] || (x.kids || []).some(k => k.cat === c[0])));
  let at = used.some(c => c[0] === cats) ? cats : '';
  const q = h('input', { type: 'search', placeholder: tr('Szukaj'), 'aria-label': tr('Szukaj'), autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', enterkeyhint: 'search', oninput: () => fill(true), onkeydown: e => {
    if (e.key === 'ArrowDown') { e.preventDefault(); const b = list.querySelector('button'); if (b) b.focus(); } else if (e.key === 'Enter') { e.preventDefault(); q.blur(); }
  } });
  const chips = h('div.chips', { role: 'group', 'aria-label': tr('Filtry') }), list = h('div.found'), none = h('p.dim', { role: 'status' });
  const done = v => { box.close(); pick(v); };
  const row = (x, sub) => h('button.opt', { type: 'button', class: (sub ? 'sub' : '') + (x.v !== undefined && x.v === value ? ' on' : ''), 'aria-current': x.v !== undefined && x.v === value ? 'true' : undefined, onclick: () => x.v === undefined ? flip(x) : done(x.v) },
    x.icon !== undefined && h('img', { alt: '', loading: 'lazy', width: 40, height: 40, src: lookURL({ icon: x.icon || 'puzzle', state: x.state === 'on' ? 'on' : 'off' }, 80) }), h('span.grow', null, h('b', null, x.name), x.note && h('small', null, x.note)));
  const flip = x => { open.has(x) ? open.delete(x) : open.add(x); fill(); const b = [...list.querySelectorAll('.unfold')].find(b => b.item === x); if (b) b.focus(); };
  const fill = top => {
    const words = plain(q.value).split(/\s+/).filter(Boolean), cat = at;
    const fits = (x, more) => { const t = plain([x.name, x.note, x.group, x.find, more].filter(Boolean).join(' ')); return (!cat || x.cat === cat) && words.every(w => t.includes(w)); };
    put(chips, used.length > 1 ? [['', tr('Wszystkie')], ...used].map(c => h('button', { type: 'button', 'aria-pressed': String(c[0] === at), onclick: () => { at = cats = c[0]; fill(true); [...chips.children].find(b => b.getAttribute('aria-pressed') === 'true').focus(); } }, c[1])) : []);
    const out = []; let group = null;
    for (const x of items) {
      const own = fits(x), all = x.kids || [], kids = all.filter(k => fits(k, x.name + ' ' + (x.group || '')));
      if (!own && !kids.length) continue;
      if (x.group !== undefined && x.group !== group) { group = x.group; out.push(h('h3', null, group)); }
      const wide = open.has(x) || !own, show = wide ? own ? all : kids : [];
      const more = own && all.length > 0 && h('button.unfold', { type: 'button', 'aria-expanded': String(wide), 'aria-label': tr`${x.name}: pokaż więcej (${all.length})`, onclick: () => flip(x) }, String(all.length));
      if (more) more.item = x;
      out.push(h('div.line', null, row(x), more), ...show.map(k => row(k, true)));
    }
    put(list, !words.length && !cat && empty !== undefined ? row({ v: '', name: empty }) : null, out);
    none.textContent = out.length ? '' : tr('Nic nie pasuje');
    if (top) list.scrollTop = 0;
  };
  const box = h('dialog.pickbox', { 'aria-label': title, onclose: () => box.remove(), onclick: e => { if (e.target === box) box.close(); } },
    h('div.row.between', null, h('h2', null, title), h('button.btn.small', { type: 'button', onclick: () => box.close() }, tr('Zamknij'))), many && q, chips, none, list);
  fill(); document.body.append(box); box.showModal();
  if (many && !touchy.matches) q.focus(); else if (many) { box.tabIndex = -1; box.focus(); } // na telefonie klawiatura zasłoniłaby listę
  const now = list.querySelector('.on'); if (now) now.scrollIntoView({ block: 'center' });
}
// Przycisk, który pokazuje obecny wybór i otwiera okno.
function chooser(label, o) {
  const all = o.items.flatMap(x => [x, ...(x.kids || []).map(k => ({ ...k, up: x }))]), x = all.find(x => x.v !== undefined && x.v === o.value);
  const name = x ? x.up && !x.up.whole ? x.up.name + ': ' + x.name : x.name : o.value ? o.lost || tr('Niedostępne: ') + o.value : o.empty;
  return h('button.chosen', { type: 'button', 'aria-haspopup': 'dialog', 'aria-label': label + ': ' + name, onclick: () => choose({ title: label, ...o }) },
    x && x.icon !== undefined && h('img', { alt: '', width: 32, height: 32, src: lookURL({ icon: x.icon || 'puzzle', state: x.state === 'on' ? 'on' : 'off' }, 64) }), h('span.grow', null, name, (t => t && h('small', null, t))(x && (x.told || (x.up || x).group))));
}
const shownName = e => e.kind === 'page' ? tr('Strona ') + (e.detail || e.name) : e.name + (e.detail === tr('playlista') ? tr(' (playlista)') : e.detail === tr('album') ? tr(' (album)') : '');
// Urządzenia pogrupowane według modułów, a w nich odczyty schowane za swoim urządzeniem.
function entityItems(filter) {
  const ok = ents.filter(filter), has = new Set(ok.map(e => e.id)), groupOf = e => e.kind === 'page' ? tr('Strony') : e.kind === 'scene' ? tr('Sceny') : modName(e.id), last = [tr('Strony'), tr('Sceny'), 'Panel'];
  const item = (e, sub) => ({ v: e.id, name: sub ? e.part || e.name : shownName(e), note: e.status && e.status !== e.name ? e.status : '', icon: e.icon || '', state: e.state, group: groupOf(e), cat: catOf(e), find: [e.orig, e.detail, sub && e.name].filter(Boolean).join(' ') });
  const out = ok.filter(e => !has.has(e.of)).map(e => { const x = item(e), kids = ok.filter(k => k.of === e.id).map(k => item(k, true)); return kids.length ? { ...x, kids } : x; });
  return out.sort((a, b) => last.indexOf(a.group) - last.indexOf(b.group) || a.group.localeCompare(b.group, lang) || a.name.localeCompare(b.name, lang, { numeric: true }));
}
const entityPick = (label, value, pick, filter, empty) => chooser(label, { value, pick, empty, items: entityItems(filter), lost: value && (byId[value] || {}).name });
// Zakres poziomu: zwykle 0–100%, a na przykład temperatura klimatyzatora 16–30°.
function range(entity, id) {
  const l = ((byId[entity] || {}).levels || []).find(x => x.id === id) || {};
  if (l.unit === 'time') return { min: 0, max: l.max || 0, unit: 's', mid: '0' };
  return l.max > (l.min || 0) ? { min: l.min || 0, max: l.max, unit: l.unit || '', mid: String(Math.round(((l.min || 0) + l.max) / 2)) } : { min: 0, max: 100, unit: '%', mid: '50' };
}
const fixed = l => l.id[0] !== '@' && l.unit !== 'time' && !l.step; // poziom, który ma sens ustawić jednym naciśnięciem
// Wybór polecenia: urządzenie, a potem co ma zrobić.
// Polecenie dla nowego klawisza. Ekran sterowania samego odczytu otwiera przytrzymanie, więc naciśnięcie zostaje wolne.
const pressOf = e => { const a = (e.actions || [])[0]; return a && !(a.id === '@panel' && e.kind === 'value') && !(a.id !== '@panel' && e.kind === 'checklist') ? { entity: e.id, do: a.id } : undefined; };
// Przytrzymanie bez własnego polecenia otwiera ekran sterowania albo ustawianie minutnika.
const heldName = o => { const e = byId[o.entity], can = id => ((e || {}).actions || []).some(a => a.id === id); return can('@panel') ? tr('Domyślnie: ekran sterowania') : e && e.dial && can('step') && (o.press || {}).do !== 'step' ? tr('Domyślnie: ustaw inny czas') : tr('Nic'); };
function actionEditor(label, value, set, prefer, none) {
  const can = e => (e.actions || []).some(a => a.id !== '@panel' || !byId[e.of]) || (e.levels || []).some(fixed); // ekran sterowania ma na liście samo urządzenie, a nie każdy jego odczyt
  const e = value && byId[value.entity];
  const pickEntity = id => {
    if (!id) return set(undefined);
    const x = byId[id];
    set({ entity: id, do: x.actions && x.actions.length ? x.actions[0].id : 'level:' + x.levels[0].id, value: x.actions && x.actions.length ? undefined : range(id, x.levels[0].id).mid });
  };
  const kids = [entityPick(label, value ? value.entity : '', pickEntity, can, none || tr('Nic'))];
  if (value && e) {
    const list = (e.actions || []).map(a => [a.id, a.label]).concat((e.levels || []).filter(fixed).map(l => ['level:' + l.id, tr('Ustaw: ') + l.label.toLowerCase()]));
    if (!list.some(o => o[0] === value.do)) list.unshift([value.do, value.do]);
    const order = v => set({ ...value, do: v, value: v.startsWith('level:') ? range(value.entity, v.slice(6)).mid : undefined });
    kids.push(list.length > 8 ? chooser(tr('Polecenie'), { value: value.do, pick: order, items: list.map(o => ({ v: o[0], name: o[1] })) }) : select(list, value.do, order));
    const rg = range(value.entity, value.do.slice(6));
    const m = /^@(up|down):(.+)$/.exec(value.do), lv = m && ((e.levels || []).find(l => l.id === m[2]) || { id: m[2], unit: m[2] === 'position' ? 'time' : '' });
    if (m && !lv.step && (!(lv.max > 0) || lv.unit === '%' || lv.unit === 'time')) {
      const s = lv.unit === 'time', own = s ? 15 : lv.id === 'volume' ? 5 : 10;
      kids.push(h('label.by', null, s ? tr('O ile sekund') : tr('O ile procent'), h('input', { type: 'number', min: 1, max: s ? 600 : 100, value: value.value || own, onchange: x => set({ ...value, value: +x.target.value === own ? undefined : x.target.value }) })));
    }
    if (value.do.startsWith('level:')) kids.push(h('input', { type: 'number', min: rg.min, max: rg.max, value: value.value || rg.mid, 'aria-label': tr`Poziom od ${rg.min} do ${rg.max}${rg.unit}`, onchange: x => set({ ...value, value: x.target.value }) }));
  }
  return h('div.f', { role: 'group', 'aria-label': label }, h('span', null, label), kids,
    !value && prefer && h('button.btn.small', { type: 'button', onclick: () => pickEntity(prefer) }, tr('Steruj tym urządzeniem')));
}
const holdEditor = (o) => view.panel && !view.hold ? h('p.hint', null, tr('Ta wersja panelu nie wykrywa przytrzymania.'))
  : actionEditor(tr('Po przytrzymaniu'), o.hold, v => change(() => { o.hold = v; }), null, heldName(o));

const SW = [['#000000', '#EEF1F3', tr('Czarne')], ['#FFB020', '#1A1300', tr('Bursztynowe')], ['#262C31', '#C3CCD2', tr('Grafitowe')], ['#1F5FD0', '#FFFFFF', tr('Niebieskie')], ['#0E6B5C', '#FFFFFF', tr('Morskie')], ['#A3211B', '#FFFFFF', tr('Czerwone')], ['#EEF1F3', '#14181B', tr('Białe')]];

const INK = [['#FFFFFF', tr('Biały')], ['#FFB020', tr('Bursztynowy')], ['#FF5A4F', tr('Czerwony')], ['#FF5FB0', tr('Różowy')], ['#B58CFF', tr('Fioletowy')], ['#4DA3FF', tr('Niebieski')], ['#3CD6C4', tr('Morski')], ['#5BD75B', tr('Zielony')], ['#14181B', tr('Czarny')]];
// Próbki kolorów, dowolny kolor i powrót do koloru z motywu.
function colorRow(label, list, value, set) {
  const own = value && !list.some(c => c[0] === value);
  return h('div.f', { role: 'group', 'aria-label': label }, h('span', null, label), h('div.sw', null,
    list.map(c => h('button', { type: 'button', style: 'background:' + c[0], title: c[1], 'aria-label': c[1], 'aria-pressed': String(value === c[0]), onclick: () => set(value === c[0] ? undefined : c[0]) })),
    h('label.own', { title: tr('Dowolny kolor'), class: own ? 'on' : '', style: own ? 'background:' + value : '' }, h('input', { type: 'color', value: value || '#4DA3FF', 'aria-label': label + tr(': dowolny kolor'), onchange: x => set(x.target.value.toUpperCase()) })),
    value && h('button.btn.small.auto', { type: 'button', 'aria-label': label + tr(': z motywu'), onclick: () => set(undefined) }, tr('Z motywu'))));
}
// Czytelny napis na wybranym tle, tak samo jak w render.Ink.
const inkOn = c => { const n = parseInt(c.slice(1), 16); return 299 * (n >> 16) + 587 * (n >> 8 & 255) + 114 * (n & 255) > 140000 ? '#14181B' : '#FFFFFF'; };

function keyForm() {
  const pg = pageAt(page), k = pg.keys[sel.i];
  const put = id => change(() => {
    if (!id) { pg.keys[sel.i] = null; return; }
    const e = byId[id];
    pg.keys[sel.i] = { entity: id, name: e.name, icon: e.icon, press: pressOf(e), looks: {} };
    look = null;
  });
  const what = h('div.f', null, h('span', null, tr('Pokazuje')), entityPick(tr('Pokazuje'), k ? k.entity : '', put, e => e.id !== 'core:panel' && (page !== SAVER && !isSide(sel.i) || e.kind !== 'page' && e.id !== 'core:nav'), tr('Wolny klawisz')));
  if (!k && pg.view && !isSide(sel.i)) return [h('h2', null, keyNo(sel.i)), h('p.hint', null, tr`Ten klawisz należy do widoku ${viewName(pg.view)}. Możesz położyć tu coś własnego.`), what, copyFrom()];
  if (!k) return [h('h2', null, keyNo(sel.i)), isSide(sel.i) && page > 0 && h('p.hint', null, tr('Pusty pokazuje to samo co na pierwszej stronie.')), what, copyFrom(), ents.some(e => MODULE(e.id) !== 'core') ? null : h('p.hint', null, tr('Nie ma jeszcze żadnych urządzeń. Ustaw moduły w '), h('a', { href: '#sklep' }, tr('Sklepie')), '.')];
  const e = byId[k.entity] || { state: 'offline', name: k.name };
  const states = DEVICE.includes(e.state) ? DEVICE : [e.state, 'offline'];
  if (!states.includes(look)) look = e.state;
  k.looks = k.looks || {};
  const o = k.looks[look] || {};
  const setLook = (v, how = change) => how(() => { const n = { ...k.looks[look], ...v }; for (const x in n) if (n[x] === undefined || x !== 'label' && n[x] === '') delete n[x]; if (Object.keys(n).length) k.looks[look] = n; else delete k.looks[look]; });
  const setIcon = v => sameIcon ? change(() => { for (const s of states) k.looks[s] = clean({ ...k.looks[s], ...v }); }) : setLook(v);
  const img = h('img', { alt: tr('Podgląd klawisza'), width: 92, height: 92, style: 'border-radius:9px' });
  live.push(() => { img.src = keyURL(k, look); });
  const name = h('input', { value: k.label ?? '', placeholder: e.label || e.name || '', maxlength: 24, onchange: x => typed(() => { k.label = x.target.value.trim() || undefined; }) });
  const label = h('input', { value: o.label ?? '', placeholder: k.label || e.label || e.name || '', maxlength: 24, onchange: x => setLook({ label: x.target.value || undefined }, typed) });
  const big = h('input', { value: o.big || '', maxlength: 6, onchange: x => setLook({ big: x.target.value, icon: undefined, full: undefined }) });
  return [
    h('div.row', { style: 'flex-wrap:nowrap;gap:16px' }, img, h('div', null, h('h2', null, e.name || tr('Klawisz')), h('span.dim', null, modName(k.entity)))),
    what, k.entity === 'core:lock' && page !== SAVER && h('div.step', null, lockSettings(), h('p.hint', null, tr('Blokada działa od razu, bez „Zapisz na panelu”. Sam klawisz trzeba zapisać.')), h('hr')),
    field(tr('Nazwa na klawiszu'), name),
    h('div.f', null, h('span', null, tr('Wygląd w stanie')), h('div.seg', null, states.map(s => h('button', { type: 'button', 'aria-pressed': String(s === look), onclick: () => { look = s; draw(); } }, STATES[s] || tr('Zwykły'))))),
    colorRow(tr('Kolor ikony'), INK, o.tint, v => setLook({ tint: v })),
    colorRow(tr('Kolor napisu'), INK, o.fg, v => setLook({ fg: v })),
    colorRow(tr('Tło'), SW.map(c => [c[0], c[2]]), o.bg, v => setLook({ bg: v, fg: v && ((SW.find(c => c[0] === v) || [])[1] || inkOn(v)) })),
    field(states.length > 2 ? tr`Inny napis w stanie „${(STATES[look] || '').toLowerCase()}”` : tr('Inny napis w tym stanie'), label),
    h('details', { open: iconsOpen, ontoggle: x => { iconsOpen = x.target.open; } }, h('summary', null, tr('Ikona lub własny tekst')), h('div.col', null,
      h('label.check', null, h('input', { type: 'checkbox', checked: sameIcon, onchange: x => { sameIcon = x.target.checked; } }), tr('Ta sama ikona w każdym stanie')),
      h('div.sw', null, cfg.icons.slice().sort().map(n => iconButton(n, o, setIcon))),
      h('div.f', null, h('span', null, tr('Własne ikony')), h('div.sw', null, cfg.custom.map((n, i) => iconButton(n, o, setIcon, tr`Własna ikona ${i + 1}`))),
        h('small', null, tr('PNG, JPG, SVG lub WebP. Najlepiej kwadrat. Jednokolorowe ikony na przezroczystym tle przyjmą kolor motywu.')), uploadButton(n => setIcon({ icon: n, big: undefined }))),
      (o.icon || '').startsWith('u:') && [h('label.check', null, h('input', { type: 'checkbox', checked: !!o.full, onchange: x => setIcon({ full: x.target.checked || undefined }) }), tr('Na cały klawisz')),
        h('button.btn.small.danger', { type: 'button', onclick: () => removeIcon(o.icon).catch(x => toast(x.message, true)) }, tr('Usuń tę ikonę z panelu'))],
      field(tr('Tekst zamiast ikony'), big))),
    moveForm(),
    isSide(sel.i) && page !== SAVER ? h('p.hint', null, tr('Tego ekranika nie da się nacisnąć, więc tylko pokazuje.')) : page === SAVER ? h('p.hint', null, tr('Pogody i okładki nie widać, dopóki moduł Pogoda nie ma miejscowości albo gdy nic nie gra.')) : h('hr'),
    page !== SAVER && !isSide(sel.i) && actionEditor(tr('Po naciśnięciu'), k.press, v => change(() => { k.press = v; }), (e.actions || []).length ? k.entity : null, byId[e.swap] && tr`Domyślnie: na zmianę z „${byId[e.swap].name}”`),
    page !== SAVER && !isSide(sel.i) && holdEditor(k),
    h('div.row', null, page !== SAVER && !isSide(sel.i) && k.press && act(tr('Wypróbuj'), 'small', () => api('POST', 'do', k.press)), h('button.btn.small.danger', { type: 'button', onclick: () => put('') }, tr('Usuń z klawisza')))
  ];
}
let iconsOpen = false, sameIcon = true;
const clean = l => Object.fromEntries(Object.entries(l).filter(([, v]) => v !== undefined));
const iconButton = (n, o, setLook, name) => h('button', { type: 'button', title: name || n, 'aria-label': name || tr('Ikona ') + n, 'aria-pressed': String(o.icon === n), onclick: () => setLook({ icon: o.icon === n ? undefined : n, big: undefined, full: undefined }) },
  h('img', { alt: '', loading: 'lazy', src: lookURL({ icon: n, state: 'off', theme: cfg.panel.theme }) }));
const lookURL = (l, size) => '/api/key.png?' + new URLSearchParams({ look: JSON.stringify(l), size: size || 64 });

// Zamienia dowolny obrazek na kwadratowy PNG, żeby panel nie musiał znać innych formatów.
async function toPNG(file) {
  const url = URL.createObjectURL(file), img = new Image();
  try {
    img.src = url;
    await img.decode().catch(() => { throw new Error(tr('Przeglądarka nie umie odczytać pliku ') + file.name); });
    const n = 128, w = img.naturalWidth || n, k = img.naturalHeight || n, c = document.createElement('canvas');
    c.width = c.height = n;
    const g = c.getContext('2d', { willReadFrequently: true }), draw = f => { const z = f(n / w, n / k); g.clearRect(0, 0, n, n); g.drawImage(img, (n - w * z) / 2, (n - k * z) / 2, w * z, k * z); };
    draw(Math.max); // zdjęcie wypełnia kwadrat
    if (g.getImageData(0, 0, n, n).data.some((v, i) => i % 4 === 3 && v < 250)) draw(Math.min); // ikona z przezroczystością mieści się cała
    return await new Promise(ok => c.toBlob(ok, 'image/png'));
  } finally { URL.revokeObjectURL(url); }
}
// Logo startowe: gotowe albo własny obrazek, który można przesunąć i powiększyć. Podgląd panelu Ajazz pokazuje go tak, jak widać przez klawisze,
// a na ekranie na GPIO widać całość, bo tam obraz rysuje sam system.
const KEYS03 = [[16, 21], [120, 21], [226, 21], [16, 127], [120, 127], [226, 127]];
function logoCard() {
  const me = usb(), gpio = me.kind === 'gpio', W = gpio ? me.w : 320, H = gpio ? me.h : 240, box = h('section.card.bootcard');
  if (!gpio && view.replug) {
    put(box, h('h2', null, tr('Logo po włączeniu')), h('p.err', null, tr('Panel nie potwierdził zapisu. Wyjmij jego wtyczkę USB i włóż ponownie, a zobaczysz, czy logo się zmieniło. Do tego czasu klawisze pokazują stary obraz.')));
    return box;
  }
  let kind = 'klikaros', own = null, zoom = 1, x = 0, y = 0;
  const ready = {}, canvas = (cls, props) => { const c = h('canvas' + cls, props); c.width = W; c.height = H; return c; };
  const view2 = canvas('.bootlogo', { role: 'img', tabindex: 0 }), note = h('p.hint'), range = h('input', { type: 'range', min: 0, max: 100, step: 1, value: 0 }), tools = h('div.col', null, field(tr('Powiększenie'), range));
  const file = h('input', { type: 'file', accept: 'image/*', hidden: true, 'aria-label': tr('Plik z logo') });
  const scale = () => Math.max(W / own.width, H / own.height) * zoom;
  const paint = g => {
    const im = kind === 'own' ? own : ready[kind];
    g.fillStyle = '#000'; g.fillRect(0, 0, W, H); g.imageSmoothingQuality = 'high';
    if (!im) return;
    if (kind !== 'own') { const k = Math.min(W / im.width, H / im.height), w = im.width * k, t = im.height * k; return g.drawImage(im, (W - w) / 2, (H - t) / 2, w, t); }
    const k = scale(), w = im.width * k, t = im.height * k, keep = (v, over) => Math.min(Math.max(v, -Math.max(over, 0) / 2), Math.max(over, 0) / 2);
    x = keep(x, w - W); y = keep(y, t - H);
    g.drawImage(im, (W - w) / 2 + x, (H - t) / 2 + y, w, t);
  };
  const show = () => {
    const g = view2.getContext('2d'), c = canvas(''); paint(gpio ? g : c.getContext('2d'));
    if (!gpio) {
      g.globalAlpha = 1; g.fillStyle = '#1b2024'; g.fillRect(0, 0, W, H); g.globalAlpha = .18; g.drawImage(c, 0, 0); g.globalAlpha = 1;
      for (const [a, b] of KEYS03) g.drawImage(c, a, b, 76, 76, a, b, 76, 76);
    }
    view2.classList.toggle('own', kind === 'own'); tools.hidden = kind !== 'own';
    view2.setAttribute('aria-label', kind === 'own' ? tr('Podgląd własnego logo. Strzałki je przesuwają.') : tr('Podgląd logo KlikarOS'));
    note.textContent = kind !== 'own' ? '' : gpio ? tr('Przesuń obrazek palcem. To, co wystaje poza ramkę, zostanie przycięte.') : tr('Przesuń obrazek palcem. Jasne pola to klawisze, a tego, co między nimi, nie będzie widać.');
    for (const b of choice.children) b.setAttribute('aria-pressed', String(b.value === kind));
  };
  const pick = k => { kind = k; if (k === 'own' || ready[k]) return show(); const im = new Image(); im.onload = () => { ready[k] = im; show(); }; im.src = gpio ? 'logo.png?gpio' : 'logo.png'; show(); };
  const choice = h('div.pair', { role: 'group', 'aria-label': tr('Które logo') }, [['klikaros', 'KlikarOS'], ['own', tr('Własny obrazek')]].map(([k, name]) => h('button.btn.small', { type: 'button', value: k, onclick: () => k === 'own' && (!own || kind === 'own') ? file.click() : pick(k) }, name)));
  const load = async f => {
    const im = new Image(), url = URL.createObjectURL(f);
    try {
      im.src = url; await im.decode().catch(() => { throw new Error(tr('Przeglądarka nie umie odczytać pliku ') + (f.name || '')); });
      // Zmniejszanie po połowie daje gładszy obraz niż jeden duży skok. SVG bez wymiarów zgłasza zero.
      let c = h('canvas'), w = im.naturalWidth || W, t = im.naturalHeight || H; const k = Math.min(1, 2048 / Math.max(w, t));
      c.width = Math.max(1, w * k); c.height = Math.max(1, t * k); c.getContext('2d').drawImage(im, 0, 0, c.width, c.height);
      while (Math.min(c.width / W, c.height / H) > 4) { const n = h('canvas'); n.width = c.width >> 1; n.height = c.height >> 1; n.getContext('2d').drawImage(c, 0, 0, n.width, n.height); c = n; }
      own = c; zoom = 1; x = y = 0;
      const all = Math.min(W / c.width, H / c.height) / Math.max(W / c.width, H / c.height); // cały obrazek, z czarnymi brzegami
      range.onchange = range.oninput = () => { const before = zoom; zoom = all * (4 / all) ** (range.value / 100); if (Math.abs(zoom - 1) < .04) zoom = 1; x *= zoom / before; y *= zoom / before; show(); };
      range.value = 100 * Math.log(1 / all) / Math.log(4 / all);
      pick('own');
    } catch (e) { toast(e.message, true); } finally { URL.revokeObjectURL(url); }
  };
  file.onchange = () => { const f = file.files[0]; file.value = ''; if (f) load(f); };
  let from = null;
  view2.onpointerdown = e => { if (kind === 'own') { from = [e.clientX, e.clientY, x, y]; view2.setPointerCapture(e.pointerId); } };
  view2.onpointermove = e => { if (!from) return; const k = W / view2.getBoundingClientRect().width; x = from[2] + (e.clientX - from[0]) * k; y = from[3] + (e.clientY - from[1]) * k; show(); };
  view2.onpointerup = view2.onpointercancel = () => { from = null; };
  view2.onkeydown = e => { const d = { ArrowLeft: [-4, 0], ArrowRight: [4, 0], ArrowUp: [0, -4], ArrowDown: [0, 4] }[e.key]; if (d && kind === 'own') { e.preventDefault(); x += d[0]; y += d[1]; show(); } };
  const send = async (query, data, done) => {
    const p = cfg.panel, here = () => cfg.panel === p && document.querySelector('.bootcard'); // zapis trwa, więc ktoś mógł przejść gdzie indziej
    try { await api('POST', 'logo' + query, data); p.ownLogo = query !== '?name=ajazz'; if (here()) draw(); toast(done); } catch (e) {
      if (cfg.panel !== p) throw e;
      await loadState().catch(() => {});
      if (!view.replug || !document.querySelector('.bootcard')) throw e;
      p.ownLogo = true; draw(); // to samo mówi teraz karta
    }
  };
  const save = act(gpio ? tr('Zapisz') : tr('Zapisz w panelu'), 'main', async () => {
    if (!gpio && !confirm(tr('Zapisać to logo w panelu? Zastąpi obecne. Nie wyjmuj wtyczki, dopóki zapis się nie skończy.'))) return;
    let data = ''; const c = canvas('');
    if (kind === 'own') { paint(c.getContext('2d')); data = await new Promise(ok => c.toBlob(ok, 'image/png')); }
    if (gpio) {
      await api('POST', 'logo' + (kind === 'own' ? '' : '?name=' + kind), data); me.logo = kind === 'own' ? '1' : '';
      return toast(me.on ? tr('Zapisano. Ekran pokaże teraz nowe logo.') : tr('Zapisano. Ekran pokaże je, gdy się włączy.'));
    }
    await send(kind === 'own' ? '' : '?name=' + kind, data, tr('Zapisano. Nowe logo zobaczysz, gdy wyjmiesz i włożysz wtyczkę panelu.'));
  });
  const back = !gpio && cfg.panel.ownLogo && act(tr('Przywróć logo Ajazz'), 'small', async () => {
    if (confirm(tr('Przywrócić logo Ajazz? Nie wyjmuj wtyczki, dopóki zapis się nie skończy.'))) await send('?name=ajazz', '', tr('Przywrócono. Logo Ajazz zobaczysz, gdy wyjmiesz i włożysz wtyczkę panelu.'));
  });
  put(box, h('h2', null, tr('Logo po włączeniu')), h('p.dim', null, gpio ? tr('Ten obraz widać na ekranie przez chwilę, gdy system się uruchamia.') : tr('Ten obraz panel pokazuje, zanim system się uruchomi. Jest zapisany w pamięci panelu.')), choice, view2, tools, note, file, h('div', null, save), back && h('div', null, back));
  pick('klikaros');
  if (gpio && me.logo) fetch('/api/' + at('logo')).then(x => x.ok && x.blob()).then(b => b && load(b)).catch(() => {});
  return box;
}
function uploadButton(done) {
  const input = h('input', { type: 'file', accept: 'image/*', multiple: true, hidden: true, 'aria-label': tr('Pliki ikon'), onchange: async () => {
    let last;
    try {
      for (const f of input.files) {
        const r = await fetch('/api/icons', { method: 'POST', headers: { 'X-Ajazz': '1' }, body: await toPNG(f) }), j = await r.json();
        if (!r.ok) throw new Error(cap(j.error));
        cfg.custom = j.custom; last = j.name;
      }
    } catch (e) { toast(e.message, true); }
    if (last) done(last);
  } });
  return h('div', null, h('button.btn.small', { type: 'button', onclick: () => input.click() }, tr('Wgraj ikony')), input);
}
async function removeIcon(n) {
  const all = layout.pages.concat(layout.saver), used = all.flatMap(p => p.keys).filter(k => k && Object.values(k.looks || {}).some(l => l.icon === n)).length;
  if (used > 1 && !confirm(tr`Tej ikony używa kilka klawiszy (${used}). Usunąć ją ze wszystkich?`)) return;
  cfg.custom = (await api('DELETE', 'icons/' + encodeURIComponent(n))).custom;
  change(() => all.forEach(p => p.keys.forEach(k => k && Object.values(k.looks || {}).forEach(l => { if (l.icon === n) { delete l.icon; delete l.full; } }))));
}

// Motyw działa od razu na wszystkich klawiszach.
function themeForm() {
  const show = [{ state: 'on', icon: 'lamp', label: tr('Lampa') }, { state: 'off', icon: 'plug', label: tr('Biurko') }, { state: 'info', icon: 'rain', label: tr('Jutro') }, { state: 'nav', icon: 'home', label: tr('Dom') }];
  return [h('h2', null, tr('Motyw ikon')), h('p.hint', null, tr('Zmienia się od razu na wszystkich klawiszach. Kolory i ikony ustawione na pojedynczych klawiszach zostają.') + (layout.pages.some(p => p.view) ? ' ' + tr('Gotowe widoki mają własny wygląd.') : '')),
    cfg.themes.map(t => h('button.theme', { type: 'button', 'aria-pressed': String((cfg.panel.theme || '') === t.id), onclick: async () => {
      const old = cfg.panel.theme;
      try { cfg.panel.theme = t.id || undefined; await api('PUT', 'panel', { theme: t.id || '' }); } catch (e) { cfg.panel.theme = old; toast(e.message, true); }
      draw();
    } }, h('b', null, t.name), h('span', null, show.map(l => h('img', { alt: '', width: 64, height: 64, src: lookURL({ ...l, theme: t.id }, 128) })))))];
}

// Przycisk lub pokrętło może działać wszędzie albo tylko na jednej stronie.
function scoped(kind) {
  const pg = pageAt(page), up = parentOf(pg), group = up || (subsOf(pg).length ? pg : null), at = pg[kind][sel.i] ? pg : up && up[kind][sel.i] ? up : layout;
  const c = at[kind][sel.i] || {}, put = () => { at[kind][sel.i] = c; };
  const radio = (to, text) => h('label.check', null, h('input', { type: 'radio', name: 'zakres', checked: at === to, onchange: () => change(() => { if (to !== pg) pg[kind][sel.i] = null; if (to === layout && up) up[kind][sel.i] = null; if (to !== layout) to[kind][sel.i] = clone(c); }) }), text);
  const scope = h('fieldset', { style: 'border:0;margin:0;padding:0' }, h('legend', { style: 'padding:0;font-weight:600;font-size:15px' }, tr('Gdzie działa')),
    radio(layout, tr('Na wszystkich stronach')),
    group && radio(group, tr`Na stronie ${group.name} i jej podstronach`),
    group !== pg && radio(pg, tr('Tylko na stronie ') + pageName(pg)));
  return { c, put, scope, at };
}
const nameField = (c, put, auto) => field(tr('Nazwa'), h('input', { value: c.name || '', placeholder: auto || tr('Wolny'), maxlength: 24, onchange: e => typed(() => { c.name = e.target.value.trim() || undefined; put(); }) }), tr('Widać ją w konfiguratorze. Ten element nie ma ekranu.'));
function roundForm() {
  const { c, put, scope } = scoped('rounds');
  return [h('h2', null, ROUNDS[sel.i]), nameField(c, put, actionName(c.press)), actionEditor(tr('Po naciśnięciu'), c.press, v => change(() => { c.press = v; put(); })),
    sel.i === 1 && !(c.hold) && view.hold && h('p.hint', null, tr('Przytrzymany przez 2 sekundy otwiera ustawianie klawiszy na samym panelu.')),
    view.panel && !view.hold ? holdEditor(c) : actionEditor(tr('Po przytrzymaniu'), c.hold, v => change(() => { c.hold = v; put(); })), scope];
}
// Gotowe pary „obrót i naciśnięcie” dla wszystkiego, co gra.
function knobPresets() {
  const out = [], act = (e, d) => (e.actions || []).some(a => a.id === d) ? { entity: e.id, do: d } : undefined;
  for (const e of ents.filter(x => MODULE(x.id) !== 'core')) {
    const level = id => (e.levels || []).some(l => l.id === id), play = act(e, 'toggle');
    if (e.kind === 'timer' && level('set')) out.push([tr`${e.name}: obrót lub naciśnięcie otwiera ustawianie czasu`, { entity: e.id, level: 'set', step: 1 }, act(e, 'step')]);
    if (level('volume')) out.push([tr`${e.name}: głośność` + (act(e, 'mute') ? tr(', naciśnięcie wycisza') : ''), { entity: e.id, level: 'volume', step: 2 }, act(e, 'mute') || play]);
    for (const l of e.lists || []) out.push([tr`${e.name}: ${l.label.toLowerCase()} z okładką, naciśnięcie włącza lub wstrzymuje`, { entity: e.id, level: 'list:' + l.id, step: 0 }, play]);
    if (e.kind === 'cover') continue;
    if (act(e, 'next') && act(e, 'prev')) out.push([tr`${e.name}: poprzedni i następny utwór, naciśnięcie wstrzymuje`, { entity: '', level: '@do', step: 0, left: act(e, 'prev'), right: act(e, 'next') }, play]);
    if (level('position')) out.push([tr`${e.name}: przewijanie, naciśnięcie wstrzymuje`, { entity: e.id, level: 'position', step: 10 }, play]);
  }
  return out;
}
let ownTurn = ''; // pokrętło, w którym widać oba polecenia, choć to zwykła zmiana utworu
function knobForm() {
  const { c, put, scope, at } = scoped('knobs'), t = c.turn, here = page + '/' + sel.i, simple = track(t) && ownTurn !== here;
  const set = v => change(() => { c.turn = v; put(); });
  const cur = !t ? '' : simple ? '@track\n' + t.left.entity : t.level === '@do' ? '@do\n' : t.entity + '\n' + t.level;
  // Co da się kręcić w danym urządzeniu, razem z jego ustawieniami.
  const ways = e => (e.levels || []).map(l => [e.id + '\n' + l.id, l.id === '@page' ? tr('Zmiana strony') : l.id === '@sub' ? tr('Zmiana podstrony') : e.of && e.part ? e.part : l.label])
    .concat((e.lists || []).map(l => [e.id + '\nlist:' + l.id, tr`${l.label} z okładką`]), ['next', 'prev'].every(d => (e.actions || []).some(a => a.id === d)) && MODULE(e.id) !== 'core' && e.kind !== 'cover' && e.kind !== 'choice' ? [['@track\n' + e.id, tr('Poprzedni i następny utwór')]] : []);
  const items = [{ v: '@do\n', name: tr('Własne polecenia w lewo i w prawo') }], turns = entityItems(e => ways(e).length || ents.some(k => k.of === e.id && ways(k).length));
  for (const x of turns) {
    const all = [x, ...(x.kids || [])].flatMap(k => ways(byId[k.v]).map(w => ({ v: w[0], name: w[1], note: k === x ? '' : k.note })));
    items.push(all.length === 1 || MODULE(x.v) === 'core' ? all.map(w => ({ ...x, kids: undefined, v: w.v, name: MODULE(x.v) === 'core' ? w.name : x.name, note: MODULE(x.v) === 'core' ? '' : w.name, told: w.name })) : { ...x, v: undefined, note: all.map(w => w.name).slice(0, 4).join(', '), kids: all });
  }
  const time = t && range(t.entity, t.level).unit === 's', say = v => tr`Zmiana na jeden ząbek: ${v}${time ? ' s' : '%'}`, step = t && t.step || (time ? 10 : 2);
  const out = h('span', null, say(step)), sets = knobPresets();
  const turnTo = v => {
    const [entity, level] = v.split('\n');
    ownTurn = entity === '@do' ? here : '';
    if (!v) return set(undefined);
    if (entity === '@track') return set({ entity: '', level: '@do', step: 0, left: { entity: level, do: 'prev' }, right: { entity: level, do: 'next' } });
    if (entity === '@do') return set({ entity: '', level: '@do', step: 0, left: t && t.left, right: t && t.right });
    set({ entity, level, step: range(entity, level).unit === 's' ? 10 : 2 });
  };
  const lists = !!t && t.level.startsWith('list:'), near = t && (t.entity || (t.right || t.left || {}).entity);
  const auto = !c.turn && !c.press && !c.hold || at === layout ? viewKnob(sel.i) : null;
  return [h('h2', null, KNOBS[sel.i]), auto && h('p.hint', null, tr`Na tej stronie działa dla widoku: ${knobName(auto)}. Własne ustawienie wybierz tylko dla tej strony.`),
    sets.length > 0 && h('div.f', null, h('span', null, tr('Gotowe zestawy')), chooser(tr('Gotowe zestawy'), { value: '', empty: tr('Wybierz, aby ustawić obrót i naciśnięcie'), pick: v => v && change(() => { ownTurn = ''; c.turn = clone(sets[v][1]); c.press = sets[v][2] && clone(sets[v][2]); put(); }), items: sets.map((s, i) => ({ v: String(i), name: s[0] })) })),
    nameField(c, put, knobName({ ...c, name: '' })),
    h('div.f', null, h('span', null, tr('Obrót')), chooser(tr('Obrót'), { value: cur, pick: turnTo, empty: tr('Nic'), items: items.flat(), lost: t && tr('Niedostępne: ') + (t.entity || (t.left || {}).entity) })),
    t && t.level === '@do' && !simple && [actionEditor(tr('Obrót w lewo'), t.left, v => set({ ...t, left: v })), actionEditor(tr('Obrót w prawo'), t.right, v => set({ ...t, right: v }))],
    t && !lists && t.level[0] !== '@' && (time || range(t.entity, t.level).unit === '%') && h('label.f', null, out, h('input', { type: 'range', min: 1, max: time ? 60 : 10, value: step, oninput: e => { out.textContent = say(e.target.value); }, onchange: e => set({ ...t, step: +e.target.value }) })),
    lists && h('p.hint', null, tr('Kręcenie pokazuje okładki i nazwy na klawiszach. Wybrana pozycja włącza się po chwili bez ruchu albo od razu po naciśnięciu pokrętła.')),
    t && !lists && !/^@(page|sub)$/.test(t.level) && h('label.check', null, h('input', { type: 'checkbox', checked: !t.quiet, onchange: e => set({ ...t, quiet: !e.target.checked }) }), t.level === '@do' ? tr('Pokaż zmianę na klawiszach') : tr('Pokaż poziom na klawiszach podczas kręcenia')),
    actionEditor(tr('Naciśnięcie'), c.press, v => change(() => { c.press = v; put(); }), near && byId[near] && (byId[near].actions || []).length ? near : null),
    view.panel && !view.hold ? null : actionEditor(tr('Po przytrzymaniu'), c.hold, v => change(() => { c.hold = v; put(); })),
    scope];
}
// Co robią przyciski pod klawiszami na stronie z podstronami: lewy i prawy, od razu na całej grupie.
const turner = d => ({ press: { entity: 'core:nav', do: d } });
function subRounds(p, on) { p.rounds[0] = on ? turner('subprev') : null; p.rounds[2] = on ? turner('subnext') : null; }
function addSub() {
  change(() => {
    const top = parentOf(pageAt(page)) || pageAt(page), first = !subsOf(top).length;
    layout.pages.splice(layout.pages.indexOf(top) + subsOf(top).length + 1, 0, { ...blankPage(), name: tr('Podstrona ') + (subsOf(top).length + 1), parent: top.id });
    // Na pierwszej stronie przyciski zostają przy zmianie stron, bo inaczej nie byłoby z niej wyjścia.
    if (first && cfg.shape.rounds && top !== layout.pages[0] && !top.rounds[0] && !top.rounds[2]) subRounds(top, true);
    page = layout.pages.indexOf(top) + subsOf(top).length; sel = { t: 'p' };
  });
}
function pageForm() {
  const pg = layout.pages[page], up = parentOf(pg), subs = subsOf(pg), tops = layout.pages.filter(p => !p.parent), peers = up ? subsOf(up) : tops, n = peers.indexOf(pg), top = up || pg;
  // Strony układają się na nowo: każda z podstronami zaraz za nią.
  const arrange = list => { const kids = p => layout.pages.filter(x => x.parent === p.id); layout.pages = list.flatMap(p => [p, ...kids(p)]); page = layout.pages.indexOf(pg); };
  const move = d => change(() => {
    const o = peers[n + d], a = layout.pages.indexOf(pg), b = layout.pages.indexOf(o);
    [layout.pages[a], layout.pages[b]] = [o, pg];
    arrange(layout.pages.filter(p => !p.parent));
  });
  // Strona bez podstron nie może zostać z przyciskami, które je przełączają.
  const tidy = p => { const d = i => ((p.rounds[i] || {}).press || {}).do; if (p && !subsOf(p).length && d(0) === 'subprev' && d(2) === 'subnext') subRounds(p, false); };
  const nest = id => change(() => { if (id) { pg.parent = id; layout.pages.splice(layout.pages.indexOf(pg), 1); layout.pages.push(pg); } else delete pg.parent; arrange(layout.pages.filter(p => !p.parent)); tidy(up); });
  const remove = () => {
    if (subs.length && !confirm(tr`Usunąć stronę ${pg.name} razem z jej podstronami?`)) return;
    change(() => { layout.pages = layout.pages.filter(p => p !== pg && p.parent !== pg.id); tidy(up); page = up ? layout.pages.indexOf(up) : Math.max(0, Math.min(page, layout.pages.length) - 1); sel = { t: 'k', i: 0 }; });
  };
  const does = d => ((top.rounds[d] || {}).press || {}).do, mode = does(0) === 'subprev' && does(2) === 'subnext' ? 'sub' : !top.rounds[0] && !top.rounds[2] ? 'page' : 'own';
  return [h('h2', null, up ? tr('Podstrona') : tr('Strona')), field(tr('Nazwa'), h('input', { value: pg.name, maxlength: 20, onchange: e => typed(() => { pg.name = e.target.value.trim() || pg.name; }) })),
    h('p.hint', null, tr('Pierwsza strona pokazuje się po włączeniu panelu.')),
    pg.view ? h('div.step', null, h('b', null, tr('Gotowy widok: ') + viewName(pg.view)),
      cfg.shape.knobs > 0 && h('p.hint', null, tr('Duże pokrętło przechodzi po widokach i ich podstronach. Lewe i prawe sterują tym, co widać.')),
      h('div.row', null, h('button.btn.small', { type: 'button', onclick: () => gallery(pg) }, tr('Zmień widok')), h('button.btn.small', { type: 'button', onclick: () => change(() => { delete pg.view; delete pg.still; }) }, tr('Zrób zwykłą stronę'))),
      h('p.dim', null, turnText()), h('button.btn.small', { type: 'button', onclick: openTurns }, tr('Zmienianie widoków')))
      : room(pg) > 0 && h('button.btn.small', { type: 'button', onclick: () => gallery(pg) }, tr('Pokaż tu gotowy widok')),
    !subs.length && (up || tops.length > 1) && field(tr('Miejsce'), select([['', tr('Osobna strona')]].concat(tops.filter(p => p !== pg).map(p => [p.id, tr('Podstrona strony ') + p.name])), pg.parent || '', nest)),
    cfg.shape.rounds > 0 && (up || subs.length > 0) && field(tr('Lewy i prawy przycisk pod klawiszami'), select([['sub', tr('Przełączają podstrony')], ['page', tr('Działają jak na innych stronach')]].concat(mode === 'own' ? [['own', tr('Własne ustawienie')]] : []), mode, v => v !== 'own' && change(() => subRounds(top, v === 'sub'))),
      tr`Dotyczy strony ${top.name} i jej podstron. Podstrony przełączysz też klawiszem, pokrętłem albo innym przyciskiem: wybierz „Zmiana strony”.`),
    h('div.row', null, h('button.btn.small', { type: 'button', disabled: n === 0, onclick: () => move(-1) }, tr('Wcześniej')), h('button.btn.small', { type: 'button', disabled: n === peers.length - 1, onclick: () => move(1) }, tr('Później')),
      h('button.btn.small.danger', { type: 'button', disabled: !up && tops.length === 1, onclick: remove }, up ? tr('Usuń podstronę') : tr('Usuń stronę'))),
    h('button.btn.small', { type: 'button', onclick: addSub }, tr('Dodaj podstronę'))];
}
function sceneForm() {
  const s = (layout.scenes || [])[sel.i];
  if (!s) { sel = { t: 'k', i: 0 }; return keyForm(); }
  return [h('h2', null, tr('Scena')), field(tr('Nazwa'), h('input', { value: s.name, maxlength: 20, onchange: e => typed(() => { s.name = e.target.value.trim() || s.name; }) })),
    h('p.hint', null, tr('Scena wykonuje wszystkie polecenia naraz. Po zapisaniu przypiszesz ją do klawisza lub przycisku.')),
    s.steps.map((a, i) => h('div.step', null, actionEditor(tr`Polecenie ${i + 1}`, a, v => change(() => { if (v) s.steps[i] = v; else s.steps.splice(i, 1); })))),
    actionEditor(tr('Dodaj polecenie'), null, v => v && change(() => { s.steps.push(v); })),
    h('div.row', null, act(tr('Wypróbuj'), 'small', async () => { for (const a of s.steps) await api('POST', 'do', a); }, { disabled: !s.steps.length }),
      h('button.btn.small.danger', { type: 'button', onclick: () => change(() => { layout.scenes.splice(sel.i, 1); sel = { t: 'k', i: 0 }; }) }, tr('Usuń scenę')))];
}

// ---- szukanie na długich listach ----
const plain = s => s.toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '').replaceAll('\u0142', 'l'); // „zarowka” znajduje „Żarówka”
const finds = {}; // zostaje po przejściu na inną zakładkę
// Pole szukania i przyciski filtrów [id, napis, warunek]. hits(lista, tekst) zwraca to, co pasuje; group to dodatkowa lista wyboru.
function finder(name, label, filters, draw, group) {
  const at = finds[name] = finds[name] || { q: '', f: '', g: '' };
  // Po zmianie wyniki zaczynają się pod polem, także gdy lista była przewinięta.
  const go = () => { draw(); const up = tags.getBoundingClientRect().top - bar.getBoundingClientRect().bottom; if (up < 0) scrollBy(0, up - 12); };
  const box = h('input', { type: 'search', value: at.q, placeholder: label, 'aria-label': label, enterkeyhint: 'search', autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', oninput: () => { at.q = box.value; go(); }, onkeydown: e => e.key === 'Enter' && box.blur() });
  const pick = group && h('select', { 'aria-label': group.label, onchange: () => { at.g = pick.value; go(); } }), bar = h('div.find', null, box, pick);
  const chips = [['', tr('Wszystkie')], ...filters].map(([id, text, test]) => ({ id, text, test, b: h('button', { type: 'button', onclick: () => { at.f = id; go(); } }) }));
  const said = h('span', { role: 'status' }), sum = h('div.row.between', { hidden: true }, said, h('button.btn.small', { type: 'button', onclick: () => { at.q = at.f = at.g = box.value = ''; go(); } }, tr('Pokaż wszystko')));
  const tags = h('div.chips', { role: 'group', 'aria-label': tr('Filtry') }, chips.map(c => c.b));
  let groups = '';
  const hits = (list, text) => {
    bar.hidden = tags.hidden = !list.length;
    if (group) {
      const all = [...new Set(list.map(group.of))].sort((a, b) => a.localeCompare(b, lang)), key = all.join('|');
      if (at.g && !all.includes(at.g)) at.g = '';
      if (key !== groups) { groups = key; put(pick, h('option', { value: '' }, group.all), all.map(g => h('option', { value: g }, g))); }
      pick.value = at.g; pick.hidden = all.length < 2;
    }
    const words = plain(at.q).split(/\s+/).filter(Boolean);
    const some = list.filter(x => { if (at.g && group.of(x) !== at.g) return false; const t = plain(text(x)); return words.every(w => t.includes(w)); });
    let out = some;
    for (const c of chips) {
      const l = c.test ? some.filter(c.test) : some, on = c.id === at.f;
      if (on) out = l;
      c.b.textContent = `${c.text} ${l.length}`; c.b.setAttribute('aria-pressed', String(on)); c.b.hidden = !on && !!c.id && !l.length;
    }
    sum.hidden = !list.length || !(words.length || at.f || at.g);
    const t = out.length ? tr`Pokazuję ${out.length} z ${list.length}` : tr('Nic nie pasuje');
    if (said.textContent !== t) said.textContent = t;
    return out;
  };
  return { bar, tags, sum, hits };
}

// ---- urządzenia ----
const song = e => [tr('playlista'), tr('album'), tr('ulubione Sonos')].includes(e.detail);
const partsOf = e => ents.filter(x => x.of === e.id);
const toggler = e => (e.actions || []).some(a => a.id === 'toggle') && e.state !== 'offline' ? act(tr('Przełącz'), 'small', () => api('POST', 'do', { entity: e.id, do: 'toggle' }), { 'aria-label': tr('Przełącz: ') + e.name }) : null;
const lister = e => e.kind === 'checklist' && h('a.btn.small', { href: '#lista/' + encodeURIComponent(e.id) }, tr('Otwórz listę'));
// Urządzenia jednego modułu, na żywo: od razu widać, co już się połączyło, a co nie i dlaczego.
function devicesOf(id, changed) {
  const rows = h('div.col.kept'), sum = h('summary'), box = h('details.step', null, sum, rows);
  let last = '', ids = '';
  const show = () => {
    const list = ents.filter(e => MODULE(e.id) === id && !song(e) && !byId[e.of]), key = JSON.stringify(list.map(e => [e.id, e.name, e.state, e.status, e.link, !!(e.actions || []).length]));
    if (key === last) return;
    if (!ids && list.length) box.open = list.length <= 8 && list.some(e => e.kind !== 'value'); // długa lista odsunęłaby ustawienia
    last = key; box.hidden = !list.length; sum.textContent = tr`Urządzenia i odczyty: ${list.length}`;
    put(rows, list.map(e => h('div.row.between', null, h('span.grow', null, e.name, h('small', null, [e.link, e.state === 'offline' ? '' : e.detail, partsOf(e).length && tr`odczyty i ustawienia: ${partsOf(e).length}`].filter(Boolean).join(', '))), h('span.tag', { class: e.state }, e.status || STATES[e.state] || ''), lister(e), toggler(e))));
    const now = list.map(e => e.id).join('|');
    if (changed && ids && ids !== now) changed();
    ids = now;
  };
  live.push(show); show();
  return box;
}
const spread = new Set(); // rozwinięte urządzenia
function drawDevices() {
  const body = h('tbody'), bands = h('div.col'), empty = h('p.dim', null, tr('Nie znalazłem jeszcze żadnych urządzeń. Włącz i ustaw moduły w '), h('a', { href: '#sklep' }, tr('Sklepie')), '.');
  let last = '';
  // Urządzenie bywa na klawiszu, pod pokrętłem, pod przyciskiem i na wygaszaczu.
  const uses = (p, id) => [p.keys, p.knobs, p.rounds].some(l => (l || []).some(x => x && (x.entity === id || [x.press, x.hold, x.turn, (x.turn || {}).left, (x.turn || {}).right].some(a => a && a.entity === id))));
  const keyed = e => layout.pages.some(p => p.keys.some(k => k && k.entity === e.id));
  const where = e => layout.pages.filter(p => uses(p, e.id)).map(pageName).concat(uses(layout, e.id) ? tr('Wszystkie strony') : [], layout.saver && uses(layout.saver, e.id) ? tr('Wygaszacz') : []).join(', ');
  const find = finder('urzadzenia', tr('Szukaj urządzenia'), [['off', tr('Niedostępne'), e => e.state === 'offline' && !byId[e.of]], ['loose', tr('Poza układem'), e => !byId[e.of] && !where(e)], ['dev', tr('Do sterowania'), e => e.kind !== 'value'], ['value', tr('Odczyty'), e => e.kind === 'value']],
    () => fill(), { label: tr('Moduł'), all: tr('Każdy moduł'), of: e => modName(e.id) });
  const fill = () => {
    const all = ents.filter(e => MODULE(e.id) !== 'core' && !song(e))
      .sort((a, b) => (a.kind === 'value') - (b.kind === 'value')); // najpierw urządzenia, potem same odczyty
    const list = find.hits(all, e => [e.name, e.orig, e.detail, e.label, modName(e.id), e.link, where(e)].filter(Boolean).join(' '));
    empty.hidden = all.length > 0; table.hidden = !list.length;
    // Odczyty stoją pod swoim urządzeniem i pokazują się po rozwinięciu. Gdy pasują tylko one, widać je od razu.
    const has = new Set(list.map(e => e.id)), rows = list.filter(e => !has.has(e.of)).flatMap(e => [e, ...(spread.has(e.id) ? partsOf(e) : [])]);
    const key = JSON.stringify(rows.map(e => [e, where(e), partsOf(e).length]));
    if (key === last) return;
    last = key;
    put(body, ...rows.map(e => {
      const on = where(e), n = has.has(e.id) ? partsOf(e).length : 0, sub = spread.has(e.of) && has.has(e.of);
      return h('tr', { class: (keyed(e) ? '' : 'loose') + (sub ? ' inner' : '') }, h('th', { scope: 'row' }, sub ? e.part || e.name : e.name, ' ', h('span.dim', { style: 'font-weight:500' }, e.orig || e.detail || ''),
        n > 0 && h('button.parts', { type: 'button', 'data-of': e.id, 'aria-expanded': String(spread.has(e.id)), onclick: () => { spread.has(e.id) ? spread.delete(e.id) : spread.add(e.id); fill(); const b = body.querySelector(`[data-of="${CSS.escape(e.id)}"]`); if (b) b.focus(); } }, tr`Odczyty i ustawienia: ${n}`)), h('td', null, modName(e.id)), h('td', null, e.link || ''),
        h('td', null, h('span.tag', { class: e.state }, e.status || '')), h('td.on', null, h('div.row', null, on && h('span', null, on), !keyed(e) && h('button.btn.small', { type: 'button', onclick: () => pickPage(e) }, tr('Dodaj do układu')))),
        h('td', null, h('div.row', { style: 'flex-wrap:nowrap' }, act(tr('Zmień nazwę'), 'small', () => rename(e)), lister(e), toggler(e))));
    }));
  };
  const table = h('div.tw', null, h('table', null, h('thead', null, h('tr', null, [tr('Nazwa'), tr('Moduł'), tr('Połączenie'), tr('Stan'), tr('Strona'), ''].map(t => h('th', { scope: 'col' }, t)))), body));
  live.push(fill);
  let opened, drawn = '';
  const drawBands = () => {
    const wait = mods.filter(m => m.enabled && m.busy), todo = mods.filter(m => m.enabled && !m.ok && !m.busy), key = JSON.stringify([wait, todo].map(l => l.map(m => [m.id, m.status])));
    if (key === drawn) return;
    drawn = key;
    put(bands, wait.length > 0 && h('section.card', { role: 'status' }, wait.map(m => h('div.run', null, h('span.spin', { 'aria-hidden': 'true' }), h('span', null, h('b', null, m.name), ': ' + m.status)))), todo.length > 0 && h('details.card.todo', { open: opened ?? (todo.length < 4 || !ents.some(e => MODULE(e.id) !== 'core' && MODULE(e.id) !== 'timer')), ontoggle: e => { opened = e.target.open; } },
      h('summary', null, tr`Moduły do ustawienia: ${todo.length}`),
      h('ul', null, todo.map(m => h('li', null, h('div.grow', null, h('b', null, m.name), h('span.dim', null, m.status)),
        act(tr('Nie używam'), 'small', async () => { await api('POST', `modules/${m.id}/enable`, { on: false }); await reload(); toast(tr`Moduł ${m.name} jest wyłączony. Włączysz go w Sklepie.`); }),
        h('button.btn.small.amber', { type: 'button', onclick: () => { shopSel = m.id; wantSheet = true; location.hash = '#sklep'; } }, tr('Ustaw')))))));
  };
  live.push(drawBands);
  const reload = async () => { mods = await api('GET', 'modules'); drawBands(); };
  reload().catch(() => {});
  return h('main.wrap', null, h('div.row.between', null, h('h1', null, tr('Urządzenia')), act(tr('Odśwież'), 'small', reload)), bands, find.bar, find.tags, find.sum, table, empty);
}
async function rename(e) {
  const n = prompt(tr`Nowa nazwa. Puste pole przywraca nazwę „${e.orig || e.name}”.`, e.name);
  if (n !== null) { await api('PUT', 'name', { entity: e.id, name: n.trim() }); await loadState(); }
}
const room = x => x.keys.slice(0, mainKeys()).filter(k => !k).length;
// Pyta, na której stronie położyć urządzenie.
async function pickPage(e) {
  try { views = await api('GET', 'views'); } catch (x) { /* wystarczy to, co już wiadomo */ }
  const on = (cfg.screens || []).length > 1 && cfg.screens.find(x => x.id === screen);
  const go = id => { // układ mógł się tymczasem zmienić na panelu
    const p = layout.pages.findIndex(x => x.id === id);
    box.close();
    if (id && !(p >= 0 && room(layout.pages[p]))) { toast(tr('Ta strona właśnie się zmieniła. Wybierz jeszcze raz.'), true); return pickPage(e); }
    place(e, p);
  };
  const line = (name, small, f, sub) => h('button.btn', { type: 'button', class: sub ? 'sub' : '', disabled: !f, onclick: f }, name, h('small', null, small));
  const whole = views.find(v => v.id === e.id && !layout.pages.some(p => p.view === v.id));
  const free = n => n ? tr`wolne klawisze: ${n}` : tr('brak wolnych klawiszy');
  const box = h('dialog.qr.topage', { 'aria-label': tr('Wybierz stronę'), onclose: () => box.remove() }, h('h2', null, tr('Wybierz stronę')), h('p.hint', null, e.name + (on ? tr`, ekran: ${on.name}` : '')),
    whole && line(tr('Cały widok'), tr('osobna strona na cały panel'), () => { box.close(); addViews([whole]); wantSheet = true; location.hash = '#uklad'; }),
    layout.pages.map(x => line(x.name, free(room(x)), room(x) ? () => go(x.id) : null, !!x.parent)),
    line(tr('Nowa strona'), free(mainKeys()), () => go('')),
    h('button.btn.main', { type: 'button', onclick: () => box.close() }, tr('Anuluj')));
  document.body.append(box); box.showModal();
}
// Bez podanej strony urządzenie trafia na pierwszą, na której jest miejsce.
function place(e, p = layout.pages.findIndex(room)) {
  if (!layout.pages[p]) { layout.pages.push(blankPage()); p = layout.pages.length - 1; }
  const i = layout.pages[p].keys.slice(0, mainKeys()).findIndex(k => !k);
  layout.pages[p].keys[i] = { entity: e.id, name: e.name, icon: e.icon, press: pressOf(e), looks: {} };
  page = p; sel = { t: 'k', i }; look = null; dirty = wantSheet = true; location.hash = '#uklad';
}

// ---- lista do odhaczania ----
function drawList() {
  const id = part, name = h('h1'), rows = h('div.col.checks'), bar = h('progress', { max: 1 }), said = h('p.dim', { role: 'status' });
  const send = (what, value) => api('POST', 'do', { entity: id, do: what, value });
  const text = h('input', { type: 'text', maxlength: 60, placeholder: tr('Co dopisać?'), 'aria-label': tr('Co dopisać?'), enterkeyhint: 'done', autocomplete: 'off' });
  const plus = act(tr('Dopisz'), 'main', async () => { if (!text.value.trim()) return text.focus(); await send('add', text.value); text.value = ''; text.focus(); });
  const form = h('form.row', { onsubmit: e => { e.preventDefault(); plus.click(); } }, text, plus);
  const clear = act(((byId[id] || {}).actions || []).filter(a => a.id === 'clear').map(a => a.label)[0] || '', 'small', () => send('clear'));
  const words = () => ((byId[id] || {}).checks || []).filter(x => !x.done).map(x => '• ' + x.name).join('\n');
  const sms = h('a.btn.small', null, 'SMS'), wa = h('a.btn.small', { target: '_blank', rel: 'noopener' }, 'WhatsApp');
  const share = h('div.row', { role: 'group', 'aria-label': tr('Wyślij listę') }, h('span.dim', null, tr('Wyślij listę:')), sms, wa, h('button.btn.small', { type: 'button', onclick: () => copy(byId[id].name + '\n' + words()) }, tr('Kopiuj')));
  let last = '';
  live.push(() => {
    const e = byId[id] || { name: tr('Nie ma takiej listy'), checks: [], state: 'offline' }, all = e.checks || [], left = all.filter(x => !x.done), shop = (e.actions || []).some(a => a.id === 'clear'), key = JSON.stringify([e.name, all, e.state]);
    if (key === last) return;
    const at = document.activeElement && document.activeElement.dataset.id; last = key;
    name.textContent = e.name; bar.value = all.length ? 1 - left.length / all.length : 0; bar.hidden = shop || !all.length;
    form.hidden = !shop; clear.hidden = all.length === left.length; clear.parentNode.hidden = !shop || clear.hidden; share.hidden = !shop || !left.length;
    said.textContent = !all.length ? e.status || '' : left.length ? shop ? '' : tr`Zrobione ${all.length - left.length} z ${all.length}` : shop ? '' : tr('Wszystko zrobione');
    const body = e.name + '\n' + words(); if (!share.hidden) { sms.href = 'sms:?body=' + encodeURIComponent(body); wa.href = 'https://wa.me/?text=' + encodeURIComponent(body); }
    put(rows, (shop ? left.concat(all.filter(x => x.done)) : all).map(x => h('button.tick', { type: 'button', role: 'checkbox', 'data-id': x.id, 'aria-checked': String(!!x.done), onclick: () => send('check', x.id).catch(f => toast(f.message, true)) }, h('span', null, x.name))));
    if (at) { const b = [...rows.children].find(x => x.dataset.id === at); if (b) b.focus(); }
  });
  return h('main.wrap', null, h('a.btn.small.up', { href: '#urzadzenia' }, tr('Urządzenia')), h('section.card.list', null, name, bar, said, form, rows, h('div.row', null, clear), share));
}

// Głośniki, które umieją zagrać sygnał. Wybrany zostaje na liście, także gdy go teraz nie ma.
const speakers = id => [['', tr('nie')]].concat(ents.filter(x => x.id === id || (x.actions || []).some(a => a.id === 'chime')).map(x => [x.id, x.name]), id && !byId[id] ? [[id, tr('Głośnik, którego nie ma')]] : []);

// ---- reguły ----
let rules = null, ruleInfo = {}, rule = null; // rule to reguła otwarta w edytorze
const NUMBER = /^[^\d:-]*-?\d+([.,]\d+)?[^\d:]*$/, ONOFF = ['light', 'switch', 'speaker', 'player', 'screen', 'climate'];
const isNumber = e => NUMBER.test((e.big || '').replace('\u2212', '-').replace(/\s/g, ''));
// Na co można czekać: najpierw zdarzenia nazwane przez moduł, potem to, co ma każde urządzenie.
function happenings(e, is) {
  const own = (e.when || []).map(w => ['@' + w.id, w.label]), out = own.slice();
  const add = (id, name, ok) => { if (ok || is === id) out.push([id, name]); };
  const turns = !own.length && (ONOFF.includes(e.kind) || ['on', 'off'].includes(e.state) || (e.actions || []).some(a => a.id === 'toggle'));
  add('on', tr('Włączy się'), turns); add('off', tr('Wyłączy się'), turns);
  const num = isNumber(e) || !e.big && !own.length && !turns && e.kind === 'value';
  add('above', tr('Pokaże więcej niż'), num); add('below', tr('Pokaże mniej niż'), num);
  add('text', tr('Pokaże napis'), true); add('offline', tr('Straci łączność'), true);
  if (is && !out.some(o => o[0] === is)) out.unshift([is, tr('Zdarzenie, którego już nie ma')]);
  return out;
}
const lower = s => s ? s[0].toLowerCase() + s.slice(1) : s;
function ruleName(r) {
  const e = byId[r.when.entity] || { name: tr('urządzenie, którego nie ma') }, c = (happenings(e, r.when.is).find(o => o[0] === r.when.is) || [])[1] || '';
  return e.name + ': ' + lower(c) + (['above', 'below'].includes(r.when.is) ? ' ' + r.when.value : r.when.is === 'text' ? ` „${r.when.value || ''}”` : '') + (r.when.minutes ? tr`, przez ${r.when.minutes} min` : '');
}
const doneBy = a => { const e = byId[a.entity], l = e && ((e.actions || []).find(x => x.id === a.do) || (e.levels || []).filter(x => 'level:' + x.id === a.do).map(x => ({ label: x.label + ' ' + a.value }))[0]); return (e ? e.name : tr('urządzenie, którego nie ma')) + (l ? ': ' + lower(l.label) : ''); };
const ruleDoes = r => [r.alert && tr('komunikat na panelu'), r.blink && tr('migający klawisz'), r.sound && tr('sygnał: ') + ((byId[r.sound] || {}).name || '?') + (r.again ? tr`, powtarzany co ${r.again} min` : ''), ...(r.steps || []).map(doneBy)].filter(Boolean).join(', ') || tr('nic nie robi');
const ago = t => { const d = new Date(t), today = new Date(); return d.toLocaleString(lang, d.toDateString() === today.toDateString() ? { hour: '2-digit', minute: '2-digit' } : { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }); };
function drawRules() {
  const top = cfg.home.main;
  if (top) return h('main.wrap', null, h('h1', null, tr('Reguły')), h('section.card', null, h('p', null, tr`Reguły działają na panelu głównym ${top.name || top.addr}.`), h('a.btn.main', { href: `http://${top.addr}/#reguly` }, tr('Otwórz panel główny'))));
  const body = h('div.col');
  const keep = j => { rules = j.rules; ruleInfo = j.info || {}; };
  const save = async list => keep(await api('PUT', 'rules', list));
  const fresh = () => api('GET', 'rules').then(j => { keep(j); if (!rule && tab === 'reguly') paint(); });
  const edit = r => { rule = r; paint(); scrollTo(0, 0); };
  const listed = () => [h('p.dim', null, tr('Gdy coś się stanie, panel może o tym powiedzieć, zagrać sygnał albo włączyć coś innego.')),
    rules.map((r, i) => { const info = ruleInfo[r.id] || {}; return h('section.card.rule', { class: r.off ? 'off' : '' },
      h('div.row.between', null, h('div.grow', null, h('h2', null, r.name || ruleName(r)), r.name && h('div.dim', null, ruleName(r)), h('div', null, '→ ' + ruleDoes(r))),
        h('label.check', null, h('input', { type: 'checkbox', checked: !r.off, 'aria-label': tr('Włączona: ') + (r.name || ruleName(r)), onchange: async x => { const l = clone(rules); l[i].off = !x.target.checked; try { await save(l); } catch (e) { toast(e.message, true); } paint(); } }), r.off ? tr('Wyłączona') : tr('Włączona'))),
      info.at > 0 && h('div.dim', null, tr('Ostatnio: ') + ago(info.at)), info.err && h('p.err', null, cap(info.err)),
      h('div.row', null, h('button.btn.small', { type: 'button', onclick: () => edit(clone(r)) }, tr('Zmień')), act(tr('Wypróbuj'), 'small', () => tryIt(r)))); }),
    !rules.length && h('p.card', null, tr('Na przykład: pralka skończy → na Sonosie gra sygnał, a jej klawisz miga, aż ktoś go naciśnie.')),
    h('div', null, h('button.btn.main', { type: 'button', onclick: () => edit({ id: '', name: '', when: { entity: '', is: '' }, alert: true, steps: [] }) }, tr('Dodaj regułę')))];
  const tryIt = async r => { await api('POST', 'rules/try', r); toast(tr('Gotowe')); };
  const form = () => {
    const r = rule, w = r.when, e = byId[w.entity], set = f => { f(); paint(); }, tick = (on, label, f) => h('label.check', null, h('input', { type: 'checkbox', checked: !!on, onchange: x => set(() => f(x.target.checked)) }), label);
    const list = e && happenings(e, w.is), num = ['above', 'below'].includes(w.is), old = rules.some(x => x.id === r.id);
    const unit = num && e ? (e.big || '').replace(/^[^\d]*[\d.,\s]+/, '').trim() : '';
    return [h('section.card', null, h('h2', null, tr('Gdy')),
      h('div.f', null, h('span', null, tr('Urządzenie')), entityPick(tr('Urządzenie'), w.entity, id => set(() => { const x = byId[id]; r.when = { entity: id, is: x ? happenings(x)[0][0] : '' }; }), x => MODULE(x.id) !== 'core' && !song(x), tr('Wybierz'))),
      list && field(tr('Co się stanie'), select(list, w.is, v => set(() => { w.is = v; w.value = undefined; }))),
      num && field(unit ? tr`Ile (${unit})` : tr('Ile'), h('input', { inputmode: 'decimal', value: w.value || '', placeholder: (e.big || '').replace(/[^\d.,\u2212-]/g, ''), onchange: x => { w.value = x.target.value; } })),
      w.is === 'text' && field(tr('Napis'), h('input', { value: w.value || '', maxlength: 40, placeholder: e.status || '', onchange: x => { w.value = x.target.value; } })),
      e && field(tr('Dopiero gdy potrwa to co najmniej'), select([[0, tr('od razu')], [1, '1 min'], [5, '5 min'], [10, '10 min'], [15, '15 min'], [30, '30 min'], [60, '1 h'], [120, '2 h'], [240, '4 h']].concat([0, 1, 5, 10, 15, 30, 60, 120, 240].includes(w.minutes || 0) ? [] : [[w.minutes, w.minutes + ' min']]), w.minutes || 0, v => { w.minutes = +v || undefined; })),
      e && h('p.hint', null, tr('Teraz: ') + (e.status || e.big || STATES[e.state] || ''))),
    h('section.card', null, h('h2', null, tr('Panel zrobi to')),
      tick(r.alert, tr('Pokaż komunikat na całym panelu'), v => { r.alert = v; }),
      r.alert && field(tr('Treść komunikatu'), h('input', { value: r.text || '', maxlength: 60, placeholder: r.name || (e || {}).name || '', onchange: x => { r.text = x.target.value.trim(); } })),
      tick(r.blink, tr('Migaj klawiszem urządzenia, aż ktoś go naciśnie'), v => { r.blink = v; }),
      speakers(r.sound).length > 1 && field(tr('Zagraj sygnał'), select(speakers(r.sound), r.sound || '', v => set(() => { r.sound = v || undefined; }))),
      r.sound && field(tr('Powtarzaj, aż ktoś zareaguje'), select([[0, tr('nie')], [1, tr('co minutę')], [2, tr('co 2 minuty')], [5, tr('co 5 minut')], [10, tr('co 10 minut')]], r.again || 0, v => set(() => { r.again = +v || undefined; })),
        r.again && tr('Ucisza go naciśnięcie czegokolwiek na panelu. Milknie też, gdy minie powód, a najpóźniej po godzinie.')),
      r.sound && nightHours() && h('div', null, tick(r.night, tr`Sygnał także w nocy (${nightHours()})`, v => { r.night = v; }), h('a', { href: '#system/noc' }, tr('Zmień godziny nocy'))),
      r.steps.map((a, i) => h('div.step', null, actionEditor(tr`Polecenie ${i + 1}`, a, v => set(() => { if (v) r.steps[i] = v; else r.steps.splice(i, 1); })))),
      h('div.step', null, actionEditor(tr('Dodaj polecenie'), null, v => v && set(() => { r.steps.push(v); })))),
    h('section.card', null, field(tr('Nazwa reguły'), h('input', { value: r.name || '', maxlength: 60, placeholder: w.entity ? ruleName(r) : '', onchange: x => { r.name = x.target.value.trim(); } })),
      h('div.row', null, act(tr('Zapisz'), 'main', async () => { await save(old ? rules.map(x => x.id === r.id ? r : x) : rules.concat(r)); rule = null; paint(); scrollTo(0, 0); toast(tr('Zapisano')); }), act(tr('Wypróbuj'), '', () => tryIt(r), { disabled: !w.entity }),
        h('button.btn', { type: 'button', onclick: () => edit(null) }, tr('Anuluj')), old && act(tr('Usuń regułę'), 'danger', async () => { if (!confirm(tr('Usunąć tę regułę?'))) return; await save(rules.filter(x => x.id !== r.id)); edit(null); })))];
  };
  const paint = () => put(body, rule ? form() : rules ? listed() : h('p.dim', null, tr('Wczytuję')));
  paint(); fresh().catch(e => toast(e.message, true));
  let at = Date.now(); live.push(() => { if (!rule && Date.now() - at > 5000) { at = Date.now(); fresh().catch(() => {}); } });
  return h('main.wrap', null, h('h1', null, rule && rule.id ? tr('Zmiana reguły') : rule ? tr('Nowa reguła') : tr('Reguły')), body);
}

// ---- sklep ----
let shopSel = sessionStorage.getItem('modul') || '', store = null, storeErr = '';
const HTTP = p => ((p || {}).http || []);
function drawShop() {
  const top = cfg.home.main;
  if (top) return h('main.wrap', null, h('h1', null, tr('Sklep z modułami')), h('section.card', null, h('p', null, tr`Moduły działają na panelu głównym ${top.name || top.addr}, a ten panel z nich korzysta. Tam je włączysz i ustawisz.`),
    h('a.btn.main', { href: `http://${top.addr}/#sklep` }, tr('Otwórz panel główny'))));
  const grid = h('div.mods'), body = h('div.col'), aside = h('aside.card.pane', null, sheetBar(tr('Wróć do listy')), body), note = h('p.dim');
  const refresh = async () => { mods = await api('GET', 'modules'); fill(); onEvent(); };
  let marks = {}, shown = '';
  // Stan modułów zmienia się też bez udziału tej strony, na przykład po zgodzie w aplikacji na telefonie.
  const mark = () => { for (const m of mods) if (marks[m.id]) { marks[m.id].textContent = !m.enabled ? tr('Wyłączony') : m.status || tr('Działa'); marks[m.id].className = 'stt' + (!m.enabled ? '' : m.busy ? ' wait' : m.ok ? '' : ' err'); } };
  live.push(() => { if (shown && sig() !== shown) fill(); mark(); });
  const list = () => mods.concat((store || []).filter(s => !mods.some(m => m.id === s.id)).map(s => ({ ...s, away: true })));
  const update = m => !m.away && (store || []).find(s => s.id === m.id && newer(s.version, m.version));
  const todo = m => !m.away && m.enabled && !m.ok && !m.busy;
  const sig = () => mods.map(m => m.id + m.enabled + m.version + todo(m)).join(); // od tego zależy, co widać po filtrowaniu
  const find = finder('sklep', tr('Szukaj modułu'), [['used', tr('Używane'), m => !m.away && m.enabled], ['todo', tr('Do ustawienia'), todo], ['up', tr('Do aktualizacji'), update], ['free', tr('Nieużywane'), m => m.away || !m.enabled]], () => fill());
  const fill = () => {
    note.textContent = store ? tr('Moduły pochodzą z publicznego repozytorium na GitHubie.') : storeErr ? tr('Sklep jest niedostępny: ') + storeErr + tr('. Moduły dostarczone z systemem działają normalnie.') : tr('Sprawdzam sklep…');
    marks = {}; shown = sig();
    put(grid, ...find.hits(list(), m => [m.id, m.name, m.description, m.about].filter(Boolean).join(' ')).map(m => h('button.mod', { type: 'button', class: m.away || !m.enabled ? 'away' : '', 'aria-pressed': String(m.id === shopSel), onclick: () => { shopSel = m.id; sessionStorage.setItem('modul', m.id); fill(); detail(); aside.scrollTop = 0; openSheet(); } },
      h('div.row', null, h('img', { alt: '', width: 40, height: 40, style: 'border-radius:7px', src: '/api/key.png?' + new URLSearchParams({ look: JSON.stringify({ icon: m.icon || 'puzzle', state: m.away || !m.enabled ? 'off' : 'on' }), size: 80 }) }), h('h3', null, m.name)),
      h('span', null, m.description), marks[m.id] = h('span.stt', null, tr('Do pobrania')))));
    mark();
  };
  let mine = [], drawn = '';
  const detail = () => {
    live = live.filter(f => !mine.includes(f)); // poprzedni moduł już nie słucha
    const before = live.length, opened = drawn === shopSel ? [...body.querySelectorAll('details')].map(d => d.open) : null, top = aside.scrollTop;
    const m = list().find(x => x.id === shopSel) || list()[0];
    if (!m) return;
    shopSel = m.id;
    const up = update(m);
    const spin = h('span.spin', { 'aria-hidden': 'true' }), said = h('span'), state = h('div.run', { role: 'status' }, spin, said), needs = m.needs && h('div', null, h('h3', null, tr('Czego potrzebuje')), h('p', null, m.needs));
    const status = () => {
      const x = mods.find(y => y.id === m.id) || {};
      state.hidden = !x.enabled || !x.status; spin.hidden = !x.busy; said.className = x.ok && !x.busy ? 'good' : x.busy ? '' : 'err';
      if (said.textContent !== x.status) said.textContent = x.status || '';
      if (needs) needs.hidden = !!x.enabled && (x.ok || (m.setup || []).length > 0);
    };
    live.push(status); status();
    const ready = !m.away && m.enabled, rights = h('ul', { style: 'margin:6px 0 0;padding-left:20px' }, m.permissions.lan && h('li', null, tr('łączyć się z urządzeniami w sieci domowej')), m.permissions.ble && h('li', null, tr('odbierać dane czujników Bluetooth')), m.permissions.own && h('li', null, tr('łączyć się z adresami, które wpiszesz w jego ustawieniach')), m.permissions.players && h('li', null, tr('odtwarzać na głośnikach i ekranach z innych modułów')), HTTP(m.permissions).map(x => h('li', null, x.startsWith('*.') ? tr('łączyć się z serwerami ') + x.slice(2) : tr('łączyć się z ') + x)), !m.permissions.lan && !m.permissions.own && !HTTP(m.permissions).length && h('li', null, tr('działać bez dostępu do sieci')));
    const fields = m.settings || [], main = fields.some(f => !f.more);
    const form = () => moduleForm(fields, m, tr('Zapisz ustawienia'), async v => { await api('POST', 'modules/' + m.id, v); await refresh(); detail(); aside.scrollTop = 0; toast(tr('Zapisano. Moduł łączy się od nowa.')); }); // na górze widać, jak idzie
    // Najpierw to, co trzeba zrobić, żeby moduł działał, a opis uprawnień i rzadkie ustawienia na końcu.
    put(body, h('div', null, h('h2', null, m.name), h('span.dim', null, tr('Wersja ') + m.version)), state, !ready && h('p', null, m.about || m.description),
      needs,
      !ready && h('div', null, h('h3', null, tr('Ten moduł może')), rights),
      m.away ? act(tr('Zainstaluj'), 'main', async () => { await api('POST', 'store/' + m.id, {}); await refresh(); detail(); toast(tr('Zainstalowano ') + m.name); })
        : m.enabled ? [
          up && act(tr('Aktualizuj do ') + up.version, 'main', async () => { await api('POST', 'store/' + m.id, {}); await refresh(); detail(); }),
          devicesOf(m.id, () => { for (const x of body.querySelectorAll('.step')) if (x.reload) x.reload(); }),
          main && form(),
          steps(m.setup || [], s => { if (s.list) return kept(m.id, s); const box = moduleForm(s.fields || [], null, s.label, async v => {
            const win = s.id === 'login' ? window.open('about:blank', '_blank') : null;
            let r; try { r = await api('POST', `modules/${m.id}/setup/${s.id}`, v); } catch (e) { if (win) win.close(); throw e; }
            if (r && r.qr) r = await scan(m.id, r);
            if (!r) return;
            if (r && r.open) { if (win) { win.opener = null; win.location = r.open; } else location.href = r.open; }
            toast((r && r.message) || tr('Gotowe')); onEvent(); if (!r.open) aside.scrollTop = 0;
            for (const x of body.querySelectorAll('.step')) if (x.reload) x.reload();
            const next = r && r.open && box.nextElementSibling && box.nextElementSibling.querySelector('input'); // dalszy ciąg po powrocie ze strony logowania
            if (next) { next.focus({ preventScroll: true }); box.nextElementSibling.scrollIntoView({ block: 'start' }); }
          }, s, m.id); return box; }),
          fields.length > 0 && !main && more(tr('Dodatkowe ustawienia'), form()),
          more(tr('O module'), h('p', null, m.about || m.description), h('div', null, h('h3', null, tr('Ten moduł może')), rights)),
          h('div.step', null, h('div.row', null, m.builtin ? act(tr('Wyłącz moduł'), '', async () => { await api('POST', `modules/${m.id}/enable`, { on: false }); await refresh(); detail(); })
            : act(tr('Usuń moduł'), 'danger', async () => { if (confirm(tr`Usunąć moduł ${m.name} i jego dane?`)) { await api('DELETE', 'modules/' + m.id); await refresh(); detail(); } })))]
          : act(tr('Włącz moduł'), 'main', async () => { await api('POST', `modules/${m.id}/enable`, { on: true }); await refresh(); detail(); }));
    mine = live.slice(before); drawn = m.id;
    if (opened) { const now = body.querySelectorAll('details'); if (now.length === opened.length) now.forEach((d, i) => { d.open = opened[i]; }); aside.scrollTop = top; }
  };
  fill(); detail();
  if (!store) api('GET', 'store').then(s => { store = s; storeErr = ''; }, e => { storeErr = e.message[0].toLowerCase() + e.message.slice(1); }).then(() => { if (tab === 'sklep') { fill(); if (store && store.some(s => !mods.some(m => m.id === s.id))) return; } });
  refresh().catch(() => {});
  return h('main.wrap', null, h('div', null, h('h1', null, tr('Sklep z modułami')), note), find.bar, find.tags, find.sum, h('div.shop', null, grid, aside));
}
const newer = (a, b) => { const x = a.split('.').map(Number), y = b.split('.').map(Number); for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] > y[i]; return false; };

// Kroki potrzebne prawie każdemu są od razu widoczne, reszta czeka zwinięta.
const more = (label, ...kids) => h('details', null, h('summary', null, label), h('div.col', null, kids));
const steps = (list, draw) => [list.filter(s => !s.more).map(draw), list.some(s => s.more) && more(tr('Inne czynności'), list.filter(s => s.more).map(draw))];
// Kopiowanie działa też na stronie bez HTTPS, gdzie przeglądarka nie daje dostępu do schowka.
function copy(text, fail) {
  const t = h('textarea', { value: text, readonly: true, style: 'position:fixed;opacity:0' });
  document.body.append(t); t.select(); t.setSelectionRange(0, text.length);
  const ok = document.execCommand('copy'); t.remove();
  toast(ok ? tr('Skopiowano') : fail || tr('Nie udało się skopiować. Przepisz: ') + text, !ok);
}
// Ikona na telefonie. Panel nie ma HTTPS, więc przeglądarka dodaje zwykły skrót do strony.
function iconCard() {
  const ua = navigator.userAgent, apple = /iPhone|iPad/.test(ua) || /Macintosh/.test(ua) && navigator.maxTouchPoints > 1;
  return h('section.card', null, h('p', null, tr('Panel może mieć własną ikonę na ekranie głównym telefonu.')),
    apple ? h('ol', null, h('li', null, tr('Otwórz tę stronę w Safari.')), h('li', null, tr('Dotknij Udostępnij, a potem „Do ekranu początkowego”.')), h('li', null, tr('Dotknij Dodaj.')))
      : h('p', null, tr('Otwórz menu ⋮ przeglądarki i wybierz „Dodaj do ekranu głównego”.')));
}

// Pole z podpowiedziami. ask(tekst) zwraca listę {value, label, note, row}, a null znaczy: za mało wpisane.
let hintNo = 0;
function hinted(label, input, help, ask, fill) {
  const box = h('div.hints', { role: 'listbox', id: 'podpowiedzi' + ++hintNo, 'aria-label': tr('Podpowiedzi: ') + label, hidden: true });
  let turn = 0, timer, at = -1, list = [];
  const open = on => { box.hidden = !on; input.setAttribute('aria-expanded', String(on)); if (!on) { at = -1; input.removeAttribute('aria-activedescendant'); } };
  const close = () => { turn++; clearTimeout(timer); open(false); };
  const pick = x => { input.value = x.value; if (x.row && fill) fill(x.row); close(); };
  const show = async () => {
    const my = ++turn, text = input.value.trim();
    if (text && box.hidden) { put(box, h('span.hint', null, tr('Szukam…'))); open(true); }
    let got; try { got = await ask(text); } catch (e) { got = null; }
    if (my !== turn || document.activeElement !== input) return;
    list = got || [];
    if (!got || !list.length && !text) return open(false);
    at = -1;
    put(box, list.length ? list.map((x, i) => h('button', { type: 'button', role: 'option', id: box.id + '-' + i, tabindex: '-1', onmousedown: e => e.preventDefault(), onclick: () => pick(x) }, x.label || x.value, x.note && h('small', null, x.note))) : h('span.hint', null, tr('Nic nie znalazłem')));
    open(true); box.scrollTop = 0;
  };
  const move = d => {
    const all = [...box.querySelectorAll('button')]; if (!all.length) return;
    at = (at + d + all.length) % all.length;
    all.forEach((b, i) => b.setAttribute('aria-selected', String(i === at)));
    input.setAttribute('aria-activedescendant', all[at].id); all[at].scrollIntoView({ block: 'nearest' });
  };
  for (const [k, v] of Object.entries({ role: 'combobox', autocomplete: 'off', 'aria-autocomplete': 'list', 'aria-expanded': 'false', 'aria-controls': box.id })) input.setAttribute(k, v);
  input.addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(show, 350); });
  input.addEventListener('focus', () => { if (!input.value.trim()) show(); });
  input.addEventListener('blur', close);
  input.addEventListener('keydown', e => {
    if (box.hidden) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); move(e.key === 'ArrowDown' ? 1 : -1); }
    else if (e.key === 'Enter' && at >= 0) { e.preventDefault(); pick(list[at]); }
    else if (e.key === 'Escape') { e.stopPropagation(); close(); }
  });
  return h('div.sug', null, field(label, input, help), box);
}
// Lista, w której każda część wiersza ma własne pole. Moduł dostaje ją jako tekst „a | b”, po jednym wpisie w wierszu.
function table(f, value, ask) {
  const rows = h('div.col'), n = f.columns.length, sep = f.sep || '|';
  const add = parts => {
    const cells = f.columns.map((c, i) => h('input', { type: 'text', value: parts[i] || '', placeholder: c.hint || '', autocapitalize: 'none', spellcheck: 'false' }));
    const row = h('div.entry', null, f.columns.map((c, i) => c.suggest ? hinted(c.label, cells[i], null, t => ask(`${f.id}.${i}`, t, cells.map(x => x.value.trim())), r => r.forEach((x, j) => { if (cells[j]) cells[j].value = x; })) : field(c.label, cells[i])),
      h('button.btn.small', { type: 'button', onclick: () => { row.remove(); if (!rows.children.length) add([]); } }, tr('Usuń')));
    rows.append(row); return row;
  };
  const lines = String(value || '').split('\n').filter(l => l.trim()).map(l => { const p = l.split(sep); return [...p.slice(0, n - 1), p.slice(n - 1).join(sep)].map(x => x.trim()); });
  (lines.length ? lines : [[]]).forEach(add);
  const read = () => [...rows.children].map(r => { const p = [...r.querySelectorAll('input')].map((x, i) => i < n - 1 ? x.value.replaceAll(sep, ' ').trim() : x.value.trim()); while (p.length && !p[p.length - 1]) p.pop(); return p.join(` ${sep} `); }).filter(Boolean).join('\n');
  return [h('fieldset', null, h('legend', null, f.label), f.help && h('p.hint', null, f.help), rows, h('button.btn.small', { type: 'button', onclick: () => add([]).querySelector('input').focus() }, tr('Dodaj kolejny'))), read];
}
const suggest = (id, field, text, form) => api('POST', `modules/${id}/suggest`, { field, text, form });
// Rzeczy zapisane w module, każda z przyciskiem, zamiast wpisywania nazwy z pamięci.
function kept(id, s) {
  const rows = h('div.col.kept');
  const load = async () => {
    let list; try { list = await suggest(id, s.id, '', {}) || []; } catch (e) { return put(rows, h('p.err', null, e.message)); }
    put(rows, list.length ? list.map(x => h('div.row.between', null, h('span.grow', null, x.label || x.value, x.note && h('small', null, x.note)),
      !x.fixed && act(s.button || tr('Usuń'), 'small', async () => {
        if (!confirm(`${s.button || tr('Usuń')}: ${x.label || x.value}?`)) return;
        const r = await api('POST', `modules/${id}/setup/${s.id}`, { [s.fields[0].id]: x.value }); toast((r && r.message) || tr('Gotowe')); await load();
      }, { 'aria-label': `${s.button || tr('Usuń')}: ${x.label || x.value}` }))) : h('p.hint', null, tr('Na razie nic tu nie ma.')));
  };
  load();
  const box = h('div.step', null, h('h3', null, s.label), s.help && h('p.hint', null, s.help), rows); box.reload = load;
  return box;
}
// Pokazuje kod QR i pyta moduł, czy został już zeskanowany.
function scan(id, r) {
  return new Promise((ok, no) => {
    const end = Date.now() + 310000, src = '/api/qr.png?' + new URLSearchParams({ text: r.qr }); let lost = 0;
    const code = h('input', { type: 'text', readonly: true, value: r.qr, onfocus: () => code.select() });
    const box = h('dialog.qr', { onclose: () => { box.remove(); ok(null); } }, h('h2', null, r.message), h('img', { alt: tr('Kod QR'), src }), r.help && h('p.hint', null, r.help),
      h('h3', null, tr('Masz tylko ten telefon?')), h('ol.hint', null, h('li', null, tr('Zapisz kod jako obraz albo zrób zrzut ekranu.')), h('li', null, tr('W skanerze aplikacji dotknij ikony galerii i wybierz ten obraz.')), h('li', null, tr('Potwierdź i wróć tutaj. Kod jest ważny około 3 minut.'))),
      h('a.btn.main', { href: src, download: 'kod-qr.png' }, tr('Zapisz kod jako obraz')),
      h('details', null, h('summary', null, tr('Treść kodu')), h('div.col', null, code, h('button.btn.small', { type: 'button', onclick: e => { code.focus(); code.select(); e.target.textContent = document.execCommand('copy') ? tr('Skopiowano') : tr('Zaznacz i skopiuj ręcznie'); } }, tr('Kopiuj')))),
      h('button.btn', { type: 'button', onclick: () => box.close() }, tr('Anuluj')));
    document.body.append(box); box.showModal();
    const ask = async () => {
      if (!box.open) return;
      let x; try { x = await api('POST', `modules/${id}/setup/${r.then}`, {}); } catch (e) {
        if (e.lost && lost++ < 10) return setTimeout(ask, 2500); // telefon usypia stronę, gdy na wierzchu jest inna aplikacja
        no(e); return box.close();
      }
      if (!x || !x.wait) { ok(x || {}); return box.close(); }
      if (Date.now() > end) { no(new Error(tr('Kod stracił ważność. Spróbuj jeszcze raz'))); return box.close(); }
      setTimeout(ask, 2500);
    };
    setTimeout(ask, 2500);
  });
}

function moduleForm(fields, m, label, submit, step, id = m && m.id) {
  const get = {}, fail = h('p.err', { role: 'alert', hidden: true });
  const values = () => Object.fromEntries(Object.keys(get).map(k => [k, get[k]()]));
  const draw = f => {
    const v = m ? m.values[f.id] : f.default, saved = m && m.saved[f.id];
    let el;
    if (f.type === 'select') { el = h('select', null, options((f.options || []).map(o => [o.value, o.label]), v)); get[f.id] = () => el.value; }
    else if (f.type === 'speaker') { const l = speakers(v); el = h('select', null, options(l, v || '')); get[f.id] = () => el.value; if (l.length < 2) return field(f.label, el, tr('Głośniki pojawią się tu, gdy włączysz moduł Sonos albo Chromecast.')); }
    else if (f.type === 'checkbox') { el = h('input', { type: 'checkbox', checked: !!v }); get[f.id] = () => el.checked; return h('label.check', null, el, f.label); }
    else if (f.type === 'list' && f.columns) { const [box, read] = table(f, v, (what, text, row) => suggest(id, what, text, { row })); get[f.id] = read; return box; }
    else if (f.type === 'list') { el = h('textarea', { value: v || '' }); get[f.id] = () => el.value; }
    else { let gone = false;
      el = h('input', { oninput: () => { gone = false; }, type: f.type === 'password' ? 'password' : 'text', value: v || '', autocomplete: f.type === 'password' ? 'new-password' : 'off', autocapitalize: 'none', spellcheck: 'false', placeholder: saved ? tr('Zapisane. Wpisz, aby zmienić.') : '' }); get[f.id] = () => gone ? null : el.value;
      if (saved) return h('div.f', null, field(f.label, el, f.help), h('button.btn.small', { type: 'button', 'aria-label': tr('Usuń zapisane: ') + f.label, onclick: () => { gone = true; el.value = ''; el.placeholder = tr('Zniknie po zapisaniu ustawień.'); } }, tr('Usuń zapisane')));
    }
    return f.suggest ? hinted(f.label, el, f.help, text => suggest(id, f.id, text, values())) : field(f.label, el, f.help);
  };
  const rare = fields.filter(f => f.more), all = rare.length === fields.length && !step;
  // Błąd zostaje przy przycisku, bo bywa instrukcją, co zrobić dalej.
  const go = async () => {
    fail.hidden = true;
    try { await submit(values()); } catch (e) { fail.textContent = e.message; fail.hidden = false; fail.scrollIntoView({ block: 'nearest' }); }
  };
  return h('div.step', null, step && step.fields && h('h3', null, step.label), step && step.help && h('p.hint', null, step.help),
    step && (step.link || step.copy) && h('div.row', null, step.link && h('a.btn', { href: step.link.url, target: '_blank', rel: 'noopener noreferrer' }, step.link.label), step.copy && h('button.btn', { type: 'button', onclick: () => copy(step.copy.text) }, step.copy.label)),
    (all ? fields : fields.filter(f => !f.more)).map(draw), !all && rare.length > 0 && more(step ? tr('Nie znajduje się sam?') : tr('Dodatkowe ustawienia'), rare.map(draw)),
    act(step && step.fields ? step.button || tr('Wykonaj') : label, step && step.more ? '' : 'main', go, step && step.fields ? { 'aria-label': step.label } : null), fail);
}

// ---- kalibracja klawiszy ----
function calibration() {
  const send = (what, more) => api('POST', 'calibrate', { do: what, ...more });
  const quick = (what, more) => () => send(what, more).catch(e => toast(e.message, true));
  const open = act(tr('Kalibruj klawisze'), 'small', () => send('start'));
  const start = h('div.f', null, open, h('small', null, tr('Gdy ikony nie są dokładnie na środku klawiszy. Każdy klawisz przesuniesz i powiększysz osobno.')));
  const keys = Array.from({ length: 6 }, (_, i) => h('button.btn', { type: 'button', onclick: quick('pick', { key: i }) }, h('b', null, tr('Klawisz ') + (i + 1)), h('small'), h('small')));
  const all = h('button.btn.small', { type: 'button', onclick: quick('pick', { key: -1 }) }, tr('Wszystkie naraz'));
  const arrow = (sign, label, d) => h('button.btn', { type: 'button', 'aria-label': label, onclick: quick('move', d) }, sign);
  const box = h('div.calib', { role: 'group', 'aria-label': tr('Kalibracja klawiszy') }, h('b', null, tr('Kalibracja klawiszy')),
    h('p.hint', null, tr('Na panelu świecą ramki. Usiądź tak, jak zwykle z niego korzystasz, a potem przesuwaj i powiększaj ramkę, aż będzie równa z każdej strony. x to przesunięcie w prawo, y w dół, a niżej jest wielkość w pikselach.')),
    h('div.six', null, keys), all,
    h('b', null, tr('Położenie')), h('div.arrows', null, arrow('←', tr('Przesuń w lewo'), { x: -1 }), arrow('→', tr('Przesuń w prawo'), { x: 1 }), arrow('↑', tr('Przesuń w górę'), { y: -1 }), arrow('↓', tr('Przesuń w dół'), { y: 1 })),
    h('b', null, tr('Wielkość')), h('div.arrows.two', null, arrow(tr('Węższy'), tr('Węższy'), { w: -1 }), arrow(tr('Szerszy'), tr('Szerszy'), { w: 1 }), arrow(tr('Niższy'), tr('Niższy'), { h: -1 }), arrow(tr('Wyższy'), tr('Wyższy'), { h: 1 })),
    h('p.hint', null, tr('Na samym panelu: naciśnij klawisz, lewym pokrętłem przesuń go w poziomie, prawym w pionie, a dużym zmień wielkość. Naciśnięty drugi raz wybiera wszystkie. Okrągły przycisk zapisuje.')),
    h('div.row', null, act(tr('Zapisz'), 'main', async () => { await send('save'); toast(tr('Kalibracja zapisana')); }), act(tr('Anuluj'), '', () => send('cancel')), act(tr('Wyzeruj'), 'small', () => send('reset')),
      h('button.btn.small', { type: 'button', onclick: () => copy(tr('Kalibracja: ') + view.calib.fit.map((f, i) => `${i + 1}: x${f[0]} y${f[1]} ${view.calib.size[i].join('×')}`).join(', ')) }, tr('Skopiuj wartości'))));
  const show = () => {
    const c = view.calib;
    start.hidden = !!c; box.hidden = !c; open.disabled = !view.panel;
    if (!c) return;
    keys.forEach((k, i) => { k.children[1].textContent = `x${c.fit[i][0]} y${c.fit[i][1]}`; k.children[2].textContent = c.size[i].join(' × '); k.setAttribute('aria-pressed', c.key < 0 || c.key === i); });
    all.setAttribute('aria-pressed', c.key < 0);
  };
  live.push(show); show();
  return h('div', null, start, box);
}

// ---- system ----
let sys = null, use = null, checkedOnce = false, fresh = null; // fresh odświeża otwarty dział
function drawSystem() {
  const root = h('main.wrap.sys'), menu = h('nav.menu', { 'aria-label': 'System' }), top = h('section.band'), netBox = h('section.card'), log = h('pre', { hidden: true });
  let timer;
  const load = async () => {
    clearTimeout(timer);
    if (!root.isConnected) return;
    try { sys = await api('GET', 'system'); cfg.home = sys.home; } catch (e) {
      if (sys && sys.update.stage === 'reboot') return waitForReboot();
      throw e;
    }
    band(); netCard(); list();
    if (sys.update.stage) timer = setTimeout(() => load().catch(() => { timer = setTimeout(load, 2000); }), 1000);
  };
  const band = () => {
    const u = sys.update;
    let head = tr`Masz wersję ${u.running}`, text = u.error ? tr('Nie wiem, czy jest nowsza.') : u.checked ? tr('To najnowsza wersja.') : tr('Nie sprawdzałem jeszcze, czy jest nowsza.'), extra = null;
    if (u.trial) { head = tr`Sprawdzam wersję ${u.running}`; text = tr('Jeśli coś nie zadziała, panel sam wróci do poprzedniej wersji.'); timer = setTimeout(load, 3000); }
    else if (u.stage === 'download') { head = tr`Pobieranie wersji ${u.latest}`; text = tr('Panel działa normalnie. Podpis pliku jest sprawdzany przed instalacją.'); extra = h('progress', { max: 100, value: u.percent }); extra.value = u.percent; }
    else if (u.stage === 'reboot') { head = tr('Uruchamianie nowej wersji'); text = tr('To potrwa około minuty.'); }
    else if (u.latest) { head = tr`Dostępna wersja ${u.latest}`; text = tr`Masz wersję ${u.running}. Panel wyłączy się na czas ponownego uruchomienia.`; }
    put(top, h('div.grow', { style: 'flex-basis:340px' }, h('h2', { style: 'font-size:28px' }, head), h('p.dim', null, text), !u.stage && u.failed && h('p.err', null, tr`Wersja ${u.failed} nie działała prawidłowo, więc wróciła poprzednia.`), u.error && h('p.err', null, cap(u.error)), u.latest && !u.stage && u.notes ? h('p', { style: 'white-space:pre-wrap;margin-top:8px' }, u.notes) : null, extra),
      h('div.row', null, u.latest && !u.stage && act(tr('Aktualizuj teraz'), 'amber', async () => { await api('POST', 'update/install', {}); await load(); }),
        !u.stage && !u.trial && act(tr('Sprawdź teraz'), '', async () => { const x = await api('POST', 'update/check', {}); sys.update = x; fresh(); }),
        !u.stage && !u.trial && u.previous && act(tr('Przywróć ') + u.previous, '', async () => { if (confirm(tr`Uruchomić ponownie z wersją ${u.previous}?`)) { await api('POST', 'update/previous', {}); waitForReboot(); } })));
  };
  const netCard = () => {
    const n = sys.net, kids = [h('p', null, tr('Adres: '), h('a', { href: `http://${sys.hostname}.local` }, `http://${sys.hostname}.local`), n && n.ip ? `, ${n.ip}` : '')];
    if (n) {
      kids.push(h('p.dim', null, n.ssid ? 'Wi‑Fi: ' + n.ssid : n.mode === 'online' ? tr('Połączenie kablem') : ''), n.error && h('p.err', null, n.error));
      const ssid = h('input', { list: 'sieci', autocapitalize: 'none' }), pass = h('input', { type: 'password', autocomplete: 'off' }), dl = h('datalist', { id: 'sieci' });
      if (n.wireless) kids.push(h('details', { ontoggle: async e => { if (e.target.open) try { put(dl, ...(await api('POST', 'wifi/scan', {}) || []).map(x => h('option', { value: x.ssid }))); } catch (x) { /* nazwę można wpisać ręcznie */ } } },
        h('summary', null, tr('Zmień Wi‑Fi')), h('div.col', null, field(tr('Nazwa sieci'), ssid), dl, field(tr('Hasło do Wi‑Fi'), pass), reveal(pass), h('p.hint', null, tr('Jeśli nowe dane nie zadziałają, panel wróci do obecnej sieci.')),
          act(tr('Połącz'), 'main', async () => { await api('POST', 'wifi', { ssid: ssid.value, password: pass.value }); toast(tr('Panel łączy się z siecią ') + ssid.value); }))));
    }
    const old = h('input', { type: 'password', autocomplete: 'current-password' }), next = h('input', { type: 'password', autocomplete: 'new-password' });
    kids.push(h('details', null, h('summary', null, tr('Zmień hasło')), h('div.col', null, field(tr('Obecne hasło'), old), field(tr('Nowe hasło'), next, tr('Co najmniej 8 znaków. Zmiana wyloguje wszystkie urządzenia.')),
      act(tr('Zmień hasło'), 'main', async () => { await api('POST', 'newpassword', { old: old.value, new: next.value }); boot(); }))),
      act(tr('Wyloguj'), 'small', async () => { await api('POST', 'logout', {}); boot(); }));
    kids.splice(1, 0, sys.setupPass && sys.net && sys.net.wireless && h('p.dim', null, tr`Gdy panel straci domowe Wi‑Fi, otworzy własną sieć ${sys.setupNet} z hasłem ${sys.setupPass}. Zapisz je, bo na ekranie może go nie być widać. Jest też w pliku HASLO.txt na karcie.`));
    if (!netBox.contains(document.activeElement)) put(netBox, ...kids.filter(Boolean));
  };
  const me = usb(), ajazz = me.kind === 'akp03', p = cfg.panel, savePanel = async v => { await api('PUT', 'panel', v); Object.assign(p, v); }; // ta wersja zgłasza błąd dalej
  const quiet = f => e => f(e).catch(x => toast(x.message, true));
  const saveImage = v => savePanel(v).catch(x => toast(x.message, true));
  const sizes = [[0, tr('Dobierz automatycznie')]].concat([60, 64, 68, 72, 76, 80, 84, 88, 96, 104, 112, 126].map(n => [n, tr`${n} × ${n} pikseli`]));
  const sizeBox = h('div.col', null,
    field(tr('Wielkość ikon'), select([[0, tr('Na cały klawisz')], [68, tr('Trochę mniejsze')], [62, tr('Mniejsze')], [56, tr('Małe')], [50, tr('Bardzo małe')]], !p.iconSize ? 0 : p.iconSize > 65 ? 68 : p.iconSize > 59 ? 62 : p.iconSize > 53 ? 56 : 50, v => saveImage({ iconSize: +v }))),
    ajazz && calibration());
  const old = field(tr('Wielkość obrazków na klawiszach'), select(sizes, p.imageSize || 0, v => saveImage({ imageSize: +v })), tr('Panel rysuje obrazek od lewego dolnego rogu klawisza, dlatego większy będzie ucięty z prawej i od góry.'));
  const fillBox = () => { sizeBox.hidden = ajazz && p.fill === 'stary'; old.hidden = p.fill !== 'stary'; };
  fillBox();
  const panelCard = () => [h('section.card', null, h('h2', null, me.name || 'Panel'), h('p.dim', null, view.panel ? tr('Podłączony: ') + view.panel : view.stuck ? tr('Panel przestał odpowiadać i nie udało się go uruchomić. Wyjmij jego wtyczkę USB i włóż ponownie. Jeśli to się powtarza, wymień kabel albo przejściówkę USB, użyj mocniejszego zasilacza lub podłącz panel przez koncentrator USB z własnym zasilaniem.') : me.kind === 'gpio' ? tr('Panel nie jest podłączony.') : tr('Panel nie jest podłączony.') + ' ' + tr('Jeśli jest wpięty, a nic nie działa, wyjmij jego wtyczkę USB na kilka sekund i włóż ponownie. Samo ponowne uruchomienie systemu nie wystarczy, bo Raspberry Pi zasila go cały czas.')),
    field(view.dark ? tr('Jasność w dzień') : tr('Jasność'), h('input', { type: 'range', min: 5, max: 100, value: view.light || p.brightness, onchange: quiet(e => savePanel({ brightness: +e.target.value })) })),
    field(tr('Wygaś ekrany po'), select([[5, tr('5 minutach')], [10, tr('10 minutach')], [30, tr('30 minutach')], [60, tr('godzinie')], [0, tr('nigdy')]], p.sleepMin, v => savePanel({ sleepMin: +v }).catch(x => toast(x.message, true)))),
    field(tr('Pierwsze naciśnięcie po wygaszeniu'), select([['', tr('Tylko budzi panel')], ['1', tr('Budzi i działa')]], p.wakeActs ? '1' : '', v => savePanel({ wakeActs: !!v }).catch(x => toast(x.message, true)))),
    h('div.f', null, h('button.btn.small', { type: 'button', onclick: () => { page = SAVER; sel = { t: 'k', i: 0 }; look = null; location.hash = '#uklad'; } }, tr('Ustaw wygaszacz')), h('small', null, tr('Zegar, pogoda i okładka po chwili bezczynności. Otworzy się w zakładce Układ.')))),
    h('section.card', null, h('h2', null, tr('Ustawianie bez telefonu')), h('div', null, act(tr('Ustaw klawisze na samym panelu'), 'small', () => api('POST', 'do', { entity: 'core:panel', do: 'setup' }), { disabled: !view.panel })),
    h('p.dim', null, cfg.shape.rounds ? tr('To samo otwiera przytrzymanie środkowego okrągłego przycisku przez 2 sekundy.') : tr('To samo otwiera przytrzymanie pustego klawisza przez 2 sekundy.'))),
    (view.logo || me.kind === 'gpio') && logoCard(),
    h('section.card', null, h('h2', null, tr('Obraz na klawiszach')), ajazz && field(tr('Ułożenie'), select([['', tr('Na całym klawiszu, wyśrodkowany')], ['osobno', tr('Wyśrodkowany, bez lewego i dolnego brzegu')], ['stary', tr('Jak w wersji 1.3')]], p.fill || '', async v => { await saveImage({ fill: v }); fillBox(); }), tr('Gdyby na całym klawiszu obraz się rozsypał, wybierz drugą możliwość.')), sizeBox,
    ajazz && old,
    me.kind !== 'gpio' && field(tr('Obrót obrazków'), select([['', tr('Dobierz automatycznie')], [0, tr('Bez obrotu')], [90, '90°'], [180, '180°'], [270, '270°']], p.rotate ?? '', v => saveImage({ rotate: v === '' ? null : +v }))))];
  const u = cfg.updates, saveUpd = v => { Object.assign(u, v); return api('PUT', 'updates', u); };
  const file = h('input', { type: 'file', accept: 'application/json', hidden: true, onchange: async e => {
    const f = e.target.files[0]; e.target.value = '';
    if (!f || !confirm(tr('Zastąpić obecne ustawienia kopią? Panel uruchomi się ponownie.'))) return;
    try { await api('POST', 'restore', await f.text()); waitForReboot(); } catch (x) { toast(x.message, true); }
  } });
  const autoBox = h('div', { hidden: !u.auto }, field(tr('Godzina aktualizacji'), select(Array.from({ length: 24 }, (_, n) => [n, n + ':00']), u.hour, v => saveUpd({ hour: +v }).catch(x => toast(x.message, true))),
    tr('Panel sam pobierze nową wersję i uruchomi się ponownie, jeśli nikt go wtedy nie używa i nie działa minutnik. Gdy nowa wersja nie zadziała, wróci poprzednia.')));
  const updCard = h('section.card', null, h('h2', null, tr('Automatycznie')),
    h('label.check', null, h('input', { type: 'checkbox', checked: u.check, onchange: quiet(e => saveUpd({ check: e.target.checked })) }), tr('Sprawdzaj, czy jest nowa wersja, po wejściu do konfiguracji')),
    h('label.check', null, h('input', { type: 'checkbox', checked: u.auto, onchange: quiet(async e => { await saveUpd({ auto: e.target.checked }); autoBox.hidden = !u.auto; }) }), tr('Aktualizuj system automatycznie')), autoBox,
    h('label.check', null, h('input', { type: 'checkbox', checked: u.modules, onchange: quiet(e => saveUpd({ modules: e.target.checked })) }), tr('Aktualizuj moduły automatycznie')),
    h('p.hint', null, tr('Po uruchomieniu panelu, także po aktualizacji systemu, a potem raz na dobę. Tylko gdy nikt nie używa panelu.')));
  const copyCard = h('section.card', null, h('p', null, tr('W jednym pliku: układ, wygląd i ustawienia modułów. Przyda się, gdy zmienisz kartę pamięci.')), h('p.hint', null, tr('Kopia zawiera klucze urządzeń, zapisane hasła i dostęp do kont z modułów. Nikomu jej nie wysyłaj.')),
    h('div.row', null, h('a.btn.small', { href: '/api/backup', style: 'display:flex;align-items:center;text-decoration:none;color:inherit' }, tr('Pobierz kopię')), h('button.btn.small', { type: 'button', onclick: () => file.click() }, tr('Wczytaj kopię')), file));
  const readLog = async () => { const r = await fetch('/api/log'); if (!r.ok) throw new Error(tr('Nie udało się odczytać dziennika')); log.textContent = await r.text(); };
  const helpCard = h('section.card', null, h('h2', null, tr('Gdy coś nie działa')), h('div.row', null, act(tr('Uruchom ponownie'), 'small', async () => { if (confirm(tr('Uruchomić panel ponownie?'))) { await api('POST', 'restart', {}); waitForReboot(); } }),
    act(tr('Pokaż dziennik'), 'small', async () => { await readLog(); log.hidden = false; log.scrollTop = log.scrollHeight; }),
    act(tr('Kopiuj dziennik'), 'small', async () => { await readLog(); copy(log.textContent, tr('Przeglądarka nie pozwala kopiować. Zapisz dziennik do pliku.')); }),
    h('a.btn.small', { href: '/api/log?file', style: 'display:flex;align-items:center;text-decoration:none;color:inherit' }, tr('Zapisz do pliku'))), h('p.hint', null, tr('Dziennik znika po ponownym uruchomieniu, więc zajrzyj do niego wcześniej.')), log);
  const link = (url, text) => h('a', { href: url, target: '_blank', rel: 'noopener' }, text);
  const langCard = h('section.card', null, cfg.home.main ? h('p.dim', null, tr('Język ustawia się na panelu głównym.')) : field('Language / Język', select(LANGS, lang, async v => { try { await setLang(v); } catch (x) { toast(x.message, true); } })));
  const about = h('section.card', null, h('h2', null, tr('O systemie')), h('div.about', null, h('img', { src: 'icon.svg', alt: '', width: 56, height: 56 }),
    h('div', null, h('p', null, h('b', null, 'KlikarOS ' + cfg.version)), h('p', null, tr('Autor: '), link('https://barniak.net/', 'Mateusz Barniak')), h('p', null, h('a', { href: 'mailto:mateusz@barniak.net' }, 'mateusz@barniak.net')))),
    h('p', null, tr('Licencja: '), link(cfg.source + '/blob/main/LICENSE', 'Apache 2.0'), ' · ', link(cfg.source, tr('kod źródłowy')), ' · ', link(cfg.source + '/blob/main/docs/' + (lang === 'pl' ? 'pl/LICENCJE.md' : 'LICENSES.md'), tr('składniki innych autorów'))),
    h('p.dim', null, tr('To niezależny projekt, niezwiązany z firmą Ajazz ani z producentami obsługiwanych urządzeń.')));
  // Lista działów ze stanem każdego z nich. Na telefonie jest osobną stroną, na komputerze stoi obok otwartego działu.
  const now = v => num(v, 0) + '%', bright = () => ((byId['core:panel'] || {}).levels || [{ value: p.brightness }])[0].value;
  const GROUPS = [
    [tr('Ten panel'), [
      ['panel', 'Panel', () => (view.panel ? tr('Podłączony') : tr('Niepodłączony')) + ' · ' + tr`jasność ${bright()}%`, () => [screenBar(), panelCard()]],
      ['noc', tr('Noc'), () => nightHours() || tr('wyłączona'), nightCards],
      ['blokada', tr('Blokada panelu'), () => (view.locked ? tr('Zablokowany') : tr('Odblokowany')) + ' · ' + (p.lockCode ? tr('własny kod') : tr('numery na panelu')), () => [screenBar(), h('section.card', null, lockSettings())]],
      ['ekrany', tr('Podpięte ekrany'), () => cfg.screens.map(x => x.name).join(', '), screensCard]]],
    [tr('Dom i sieć'), [
      ['dom', tr('Panele w domu'), () => cfg.home.main ? tr('Dołączony do innego panelu') : cfg.home.members.length ? tr`Dołączone panele: ${cfg.home.members.length}` : cfg.home.name || tr('Działa samodzielnie'), homeCard],
      ['siec', tr('Sieć i dostęp'), () => sys && (sys.net && sys.net.ssid ? 'Wi‑Fi: ' + sys.net.ssid : sys.net && sys.net.mode === 'online' ? tr('Połączenie kablem') : sys.hostname + '.local'), () => netBox]]],
    ['System', [
      ['aktualizacje', tr('Aktualizacje'), () => sys && (sys.update.stage === 'download' ? tr`Pobieranie wersji ${sys.update.latest}` + ` · ${sys.update.percent}%` : tr`Masz wersję ${sys.update.running}`), () => [top, updCard], () => sys && !sys.update.stage && sys.update.latest && tr`Nowa ${sys.update.latest}`],
      ['raspberry', 'Raspberry Pi', () => !use || !use.cpu ? tr('Zużycie, dziennik i ponowne uruchomienie') : [tr('procesor ') + now(use.cpu.now), use.ram && 'RAM ' + now(use.ram.now), use.temp && num(use.temp.now, 0) + ' °C'].filter(Boolean).join(' · '), () => [statsCard(v => { use = v; list(); }), helpCard]],
      ['ikona', tr('Ikona na telefonie'), () => tr('Skrót na ekranie głównym'), iconCard],
      ['kopia', tr('Kopia ustawień'), () => tr('Pobierz albo wczytaj'), () => copyCard],
      ['jezyk', tr('Język i informacje'), () => LANGS.find(l => l[0] === lang)[1] + ' · KlikarOS ' + cfg.version, () => [langCard, about]]]]];
  const all = GROUPS.flatMap(g => g[1]), open = all.find(x => x[0] === part) || all[0];
  const rows = GROUPS.map(g => [h('h2', null, g[0]), h('ul', null, g[1].map(x => h('li', null, h('a', { href: '#system/' + x[0], class: x === open ? 'open' : undefined, 'aria-current': x[0] === part ? 'true' : undefined }, h('span.grow', null, h('b', null, x[1]), h('small')), h('span.tag.on', { hidden: true })))))]);
  put(menu, rows);
  const list = () => menu.querySelectorAll('a').forEach((a, i) => {
    const [, , about, , tag] = all[i], text = about() || '', mark = tag && tag() || '', note = a.querySelector('small'), chip = a.querySelector('.tag');
    if (note.textContent !== text) note.textContent = text;
    chip.textContent = mark; chip.hidden = !mark;
  });
  live.push(list);
  fresh = () => { band(); list(); };
  setTimeout(async () => {
    try {
      await load(); api('GET', 'stats').then(v => { use = v; list(); }).catch(() => {});
      if (u.check && !checkedOnce && !sys.update.stage) { checkedOnce = true; const x = await api('POST', 'update/check', {}); sys.update = x; fresh(); } // przez ten czas ktoś mógł przejść do innego działu
    } catch (e) { toast(e.message, true); }
  });
  if (part) root.classList.add('deep');
  put(root, h('h1', null, 'System'), menu, h('div.part', null, h('a.btn.small.back', { href: '#system' }, 'System'), h('h1', null, open[1]), open[3]()));
  return root;
}

// ---- zużycie Raspberry Pi ----
const svg = (tag, props) => { const el = document.createElementNS('http://www.w3.org/2000/svg', tag); for (const k in props) el.setAttribute(k, props[k]); return el; };
const size = b => b >= 2 ** 30 ? num(b / 2 ** 30) + ' GB' : Math.round(b / 2 ** 20) + ' MB';
const num = (v, d = 1) => v.toLocaleString(lang, { maximumFractionDigits: d });
function statsCard(seen) {
  const box = h('section.card', { hidden: true }), up = h('p.dim'), tiles = h('div.stats'), table = h('tbody'), head = h('tr');
  const hourly = h('details', null, h('summary', null, tr('Największe wartości godzina po godzinie')), h('div.scroll', null, h('table.hours', null, h('thead', null, head), table)));
  box.append(up, tiles, hourly);
  // Kolejne części tej samej całości mają wspólną oś czasu, więc wskazanie chwili na jednej pokazuje ją na wszystkich.
  const KINDS = [['cpu', tr('Procesor'), '%', 0, 100], ['ram', tr('Pamięć RAM'), '%', 0, 100], ['disk', tr('Karta pamięci'), '%', 0, 100], ['temp', tr('Temperatura'), '°C', 20, 90]];
  let data = null, at = null, shown = [], gone;
  const time = ago => new Date(Date.now() - ago * 60000).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' });
  const ago = i => (shown[0].s.points.length - 1 - i) * data.step;
  const say = (v, unit) => num(v, 0) + (unit === '%' ? '%' : ' ' + unit);
  const point = () => { // opis pod liczbą: największa wartość albo wskazana chwila
    for (const t of shown) {
      const n = t.s.points.length, i = at === null ? t.s.points.indexOf(Math.max(...t.s.points)) : Math.min(at, n - 1), v = t.s.points[i];
      t.note.textContent = at === null ? tr`maks. ${say(v, t.unit)} o ${time(ago(i))}` : `${time(ago(i))}: ${v < 0 ? '–' : say(v, t.unit)}`;
      t.mark.hidden = v < 0;
      t.mark.style.left = (n > 1 ? 100 * i / (n - 1) : 100) + '%';
      t.mark.style.setProperty('--y', 100 - 100 * Math.min(Math.max((v - t.lo) / (t.hi - t.lo), 0), 1) + '%');
      t.mark.classList.toggle('on', at !== null);
    }
  };
  const tile = ([id, name, unit, lo, hi]) => {
    const s = data[id]; if (!s || !s.points.length) return null;
    const note = h('span.dim'), mark = h('i'), now = h('b', null, say(s.now, unit)), n = s.points.length;
    const pic = svg('svg', { viewBox: '0 0 100 100', preserveAspectRatio: 'none', 'aria-hidden': 'true' });
    for (const y of [0, 50, 100]) pic.append(svg('line', { x1: 0, x2: 100, y1: y, y2: y, class: 'net' }));
    const xy = s.points.map((v, i) => [n > 1 ? 100 * i / (n - 1) : 100, v < 0 ? null : 100 - 100 * Math.min(Math.max((v - lo) / (hi - lo), 0), 1)]).filter(p => p[1] !== null);
    if (xy.length === 1) xy.unshift([0, xy[0][1]]);
    const line = xy.map(p => p[0].toFixed(2) + ' ' + p[1].toFixed(2)).join(' L');
    pic.append(svg('path', { d: `M${line} L${xy[xy.length - 1][0]} 100 L${xy[0][0]} 100 Z`, class: 'area' }), svg('path', { d: 'M' + line, class: 'line' }));
    const move = d => { at = Math.min(Math.max((at === null ? n - 1 : at) + d, 0), n - 1); point(); }, clear = () => { at = null; point(); };
    const leave = e => { clearTimeout(gone); if (e.pointerType === 'touch') gone = setTimeout(clear, 4000); else clear(); }; // po dotknięciu odczyt ma chwilę zostać
    const over = e => { clearTimeout(gone); const r = plot.getBoundingClientRect(); at = Math.round(Math.min(Math.max((e.clientX - r.left) / r.width, 0), 1) * (n - 1)); point(); };
    const top = Math.max(...s.points);
    const plot = h('div.plot', { tabindex: 0, role: 'img', 'aria-label': tr`${name}: teraz ${say(s.now, unit)}, najwięcej ${say(top, unit)}`, onpointermove: over, onpointerdown: over, onpointerleave: leave, onpointercancel: leave, onblur: clear,
      onkeydown: e => { const d = { ArrowLeft: -1, ArrowRight: 1 }[e.key]; if (d) { e.preventDefault(); move(d); } } }, pic, mark);
    shown.push({ s, unit, lo, hi, note, mark });
    return h('div.stat', null, h('h3', null, name), h('div.row.between', null, now, note), plot,
      h('div.row.between.ends', null, h('span', null, time((n - 1) * data.step)), h('span', null, s.total ? tr`${size(s.used)} z ${size(s.total)}` : tr`skala ${lo}–${hi}${unit === '%' ? '%' : ' ' + unit}`), h('span', null, tr('teraz'))));
  };
  const hours = () => {
    put(head, h('th', null, tr('Godzina')), shown.map(t => h('th', null, t.name)));
    const n = shown[0].s.points.length, rows = new Map();
    for (let i = n - 1; i >= 0; i--) {
      const d = new Date(Date.now() - ago(i) * 60000), k = d.toDateString() + d.getHours();
      if (!rows.has(k)) rows.set(k, [d.getHours() + ':00', ...shown.map(() => -1)]);
      shown.forEach((t, c) => { rows.get(k)[c + 1] = Math.max(rows.get(k)[c + 1], t.s.points[i]); });
    }
    put(table, [...rows.values()].map(r => h('tr', null, h('th', { scope: 'row' }, r[0]), r.slice(1).map((v, c) => h('td', null, v < 0 ? '–' : say(v, shown[c].unit))))));
  };
  const load = async () => {
    if (!box.isConnected) return;
    try { if (at === null && !document.hidden) { data = await api('GET', 'stats'); draw(); seen(data); } } catch (e) { /* ponowi się za chwilę */ }
    setTimeout(load, 10000);
  };
  const draw = () => {
    if (at !== null) return;
    const focus = [...tiles.querySelectorAll('.plot')].indexOf(document.activeElement);
    shown = []; const list = KINDS.map(k => { const t = tile(k); if (t) shown[shown.length - 1].name = k[1]; return t; });
    box.hidden = !shown.length; if (!shown.length) return;
    put(tiles, list); point(); hours();
    if (focus >= 0) tiles.querySelectorAll('.plot')[focus].focus({ preventScroll: true });
    const m = Math.floor(data.uptime / 60), d = Math.floor(m / 1440), g = Math.floor(m / 60) % 24, len = shown[0].s.points.length * data.step;
    up.textContent = (len >= 1435 ? tr('Wykresy pokazują największe wartości z ostatnich 24 godzin.') : tr('Wykresy pokazują największe wartości od uruchomienia, a docelowo z ostatnich 24 godzin.')) + ' ' + tr('Działa od: ') + (d ? tr`${d} d ${g} godz.` : g ? tr`${g} godz. ${m % 60} min` : tr`${m} min`);
  };
  setTimeout(load);
  return box;
}

// ---- podpięte ekrany ----
// Ekranu na GPIO nie da się wykryć, więc model wybiera się z listy, a zmiany widać na nim po chwili.
function screensCard() {
  const box = h('section.card', null, h('p.dim', null, tr('Panel USB pojawia się tu sam. Ekran na złączu GPIO trzeba wybrać z listy, bo nie potrafi się przedstawić.'))), body = h('div.col');
  const file = h('input', { type: 'file', hidden: true, 'aria-label': tr('Plik z opisem ekranu'), onchange: async () => {
    const f = file.files[0]; file.value = '';
    if (f) try { await chosen(await api('POST', 'screens/read?name=' + encodeURIComponent(f.name), f)); } catch (e) { toast(e.message, true); }
  } });
  box.append(body, file);
  let chosen; // co zrobić z wczytanym opisem
  const pinList = o => [o.pins.dc, o.pins.reset, o.pins.touch, o.pins.backlight].concat(o.pins.buttons || []).filter(Boolean).sort((a, b) => a - b).join(', ');
  const pinText = o => tr`Ten ekran używa GPIO ${pinList(o)} oraz 7–11. Nic innego na złączu nie może ich używać.`;
  const own = o => ['own', `${o.name}, ${o.width} × ${o.height}`];
  // Ekran spoza listy włącza się z pliku.
  const fromFile = (mine, use) => more(mine ? tr('Opis tego ekranu') : tr('Nie ma go na liście?'), h('p.hint', null, tr('Wgraj plik .dtbo albo .dtb od producenta ekranu lub własny opis w pliku .json. Ekran musi mieć dotyk na układzie XPT2046 albo ADS7846. '),
    h('a', { href: cfg.source + '/blob/main/docs/' + (cfg.lang === 'pl' ? 'pl/EKRANY.md' : 'SCREENS.md'), target: '_blank', rel: 'noopener' }, tr('Jak przygotować opis'))),
  mine && h('p.hint', null, pinText(mine)),
  h('div.row', null, h('button.btn.small', { type: 'button', onclick: () => { chosen = use; file.click(); } }, mine ? tr('Wgraj inny plik') : tr('Wgraj plik')),
    mine && h('a.btn.small', { href: 'data:application/json;charset=utf-8,' + encodeURIComponent(JSON.stringify(mine, null, 1)), download: mine.name.replace(/[^\p{L}\p{N}]+/gu, '-') + '.json', style: 'display:flex;align-items:center;text-decoration:none;color:inherit' }, tr('Zapisz opis do pliku'))));
  let data, drawn = '', adding = false, polling;
  const load = async () => {
    data = await api('GET', 'screens');
    const names = l => JSON.stringify(l.map(x => [x.id, x.name, x.shape]));
    if (names(data.screens) !== names(cfg.screens)) { await loadConfig(true); if (tab === 'system') draw(); return; }
    cfg.screens = data.screens; fill();
  };
  const change = (x, v) => {
    if (dirty && x.id === screen && (v.grid || v.turn !== undefined) && !confirm(tr('Porzucić niezapisane zmiany tego ekranu?'))) return Promise.resolve(fill(true));
    return api('PUT', 'screen?screen=' + x.id, v).then(load);
  };
  const quiet = f => (...a) => f(...a).catch(e => toast(e.message, true));
  const models = () => data.models.map(m => [m.id, `${m.name}, ${m.w} × ${m.h}` + (m.buttons ? tr`, ${m.buttons} przyciski` : '')]);
  const grids = () => data.grids.map(g => { const [c, r] = g.split('x'); return [g, tr`${c * r} (${c} × ${r})`]; });
  const row = x => {
    const gpio = x.kind === 'gpio', tag = x.error ? h('span.tag.offline', null, tr('Błąd')) : x.on ? h('span.tag', { class: gpio && !x.seen ? 'info' : 'on' }, gpio && !x.seen ? tr('Włączony') : tr('Działa')) : h('span.tag.offline', null, tr('Odłączony'));
    const n = x.shape, about = (gpio ? 'GPIO' : 'USB') + ' · ' + tr`klawisze: ${n.cols * n.rows}` + (n.side ? tr`, małe ekraniki: ${n.side}` : '') + (n.rounds ? tr`, przyciski: ${n.rounds}` : '') + (n.knobs ? tr`, pokrętła: ${n.knobs}` : '') + (n.touch ? tr(', dotyk') : '');
    const others = cfg.screens.filter(y => y.id !== x.id).map(y => ['s' + y.id, y.name]), from = cfg.home.main ? [['m', tr('panel główny')]] : [];
    return h('div.entry', null, h('div.row.between', { style: 'flex-wrap:nowrap;align-items:flex-start' }, h('div.grow', null, h('h3', null, x.name), h('p.dim', null, about)), tag),
      x.error && h('p.err', null, cap(x.error)),
      gpio && !x.seen && (x.on || x.trial) && h('div.locked', null, h('span', null, x.trial ? tr('Czy na tym ekranie widać klawisze? Jeśli nie potwierdzisz w ciągu 2 minut, wróci poprzedni ekran.') : tr('Czy na tym ekranie widać klawisze? Jeśli nie, wybierz inny model.')),
        x.on && act(tr('Widzę obraz'), 'small', () => change(x, { seen: true })), x.trial && act(tr('Wróć do poprzedniego'), 'small', async () => { await api('POST', 'screen/back?screen=' + x.id, {}); await load(); })),
      gpio && [field(tr('Model'), select((x.own ? [own(x.own)] : []).concat(models()), x.own ? 'own' : x.model, quiet(v => v !== 'own' && change(x, { model: v }))), tr('Napis jest na płytce z tyłu ekranu.')),
        fromFile(x.own, o => confirm(tr`Włączyć ekran ${o.name}?` + '\n\n' + pinText(o)) && change(x, { own: o })),
        field(tr('Klawisze na ekranie'), select(grids(), x.grid, quiet(v => change(x, { grid: v }))), x.turn % 180 ? tr('Na stojącym ekranie klawisze układają się po trzy w rzędzie.') : ''),
        field(tr('Obrót obrazu'), select([[0, tr('Bez obrotu')], [90, '90°'], [180, '180°'], [270, '270°']], x.turn, quiet(v => change(x, { turn: +v }))), tr('Wybierz ten, przy którym obraz jest prosto.')),
        x.touching ? h('p', { role: 'status' }, h('b', null, tr('Dotknij po kolei czterech krzyżyków na ekranie.'))) : h('div.f', null, act(tr('Ustaw dotyk'), 'small', async () => { await api('POST', 'screen/touch?screen=' + x.id, {}); await load(); }, { disabled: !x.on }), h('small', null, x.own && !x.tuned ? tr('Zrób to, gdy już widać obraz. Na ekranie pojawią się 4 krzyżyki.') : tr('Gdy działa nie ten klawisz, którego dotykasz. Na ekranie pojawią się 4 krzyżyki.'))),
        x.touchError && h('p.err', null, cap(x.touchError)),
        more(tr('Gdy kolory są złe'), h('label.check', null, h('input', { type: 'checkbox', checked: x.swap, onchange: quiet(e => change(x, { swap: e.target.checked })) }), tr('Zamień czerwony z niebieskim')),
          h('label.check', null, h('input', { type: 'checkbox', checked: x.negative, onchange: quiet(e => change(x, { negative: e.target.checked })) }), tr('Odwróć kolory')))],
      h('div.row', null, h('button.btn.small', { type: 'button', onclick: () => openScreen(x.id, 'uklad').catch(e => toast(e.message, true)) }, tr('Układ')),
        x.id && act(tr('Zmień nazwę'), 'small', async () => { const v = prompt(tr('Nazwa ekranu'), x.name); if (v && v.trim()) await change(x, { name: v.trim() }); }),
        x.id && (gpio || !x.on) && act(tr('Usuń'), 'small danger', async () => { if (confirm(tr`Usunąć ekran ${x.name} razem z jego układem?`)) { await api('DELETE', 'screen?screen=' + x.id); await load(); } })),
      (others.length > 0 || from.length > 0) && field(tr('Skopiuj tu układ'), select([['', tr('Wybierz, skąd')]].concat(others, from), '', quiet(async v => {
        if (!v || !confirm(tr`Zastąpić układ ekranu ${x.name}? Klawisze dopasują się do jego wielkości.`)) return fill(true);
        await api('POST', 'screen/copy?screen=' + x.id, v === 'm' ? { main: true } : { from: v.slice(1) });
        toast(tr('Układ skopiowany')); await loadConfig(); draw();
      }))));
  };
  let fresh; // opis wczytany dla nowego ekranu
  const add = () => {
    const model = select((fresh ? [own(fresh)] : []).concat(models()), fresh ? 'own' : data.models[0].id), grid = select(grids(), data.grids[0]), used = cfg.screens.find(x => x.id === screen), from = select([['1', tr`Dopasowany z ekranu ${used.name}`], ['', tr('Pusty')]], '1');
    return h('div.entry', null, h('h3', null, tr('Nowy ekran na GPIO')), h('p.hint', null, tr('Podłączaj ekran tylko przy wyłączonym zasilaniu.')), field(tr('Model'), model, tr('Napis jest na płytce z tyłu ekranu.')), fromFile(fresh, o => { fresh = o; fill(true); }), field(tr('Klawisze na ekranie'), grid), field(tr('Układ na początek'), from),
      h('div.row', null, act(tr('Włącz ekran'), 'main', async () => { await api('POST', 'screens', { ...(model.value === 'own' ? { own: fresh } : { model: model.value }), grid: grid.value, from: from.value ? screen : '-' }); adding = false; fresh = undefined; await load(); }), h('button.btn', { type: 'button', onclick: () => { adding = false; fresh = undefined; fill(true); } }, tr('Anuluj'))));
  };
  const fill = force => {
    clearTimeout(polling);
    if (data.screens.some(x => x.touching || x.trial || x.kind === 'gpio' && !x.on)) polling = setTimeout(() => box.isConnected && load().catch(() => {}), 1500);
    const key = JSON.stringify(data) + adding;
    if (!force && (key === drawn || body.contains(document.activeElement) && document.activeElement.matches('select:focus-visible'))) return;
    const open = [...body.querySelectorAll('details')].map(d => d.open);
    drawn = key;
    put(body, data.screens.map(row), !data.screens.some(x => x.kind === 'gpio') && (adding ? add() : h('button.btn.main', { type: 'button', onclick: () => { adding = true; fill(true); } }, tr('Dodaj ekran na GPIO'))));
    body.querySelectorAll('details').forEach((d, i) => { d.open = !!open[i]; });
  };
  load().catch(e => toast(e.message, true));
  live.push(() => { if (data && !adding) { const on = JSON.stringify(data.screens.map(x => x.on)); api('GET', 'screens').then(d => { if (box.isConnected && JSON.stringify(d.screens.map(x => x.on)) !== on) { data = d; fill(); } }).catch(() => {}); } });
  return box;
}

// ---- panele w domu ----
function homeCard() {
  const box = h('section.card'), body = h('div.col');
  box.append(body);
  let drawn = '', asking = '', timer;
  const name = h('input', { maxlength: 30, value: cfg.home.name, placeholder: tr('np. Kuchnia') });
  const when = t => new Date(t * 1000).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' });
  const title = p => p.name || p.addr || p.id;
  const load = async () => {
    clearTimeout(timer);
    cfg.home = await api('GET', 'home'); fill();
    if (box.isConnected) timer = setTimeout(() => box.isConnected && load().catch(() => {}), cfg.home.job ? 2000 : 10000);
  };
  const go = p => h('a.btn.small', { href: `http://${p.addr}/` }, tr('Otwórz'));
  const line = (p, text, tag, ...kids) => h('div.entry', null, h('div.row.between', { style: 'flex-wrap:nowrap;align-items:flex-start' }, h('div.grow', null, h('h3', null, title(p)), h('p.dim', null, text)), tag), ...kids);
  const on = () => h('span.tag.on', null, tr('Działa')), off = () => h('span.tag.offline', null, tr('Brak w sieci'));
  const leave = async () => { if (confirm(tr('Odłączyć ten panel? Uruchomi się ponownie i będzie działać z własnymi modułami.'))) { await api('POST', 'home/leave', {}); waitForReboot(); } };
  const member = m => line(m, [m.ver && tr('wersja ') + m.ver, !m.online && m.last && tr('ostatnio ') + when(m.last)].filter(Boolean).join(' · '), m.online ? on() : off(), m.error && h('p.err', null, cap(m.error)),
    h('div.row', null, m.online && go(m), m.online && act(tr('Skopiuj tam układ'), 'small', async () => { if (confirm(tr`Zastąpić układ panelu ${title(m)} układem z tego panelu?`)) { await api('POST', `home/members/${m.id}/copy`, {}); toast(tr('Układ wysłany')); } }),
      act(tr('Odłącz'), 'small danger', async () => { if (confirm(tr`Odłączyć panel ${title(m)}?`)) { await api('DELETE', 'home/members/' + m.id); await load(); } })));
  const joinForm = p => {
    const secret = h('input', { type: 'password', autocomplete: 'off' }), addr = h('input', { inputmode: 'decimal', placeholder: '192.168.1.20' });
    return h('div.entry', null, h('h3', null, p.id ? tr`Dołącz do panelu ${title(p)}` : tr('Dołącz do panelu')), h('p.hint', null, tr('Moduły z tego panelu się wyłączą, a ich ustawienia zostaną na później. Ten panel dostanie wszystkie urządzenia panelu głównego.')),
      !p.id && field(tr('Adres tamtego panelu'), addr), field(tr('Hasło do tamtego konfiguratora albo kod z jego ekranu'), secret), reveal(secret),
      h('div.row', null, act(tr('Dołącz'), 'main', async () => { await api('POST', 'home/join', { id: p.id, addr: addr.value.trim(), secret: secret.value }); waitForReboot(); }), h('button.btn', { type: 'button', onclick: () => { asking = ''; fill(true); } }, tr('Anuluj'))));
  };
  const fill = force => {
    const c = cfg.home, key = JSON.stringify(c) + asking;
    if (!force && (key === drawn || body.contains(document.activeElement) && document.activeElement.matches('input'))) return;
    drawn = key;
    const joined = new Set(c.members.map(m => m.id)), rest = c.found.filter(p => !joined.has(p.id) && !(c.main && p.id === c.main.id)), free = !c.main && !c.members.length;
    const old = c.members.some(m => m.online && newer(cfg.version, m.ver || '0')) || sys && sys.update.latest;
    put(body, field(tr('Nazwa tego panelu'), name, c.host ? tr`Adres: ${c.host}.local` : ''), act(tr('Zapisz nazwę'), 'small', async () => { await api('PUT', 'home', { name: name.value.trim() }); cfg.home.name = name.value.trim(); toast(tr('Zapisano')); draw(); }),
      c.main && line(c.main, tr('Panel główny, na nim działają moduły'), c.main.online ? on() : off(), c.main.error && h('p.err', null, cap(c.main.error)), h('div.row', null, go(c.main), act(tr('Działaj samodzielnie'), 'small', leave))),
      c.members.length > 0 && h('p.dim', null, tr('Ten panel jest główny: na nim działają moduły, a pozostałe z nich korzystają.')), c.members.map(member),
      c.members.length > 0 && (c.job ? h('div.run', { role: 'status' }, h('span.spin', { 'aria-hidden': 'true' }), h('span', null, tr`Aktualizuję do wersji ${c.job.ver}: ${title(c.members.find(m => m.id === c.job.now) || { name: tr('ten panel') })}`))
        : old && h('div.f', null, act(tr('Zaktualizuj wszystkie'), 'amber', async () => { await api('POST', 'home/update', {}); await load(); }), h('small', null, tr('Panele instalują nową wersję po kolei, a ten na końcu.')))),
      rest.map(p => asking === p.id ? joinForm(p) : line(p, p.first ? tr('Nowy, jeszcze nieustawiony') : p.main ? tr('Dołączony do innego panelu') : tr('Działa samodzielnie'), null, h('div.row', null, go(p), free && !p.first && !p.main && h('button.btn.small', { type: 'button', onclick: () => { asking = p.id; fill(true); } }, tr('Dołącz do niego'))))),
      free && !rest.length && h('p.dim', null, tr('Nie widzę innych paneli w sieci. Nowy panel pojawi się tu sam i przy pierwszym uruchomieniu zapyta, czy dołączyć do tego.')),
      free && (asking === '-' ? joinForm({}) : h('button.btn.small', { type: 'button', onclick: () => { asking = '-'; fill(true); } }, tr('Dołącz po adresie'))));
  };
  fill(); setTimeout(() => load().catch(() => {}));
  return box;
}

function waitForReboot() {
  if (events) { events.close(); events = null; }
  dirty = false;
  put(app, h('div.gate', null, h('h1', null, tr('Panel uruchamia się ponownie')), h('p.dim', null, tr('Ta strona wróci sama. To potrwa około minuty.'))));
  const ping = async () => { try { if ((await fetch('/api/session', { signal: AbortSignal.timeout(3000) })).ok) return location.reload(); } catch (e) { /* jeszcze nie działa */ } setTimeout(ping, 2000); };
  setTimeout(ping, 6000);
}

boot();
