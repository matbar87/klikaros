// Ostrzeżenia IMGW są wydawane dla powiatów; numer powiatu to kod TERYT.
const COUNTIES = [ // dane: nazwy własne
  '02 dolnośląskie|01 bolesławiecki|02 dzierżoniowski|03 głogowski|04 górowski|05 jaworski|06 karkonoski|07 kamiennogórski|08 kłodzki|09 legnicki|10 lubański|11 lubiński|12 lwówecki|13 milicki|14 oleśnicki|15 oławski|16 polkowicki|17 strzeliński|18 średzki|19 świdnicki|20 trzebnicki|21 wałbrzyski|22 wołowski|23 wrocławski|24 ząbkowicki|25 zgorzelecki|26 złotoryjski|61 Jelenia Góra|62 Legnica|64 Wrocław|65 Wałbrzych',
  '04 kujawsko-pomorskie|01 aleksandrowski|02 brodnicki|03 bydgoski|04 chełmiński|05 golubsko-dobrzyński|06 grudziądzki|07 inowrocławski|08 lipnowski|09 mogileński|10 nakielski|11 radziejowski|12 rypiński|13 sępoleński|14 świecki|15 toruński|16 tucholski|17 wąbrzeski|18 włocławski|19 żniński|61 Bydgoszcz|62 Grudziądz|63 Toruń|64 Włocławek',
  '06 lubelskie|01 bialski|02 biłgorajski|03 chełmski|04 hrubieszowski|05 janowski|06 krasnostawski|07 kraśnicki|08 lubartowski|09 lubelski|10 łęczyński|11 łukowski|12 opolski|13 parczewski|14 puławski|15 radzyński|16 rycki|17 świdnicki|18 tomaszowski|19 włodawski|20 zamojski|61 Biała Podlaska|62 Chełm|63 Lublin|64 Zamość',
  '08 lubuskie|01 gorzowski|02 krośnieński|03 międzyrzecki|04 nowosolski|05 słubicki|06 strzelecko-drezdenecki|07 sulęciński|08 świebodziński|09 zielonogórski|10 żagański|11 żarski|12 wschowski|61 Gorzów Wielkopolski|62 Zielona Góra',
  '10 łódzkie|01 bełchatowski|02 kutnowski|03 łaski|04 łęczycki|05 łowicki|06 łódzki wschodni|07 opoczyński|08 pabianicki|09 pajęczański|10 piotrkowski|11 poddębicki|12 radomszczański|13 rawski|14 sieradzki|15 skierniewicki|16 tomaszowski|17 wieluński|18 wieruszowski|19 zduńskowolski|20 zgierski|21 brzeziński|61 Łódź|62 Piotrków Trybunalski|63 Skierniewice',
  '12 małopolskie|01 bocheński|02 brzeski|03 chrzanowski|04 dąbrowski|05 gorlicki|06 krakowski|07 limanowski|08 miechowski|09 myślenicki|10 nowosądecki|11 nowotarski|12 olkuski|13 oświęcimski|14 proszowicki|15 suski|16 tarnowski|17 tatrzański|18 wadowicki|19 wielicki|61 Kraków|62 Nowy Sącz|63 Tarnów',
  '14 mazowieckie|01 białobrzeski|02 ciechanowski|03 garwoliński|04 gostyniński|05 grodziski|06 grójecki|07 kozienicki|08 legionowski|09 lipski|10 łosicki|11 makowski|12 miński|13 mławski|14 nowodworski|15 ostrołęcki|16 ostrowski|17 otwocki|18 piaseczyński|19 płocki|20 płoński|21 pruszkowski|22 przasnyski|23 przysuski|24 pułtuski|25 radomski|26 siedlecki|27 sierpecki|28 sochaczewski|29 sokołowski|30 szydłowiecki|32 warszawski zachodni|33 węgrowski|34 wołomiński|35 wyszkowski|36 zwoleński|37 żuromiński|38 żyrardowski|61 Ostrołęka|62 Płock|63 Radom|64 Siedlce|65 Warszawa',
  '16 opolskie|01 brzeski|02 głubczycki|03 kędzierzyńsko-kozielski|04 kluczborski|05 krapkowicki|06 namysłowski|07 nyski|08 oleski|09 opolski|10 prudnicki|11 strzelecki|61 Opole',
  '18 podkarpackie|01 bieszczadzki|02 brzozowski|03 dębicki|04 jarosławski|05 jasielski|06 kolbuszowski|07 krośnieński|08 leżajski|09 lubaczowski|10 łańcucki|11 mielecki|12 niżański|13 przemyski|14 przeworski|15 ropczycko-sędziszowski|16 rzeszowski|17 sanocki|18 stalowowolski|19 strzyżowski|20 tarnobrzeski|21 leski|61 Krosno|62 Przemyśl|63 Rzeszów|64 Tarnobrzeg',
  '20 podlaskie|01 augustowski|02 białostocki|03 bielski|04 grajewski|05 hajnowski|06 kolneński|07 łomżyński|08 moniecki|09 sejneński|10 siemiatycki|11 sokólski|12 suwalski|13 wysokomazowiecki|14 zambrowski|61 Białystok|62 Łomża|63 Suwałki',
  '22 pomorskie|01 bytowski|02 chojnicki|03 człuchowski|04 gdański|05 kartuski|06 kościerski|07 kwidzyński|08 lęborski|09 malborski|10 nowodworski|11 pucki|12 słupski|13 starogardzki|14 tczewski|15 wejherowski|16 sztumski|61 Gdańsk|62 Gdynia|63 Słupsk|64 Sopot',
  '24 śląskie|01 będziński|02 bielski|03 cieszyński|04 częstochowski|05 gliwicki|06 kłobucki|07 lubliniecki|08 mikołowski|09 myszkowski|10 pszczyński|11 raciborski|12 rybnicki|13 tarnogórski|14 bieruńsko-lędziński|15 wodzisławski|16 zawierciański|17 żywiecki|61 Bielsko-Biała|62 Bytom|63 Chorzów|64 Częstochowa|65 Dąbrowa Górnicza|66 Gliwice|67 Jastrzębie-Zdrój|68 Jaworzno|69 Katowice|70 Mysłowice|71 Piekary Śląskie|72 Ruda Śląska|73 Rybnik|74 Siemianowice Śląskie|75 Sosnowiec|76 Świętochłowice|77 Tychy|78 Zabrze|79 Żory',
  '26 świętokrzyskie|01 buski|02 jędrzejowski|03 kazimierski|04 kielecki|05 konecki|06 opatowski|07 ostrowiecki|08 pińczowski|09 sandomierski|10 skarżyski|11 starachowicki|12 staszowski|13 włoszczowski|61 Kielce',
  '28 warmińsko-mazurskie|01 bartoszycki|02 braniewski|03 działdowski|04 elbląski|05 ełcki|06 giżycki|07 iławski|08 kętrzyński|09 lidzbarski|10 mrągowski|11 nidzicki|12 nowomiejski|13 olecki|14 olsztyński|15 ostródzki|16 piski|17 szczycieński|18 gołdapski|19 węgorzewski|61 Elbląg|62 Olsztyn',
  '30 wielkopolskie|01 chodzieski|02 czarnkowsko-trzcianecki|03 gnieźnieński|04 gostyński|05 grodziski|06 jarociński|07 kaliski|08 kępiński|09 kolski|10 koniński|11 kościański|12 krotoszyński|13 leszczyński|14 międzychodzki|15 nowotomyski|16 obornicki|17 ostrowski|18 ostrzeszowski|19 pilski|20 pleszewski|21 poznański|22 rawicki|23 słupecki|24 szamotulski|25 średzki|26 śremski|27 turecki|28 wągrowiecki|29 wolsztyński|30 wrzesiński|31 złotowski|61 Kalisz|62 Konin|63 Leszno|64 Poznań',
  '32 zachodniopomorskie|01 białogardzki|02 choszczeński|03 drawski|04 goleniowski|05 gryficki|06 gryfiński|07 kamieński|08 kołobrzeski|09 koszaliński|10 myśliborski|11 policki|12 pyrzycki|13 sławieński|14 stargardzki|15 szczecinecki|16 świdwiński|17 wałecki|18 łobeski|61 Koszalin|62 Szczecin|63 Świnoujście'
].flatMap(l => { const [w, ...list] = l.split('|'), [code, ...name] = w.split(' '); return list.map(x => ({ id: code + x.slice(0, 2), name: x.slice(3), region: name.join(' '), city: +x.slice(0, 2) > 60 })); });
const low = s => String(s || '').toLowerCase().trim(), plain = s => low(s).replace(/[ąćęłńóśźż]/g, c => 'acelnoszz'['ąćęłńóśźż'.indexOf(c)]);
const title = c => c.city ? c.name : `powiat ${c.name}, ${c.region}`;
const county = s => COUNTIES.find(c => low(title(c)) === low(s));
const here = String(settings.county || '').trim() ? county(settings.county) : null;

