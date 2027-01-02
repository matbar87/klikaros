# Jak działa system

*[English version](../SYSTEM.md)*

Makiety z początku prac: https://claude.ai/artifact/LFhvieLekQvCFyAFo23MuG

## Karta SD

| Partycja | Zawartość | Zapis |
|---|---|---|
| 1, FAT, 256 MB | pliki startowe Raspberry Pi, `config.txt`, dwie kopie systemu: `a/` i `b/` | tylko przy aktualizacji |
| 2, ext4, 64 MB | ustawienia, moduły ze sklepu, własne ikony, hasło Wi-Fi | przy zmianie ustawień |

Każda kopia to dwa jądra (jedno dla Zero W i Pi 1, drugie dla Zero 2 W, Pi 2 i Pi 3), opisy sprzętu każdej płytki i jeden plik `initramfs`, który rozpakowuje się do RAM-u. Są w nim BusyBox,
`wpa_supplicant`, sterowniki, oprogramowanie kart Wi-Fi i Bluetooth oraz program `ajazz`. Po starcie karta służy tylko do
zapisu ustawień. Dziennik zostaje w pamięci i znika po wyłączeniu.

Ustawienia zapisują się do nowego pliku, który dopiero potem zastępuje stary. Obok zostaje poprzednia wersja.

## Aktualizacja

1. Konfigurator pyta GitHuba o najnowsze wydanie i sprawdza podpis pliku `system.json` (Ed25519).
2. Paczka trafia do katalogu `nowa`, który dopiero po sprawdzeniu zastępuje nieużywaną kopię. Zanik zasilania niczego więc nie psuje. Program porównuje jej sumę SHA-256, a potem jeszcze raz czyta zapisane pliki z karty.
3. Restart z poleceniem `0 tryboot` jednorazowo czyta `tryboot.txt`, który wskazuje nową kopię.
4. Nowa wersja zatwierdza się, gdy przez 15 sekund działają konfigurator oraz panel i sieć, o ile działały przed aktualizacją.
5. Gdy to się nie uda w 4 minuty, następuje zwykły restart i wraca poprzednia kopia. Tak samo kończy się panika jądra,
   zawieszenie (pilnuje go sprzętowy watchdog) i ciągłe wywracanie się programu (po 6 minutach restartuje `/etc/rcS`).

## Program

```
ekrany ◄─USB, SPI─► internal/panel, internal/lcd ◄─► internal/core ◄─► internal/modules ◄─► moduły JavaScript ◄─► urządzenia
                                                          ▲
                            internal/web: konfigurator i podgląd na żywo; internal/home: inne panele
```

| Katalog | Zadanie |
|---|---|
| `internal/panel` | protokół USB paneli Ajazz |
| `internal/lcd` | ekrany dotykowe Waveshare na złączu GPIO |
| `internal/screens` | wykrywanie i włączanie ekranów podpiętych do tego Raspberry Pi |
| `internal/home` | inne panele w domu: nazwy, dołączanie, wspólne urządzenia i aktualizacja |
| `internal/core` | strony, stany, przyciski, pokrętła, sceny, wygaszanie |
| `internal/render` | rysowanie klawiszy, motywy, własne ikony, plansze na telewizor |
| `internal/modules` | uruchamianie modułów w odizolowanym środowisku JavaScript |
| `internal/lang` | angielskie teksty systemu; kluczem jest polski tekst z kodu |
| `internal/web` | konfigurator, logowanie, kopie ustawień |
| `internal/netcfg` | Wi-Fi, własna sieć `KlikarOS-Setup`, karta sieciowa USB, zegar |
| `internal/update` | podpisane wydania, sklep i dwie kopie systemu |
| `internal/ble`, `internal/mdns` | odbiór czujników Bluetooth, wykrywanie urządzeń i adres `klikaros.local` |
| `modules` | kod modułów |
| `os` | budowanie obrazu karty |
| `test` | atrapy urządzeń i próby gotowego obrazu w emulatorze |

## Panel

| | Rewizja 1 (`0300:1001`–`1003`) | Rewizja 2 (`0300:3002`, `3003`) |
|---|---|---|
| Obrazek | 60 × 60, bez obrotu | 64 × 64, obrót 90° |
| Zgłasza puszczenie klawisza | nie | tak |

