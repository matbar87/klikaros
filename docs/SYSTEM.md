# How the system works

*[Polska wersja](pl/SYSTEM.md)*

## SD card

| Partition | Contents | Written |
|---|---|---|
| 1, FAT, 256 MB | Raspberry Pi boot files, `config.txt`, two copies of the system: `a/` and `b/` | only during an update |
| 2, ext4, 64 MB | settings, modules from the store, custom icons, Wi-Fi password | when settings change |

Each copy is two kernels (one for the Zero W and Pi 1, the other for the Zero 2 W, Pi 2 and Pi 3), hardware descriptions of each board and one `initramfs` file that unpacks into RAM. It contains BusyBox,
`wpa_supplicant`, drivers, firmware for the Wi-Fi and Bluetooth chips, and the `ajazz` program. After boot the card is used only
for saving settings. The log stays in memory and is lost when the power goes off.

Settings are written to a new file, which only then replaces the old one. The previous version is kept next to it.

## Updating

1. The configurator asks GitHub for the latest release and checks the signature of `system.json` (Ed25519).
2. The package goes into the `nowa` directory, which replaces the unused copy only after it has been checked, so a power cut breaks nothing. The program compares its SHA-256 sum and then reads the written files back from the card.
3. A restart with the command `0 tryboot` reads `tryboot.txt` once, which points to the new copy.
4. The new version confirms itself when the configurator, the panel and the network have worked for 15 seconds, as long as they worked before the update.
5. If that doesn't happen within 4 minutes, a normal restart brings the previous copy back. The same happens after a kernel panic,
   a freeze (watched by the hardware watchdog) and when the program keeps crashing (after 6 minutes `/etc/rcS` restarts the board).

## Program

```
screens ◄─USB, SPI─► internal/panel, internal/lcd ◄─► internal/core ◄─► internal/modules ◄─► JavaScript modules ◄─► devices
                                                           ▲
                             internal/web: configurator and live preview; internal/home: other panels
```

| Directory | Purpose |
|---|---|
| `internal/panel` | the USB protocol of Ajazz panels |
| `internal/lcd` | Waveshare touch screens on the GPIO header |
| `internal/screens` | detecting and turning on the screens connected to this Raspberry Pi |
| `internal/home` | other panels at home: names, joining, shared devices and updating |
| `internal/core` | pages, states, buttons, knobs, scenes, turning screens off |
| `internal/render` | drawing keys, themes, custom icons, TV boards |
| `internal/modules` | running modules in an isolated JavaScript environment |
| `internal/lang` | English texts of the system; the key is the Polish text from the code |
| `internal/web` | configurator, sign-in, settings backups |
| `internal/netcfg` | Wi-Fi, the panel's own `KlikarOS-Setup` network, USB network adapter, clock |
| `internal/update` | signed releases, the store and the two copies of the system |
| `internal/ble`, `internal/mdns` | receiving Bluetooth sensors, discovering devices and the `klikaros.local` address |
| `modules` | module code |
| `os` | building the card image |
| `test` | fake devices and trials of the finished image in an emulator |

Comments in the code are in Polish.

## Panel

| | Revision 1 (`0300:1001`–`1003`) | Revision 2 (`0300:3002`, `3003`) |
|---|---|---|
| Image | 60 × 60, no rotation | 64 × 64, rotated 90° |
| Reports key releases | no | yes |