const LEVELS = ['', '#F2C200', '#EF7D00', '#C62828'];
const ICONS = [[/burz|grad/, 'storm'], [/wiatr|wichur|traba|trab /, 'wind'], [/sniez|snieg|zawiej|zamiec/, 'snowfall'], [/marzn|oblodz|golole|mroz|przymroz/, 'snow'], [/mgl/, 'fog'], [/upal/, 'sun'], [/deszcz|opad/, 'downpour'], [/roztop/, 'drop']];
const ENGLISH = [[/silny deszcz z burz/, 'Heavy rain with storms'], [/burz/, 'Thunderstorms'], [/intensywne opady deszcz/, 'Heavy rain'], [/intensywne opady snieg/, 'Heavy snow'], [/opady snieg/, 'Snow'], [/opady marzn/, 'Freezing rain'], [/oblodz/, 'Icy surfaces'], [/mgl/, 'Dense fog'], [/przymroz/, 'Ground frost'], [/mroz/, 'Severe frost'], [/wiatr/, 'Strong wind'], [/upal/, 'Heat'], [/roztop/, 'Thaw'], [/zawiej|zamiec/, 'Snow blizzard']];
const called = s => lang === 'pl' ? s : (ENGLISH.find(x => x[0].test(plain(s))) || [0, s])[1];
// Daty przychodzą jako „2027-01-02 18:00:00” czasu polskiego.
const at = s => { const m = /^(\d{4})-(\d\d)-(\d\d)[ T](\d\d):(\d\d)/.exec(s || ''); return m ? time.from(+m[1], +m[2], +m[3], +m[4], +m[5], 0, 'Europe/Warsaw') : NaN; };
const DAYS = [tr('nd.'), tr('pn.'), tr('wt.'), tr('śr.'), tr('czw.'), tr('pt.'), tr('sob.')];
const when = ms => { const p = time.parts(ms, 'Europe/Warsaw'), n = time.parts(Date.now(), 'Europe/Warsaw'), h = `${p.hour}:${String(p.minute).padStart(2, '0')}`; return p.day === n.day && p.month === n.month ? h : `${DAYS[p.weekday]} ${h}`; };

