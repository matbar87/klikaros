<img src="internal/web/ui/icon.svg" width="96" alt="">

# KlikarOS

*[Polska wersja](README.pl.md)*

A small operating system for the Raspberry Pi Zero W, Zero 2 W, 1, 2 and 3 that controls your home from an Ajazz panel or a small Waveshare
touch screen. It boots into RAM, shows the state of your devices on the keys and is set up in a browser on your
home network. The panel's own firmware does not need to be changed.

KlikarOS is an independent project. It is not made or supported by Ajazz or Waveshare.

**[⬇ Download the latest release](../../releases/latest)** · [Connect the hardware](#connect-the-hardware) · [Install](#install) · [Several panels](#several-panels-at-home) · [What it can do](#what-it-can-do)

## What you need

| | |
|---|---|
| **Raspberry Pi** | Ideally a Zero W: KlikarOS is made for it, so a faster model is not needed. The others are in the [list below](#which-raspberry-pi-works). |
| **A screen** | At least one from the list below. One Raspberry Pi can run a USB panel and a GPIO screen at the same time; each has its own key layout. |
| **micro SD card** | 1 GB or more. The system takes up little space and only writes to the card when you change something. |
| **OTG adapter** | Only for a USB panel and only with a Zero: from micro USB to a regular USB-A socket. The panel's cable plugs into it. |
| **5 V power supply** | With a micro USB plug, ideally 2.5 A. It powers the panel too. |
| **Home network** | Wi-Fi or a cable, depending on the Raspberry Pi model. |

### Which Raspberry Pi works

There is one image for all models.

| Model | Network | Connecting a USB panel | Tested |
|---|---|---|---|
| **Zero W**, **Zero WH** | 2.4 GHz Wi-Fi | through an OTG adapter | on real hardware |
| **Zero 2 W** | 2.4 GHz Wi-Fi | through an OTG adapter | in simulation only |
| **3A+** | 2.4 and 5 GHz Wi-Fi | directly | in simulation only |
| **3B** | 2.4 GHz Wi-Fi or a cable | directly | in simulation only |
| **3B+** | 2.4 and 5 GHz Wi-Fi or a cable | directly | in simulation only |
| **2B** | cable only | directly | in simulation only |
| **1B**, **1B+** | cable only | directly | in simulation only |

- The simulation does not cover the Wi-Fi, Bluetooth or network port of these boards. If you run KlikarOS on one of them, please tell us in *Issues* how it works.
- Models 1 and 2 have no Bluetooth either, so they cannot receive Xiaomi sensors directly.
- The Pi 1B has weak USB ports. Connect the panel through a USB hub with its own power supply. Instead of a micro SD card it needs a full-size SD card or an adapter.
- Models with a single USB port can use a network cable through a USB hub with a network adapter.
- **Not supported:** Raspberry Pi 4, 400, 5 and 500, the Zero without a “W” in its name, 1A, 1A+, Compute Module and Pico.

### Supported screens

| Screen | What it has | Tested |
|---|---|---|
| **Ajazz AKP03E** (USB) | 6 keys with screens, 3 round buttons, 3 knobs | on a real panel |
| **Ajazz AKP153, AKP153E** (USB) | 15 keys with screens and 3 small screens that only show things | only in simulation |
| **Waveshare 3.2″ RPi LCD (B)** (GPIO) | 320 × 240 touch screen and 3 buttons | only in simulation |
| **Waveshare 3.5″ RPi LCD (A), (B), (B) Rev 2.0, (C)** (GPIO) | 480 × 320 touch screen | only in simulation |
| **Waveshare 4″ RPi LCD (A), (C)** (GPIO) | 480 × 320 touch screen | only in simulation |
| **Other SPI screens with XPT2046 touch** (GPIO) | you upload the maker's `.dtbo` file or [your own description](docs/SCREENS.md) | only in simulation |

You divide a touch screen into 6, 12 or 15 keys. Waveshare HDMI screens are not supported.

## Connect the hardware

### USB panel

![Power supply to the PWR port, panel through an OTG adapter to the USB port](docs/connection.svg)

Hold the Raspberry Pi with the row of pins at the top and the card slot on the left. Of the two small ports at the bottom right:

1. The **middle one, `USB`**, is for the panel: plug in the OTG adapter and the panel's cable into the adapter.
2. The **one on the right, `PWR`**, is for the power supply. Connect it last, with the card already in the slot.

The ports look the same, but only `USB` carries data. In the other one the panel lights up with its logo and nothing else happens.

On a **Raspberry Pi 1, 2 and 3** it is simpler: connect the panel to any of the large USB ports and the power supply to the only micro USB port.

### GPIO screen

1. Disconnect the power.
2. Put the screen on the Raspberry Pi's row of pins so that it covers the board. The screen's socket has 26 pins and goes on the end of the row nearest the card.
3. Connect the power supply, on a Zero to the `PWR` port.

The Raspberry Pi Zero **W** often comes without soldered pins. The **WH** version has them; on a plain W you need to solder them on.
The oldest Pi 1B (Rev 1, from 2012) has its pins wired differently and does not support the 3.2″ (B) screen.
The screen stays dark or white until you choose its model in the configurator, because the system cannot recognise such a screen by itself.
For the first installation follow [Install without a USB panel](#install-without-a-usb-panel).

## Install

1. Download `klikaros-….img.zip` from the **[latest release](../../releases/latest)**. You don't need to unpack it.
2. Install [Raspberry Pi Imager](https://www.raspberrypi.com/software/) on your computer and put the card in the reader.
   Choose your Raspberry Pi model, then *Use custom* at the bottom of the system list and the downloaded file, and finally the card.
   Skip the extra settings: they are for a different system. Writing erases everything on the card.
3. Put the card in the Raspberry Pi and connect the power. When the system has started, the first instructions appear on the keys.
4. Connect a network cable and go to step 5, or give it your Wi-Fi details in one of two ways:
   - **with a phone:** connect to the `KlikarOS-Setup` network. The password is shown on the keys. The page
     for choosing a network opens by itself. If it doesn't, go to `http://192.168.4.1`.
   - **on a computer:** before putting the card into the Raspberry Pi, create a file named `wifi.txt` on it:
     ```
     ssid=YourNetworkName
     password=YourWifiPassword
     ```
     The file disappears from the card after the first start.
5. Open `http://klikaros.local` on a phone or computer in the same network. If the address doesn't work, look for the IP address
   of the "klikaros" device in your router.
6. Choose English or Polish, enter the six digits shown on the keys and set your own password.
7. In the *Store* tab turn on the modules for your devices, and in *Layout* put them on the keys.

Later versions install from the *System* tab, without taking out the card.

You can change the language later in the *System* tab.

### Install without a USB panel

If you only have a GPIO screen, there is nowhere to show the code and password, but you can do everything with a phone:

1. Connect the phone to the `KlikarOS-Setup` network with the password `12345678` and enter your Wi-Fi details. You can use the `wifi.txt` file or a network cable instead.
2. Open `http://klikaros.local`, enter `12345678` instead of the code and set your own password.
3. In the *System* tab press *Add a GPIO screen* and choose the model. Its name is printed on the board at the back of the screen.
   If it is not on the list, [upload its description from a file](docs/SCREENS.md).
   If you see nothing, choose another model. If the picture is sideways, change the rotation.
4. If a different key responds than the one you touch, press *Set up touch* and touch the four crosses one after another.

The password `12345678` stops working once you set your own. From then on the password of the emergency network is shown in the *System* tab and in the file `PASSWORD.txt` on the card.

**The panel shows only a logo?** On a Zero the cables are most often swapped: the panel belongs in the `USB` port and the power supply in `PWR`.
If they are right, connect your phone to the `KlikarOS-Setup` network with the password `12345678` and open `http://192.168.4.1`, or with a network cable `http://klikaros.local`.
The page tells you what the system sees on USB. Enter `12345678` instead of the code from the keys as well. This password works only without
a panel and until you set your own. After that the emergency password is in the file `PASSWORD.txt` on the card.

**The panel froze and nothing on it works?** Unplug its USB cable for a few seconds and plug it in again. Restarting the system is not
enough, because the Raspberry Pi keeps powering the panel. If it keeps happening, replace the adapter or cable, use a stronger power
supply, or connect the panel through a powered USB hub. The log shows what happened before the failure: *System*, *Raspberry Pi*.

## Several panels at home

Each Raspberry Pi with a screen is one panel. Panels on the same network find each other. On its first start a further panel asks how it should work:

- **Join:** modules run on the main panel, and the joined one gets all of its devices right away. You don't sign in anywhere a second time.
  Its key layout, screensaver and lock are its own. When the main panel is off, the joined one can't control devices.
- **Work on its own:** the panel has its own modules and sign-ins and doesn't depend on the others.

You can change this later in *System*, *Panels at home*. There you also name the panel, copy a layout to another one and update all of them at once.
A panel named "Kitchen" opens at `http://klikaros-kitchen.local`, and `http://klikaros.local` leads to the main one.

## What it can do

- **Keys** show the state of your devices. For every state you can change the icon, text and colours, upload your own icon
  (PNG, JPG or SVG) and choose one of the icon themes.
- **Ready-made views** for the whole panel: today, weather, air quality, calendar, departures, waste collection, timers, washing machine, air conditioning and music with its cover.
  Add them in *Layout*, *Add ready-made views*. The large knob goes through views and subpages, and the others control what you see.
  Views can change by themselves at a set interval, on pages or as the screensaver (*Changing views*). They wait while someone uses the panel.
- **Round buttons and knobs** change pages and brightness by default. You can assign something else to each of them,
  for one page or for all.
- **Touch screen:** swipe left or right to change the page, up or down to change the subpage. Holding works as on a key.
- **Subpages:** a page can have its own subpages. On such a page the left and right button switch subpages and the middle one goes back
  to the first page; you can change this for every page, or switch subpages with a key or knob.
- **Knobs** are also buttons. Turning changes the volume, brightness or temperature, seeks in a track or runs two commands:
  one to the left and one to the right, for example previous and next track. Pressing and holding do whatever you choose.
  "Ready-made sets" configure things like volume with press-to-mute in one step.
- **Anything a knob does** can also go on a key: volume up, dim the light, skip 15 seconds, next album, playlist or favourite.
- **Covers** from Sonos and Spotify: the cover of what is playing can be shown on a key. When you pick a track or album
  with a knob, it takes up four keys, next to the title and artist. A key with a playlist, album or Sonos favourite also has its own cover.
- **Screensaver:** after a minute without use it shows the date, time, weather and cover. Change its keys, delay and brightness
  in *Layout*, *Screensaver*. Pressing anything goes back to the last page,
  and pressing the key with the cover enlarges it and shows the title. The large cover can also appear by itself when music plays.
- **Panel lock** under a padlock key: you see the screensaver, and the keys and knobs do nothing except enlarging the cover. Press four keys in order to unlock it,
  following numbers shown on the panel or your own code. A forgotten code is no problem, because you can also unlock the panel in the browser.
- **Setup on the panel itself:** hold the middle round button for 2 seconds, then press a key. On a screen without buttons hold an empty key. On the screen with the page name, the "Pages" key adds and deletes pages and subpages.
  On a free key you choose a module and a device. A used one can be changed, moved, deleted, or given another action and look.
  Every choice is saved right away. The bottom left key and the left button go back, and the knobs scroll through pages.
- **Control screen:** hold a device's key. The knobs then change what you see in the top row, for example
  fan speed, temperature or volume, and the other keys hold commands. "Turn off in" turns the device off after a chosen time.
  The countdown is lost when the panel is unplugged. If you assign something else to holding, you will also find this screen in the command list.
  It also shows readings and settings, for example the power used by a plug, the programme of a washing machine or the forecast for the next days.
- **Your own timer:** press its key, set the minutes with a knob, press the knob, set the seconds and press again.
  Pressing the key while it runs stops it.
- **Scenes** run several commands at once.
- **Rules** in the *Rules* tab: when something happens, the panel shows a message, blinks a key, plays a chime on a Sonos or Chromecast speaker
  or runs commands. For example, when the washing is done the washer's key blinks until someone presses it, and a cold room triggers a warning.
  The chime can repeat until someone reacts.
- **Night** in *System → Night*: shared hours when the panel and screensaver are dimmer and chimes stay silent.
- **Icon on your phone:** choose “Add to Home screen” in the browser menu ⋮. The panel gets its own icon.
- **The logo at power-on** of an AKP03E revision 2 can be changed in *System → Panel*: to KlikarOS or your own picture. Later you can restore the Ajazz logo. A screen on GPIO shows KlikarOS or your picture while starting.
- **Settings backup** is saved to a file. It also contains device keys, passwords and access to accounts from modules, so treat it like a password.

| Module | What it supports | What it requires |
|---|---|---|
| Tuya | sockets, power strips, lights, blinds, heating, sensors; power use and the settings each device has | scanning a QR code once in the Smart Life app |
| Sonoff | sockets and relays on the home network | DIY mode or a one-time eWeLink sign-in with a key from dev.ewelink.cc |
| Sonos | Sonos and IKEA Symfonisk | nothing |
| Chromecast | Google Cast TVs and screens | nothing |
| Spotify | playback control | a Premium account and your own Client ID |
| Weather | Open-Meteo | the name of a town |
| Time | stopwatch, timers, date, world clocks | nothing |
| Calendar | Google and Outlook through an iCal address | an iCal address |
| Gree+ air conditioning | Gree, some Sinclair models and others from the Gree+ and EWPE Smart apps | an air conditioner on your home Wi-Fi |
| NetHome Plus air conditioning | Sinclair, Midea and others from the NetHome Plus app; power use, humidity and extra functions if the model has them | a NetHome Plus account (e-mail and password) |
| hOn washing machine | state, time left, use of energy and water, and starting a programme for Haier, Candy and Hoover appliances | an hOn account (e-mail and password) |
| Xiaomi | vacuum, camera (sleep, monitoring, settings), sensors, sockets, lights, scenes from Xiaomi Home | a Xiaomi account |

From the store:

| Module | What it supports | What it needs |
|---|---|---|
| Home Assistant | whatever you have in Home Assistant | an address and a token |
| Shelly and Tasmota | relays, lights, blinds, sensors | nothing, or a password if one is set |
| WLED | LED strips, brightness and presets | nothing |
| Philips Hue | lights, rooms, scenes, sensors | a press of the button on the bridge |
| MQTT and Zigbee2MQTT | Zigbee devices and your own topics | the MQTT server's address |
| LG TV, Samsung TV | power, volume, sources, apps | a confirmation on the TV screen |
| Internet radio | stations on Sonos and Chromecast speakers | the Sonos or Chromecast module |
| Computer | turning on over the network and checking if it runs | a MAC address |
| Pi-hole and AdGuard | ad blocking and pausing it | an address and a password |
| Air quality (Poland) | measurements from the Polish GIOŚ stations | the name of a town in Poland |
| Waste collection | dates from an iCal calendar or entered by hand | a schedule |
| Weather warnings (Poland) | official IMGW warnings for a Polish county | the name of a county |
| Daily tasks | things to do every day, starting over each morning | a list of tasks |
| Shopping list | products added with a key, the list on your phone | nothing, a Todoist account is optional |
| Who is home | people recognised by their phones on the Wi-Fi | phones on the same network |
| Internet status | whether it works, response time, outages | nothing |
| Day countdown | days to a holiday, a birthday or a car inspection | dates |
| Exchange rates | average rates of the Polish central bank (NBP) | nothing |
| Departures | next departures from a stop | a stop name |
| Custom addresses | your own HTTP addresses under a key | an address |

### What it can't do

- Google does not share the device list from Google Home, so the panel connects to devices directly.
- Tuya devices that the panel can't see on the home network, and those behind a Zigbee or Bluetooth gateway, work over the internet through a Smart Life account.
- The Sonoff module works only on the home network, so the device needs LAN control enabled in eWeLink.
- The hOn module uses an unofficial connection to the Haier server, so it may stop working if they change something.
- Sonos albums are the ones in your favourites in the Sonos app, and Spotify albums are the ones saved in your library.
- The Xiaomi module does not show the camera picture. To clean a chosen room from a key, make a scene for it in the Xiaomi Home app.
- Weather warnings come from the Polish Institute of Meteorology and Water Management (IMGW-PIB) and have been processed.
- Energy used today is counted by the panel, so it covers only the time when the panel was running.
- The older panel revision (USB `0300:1001`–`1003`) does not report key releases, so it has no "when held" action.

## Updates

When you open the configuration, the panel checks GitHub for a newer version. You start the update with a button.
You can also turn on automatic updates at a chosen hour in *System* (3:00 to begin with). The panel waits if someone is using it or a timer
is running, and never returns by itself to a version it rolled back from.
A new version starts on trial: if it can't see the panel or the network, or doesn't start at all, the previous one comes back. Your settings stay.

## For the repository owner

Once, before the first release:

1. *Settings → Secrets and variables → Actions → New repository secret*: name `AJAZZ_KLUCZ`, value: the private key.
   The public key is in `internal/update/klucz-publiczny.txt`. Without the matching private key, installed panels
   will not accept updates, so keep a copy of it outside GitHub.
2. *Settings → General → Change visibility*: public. The panel downloads releases and the store without signing in.

Then:

- **A new system version:** add a new number and a description of the changes at the top of [`WERSJA`](WERSJA) (Polish) and [`WERSJA.en`](WERSJA.en) (English)
  and leave older ones below. After merging into `main` the release builds and publishes itself, and the previous one disappears,
  so GitHub always holds only the newest.
- **Modules in the store** publish themselves after a change in `modules/` on the `main` branch. A changed module needs a higher version number.

To build it yourself (Linux), run `os/build.sh 1.0.0`. The result is in `dist/`.

## More

- [How the system works](docs/SYSTEM.md)
- [How to write a module](docs/MODULES.md)

## Author and licence

Created by **Mateusz Barniak** · [barniak.net](https://barniak.net/) · [mateusz@barniak.net](mailto:mateusz@barniak.net)

Available under the [Apache License 2.0](LICENSE). You may use, change and share it, also commercially, as long as you keep the information about the author
from the [`NOTICE`](NOTICE) file. The image also contains [components by other authors](docs/LICENSES.md).
Product names belong to their owners and are used only to describe compatibility.
The Ajazz logo is a trademark of Ajazz and is not covered by this licence. The system uses it only to restore the logo of a panel whose owner has changed it.
