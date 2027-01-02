# Własny ekran na złączu GPIO

Ekran, którego nie ma na liście modeli, włączysz z pliku. W konfiguratorze otwórz *System → Podpięte ekrany*, a pod wyborem modelu
rozwiń *Nie ma go na liście?* i wgraj plik. Po włączeniu potwierdź przyciskiem *Widzę obraz*. Gdy zmieniasz ekran, który już działał,
i nie potwierdzisz w ciągu 2 minut, wróci poprzedni. Na koniec naciśnij *Ustaw dotyk*.

Plik opisuje ekran, ale nie zawiera programu, więc zadziała tylko ekran, który:

- jest połączony przez SPI: obraz na `CE0` (GPIO 8), dotyk na `CE1` (GPIO 7),
- przyjmuje kolory 16-bitowe i zwykłe polecenia układów takich jak ILI9341, ILI9486, ST7789 i ST7796,
- ma dotyk na układzie XPT2046 albo ADS7846.

Ekrany HDMI, DSI, ekrany z dotykiem pojemnościowym i papier elektroniczny tak nie zadziałają.

**Piny.** Zły opis może sterować pinem, do którego jest podłączone coś innego, i to uszkodzić. Wgrywaj opisy swojego ekranu,
a przy pierwszej próbie odłącz od złącza resztę urządzeń.

## Plik od producenta

Producenci ekranów dają do Raspberry Pi OS plik `.dtbo` albo `.dtb`, zwykle w paczce *LCD-show*. Nazywa się tak jak ekran,
na przykład `mhs35-overlay.dtb`. Wgraj go bez zmian. System czyta nakładki sterownika *fbtft* dla układów ILI9340, ILI9341, ILI9486,
ST7789V i S6D02A1. Odczytany opis zapiszesz przyciskiem *Zapisz opis do pliku* i poprawisz w edytorze tekstu.

## Własny opis

To plik JSON. Ten przykład opisuje popularny ekran 3,5 cala z układem ILI9486:

```json
{
 "klikarosScreen": 1,
 "name": "Mój ekran 3,5 cala",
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

| Pole | Znaczenie |
|---|---|
| `klikarosScreen` | wersja formatu, zawsze `1` |
| `name` | nazwa, najwyżej 40 znaków |
| `width`, `height` | wielkość leżącego obrazu, od 320 × 240 do 800 × 480 |
| `speed` | zegar SPI w MHz, od 1 do 64; gdy obraz się sypie, zmniejsz |
| `mode` | tryb SPI, od 0 do 3; bez tego pola 0 |
| `registers` | `16`, gdy ekran ma układ rejestrów 74HC4040 i 74HC4094 jak większość ekranów 3,5 cala, inaczej `8` |
| `swap` | `true`, gdy czerwony jest zamieniony z niebieskim |
| `mirror` | `true`, gdy obraz jest lustrzany; tak jest w ekranach ST7789 |
| `pins.dc` | numer GPIO linii DC, nazywanej też RS |
| `pins.reset` | GPIO linii RESET; pomiń, jeśli ekran jej nie ma |
| `pins.touch` | GPIO linii dotyku, nazywanej PENIRQ albo TP_IRQ |
| `pins.backlight` | GPIO podświetlenia włączanego stanem wysokim; pomiń, jeśli świeci zawsze |
| `pins.buttons` | GPIO najwyżej trzech przycisków zwierających do masy, na przykład `[18, 23, 24]` |
| `init` | polecenia startowe szesnastkowo: najpierw polecenie, po nim dane; `wait 120` to przerwa 120 milisekund |

Piny to numery GPIO, a nie miejsca na złączu. Dozwolone są od 2 do 27 oprócz 7–11, które zajmuje SPI.

Polecenia startowe są w dokumentacji ekranu, w przykładach producenta albo w polu `init` jego nakładki. Poleceń `29`, `2A`, `2B`, `2C` i `36`
nie trzeba podawać: kierunek obrazu i włączenie ekranu ustawia system. Dodaje też wyjście ze snu, `11`, jeśli go brakuje.

## Gdy coś się nie zgadza

- **Obraz jest bokiem albo do góry nogami:** zmień *Obrót obrazu*.
- **Obraz jest lustrzany:** zmień `mirror`.
- **Kolory są złe:** zaznacz *Zamień czerwony z niebieskim* albo *Odwróć kolory* w konfiguratorze.
- **Ekran jest biały:** sprawdź `registers`, `pins.dc` i `pins.reset`.
- **Ekran jest czarny:** sprawdź `pins.backlight`.
- **Dotyk nie reaguje:** sprawdź `pins.touch`.
