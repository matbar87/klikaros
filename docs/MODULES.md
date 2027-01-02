# How to write a module

*[Polska wersja](pl/MODULY.md)*

A module is a directory with `module.json` (description and permissions), `module.js` (code) and, if it speaks two languages, `en.json`. Nothing has to be compiled.
It runs in its own JavaScript environment, without Node.js, `require`, `fetch`, files or access to other modules.

The easiest way is to start from an existing one: [`weather`](../modules/weather) uses the internet, [`sinclair`](../modules/sinclair)
uses the home network, and [`homeassistant`](../modules/homeassistant) is a short example with settings and polling.

## Example

`modules/meter/module.json`

```json
{
  "id": "meter",
  "name": "Meter",
  "version": "1.0.0",
  "api": 1,
  "icon": "plug",
  "description": "Electricity meter reading.",
  "needs": "The meter's IP address.",
  "permissions": { "lan": true },
  "settings": [{ "id": "ip", "type": "text", "label": "IP address" }]
}
```

`modules/meter/module.js`

```js
async function refresh() {
  if (!settings.ip) return status('Enter the meter address', false);
  try {
    const r = await http({ url: `http://${settings.ip}/state` });
    const { power } = JSON.parse(r.body);
    entities.set([{ id: 'power', name: 'Power use', kind: 'value', icon: 'plug', state: 'info', big: power + ' W', status: power + ' W' }]);
    status('Connected');
  } catch (e) { status(e.message, false); }
}