The manufacturer does not document the protocol. The details come from the projects
[opendeck-akp03](https://github.com/4ndv/opendeck-akp03), [mirajazz](https://github.com/4ndv/mirajazz)
and [ajazz-akp03e](https://github.com/tomekceszke/ajazz-akp03e). The last one gives a 60 × 60 image and 270° rotation for revision 2.
If the images are rotated or shifted, change the drawing method and rotation, or calibrate the keys in the configurator: *System → Panel*.

The logo that the panel shows before the system starts is saved with the `LOG` command: the length in 4 bytes, the byte `01`, then a 320 × 240 JPEG
rotated 90° clockwise. The panel should answer with a report with code 0, and only then may `STP` be sent. Without an answer it gets no more
images until it is unplugged, because `STP` would leave a black logo. The method comes from a description of a related panel, `5548:1001`, and from
the ajazz-sdk library, and has not been tested on an AKP03E yet. The ready pictures are in `internal/panel/logo/`; the Ajazz logo
is redrawn from a photo of the factory one. A larger picture is cropped, and the file has at most 20 kB.

A screen on GPIO has no logo of its own, so for 3 seconds after the start the system draws it (`internal/screens`): `logo.png` from the program or
your `logo.png` from the data. The latter is also included in the settings backup.

The AKP153 and AKP153E (`0300:1010`, `0300:3010`) use the same protocol, but count keys in columns from the right, and the images are larger:
85 × 85 in the older revision, 95 × 95 in the newer one (82 × 82 on the small screens at the side). The data comes from the projects mirajazz
and [opendeck-akp153](https://github.com/4ndv/opendeck-akp153) and has not been tested on a real panel.

## GPIO screens

Waveshare screens cannot identify themselves, so the user chooses the model. The models (pins, start sequence, SPI speed, touch points)
are described in `internal/lcd/models.go`. The picture goes through `/dev/spidev0.0` and touch (XPT2046) through `/dev/spidev0.1`. The drivers
load only when a screen has been added. `os/spi.py` turns SPI on in the hardware description, so `config.txt` on the card does not change.
The backlight of these screens cannot be controlled, so brightness darkens the picture itself.

A screen that is not on the list has a description uploaded from a file, see [Your own GPIO screen](SCREENS.md). `internal/config/display.go` checks
its pins and commands, and `internal/lcd/overlay.go` turns `.dtbo` overlays of the fbtft driver into it. The description is kept in the screen's settings (`own`), so backups include it.
When the user changes the model of a screen that worked, the previous one waits in the `was` field and returns after 2 minutes without confirmation or after a restart.

## Several panels

Every screen has its own engine (`core.Engine`) and they all share the devices. A joined panel does not run modules: it keeps an HTTP connection
to the main one, receives devices and notifications through it and sends commands back. Panels announce themselves with mDNS as `_klikaros._tcp`.

Joining needs the configurator password of the main panel or the code from its screen. The joined panel then gets its own key, and the main one keeps only a hash of it.
Keys to accounts and devices stay on the main panel. Traffic between panels is not encrypted, just like the configurator itself.

## Security

- The first visit requires the code from the panel's keys, later ones your own password. Only its hash is stored.
  Anyone on the home network can ask for the code, so pressing anything on the panel takes it off the screen, and further requests have to wait longer and longer.
- Without the configurator password, Wi-Fi can be set up only through the panel's own `KlikarOS-Setup` network.
- The configurator uses HTTP, because browsers would warn about a self-made certificate. Do not expose it to the internet.
- The system has no SSH or any other remote access.
- Device keys never go back to the browser, but they are in the settings backup.
- The SD card is not encrypted: whoever takes it out can read the device keys and the Wi-Fi password.
- A module sees only the servers listed in its permissions and, if allowed, addresses on the home network.

## Tests

```
python3 -m venv ~/v && ~/v/bin/pip install -r test/requirements.txt
FAKES_PYTHON=~/v/bin/python go test ./...
```

In the tests, modules talk to fake devices from `test/fakes.py`. Without `FAKES_PYTHON` those tests are skipped.

`test/qemu.py` runs the real card image in a Raspberry Pi emulator with a fake panel, router and GitHub. It needs
administrator rights (ports 443 and 123), QEMU, and releases 1.0.0 and 1.0.1 built with `os/build.sh`:

| Scenario | What it checks |
|---|---|
| `podstawy`, `zero2`, `pi1`, `pi1plus`, `pi2`, `pi3`, `pi3plus` | boot, panel, code, sign-in, changing pages on every board |
| `bezsieci` | a board without Wi-Fi or a cable: the panel asks for a cable |
| `wifi`, `wifitxt` | own network, wrong and right password, another boot, the `wifi.txt` file |
| `gpio` | the GPIO screen driver, choosing a model and starting without a USB panel; needs QEMU 9 |
| `bezpanelu`, `slepawifi` | the password file on the card when the panel doesn't work |
| `aktualizacja` | download, trial boot, confirmation, return to the previous version |
| `panika`, `petla`, `slepa` | rolling back a version that doesn't boot, keeps crashing or can't see the panel |
| `bluetooth` | drivers loaded on demand and receiving a sensor's advertisement |
| `zasilanie` | a power cut while saving settings and downloading an update |
| `bezdanych` | an unreadable settings partition: the system still starts and the configurator says so |

The emulator has no Raspberry Pi Wi-Fi or Bluetooth chip and no Raspberry Pi bootloader. It does not measure real speed either.

## Drawing on the keys

Under the keys of revision 2 there is one 320 × 240 screen. The panel draws a key's image without scaling, from a fixed point in its bottom
left corner, and moves one that is too large so that it fits on the screen. That point does not match the corner of the key's
window, so a small key image never fills it completely. That is why `internal/panel` has the dimensions of the windows (`Screen`), and the program
keeps an image of the whole screen and sends it as one 320 × 240 picture. When a change fits within single keys, it sends only those: the image
of a top key is 96 × 112 pixels and of a bottom key 96 × 240, so the panel pushes them to the edge of the screen and no seam is visible in the window.
The panel accepts at most 8192 bytes per image and loses the rest, so JPEG quality is chosen to fit that limit. It counts positions in whole
blocks of 16 pixels, so in the right column it starts the image 4 pixels further to the left. `Origins` takes this shift into account.

The screen lies deeper than the glass of the keys, so the position of the windows depends on where you look from, and a close-up photo shows
the outer columns about 3 pixels further from the centre. *System → Panel → Calibrate keys* shows frames on the panel
and lets you move and resize each window separately (`window` in the settings: shift right and down, change of width and height).
