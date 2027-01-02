// Stoper i minutniki liczą czas zegarem time.mono(), więc przestawienie godziny ich nie psuje.
const lines = s => String(s || '').split('\n').map(l => l.split('=').map(x => x.trim())).filter(l => l[0] && l[1]);
// Identyfikator pochodzi z nazwy, więc klawisz trafia w swój minutnik także po zmianie kolejności na liście.
const used = {}, uid = s => { while (used[s]) s += '+'; used[s] = true; return s; };
const two = n => String(n).padStart(2, '0');
const span = s => s >= 3600 ? `${Math.floor(s / 3600)}:${two(Math.floor(s / 60) % 60)}:${two(s % 60)}` : `${Math.floor(s / 60)}:${two(s % 60)}`;
// Czas ustawia się na panelu: polecenie „step” otwiera ustawianie, a gotowy czas przychodzi w „start”. W trakcie odliczania „step” trafia tutaj i zatrzymuje.
const own = Object.assign({ id: 'own', name: tr('Własny minutnik'), min: 5, sec: 0 }, store.get('own'), { end: 0 });
const watch = { run: false, sum: 0, from: 0 };
const timers = lines(settings.timers).map(([name, min]) => ({ id: uid('t.' + name), name, len: Math.round(parseFloat(min.replace(',', '.')) * 60000), end: 0, left: 0 })).filter(t => t.len > 0 && t.len < 86400000);
// Odliczanie przetrwa ponowne uruchomienie modułu, np. po zmianie języka. Po restarcie panelu zegar mono() liczy od nowa, więc zapis się nie przyda.
function save() {
  const run = { boot: time.boot, own: own.end, watch: Object.assign({}, watch), timers: {} };
  for (const t of timers) if (t.end || t.left) run.timers[t.id] = { end: t.end, left: t.left };
  try { store.set('run', run); } catch (e) { /* odliczanie działa także bez zapisu */ }
}
let later = 0;
const saveSoon = () => { clearTimeout(later); later = setTimeout(save, 1000); };
const was = store.get('run');
if (was && was.boot === time.boot) {
  own.end = was.own;
  Object.assign(watch, was.watch);
  for (const t of timers) Object.assign(t, was.timers[t.id]);
}
const zones = [], bad = [];
for (const [name, zone] of lines(settings.zones)) { try { time.parts(0, zone); zones.push([name, zone, uid('z.' + name)]); } catch (e) { bad.push(name); } }
const MONTHS = [tr('stycznia'), tr('lutego'), tr('marca'), tr('kwietnia'), tr('maja'), tr('czerwca'), tr('lipca'), tr('sierpnia'), tr('września'), tr('paźdz.'), tr('listopada'), tr('grudnia')];
const DAYS = [tr('Niedziela'), tr('Poniedziałek'), tr('Wtorek'), tr('Środa'), tr('Czwartek'), tr('Piątek'), tr('Sobota')];

