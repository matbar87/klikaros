# Your own GPIO screen

A screen that is not on the list of models can be turned on from a file. In the configurator open *System → Connected screens*, unfold
*Not on the list?* below the choice of model and upload the file. Once it is on, confirm with *I can see it*. When you change a screen
that already worked and don't confirm within 2 minutes, the previous one returns. Finally press *Set up touch*.

The file describes the screen but contains no program, so it only works with a screen that:

- is connected over SPI: the picture on `CE0` (GPIO 8), the touch on `CE1` (GPIO 7),
- takes 16-bit colours and the usual commands of chips such as ILI9341, ILI9486, ST7789 and ST7796,
- has an XPT2046 or ADS7846 touch chip.

HDMI and DSI screens, screens with capacitive touch and e-paper do not work this way.

**Pins.** A wrong description can drive a pin that something else is connected to and damage it. Upload descriptions of your own screen,
and for the first try disconnect everything else from the header.

## A file from the maker

Screen makers provide a `.dtbo` or `.dtb` file for Raspberry Pi OS, usually in a package named *LCD-show*. It is named after the screen,
for example `mhs35-overlay.dtb`. Upload it unchanged. The system reads overlays of the *fbtft* driver for the ILI9340, ILI9341, ILI9486,
ST7789V and S6D02A1 chips. You can save the description it read with *Save the description to a file* and edit it in a text editor.

## Your own description

It is a JSON file. This example describes a common 3.5 inch screen with an ILI9486 chip:

```json
{
 "klikarosScreen": 1,
 "name": "My 3.5 inch screen",
 "width": 480,
 "height": 320,
 "speed": 16,
 "registers": 16,
 "pins": {"dc": 24, "reset": 25, "touch": 17},
 "init": [
  "B0 00",
  "11",
  "wait 255",
  "3A 55",
  "C2 44",
  "C5 00 00 00 00",
  "E0 0F 1F 1C 0C 0F 08 48 98 37 0A 13 04 11 0D 00",
  "E1 0F 32 2E 0B 0D 05 47 75 37 06 10 03 24 20 00"
 ]
}
```

| Field | Meaning |
|---|---|
| `klikarosScreen` | format version, always `1` |
| `name` | the name, 40 characters at most |
| `width`, `height` | size of the landscape picture, from 320 × 240 to 800 × 480 |
| `speed` | SPI clock in MHz, from 1 to 64; lower it if the picture breaks up |
| `mode` | SPI mode, from 0 to 3; 0 without this field |
| `registers` | `16` if the screen uses 74HC4040 and 74HC4094 shift registers, like most 3.5 inch screens, otherwise `8` |
| `swap` | `true` if red is swapped with blue |
| `mirror` | `true` if the picture is mirrored, as on ST7789 screens |
| `pins.dc` | GPIO number of the DC line, also called RS |
| `pins.reset` | GPIO of the RESET line; leave it out if the screen has none |
| `pins.touch` | GPIO of the touch line, called PENIRQ or TP_IRQ |
| `pins.backlight` | GPIO of a backlight turned on by a high level; leave it out if it is always on |
| `pins.buttons` | GPIO of up to three buttons that connect to ground, for example `[18, 23, 24]` |
| `init` | start commands in hexadecimal: the command first, then its data; `wait 120` is a pause of 120 milliseconds |

Pins are GPIO numbers, not positions on the header. Allowed are 2 to 27 except 7–11, which SPI uses.

The start commands are in the screen's documentation, in the maker's examples or in the `init` field of its overlay. You don't need to give the commands
`29`, `2A`, `2B`, `2C` and `36`: the system sets the direction of the picture and turns the screen on. It also adds `11`, leaving sleep, if it is missing.

## When something is wrong

- **The picture is sideways or upside down:** change *Image rotation*.
- **The picture is mirrored:** change `mirror`.
- **The colours are wrong:** tick *Swap red and blue* or *Invert colours* in the configurator.
- **The screen is white:** check `registers`, `pins.dc` and `pins.reset`.
- **The screen is black:** check `pins.backlight`.
- **Touch does not respond:** check `pins.touch`.
