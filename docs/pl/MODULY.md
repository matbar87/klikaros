# Jak napisać moduł

*[English version](../MODULES.md)*

Moduł to katalog z plikami `module.json` (opis i uprawnienia), `module.js` (kod) i, jeśli chcesz, `en.json` (angielskie teksty). Nie trzeba niczego kompilować.
Działa w osobnym środowisku JavaScript: bez Node.js, `require`, `fetch`, plików i dostępu do innych modułów.

Najprościej zacząć od gotowego: [`weather`](../../modules/weather) korzysta z internetu, [`sinclair`](../../modules/sinclair)
z sieci domowej, a [`homeassistant`](../../modules/homeassistant) to krótki przykład z ustawieniami i odpytywaniem.

## Przykład

`modules/licznik/module.json`

```json
{
  "id": "licznik",
  "name": "Licznik",
  "version": "1.0.0",
  "api": 1,
  "icon": "plug",
  "description": "Odczyt licznika prądu.",
  "needs": "Adresu IP licznika.",
  "permissions": { "lan": true },
  "settings": [{ "id": "ip", "type": "text", "label": "Adres IP" }]
}
```

`modules/licznik/module.js`

```js
async function refresh() {
  if (!settings.ip) return status('Wpisz adres licznika', false);
  try {
    const r = await http({ url: `http://${settings.ip}/stan` });
    const { moc } = JSON.parse(r.body);
    entities.set([{ id: 'moc', name: 'Pobór mocy', kind: 'value', icon: 'plug', state: 'info', big: moc + ' W', status: moc + ' W' }]);
    status('Połączono');
  } catch (e) { status(e.message, false); }
}