const over = text => alert({ icon: 'timer', big: tr('Koniec'), text, full: true, sound: settings.sound || '', again: +settings.again || 0, night: !!settings.night });
const hush = (t, text) => { if (t.rang) alert({ stop: true, text }); t.rang = false; }; // kto rusza minutnik w telefonie, ten już wie
const ended = t => [{ id: 'end', label: tr('Skończy odliczać'), on: !!t.rang && !t.end }]; // trwa do następnego uruchomienia
function tick() {
  const now = time.mono(), out = [], w = watch.sum + (watch.run ? now - watch.from : 0);
  out.push({ id: 'stopwatch', name: tr('Stoper'), kind: 'timer', icon: 'timer', state: watch.run ? 'on' : w ? 'info' : 'off', big: w || watch.run ? span(Math.floor(w / 1000)) : '',
    status: watch.run ? tr('Mierzy ') + span(Math.floor(w / 1000)) : w ? tr('Zatrzymany, ') + span(Math.floor(w / 1000)) : tr('Gotowy'),
    actions: [{ id: 'cycle', label: tr('Start, stop, wyzeruj') }, { id: 'toggle', label: tr('Start lub stop') }, { id: 'reset', label: tr('Wyzeruj') }] });
  for (const t of timers) {
    if (t.end && t.end <= now) { t.end = 0; t.rang = true; save(); over(t.name); }
    const ms = t.end ? t.end - now : t.left, s = Math.ceil(ms / 1000);
    out.push({ id: t.id, name: t.name, kind: 'timer', icon: 'timer', state: t.end ? 'on' : t.left ? 'info' : 'off', big: ms ? span(s) : '', dial: Math.ceil((t.left || t.len) / 1000), detail: tr('minutnik ') + span(t.len / 1000),
      when: ended(t), status: t.end ? tr('Zostało ') + span(s) : t.left ? tr('Wstrzymany, ') + span(s) : tr('Gotowy'),
      actions: [{ id: 'toggle', label: tr('Start lub wyzeruj') }, { id: 'pause', label: tr('Start lub pauza') }, { id: 'step', label: tr('Ustaw inny czas') }, { id: 'plus', label: tr('Dodaj minutę') }, { id: 'reset', label: tr('Wyzeruj') }] });
  }
  if (own.end && own.end <= now) { own.end = 0; own.rang = true; save(); over(tr('Minutnik')); }
  const o = own.end ? Math.ceil((own.end - now) / 1000) : own.min * 60 + own.sec;
  out.push({ id: own.id, name: own.name, kind: 'timer', icon: 'timer', state: own.end ? 'on' : 'info', big: span(o), label: tr('Minutnik'), dial: own.min * 60 + own.sec || 60, detail: tr('minutnik ustawiany na panelu'),
    when: ended(own), status: own.end ? tr('Zostało ') + span(o) : tr`Ustawione ${span(o)}`,
    levels: [{ id: 'set', label: tr('Minuty'), value: own.end ? Math.floor(o / 60) : own.min, min: 0, max: 180, unit: ' min', step: 1 }],
    actions: [{ id: 'step', label: tr('Ustaw i uruchom, potem zatrzymaj') }, { id: 'toggle', label: tr('Uruchom od razu lub zatrzymaj') }, { id: 'reset', label: tr('Zatrzymaj') }] });
  const p = time.parts(Date.now(), '');
  out.push({ id: 'date', name: tr('Data'), kind: 'value', state: 'info', icon: 'calendar', big: String(p.day), label: MONTHS[p.month - 1], status: `${DAYS[p.weekday]}, ${p.day} ${MONTHS[p.month - 1]}` });
  zones.forEach(([name, zone, id]) => { const z = time.parts(Date.now(), zone), h = `${two(z.hour)}:${two(z.minute)}`; out.push({ id, name, kind: 'value', state: 'info', icon: 'clock', big: h, detail: tr('zegar'), status: `${DAYS[z.weekday]}, ${h}` }); });
  entities.set(out);
}