let list = [], error = '', read = 0, shown = '', known = [];
const news = [0, 0, 0, 0]; // ile ostrzeżeń co najmniej danego stopnia doszło; zmiana wystarcza regułom
function count(live) {
  const all = live.map(w => w.name + w.level);
  for (const w of live) if (!known.includes(w.name + w.level)) for (let i = 1; i <= w.level; i++) news[i]++;
  known = all;
}
function publish() {
  const now = Date.now(), live = list.filter(w => w.to > now).sort((a, b) => b.level - a.level || a.from - b.from), top = live[0], old = now - read > 3 * 3600000;
  count(live);
  const say = w => `${w.name}, ` + tr`${w.level}. stopień` + (w.from > now ? tr(', od ') + when(w.from) : '') + tr(', do ') + when(w.to);
  const rows = [Object.assign({ id: 'now', name: tr('Ostrzeżenia pogodowe'), kind: 'value', detail: here ? title(here) : '', link: tr('Przez internet'),
    when: [{ id: 'any', label: tr('Pojawi się ostrzeżenie'), on: !!top, key: String(news[1]) }, { id: 'two', label: tr('Pojawi się ostrzeżenie co najmniej 2. stopnia'), on: !!top && top.level > 1, key: String(news[2]) }, { id: 'three', label: tr('Pojawi się ostrzeżenie 3. stopnia'), on: !!top && top.level > 2, key: String(news[3]) }] },
  !here || !read || old ? { state: 'offline', icon: 'alert', status: error || tr('Czekam na odpowiedź') }
    : top ? { state: 'on', icon: top.icon, color: LEVELS[top.level], label: top.name, wrap: true, big: (top.from > now ? tr('od ') + when(top.from) : tr('do ') + when(top.to)), status: live.map(say).join('; ') }
      : { state: 'off', icon: 'shield', label: tr('Bez ostrzeżeń'), status: tr('Brak ostrzeżeń') })];
  const s = JSON.stringify(rows);
  if (s !== shown) { shown = s; entities.set(rows); }
  if (here && read) status(error || (top ? say(top) : tr('Brak ostrzeżeń: ') + title(here)), !error);
}
function tell() { // każde ostrzeżenie raz, także po ponownym uruchomieniu
  const min = +settings.alert || 9, told = (store.get('told') || []).filter(x => list.some(w => w.id === x)), fresh = list.filter(w => w.level >= min && w.to > Date.now() && !told.includes(w.id));
  if (!fresh.length) return;
  store.set('told', told.concat(fresh.map(w => w.id)));
  const w = fresh.sort((a, b) => b.level - a.level)[0];
  alert({ icon: w.icon, big: tr`${w.level}. stopień`, text: w.name + (w.from > Date.now() ? tr(' od ') + when(w.from) : tr(' do ') + when(w.to)) });
}
async function load() {
  const r = await http({ url: 'https://danepubliczne.imgw.pl/api/data/warningsmeteo', timeout: 20000 });
  if (r.status !== 200) throw new Error(tr('IMGW odpowiada błędem ') + r.status);
  const j = JSON.parse(r.body); // gdy ostrzeżeń nie ma, przychodzi sama wiadomość zamiast listy
  list = (Array.isArray(j) ? j : []).filter(w => (w.teryt || []).some(t => String(t).padStart(4, '0') === here.id)).map(w => {
    const kind = String(w.nazwa_zdarzenia || '').trim(), name = called(kind);
    return { id: String(w.id || kind + w.obowiazuje_od), name: name ? name[0].toUpperCase() + name.slice(1) : tr('Ostrzeżenie'), icon: (ICONS.find(x => x[0].test(plain(kind))) || [0, 'alert'])[1], level: Math.min(Math.max(+w.stopien || 1, 1), 3), from: at(w.obowiazuje_od), to: at(w.obowiazuje_do) };
  }).filter(w => w.from >= 0 && w.to >= 0);
  error = ''; read = Date.now();
}
async function lookup(text) { // miejscowość → powiat
  const r = await http({ url: 'https://geocoding-api.open-meteo.com/v1/search?count=30&language=pl&name=' + encodeURIComponent(text) });
  const out = [];
  for (const g of JSON.parse(r.body).results || []) {
    if (g.country_code !== 'PL') continue;
    const name = low(g.admin2).replace(/^powiat /, ''), c = COUNTIES.find(x => (low(x.name) === name || low(x.name) === low(g.name) && x.city) && low(g.admin1).includes(x.region));
    if (c && !out.some(x => x.value === title(c))) out.push({ value: title(c), label: g.name, note: title(c) });
  }
  return out;
}
module.exports = {
  async suggest(field, text) {
    const q = plain(text).replace(/^powiat /, '');
    if (q.length < 2) return null;
    const own = COUNTIES.filter(c => plain(title(c)).replace(/^powiat /, '').startsWith(q)).slice(0, 6).map(c => ({ value: title(c) }));
    let far = []; try { far = await lookup(text.trim()); } catch (e) { /* zostają same powiaty */ }
    return own.concat(far.filter(x => !own.some(y => y.value === x.value))).slice(0, 12);
  },
  async start() {
    publish();
    if (!here) return status(settings.county ? tr('Wybierz powiat z listy podpowiedzi') : tr('Wybierz swój powiat'), 'stop');
    status(tr('Sprawdzam ostrzeżenia'), 'busy');
    setInterval(publish, 30000);
    for (;;) {
      try { await load(); tell(); } catch (e) { error = String(e.message || e); if (!read) status(error, false); }
      publish();
      await sleep(error ? 120000 : 600000);
    }
  }
};