module.exports = {
  async start() { for (;;) { await refresh(); await sleep(5000); } },
  async action(id, what, value) {},
  async level(id, level, value) {}
};
```

## module.json

| Pole | Znaczenie |
|---|---|
| `id` | małe litery, cyfry i myślniki, 2–31 znaków, zaczyna się literą |
| `version` | `1.2.3`; sklep proponuje aktualizację, gdy numer wzrośnie |
| `api` | `1`; `2`, gdy moduł używa rzeczy oznaczonych niżej jako *api 2*, i podobnie `3`–`15`. Starszy system poprosi wtedy o aktualizację |
| `description`, `about`, `needs` | krótki opis, dłuższy opis, czego potrzebuje użytkownik |
| `permissions.http` | serwery w internecie, tylko HTTPS: `["api.example.com", "*.example.com"]` |
| `permissions.lan` | `true`, gdy moduł łączy się z urządzeniami w domu |
| `permissions.own` | *api 2*: `true`, gdy moduł łączy się z adresami, które użytkownik sam wpisał w ustawieniach (HTTP i HTTPS) |
| `permissions.players` | *api 2*: `true`, gdy włącza coś na głośnikach i ekranach z innych modułów |
| `permissions.ble` | `true`, gdy odbiera ogłoszenia czujników Bluetooth |
| `settings` | pola formularza: `id`, `type`, `label`, `help`, `default`, `options` (`[{value, label}]`); `more: true` chowa rzadziej potrzebne pole pod „Dodatkowe ustawienia” |
| `setup` | czynności z przyciskiem: `id`, `label`, `help`, `fields`; *api 3*: `more: true` chowa rzadziej potrzebną czynność pod „Inne czynności”; `button` to napis na przycisku, `link` (`{label, url}`) otwiera potrzebną stronę, a `copy` (`{label, text}`) kopiuje tekst. `list: true` zamiast pól pokazuje pozycje z `suggest('id kroku')` i przycisk przy każdej, poza tymi z `fixed: true`. Pól `button`, `link`, `copy` i `more` starszy system nie pokaże, ale moduł w nim zadziała |

Typy pól: `text`, `password`, `select`, `checkbox`, `list` (kilka wierszy; w kodzie to jeden tekst z podziałem na linie), a od *api 14* `speaker` (głośnik z poleceniem `chime`; pusty tekst, gdy żaden).
*Api 6*: `list` z `columns` (`[{label, hint}]`) pokazuje osobne pole na każdą część wiersza, a w kodzie wiersz ma postać `pierwsza | druga | trzecia` (inny znak ustawia `sep`).
Hasła nie wracają do przeglądarki. Zmiana ustawień uruchamia moduł od nowa.

## Dwa języki

*Api 9.* Teksty w `module.json` i w kodzie pisz po polsku, a w `en.json` podaj ich angielskie wersje: `{ "Połączono": "Connected" }`. Teksty z `module.json`
tłumaczą się same. W kodzie użyj `tr('Połączono')` albo ``tr`Lampy: ${n} z ${m}` `` z kluczem `"Lampy: {1} z {2}"`. Tekst bez tłumaczenia zostaje
bez zmian, więc moduł może też być tylko po angielsku. Zmiana języka uruchamia moduł od nowa. Nie tłumacz niczego, co trafia do `store` lub `id`.

| Funkcja | Opis |
|---|---|
| `lang` | `'en'` albo `'pl'` |
| `num(21.5)` | liczba ze znakiem dziesiętnym języka: `21.5` albo `21,5` |
| `dayMonth(5, 1)` | krótka data: `5 Jan` albo `5.01` |

## Co moduł eksportuje

| Funkcja | Kiedy działa |
|---|---|
| `start()` | po uruchomieniu; może pracować bez końca, byle z `await sleep(…)` |
| `action(id, action, value)` | użytkownik wydał polecenie; wyjątek pokaże na klawiszu „Błąd” |
| `level(id, level, value)` | pokrętło lub suwak ustawia poziom; wysyłana jest zawsze ostatnia wartość |
| `play(id, media)` | *api 2*: inny moduł chce odtworzyć `media.url` (`type`, `title`) na głośniku, który ma `plays: true` |
| `suggest(field, text, form)` | użytkownik pisze w polu z `suggest: true`; zwróć listę `{ value, label, note, row }` albo `null`, gdy tekst jest za krótki. `field` to `id` pola, a w liście z `columns` `id.numer`, wtedy `form.row` to cały wiersz, a `row` w podpowiedzi wypełnia go w całości |
| `setup(step, input)` | użytkownik nacisnął przycisk z `setup`; *api 13*: `input['@ip']` to adres telefonu lub komputera, na którym to zrobił; zwróć `{ message: '…' }` albo `{ message, open: 'https://…' }`; *api 3*: `{ message, qr: 'tekst', then: 'krok' }` pokazuje kod QR i co 2,5 s woła `setup('krok')`, dopóki ten zwraca `{ wait: true }`; `help` dopisuje pod kodem, gdzie go zeskanować. Telefon może w tym czasie zamknąć stronę panelu, więc na zgodę czekaj w samym module, a `setup('krok')` niech tylko zwraca stan |

Polecenie musi skończyć się w 10 sekund. Moduł, który zajmie procesor na dłużej niż 30 sekund, zostanie zatrzymany
i uruchomiony ponownie.

## Urządzenia

`entities.set([...])` zastępuje całą listę urządzeń modułu.

| Pole | Znaczenie |
|---|---|
| `id`, `name` | stały identyfikator i nazwa |
| `kind` | `light`, `switch`, `speaker`, `screen`, `player`, `value`, `button`, a w *api 4* także `cover`: klawisz wypełnia okładka z `card`; „Zgaś wszystkie lampy” wysyła `off` do `light`. *Api 10*: `number` to liczba do ustawienia (poziom `set`), a `choice` wybór z listy (polecenia `next` i `=<wartość>`) |
| `state` | `on`, `off`, `info` (sama informacja), `offline` |
| `status` | stan słowami, dla konfiguratora |
| `icon`, `big`, `label` | ikona, duża liczba zamiast ikony, napis inny niż nazwa |
| `color` | *api 2*: tło klawisza, np. `'#c62828'`, gdy kolor coś znaczy; działa w stanach `on` i `info`, kolor napisu dobierze się sam |
| `plays`, `media` | *api 2*: `true`, gdy głośnik odtworzy adres z innego modułu; `media` to adres, który teraz gra na takie zlecenie |
| `detail`, `link` | drobny opis i sposób połączenia, np. `Lokalnie` |
| `actions` | `[{ id: 'toggle', label: 'Przełącz' }]`; `on: true` przy poleceniu, które włącza funkcję, np. tryb cichy, oznacza, że teraz działa |
| `levels` | `[{ id: 'volume', label: 'Głośność', value: 32 }]`; inny zakres: `min`, `max`, `unit`, np. `16`, `30`, `'°'`. Miejsce w utworze ma `id: 'position'`, `unit: 'time'`, `value` i `max` w sekundach (`max: 0`, gdy nie da się przewijać) oraz `at`: chwilę odczytu w ms, jeśli utwór gra. *Api 3*: `step` to stała zmiana na jeden ząbek; taki poziom ustawia się tylko pokrętłem, bo może zmieniać znaczenie |
| `card` | *api 4*: co teraz gra: `{ name, detail, art }`, czyli tytuł, wykonawca i adres okładki. Obrazek pobiera panel, więc jego adres musi być objęty zgodą `http` |
| `art` | *api 13*: adres obrazka, który zastępuje ikonę na klawiszu, np. okładki playlisty. Pobiera go panel dopiero wtedy, gdy klawisz jest widoczny, a jego adres musi być w uprawnieniach. Starsze systemy to pole pomijają i pokazują `icon` |
| `dial` | *api 5*: ustawiony czas minutnika w sekundach. Polecenie `step` otwiera wtedy na panelu ustawianie minut i sekund pokrętłem, a wybrany czas przychodzi jako `action(id, 'start', '150')`. Gdy `state` to `on`, `step` trafia do modułu |
| `of`, `part` | *api 10*: odczyt albo ustawienie innego urządzenia modułu: `of` to jego `id`, `part` to krótka nazwa, np. `Pobór mocy`. `name` podaj nadal w całości. Takie pozycje konfigurator zwija pod urządzeniem |
| `skip` | *api 11*: `true`, gdy ekran sterowania ma tej pozycji nie pokazywać, bo to samo mówi już inna. Starsze systemy to pole pomijają |
| `wrap` | *api 12*: `true`, gdy najważniejszy jest długi `label`, np. nazwa wydarzenia. Klawisz pokazuje go wtedy w kilku wierszach, a `big` małym napisem pod nim. Starsze systemy to pole pomijają |
| `when` | *api 13*: zdarzenia, na które użytkownik może ustawić regułę: `[{ id: 'done', label: 'Skończy program', on: true }]`. `on` mówi, że zdarzenie właśnie trwa; reguła rusza, gdy zmieni się z `false` na `true`, i nie rusza od stanu zastanego po starcie modułu. Gdy następne zdarzenie może przyjść, zanim poprzednie minie, np. wywóz dzień po dniu, podaj też `key`: reguła rusza, gdy się zmieni. Bez `when` reguły i tak znają włączenie, wyłączenie, liczbę i napis z klawisza oraz utratę łączności |
| `checks` | *api 13*: pozycje listy do odhaczania, `[{ id, name, done }]`, dla `kind: 'checklist'`. Konfigurator pokazuje je pod „Otwórz listę” i wysyła polecenie `check` z `id` pozycji jako wartością. Gdy w `actions` jest `clear`, jest tam też pole, które wysyła `add` z wpisanym tekstem, przycisk usuwania odhaczonych i wysyłanie listy. Pozycje na klawiszach to urządzenia `kind: 'check'` z `of` listy |
| `view` | *api 15*: gotowy widok na cały panel, opisany niżej. Starsze systemy to pole pomijają |
| `lists` | *api 4*: listy do przeglądania pokrętłem: `[{ id: 'albums', label: 'Wybór albumu', at: 3, items: [{ id, name, detail, art }] }]`. `at` to numer bieżącej pozycji (`-1`, gdy żadna), najwyżej 100 pozycji. Wybór wywołuje `action(id, 'pick:albums', <id pozycji>)`. *api 9*: `empty` to napis, gdy lista jest pusta |

Pierwsze polecenie z `actions` trafia na klawisz jako domyślne. Co gra, niech ma polecenia `toggle`, `next`, `prev` i `mute` oraz poziomy `volume` i `position`. Z nich konfigurator układa gotowe zestawy dla pokręteł. *Api 4*: polecenie `@cover` pokazuje dużą okładkę z `card` i nie trafia do modułu.

**Polecenia dla klawiszy.** Każdy poziom i każda lista dostają też polecenia, które robią to samo co obrót pokrętła: `@up:<poziom>`, `@down:<poziom>`, `@next:<lista>` i `@prev:<lista>`. Moduł nie musi ich obsługiwać: przychodzą do niego jako `level` i `pick:<lista>`. Nie ma ich, gdy moduł ma własne `volup`, `warmer` albo `next`.

**Sygnał dla reguł** (*api 13*). Głośnik z poleceniem `chime` pojawia się w regułach na liście „Zagraj sygnał”. Po sygnale powinien wrócić do tego, co grał.

**Gotowy widok** (*api 15*). `view: { name, idle, pages: [{ name, auto, back, keys }] }` to strony, które użytkownik doda przyciskiem „Dodaj gotowe widoki”. `idle: true` znaczy, że nie ma nic do pokazania, więc widok wypada ze zmieniania co jakiś czas. Kolejne strony to podstrony; `auto: true` pokazuje także daną podstronę przy zmianie.

- `back` to tło wspólne dla wszystkich klawiszy: `{ kind: 'sky', sky: 'rain', hour: 2 }` (niebo; `hour`: 0 noc, 1 świt lub zmierzch, 2 dzień; `plain: true` bez dużego obrazu pogody na pierwszym klawiszu), `{ kind: 'tint', color: '#2e7d32' }` (spokojna barwa) albo `{ kind: 'water', color, fill: 0.4 }` (poziom od 0 do 1).
- `keys` to do sześciu pól, po kolei od lewej w rzędach po trzy. Pole ma dowolne z: `top` (mały napis u góry), `icon`, `big` (największa treść), `text` (dłuższy tekst), `low` (mały napis na dole), `color`, `ring` i `bar` (postęp od 0 do 1), `art` (adres obrazka), `night`.
- `press: true` z `do` i ewentualnym `value` robi z pola przycisk tego urządzenia; `entity` wskazuje inne urządzenie modułu, a `on: true` wyróżnia włączony. Pole bez `press` tylko informuje.

Głośniki, odtwarzacze, ekrany i klimatyzacja mają widok od systemu. Lewe pokrętło zmienia na widoku pierwszy poziom z `levels`, a prawe drugi albo utwory.

**Ekran sterowania** (przytrzymanie klawisza) powstaje sam z `levels`, `lists` i `actions`. Pierwszy poziom trafia na duże pokrętło, drugi na lewe, trzeci na prawe. Polecenia o znanych nazwach dostają ikonę i krótki napis: `toggle power open stop close start pause dock fan find mode:next prev next mute like motion led quiet turbo eco sleep swing light`. Pozostałe widać pod ich `label`, a gdy zawiera dwukropek, pod tym, co jest po nim. „Wyłącz za” pojawia się przy włączonych urządzeniach, które mają `toggle` lub `power` oraz `off`, `pause` albo `stop`.

*Od systemu 2.3.0* ekran sterowania pokazuje też pozycje, które mają `of` tego urządzenia, więc dostaje go każde urządzenie z takimi pozycjami, także `value`. Przytrzymanie odczytu albo przycisku (`value`, `button`) otwiera ekran całego urządzenia. Najpierw stoją czynne przyciski (`button` ze stanem `on` lub `info`), potem ustawienia, a na końcu odczyty, w kolejności z `entities.set`. `number` trafia na wolne pokrętło, a gdy takiego nie ma, otwiera własny ekran. `choice` z najwyżej trzema możliwościami przełącza się po kolei, a z większą liczbą otwiera listę; jej pozycje to polecenia `=<wartość>`, a wybraną oznacza `on`. Naciśnięcie odczytu pokazuje cały jego `status`. Pozycji ze stanem `offline` nie widać.

Ikony: `timer calendar thermometer ac vacuum camera lamp plug coffee strip play pause volume mute cast film tv image kettle fan
heater gate power note playlist cloud rain storm fog sun moon snow wind drop next prev home speaker skip back download wifi stop
heart scene clock key puzzle check alert`, a w *api 2* także `trash bus computer shield radio leaf send`, w *api 4* `washer`.

*Api 7*, ikony pogody: `sun-cloud moon-cloud clouds drizzle downpour showers sleet snowfall`.

*Api 13*: `pill tooth paw cart bell people user globe coins gift list bolt`.

## Funkcje

| Funkcja | Opis |
|---|---|
| `settings` | wartości z formularza |
| `status(text, ok = true)` | stan modułu w konfiguratorze; `'busy'` zamiast `true` mówi, że moduł jeszcze się łączy, a `'stop'` (*api 8*) zamiast `false`, że bez użytkownika nic się nie zmieni, np. po odrzuconym haśle. Ustawiony moduł, który przez kilka minut ma `false` i żadnego działającego urządzenia, jest uruchamiany ponownie, a po `'stop'` nie |
| `log(…)` | wpis w dzienniku; nie zapisuj tu kluczy ani haseł |
| `store.get(k)`, `store.set(k, v)` | trwały zapis; trafia na kartę SD, więc nie rób tego co chwilę |
| `sleep(ms)`, `setTimeout`, `setInterval`, `clearTimeout`, `clearInterval` | czas |
| `http({ url, method, headers, body, timeout, only })` | obietnica `{ status, headers, cookies, body }`; odpowiedź do 12 MB. *api 9*: `only` to drzewo potrzebnych pól JSON, np. `{ items: { name: 1, images: 1 } }`; listy przechodzą w całości, a reszta odpada, zanim trafi do modułu. *Api 10*: `'*'` w drzewie pasuje do każdej nazwy, której w nim nie ma. Używaj przy dużych odpowiedziach: odczytanie 1 MB w JavaScripcie zajmuje Zero W kilka sekund |
| `net.tcp({ host, port, tls, timeout })` | obietnica połączenia: `write(dane)`, `close()`, `localIP`, `onData = b => …`, `onClose = () => …` |
| `net.udp(port, (dane, ip, port) => …)` | gniazdo z `send(dane, ip, port)` i `close()`; port `0` wybiera system |
| `net.alive(ip)` | *api 2*: obietnica `{ state, mac }`; `up` odpowiada, `silent` jest w sieci, ale zapora milczy, `down` nie ma go |
| `net.addresses()` | *api 8*: adresy IPv4 panelu w domowej sieci |
| `net.devices()` | *api 13*: urządzenia, które panel widzi teraz w sieci: `[{ ip, mac }]` |
| `net.gateway()` | *api 13*: adres routera albo pusty tekst |
| `net.scan(port)` | *api 2*: obietnica adresów w domowej sieci, które przyjmują połączenia na tym porcie; trwa kilka sekund, więc używaj go w `setup` |
| `ws({ host, port, path, tls, timeout })` | *api 2*: obietnica połączenia WebSocket: `send(tekst)`, `close()`, `onMessage`, `onClose`; *api 13*: `headers` dodaje nagłówki |
| `players.list()` | *api 2*: głośniki i ekrany `{ id, name, state, media }` |
| `players.play(id, { url, type, title })`, `players.action(id, polecenie)` | *api 2*: odtwarza adres albo wydaje polecenie, np. `stop` |
| `net.mdns('_usluga._tcp', s => …)` | wykrywanie: `s.name`, `s.ip`, `s.port`, `s.txt`; zwraca funkcję, która kończy szukanie |
| `ble.listen(0xFE95, (mac, dane, rssi) => …)` | dane usługi z ogłoszeń Bluetooth; zwraca funkcję, która kończy odbiór |
| `ble.eager(10)` | od systemu 2.1.1: przez 10 minut (najwyżej 30) słucha uważniej, gdy czujnik milczy. W starszym systemie tej funkcji nie ma |
| `alert({ icon, big, text })` | miga na całym panelu do naciśnięcia czegokolwiek, najwyżej minutę; *api 14*: `full: true` zostawia `big` w dolnym rzędzie na całą szerokość także wtedy, gdy `text` jest długi, `sound` to głośnik z pola `speaker`, który zagra sygnał, `again` powtarza go co tyle minut, aż ktoś zareaguje, a `night: true` pozwala mu grać także w nocy; `alert({ stop: true, text })` kończy powtarzanie; *api 15*: `key` odróżnia komunikaty o tej samej treści, podaj go wtedy także przy `stop` |
| `time.parts(ms, strefa)`, `time.from(rok, miesiąc, dzień, godz, min, s, strefa)` | data w strefie, np. `Europe/Warsaw`; pusty tekst to strefa użytkownika; `weekday` 0 to niedziela |
| `time.mono()` | milisekundy, na które nie wpływa przestawienie zegara; po restarcie panelu liczą od nowa, a `time.boot` się zmienia |
| `boards.set(id, nazwa, { title, note, items })`, `boards.list()`, `boards.url(id, ip)` | plansza na telewizor; `items`: `{ icon, big, label }` |
| `boards.chime(ip)` | *api 13*: adres krótkiego sygnału WAV dla urządzenia o tym adresie |
| `bytes.*` | `from`, `text`, `hex`, `fromHex`, `b64`, `fromB64`, `concat`, `u32`, `readU32`, `equal` |
| `xml.*` | `tag(s, nazwa)`, `attr(s, nazwa)`, `encode`, `decode` |
| `crypto.*` | `random`, `md5`, `sha1`, `sha256`, `hmac`, `rc4`, `ecbEncrypt/Decrypt`, `cbcEncrypt/Decrypt`, `gcmEncrypt/Decrypt`, `ccmDecrypt` (AES) |

Dane binarne to `Uint8Array`. Adresy w sieci domowej podaje się jako IP, nie nazwy.

## Sprawdzenie i publikacja

```
go run ./cmd/ajazz -port 8080      # konfigurator na komputerze, bez panelu
go test ./internal/modules
```

Moduł z katalogu `modules/` trafia do sklepu po scaleniu z gałęzią `main`. Żeby był też w samym systemie, dopisz go do
`modules/embed.go`. Przed instalacją użytkownik widzi listę uprawnień, więc proś tylko o potrzebne.