const CITIES = tr('Ateny=Europe/Athens Auckland=Pacific/Auckland Bali=Asia/Makassar Bangkok=Asia/Bangkok Berlin=Europe/Berlin Bogota=America/Bogota Buenos_Aires=America/Argentina/Buenos_Aires Chicago=America/Chicago Dallas=America/Chicago Delhi=Asia/Kolkata Denver=America/Denver Dubaj=Asia/Dubai Dublin=Europe/Dublin Dżakarta=Asia/Jakarta Hanoi=Asia/Ho_Chi_Minh Hawana=America/Havana Helsinki=Europe/Helsinki Hongkong=Asia/Hong_Kong Honolulu=Pacific/Honolulu Johannesburg=Africa/Johannesburg Kair=Africa/Cairo Katmandu=Asia/Kathmandu Kijów=Europe/Kyiv Kolombo=Asia/Colombo Lagos=Africa/Lagos Lima=America/Lima Lizbona=Europe/Lisbon Londyn=Europe/London Los_Angeles=America/Los_Angeles Madryt=Europe/Madrid Manila=Asia/Manila Meksyk=America/Mexico_City Melbourne=Australia/Melbourne Miami=America/New_York Mumbaj=Asia/Kolkata Nairobi=Africa/Nairobi Nowy_Jork=America/New_York Oslo=Europe/Oslo Paryż=Europe/Paris Pekin=Asia/Shanghai Perth=Australia/Perth Reykjavik=Atlantic/Reykjavik Rio_de_Janeiro=America/Sao_Paulo Rzym=Europe/Rome San_Francisco=America/Los_Angeles Santiago=America/Santiago Seattle=America/Los_Angeles Seul=Asia/Seoul Singapur=Asia/Singapore Stambuł=Europe/Istanbul Sydney=Australia/Sydney Szanghaj=Asia/Shanghai Sztokholm=Europe/Stockholm São_Paulo=America/Sao_Paulo Tajpej=Asia/Taipei Tbilisi=Asia/Tbilisi Tel_Awiw=Asia/Jerusalem Tokio=Asia/Tokyo Toronto=America/Toronto UTC=UTC Vancouver=America/Vancouver Waszyngton=America/New_York Wilno=Europe/Vilnius').split(' ').map(x => { const [c, z] = x.split('='); return [c.replace(/_/g, ' '), z]; });
module.exports = {
  suggest(field, text) {
    const t = text.toLowerCase();
    return CITIES.filter(([c, z]) => (c + ' ' + z).toLowerCase().includes(t)).map(([c, z]) => ({ value: field === 'zones.0' ? c : z, label: c, note: z, row: [c, z] }));
  },
  start() { status(bad.length ? tr('Nie znam strefy: ') + bad.join(', ') : tr('Działa'), !bad.length); tick(); setInterval(tick, 250); },
  action(id, what, value) {
    const now = time.mono();
    if (id === 'stopwatch') {
      const idle = !watch.run && watch.sum > 0;
      if (what === 'reset' || what === 'cycle' && idle) { watch.run = false; watch.sum = 0; }
      else if (watch.run) { watch.sum += now - watch.from; watch.run = false; }
      else { watch.from = now; watch.run = true; }
      save();
      return tick();
    }
    const secs = what === 'start' ? Math.min(Math.max(Math.round(+value) || 0, 0), 86399) : 0;
    if (id === own.id) {
      hush(own, tr('Minutnik'));
      if (secs) { own.min = Math.floor(secs / 60); own.sec = secs % 60; try { store.set('own', { min: own.min, sec: own.sec }); } catch (e) { /* odliczanie działa także bez zapisu */ } }
      own.end = what === 'reset' || own.end && !secs ? 0 : now + (own.min * 60 + own.sec || 60) * 1000;
      save();
      return tick();
    }
    const t = timers.find(x => x.id === id);
    if (!t) return;
    hush(t, t.name);
    const on = t.end > 0, left = on ? t.end - now : t.left;
    if (secs) { t.end = now + secs * 1000; t.left = 0; }
    else if (what === 'plus') { if (on || !left) t.end = now + Math.min(left + 60000, 86400000); else t.left = left + 60000; }
    else if (what === 'pause') { if (on) { t.left = left; t.end = 0; } else { t.end = now + (left || t.len); t.left = 0; } }
    else if (what === 'reset' || on || left) { t.end = 0; t.left = 0; }
    else t.end = now + t.len;
    save(); tick();
  },
  level(id, _, v) {
    if (id !== own.id) return;
    const now = time.mono();
    v = Math.round(v);
    if (own.end) saveSoon();
    if (own.end) own.end = Math.max(now + 1000, own.end + (v - Math.floor(Math.ceil((own.end - now) / 1000) / 60)) * 60000); // w trakcie zmienia, ile zostało
    else own.min = v;
    tick();
  }
};