module.exports = {
  async start() { for (;;) { await refresh(); await sleep(5000); } },
  async action(id, what, value) {},
  async level(id, level, value) {}
};
```

## module.json

| Field | Meaning |
|---|---|
| `id` | lowercase letters, digits and hyphens, 2–31 characters, starting with a letter |
| `version` | `1.2.3`; the store offers an update when the number grows |
| `api` | `1`; `2` if the module uses anything marked below as *api 2*, and likewise `3`–`15`. An older system then asks for an update |
| `description`, `about`, `needs` | short description, longer description, what the user needs |
| `permissions.http` | servers on the internet, HTTPS only: `["api.example.com", "*.example.com"]` |
| `permissions.lan` | `true` if the module connects to devices at home |
| `permissions.own` | *api 2*: `true` if the module connects to addresses the user entered in its settings (HTTP and HTTPS) |
| `permissions.players` | *api 2*: `true` if it plays something on speakers and screens from other modules |
| `permissions.ble` | `true` if it receives advertisements from Bluetooth sensors |
| `settings` | form fields: `id`, `type`, `label`, `help`, `default`, `options` (`[{value, label}]`); `more: true` hides a less used field under "Additional settings" |
| `setup` | actions with a button: `id`, `label`, `help`, `fields`; *api 3*: `more: true` hides a less used action under "Other actions"; `button` is the text on the button, `link` (`{label, url}`) opens a page that is needed, and `copy` (`{label, text}`) copies a text. `list: true` shows, in place of fields, the items from `suggest('step id')` with a button next to each one except those with `fixed: true`. An older system won't show `button`, `link`, `copy` and `more`, but the module will work on it |

Field types: `text`, `password`, `select`, `checkbox`, `list` (several rows; in the code it is one text split into lines) and, from *api 14*, `speaker` (a speaker with a `chime` action; an empty string if none).
*Api 6*: a `list` with `columns` (`[{label, hint}]`) shows a separate field for each part of a row, and in the code the row looks like `first | second | third` (`sep` sets a different character).
Passwords never go back to the browser. Changing settings restarts the module.

## Two languages

*Api 9.* The system speaks English and Polish. The texts in `module.json` and in the code are the keys, and `en.json` gives their English versions:
`{ "Połączono": "Connected" }`. Texts from `module.json` are translated automatically. In the code use `tr('Połączono')` or ``tr`Lampy: ${n} z ${m}` ``
with the key `"Lampy: {1} z {2}"`. A text without a translation stays as it is, so a module may also be written only in English, without `en.json`.
Changing the language restarts the module. Do not translate anything that goes into `store` or `id`.

| Function | Description |
|---|---|
| `lang` | `'en'` or `'pl'` |
| `num(21.5)` | a number with the language's decimal mark: `21.5` or `21,5` |
| `dayMonth(5, 1)` | a short date: `5 Jan` or `5.01` |

## What a module exports

| Function | When it is called |
|---|---|
| `start()` | after launch; it may run forever, as long as it uses `await sleep(…)` |
| `action(id, action, value)` | the user gave a command; an exception shows "Error" on the key |
| `level(id, level, value)` | a knob or slider sets a level; only the latest value is sent |
| `play(id, media)` | *api 2*: another module wants to play `media.url` (`type`, `title`) on a speaker that has `plays: true` |
| `suggest(field, text, form)` | the user is typing in a field with `suggest: true`; return a list of `{ value, label, note, row }`, or `null` if the text is too short. `field` is the field's `id`, and in a list with `columns` it is `id.number`; then `form.row` is the whole row, and `row` in a suggestion fills all of it |
| `setup(step, input)` | the user pressed a button from `setup`; *api 13*: `input['@ip']` is the address of the phone or computer they used; return `{ message: '…' }` or `{ message, open: 'https://…' }`; *api 3*: `{ message, qr: 'text', then: 'step' }` shows a QR code and calls `setup('step')` every 2.5 s as long as it returns `{ wait: true }`; `help` adds a note under the code saying where to scan it. The phone may close the panel's page in the meantime, so wait for the confirmation in the module itself and let `setup('step')` only return the state |

A command has to finish within 10 seconds. A module that keeps the processor busy for more than 30 seconds is stopped
and started again.

## Devices

`entities.set([...])` replaces the module's whole device list.

| Field | Meaning |
|---|---|
| `id`, `name` | a fixed identifier and a name |
| `kind` | `light`, `switch`, `speaker`, `screen`, `player`, `value`, `button`, and in *api 4* also `cover`: the key is filled by the cover from `card`; "Turn all lights off" sends `off` to every `light`. *Api 10*: `number` is a number to set (the level `set`), and `choice` is a pick from a list (the commands `next` and `=<value>`) |
| `state` | `on`, `off`, `info` (information only), `offline` |
| `status` | the state in words, for the configurator |
| `icon`, `big`, `label` | an icon, a large number in place of the icon, a text other than the name |
| `color` | *api 2*: key background, e.g. `'#c62828'`, when the colour means something; works in the `on` and `info` states, and the text colour is chosen automatically |
| `plays`, `media` | *api 2*: `true` if the speaker can play an address from another module; `media` is the address now playing on such a request |
| `detail`, `link` | a small description and the kind of connection, e.g. `Local` |
| `actions` | `[{ id: 'toggle', label: 'Toggle' }]`; `on: true` on a command that enables a feature, e.g. quiet mode, means it is active now |
| `levels` | `[{ id: 'volume', label: 'Volume', value: 32 }]`; for another range: `min`, `max`, `unit`, e.g. `16`, `30`, `'°'`. The position in a track has `id: 'position'`, `unit: 'time'`, `value` and `max` in seconds (`max: 0` if seeking is impossible) and `at`: the time of reading in ms if the track is playing. *Api 3*: `step` is a fixed change per click; such a level can be set only with a knob, because it may change its meaning |
| `card` | *api 4*: what is playing now: `{ name, detail, art }`, that is the title, the artist and the cover's address. The panel downloads the image, so its address must be covered by the `http` permission |
| `art` | *api 13*: the address of a picture that replaces the icon on the key, e.g. a playlist cover. The panel downloads it only when the key is visible, and its address must be covered by the permissions. Older systems ignore this field and show `icon` |
| `dial` | *api 5*: the set time of a timer in seconds. The `step` command then opens setting minutes and seconds with a knob on the panel, and the chosen time arrives as `action(id, 'start', '150')`. When `state` is `on`, `step` goes to the module |
| `of`, `part` | *api 10*: a reading or a setting of another device of the module: `of` is that device's `id`, `part` is a short name, e.g. `Power use`. Still give the full `name`. The configurator folds such items under the device |
| `skip` | *api 11*: `true` when the control screen should leave this item out, because another one already says the same. Older systems ignore this field |
| `wrap` | *api 12*: `true` when a long `label` matters most, e.g. the name of an event. The key then shows it in several lines, with `big` in small text below. Older systems ignore this field |
| `when` | *api 13*: events the user can build a rule on: `[{ id: 'done', label: 'Finishes the programme', on: true }]`. `on` says that the event is happening now; the rule runs when it changes from `false` to `true`, and not for a state found when the module starts. If the next event can come before the previous one is over, e.g. collections on consecutive days, also give a `key`: the rule runs when it changes. Without `when`, rules still know turning on and off, the number and text on the key, and a lost connection |
| `checks` | *api 13*: items of a checklist, `[{ id, name, done }]`, for `kind: 'checklist'`. The configurator shows them under "Open list" and sends the `check` action with the item's `id` as the value. When `actions` has `clear`, it also shows a field that sends `add` with the typed text, a button that removes the ticked items, and ways to send the list. Items on keys are devices with `kind: 'check'` and `of` set to the list |
| `view` | *api 15*: a ready-made view for the whole panel, described below. Older systems ignore this field |
| `lists` | *api 4*: lists to browse with a knob: `[{ id: 'albums', label: 'Pick an album', at: 3, items: [{ id, name, detail, art }] }]`. `at` is the number of the current item (`-1` if none), at most 100 items. Choosing one calls `action(id, 'pick:albums', <item id>)`. *api 9*: `empty` is what to show when the list has no items |

The first command in `actions` becomes the default one on a key. Anything that plays should have the commands `toggle`, `next`, `prev` and `mute` and the levels `volume` and `position`. The configurator builds ready-made knob sets from them. *Api 4*: the `@cover` command shows the large cover from `card` and does not reach the module.

**Commands for keys.** Every level and list also gets commands that do the same as turning a knob: `@up:<level>`, `@down:<level>`, `@next:<list>` and `@prev:<list>`. You do not have to handle them: they arrive as `level` and `pick:<list>`. They are left out when the module has its own `volup`, `warmer` or `next`.

**A chime for rules** (*api 13*). A speaker with a `chime` action appears in rules under "Play a chime". After the chime it should go back to what it was playing.

**A ready-made view** (*api 15*). `view: { name, idle, pages: [{ name, auto, back, keys }] }` describes pages the user adds with "Add ready-made views". `idle: true` means there is nothing to show, so the view is skipped when views change by themselves. Further pages are subpages; `auto: true` includes a subpage in that change too.

- `back` is a background shared by all keys: `{ kind: 'sky', sky: 'rain', hour: 2 }` (a sky; `hour`: 0 night, 1 dawn or dusk, 2 day; `plain: true` leaves out the large weather picture on the first key), `{ kind: 'tint', color: '#2e7d32' }` (a calm colour) or `{ kind: 'water', color, fill: 0.4 }` (a level from 0 to 1).
- `keys` holds up to six fields, from the left in rows of three. A field has any of: `top` (small text above), `icon`, `big` (the largest text), `text` (a longer text), `low` (small text below), `color`, `ring` and `bar` (progress from 0 to 1), `art` (a picture address), `night`.
- `press: true` with `do` and an optional `value` makes the field a button of this device; `entity` points to another device of the module and `on: true` highlights an active one. A field without `press` only informs.

Speakers, players, screens and air conditioners get a view from the system. On a view the left knob changes the first level from `levels`, and the right one the second level or the tracks.

**The control screen** (holding a key) is built automatically from `levels`, `lists` and `actions`. The first level goes to the large knob, the second to the left one, the third to the right one. Commands with known names get an icon and a short text: `toggle power open stop close start pause dock fan find mode:next prev next mute like motion led quiet turbo eco sleep swing light`. Others are shown under their `label`, and if it contains a colon, under what follows it. "Turn off in" appears for devices that are on and have `toggle` or `power`, and `off`, `pause` or `stop`.

*Since system 2.3.0* the control screen also shows the items whose `of` points at the device, so every device with such items gets one, `value` included. Holding a reading or a button (`value`, `button`) opens the screen of the whole device. Active buttons come first (`button` with the state `on` or `info`), then settings, then readings, in the order of `entities.set`. A `number` goes to a free knob, and when there is none it opens a screen of its own. A `choice` with up to three options switches to the next one, and with more it opens a list; its items are the `=<value>` commands, and `on` marks the chosen one. Pressing a reading shows its full `status`. Items with the state `offline` are not shown.

Icons: `timer calendar thermometer ac vacuum camera lamp plug coffee strip play pause volume mute cast film tv image kettle fan
heater gate power note playlist cloud rain storm fog sun moon snow wind drop next prev home speaker skip back download wifi stop
heart scene clock key puzzle check alert`, in *api 2* also `trash bus computer shield radio leaf send`, in *api 4* `washer`.

*Api 7*, weather icons: `sun-cloud moon-cloud clouds drizzle downpour showers sleet snowfall`.

*Api 13*: `pill tooth paw cart bell people user globe coins gift list bolt`.

## Functions

| Function | Description |
|---|---|
| `settings` | values from the form |
| `status(text, ok = true)` | the module's state in the configurator; `'busy'` in place of `true` says the module is still connecting, and `'stop'` (*api 8*) in place of `false` says nothing will change without the user, e.g. after a rejected password. A configured module that has `false` and no working device for a few minutes is restarted, but not after `'stop'` |
| `log(…)` | a log entry; never write keys or passwords here |
| `store.get(k)`, `store.set(k, v)` | permanent storage; it goes to the SD card, so don't use it all the time |
| `sleep(ms)`, `setTimeout`, `setInterval`, `clearTimeout`, `clearInterval` | time |
| `http({ url, method, headers, body, timeout, only })` | a promise of `{ status, headers, cookies, body }`; a response of up to 12 MB. *api 9*: `only` is a tree of the JSON fields you need, e.g. `{ items: { name: 1, images: 1 } }`; lists are passed through and everything else is dropped before it reaches the module. *Api 10*: `'*'` in the tree matches every name that is not in it. Use it for large answers: parsing 1 MB in JavaScript takes the Zero W several seconds |
| `net.tcp({ host, port, tls, timeout })` | a promise of a connection: `write(data)`, `close()`, `localIP`, `onData = b => …`, `onClose = () => …` |
| `net.udp(port, (data, ip, port) => …)` | a socket with `send(data, ip, port)` and `close()`; with port `0` the system chooses one |
| `net.alive(ip)` | *api 2*: a promise of `{ state, mac }`; `up` answers, `silent` is on the network but its firewall is silent, `down` is not there |
| `net.addresses()` | *api 8*: the panel's IPv4 addresses on the home network |
| `net.devices()` | *api 13*: devices the panel can see on the network now: `[{ ip, mac }]` |
| `net.gateway()` | *api 13*: the router's address or an empty string |
| `net.scan(port)` | *api 2*: a promise of home network addresses that accept connections on this port; it takes a few seconds, so use it in `setup` |
| `ws({ host, port, path, tls, timeout })` | *api 2*: a promise of a WebSocket connection: `send(text)`, `close()`, `onMessage`, `onClose`; *api 13*: `headers` adds headers |
| `players.list()` | *api 2*: speakers and screens `{ id, name, state, media }` |
| `players.play(id, { url, type, title })`, `players.action(id, command)` | *api 2*: plays an address or gives a command, e.g. `stop` |
| `net.mdns('_service._tcp', s => …)` | discovery: `s.name`, `s.ip`, `s.port`, `s.txt`; returns a function that ends the search |
| `ble.listen(0xFE95, (mac, data, rssi) => …)` | service data from Bluetooth advertisements; returns a function that ends listening |
| `ble.eager(10)` | since system 2.1.1: listens more closely for 10 minutes (30 at most) when a sensor is silent. Older systems do not have this function |
| `alert({ icon, big, text })` | flashes on the whole panel until something is pressed, for a minute at most; *api 14*: `full: true` keeps `big` across the whole bottom row even when `text` is long, `sound` is a speaker from a `speaker` field that plays a chime, `again` repeats it every so many minutes until someone reacts, and `night: true` lets it play at night too; `alert({ stop: true, text })` ends the repeating; *api 15*: `key` tells apart messages with the same text, so pass it with `stop` too |
| `time.parts(ms, zone)`, `time.from(year, month, day, hour, min, s, zone)` | a date in a time zone, e.g. `Europe/Warsaw`; an empty text is the user's zone; `weekday` 0 is Sunday |
| `time.mono()` | milliseconds that are not affected by setting the clock; they start again when the panel restarts, and `time.boot` changes then |
| `boards.set(id, name, { title, note, items })`, `boards.list()`, `boards.url(id, ip)` | a board for the TV; `items`: `{ icon, big, label }` |
| `boards.chime(ip)` | *api 13*: the address of a short WAV chime for the device with that IP |
| `bytes.*` | `from`, `text`, `hex`, `fromHex`, `b64`, `fromB64`, `concat`, `u32`, `readU32`, `equal` |
| `xml.*` | `tag(s, name)`, `attr(s, name)`, `encode`, `decode` |
| `crypto.*` | `random`, `md5`, `sha1`, `sha256`, `hmac`, `rc4`, `ecbEncrypt/Decrypt`, `cbcEncrypt/Decrypt`, `gcmEncrypt/Decrypt`, `ccmDecrypt` (AES) |

Binary data is a `Uint8Array`. Addresses on the home network are given as IP numbers, not names.

## Testing and publishing

```
go run ./cmd/ajazz -port 8080      # the configurator on a computer, without a panel
go test ./internal/modules
```

A module from the `modules/` directory reaches the store after it is merged into the `main` branch. To have it in the system itself as well, add it to
`modules/embed.go`. Before installing, the user sees the list of permissions, so ask only for the ones you need.