Producent nie opisuje protokołu. Dane pochodzą z projektów
[opendeck-akp03](https://github.com/4ndv/opendeck-akp03), [mirajazz](https://github.com/4ndv/mirajazz)
i [ajazz-akp03e](https://github.com/tomekceszke/ajazz-akp03e). Ten ostatni podaje dla rewizji 2 obrazek 60 × 60 i obrót 270°.
Jeśli obrazki są obrócone albo przesunięte, zmień sposób rysowania i obrót albo skalibruj klawisze w konfiguratorze: *System → Panel*.

Logo, które panel pokazuje przed uruchomieniem systemu, zapisuje polecenie `LOG`: długość w 4 bajtach, bajt `01`, a potem JPEG 320 × 240
obrócony o 90° w prawo. Panel powinien odpowiedzieć raportem z kodem 0 i dopiero wtedy wolno wysłać `STP`. Bez odpowiedzi nie dostaje już żadnych
obrazków, aż do wyjęcia wtyczki, bo `STP` zostawiłoby czarne logo. Sposób pochodzi z opisu pokrewnego panelu `5548:1001` i z biblioteki ajazz-sdk,
a na AKP03E nie był jeszcze sprawdzony. Gotowe obrazy są w `internal/panel/logo/`; logo Ajazz
jest narysowane według zdjęcia fabrycznego. Większy obrazek jest przycinany, a plik ma najwyżej 20 kB.

Ekran na GPIO nie ma własnego logo, więc przez 3 sekundy po starcie obraz rysuje system (`internal/screens`): `logo.png` z programu albo własny plik
`logo.png` z danych. Ten drugi trafia też do kopii ustawień.

AKP153 i AKP153E (`0300:1010`, `0300:3010`) mówią tym samym protokołem, ale liczą klawisze kolumnami od prawej, a obrazki są większe:
85 × 85 w starszej rewizji, 95 × 95 w nowszej (82 × 82 na małych ekranikach z boku). Dane pochodzą z projektów mirajazz
i [opendeck-akp153](https://github.com/4ndv/opendeck-akp153) i nie były sprawdzane na prawdziwym panelu.

## Ekrany na złączu GPIO

Ekrany Waveshare nie przedstawiają się, więc model wybiera użytkownik. Opisy modeli (piny, sekwencja startowa, prędkość SPI, punkty dotyku)
są w `internal/lcd/models.go`. Obraz idzie przez `/dev/spidev0.0`, a dotyk (XPT2046) przez `/dev/spidev0.1`. Sterowniki ładują się
dopiero wtedy, gdy ekran jest dodany. SPI włącza `os/spi.py` w opisie sprzętu, więc `config.txt` na karcie się nie zmienia.
Podświetlenia tych ekranów nie da się regulować, dlatego jasność przyciemnia sam obraz.

Ekran spoza listy ma opis wgrany z pliku, zob. [Własny ekran](EKRANY.md). `internal/config/display.go` sprawdza w nim piny i polecenia,
a `internal/lcd/overlay.go` zamienia na niego nakładki `.dtbo` sterownika fbtft. Opis jest w ustawieniach ekranu (`own`), więc trafia do kopii.
Gdy użytkownik zmienia model ekranu, który działał, poprzedni czeka w polu `was` i wraca po 2 minutach bez potwierdzenia albo po restarcie.

## Kilka paneli

Każdy ekran ma własny silnik (`core.Engine`), a wszystkie dzielą urządzenia. Dołączony panel nie uruchamia modułów: trzyma połączenie HTTP
z głównym, dostaje nim urządzenia i powiadomienia, a polecenia odsyła. Panele ogłaszają się w sieci przez mDNS jako `_klikaros._tcp`.

Dołączenie wymaga hasła do konfiguratora głównego panelu albo kodu z jego ekranu. Dołączony dostaje wtedy własny klucz, a główny pamięta tylko jego skrót.
Klucze do kont i urządzeń zostają na głównym. Ruch między panelami nie jest szyfrowany, tak jak sam konfigurator.

## Bezpieczeństwo

- Pierwsze wejście wymaga kodu z klawiszy panelu, potem własnego hasła. Zapisany jest tylko jego skrót.
  O kod może poprosić każdy w sieci domowej, dlatego naciśnięcie czegokolwiek na panelu go zdejmuje, a kolejne prośby muszą czekać coraz dłużej.
- Wi-Fi bez hasła do konfiguratora można ustawić tylko przez własną sieć panelu `KlikarOS-Setup`.
- Konfigurator używa HTTP, bo przeglądarki ostrzegałyby przed własnym certyfikatem. Nie udostępniaj go w internecie.
- W systemie nie ma SSH ani innego zdalnego dostępu.
- Klucze urządzeń nie wracają do przeglądarki, ale są w pliku kopii ustawień.
- Karta SD nie jest szyfrowana: kto ją wyjmie, odczyta klucze urządzeń i hasło Wi-Fi.
- Moduł widzi tylko serwery wymienione w jego uprawnieniach oraz, jeśli ma zgodę, adresy sieci domowej.

## Testy

```
python3 -m venv ~/v && ~/v/bin/pip install -r test/requirements.txt
FAKES_PYTHON=~/v/bin/python go test ./...
```

Moduły rozmawiają w testach z atrapami urządzeń z `test/fakes.py`. Bez `FAKES_PYTHON` te testy są pomijane.

`test/qemu.py` uruchamia prawdziwy obraz karty w emulatorze Raspberry Pi z atrapą panelu, routera i GitHuba. Potrzebuje
uprawnień administratora (porty 443 i 123), QEMU oraz wydań 1.0.0 i 1.0.1 zbudowanych przez `os/build.sh`:

| Scenariusz | Co sprawdza |
|---|---|
| `podstawy`, `zero2`, `pi1`, `pi1plus`, `pi2`, `pi3`, `pi3plus` | start, panel, kod, logowanie, zmiana strony na każdej płytce |
| `bezsieci` | płytka bez Wi-Fi i kabla: panel prosi o kabel |
| `wifi`, `wifitxt` | własna sieć, złe i dobre hasło, ponowny start, plik `wifi.txt` |
| `gpio` | sterownik ekranu na GPIO, wybór modelu i start bez panelu USB; wymaga QEMU 9 |
| `bezpanelu`, `slepawifi` | plik `HASLO.txt` albo `PASSWORD.txt` na karcie, gdy panel nie działa |
| `aktualizacja` | pobranie, próbny start, zatwierdzenie, powrót do poprzedniej wersji |
| `panika`, `petla`, `slepa` | wycofanie wersji, która nie startuje, ciągle pada albo nie widzi panelu |
| `bluetooth` | sterowniki ładowane na żądanie i odbiór ogłoszenia czujnika |
| `zasilanie` | odcięcie prądu podczas zapisu ustawień i pobierania aktualizacji |
| `bezdanych` | nieczytelna partycja z ustawieniami: system wstaje, a konfigurator o tym mówi |

Emulator nie ma układu Wi-Fi i Bluetooth z Raspberry Pi ani jego programu startowego. Nie mierzy też prawdziwej szybkości.

## Rysowanie na klawiszach

Pod klawiszami rewizji 2 jest jeden ekran 320 × 240. Panel rysuje obrazek klawisza bez skalowania, od stałego punktu w jego lewym
dolnym rogu, a za duży przesuwa tak, żeby zmieścił się na ekranie. Ten punkt nie pokrywa się z rogiem
okienka, więc mały obrazek klawisza nigdy nie wypełni go całego. Dlatego `internal/panel` ma wymiary okienek (`Screen`), a program
trzyma obraz całego ekranu i wysyła go w jednym obrazku 320 × 240. Gdy zmiana mieści się w klawiszach, wysyła tylko je: obrazek
górnego klawisza ma 96 × 112, a dolnego 96 × 240 pikseli, więc panel dosuwa je do krawędzi ekranu i w okienku nie ma łączenia.
Panel przyjmuje najwyżej 8192 bajty na obrazek, a resztę gubi, dlatego jakość JPEG dobiera się do tego limitu. Miejsce liczy całymi
blokami po 16 pikseli, więc w prawej kolumnie zaczyna obrazek 4 piksele bliżej lewej strony. `Origins` uwzględnia to przesunięcie.

Ekran leży głębiej niż szybki klawiszy, więc położenie okienek zależy od tego, skąd się patrzy, a zdjęcie z bliska pokazuje
skrajne kolumny o około 3 piksele dalej od środka. *System → Panel → Kalibruj klawisze* pokazuje na panelu ramki
i pozwala przesunąć oraz powiększyć każde okienko osobno (`window` w ustawieniach: przesunięcie w prawo i w dół, zmiana szerokości i wysokości).
