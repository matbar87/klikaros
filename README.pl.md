<img src="internal/web/ui/icon.svg" width="96" alt="">

# KlikarOS

*[English version](README.md)*

Mały system operacyjny na Raspberry Pi Zero W, Zero 2 W, 1, 2 i 3, który steruje domem z panelu Ajazz albo małego ekranu dotykowego Waveshare. Startuje do pamięci RAM,
pokazuje na klawiszach stan urządzeń i daje się ustawić w przeglądarce, w sieci domowej.
Oprogramowania samego panelu nie trzeba zmieniać.

KlikarOS to niezależny projekt. Nie tworzą go ani nie wspierają firmy Ajazz i Waveshare.

**[⬇ Pobierz najnowsze wydanie](../../releases/latest)** · [Połączenie sprzętu](#połączenie-sprzętu) · [Instalacja](#instalacja) · [Kilka paneli](#kilka-paneli-w-domu) · [Co potrafi](#co-potrafi)

## Czego potrzebujesz

| | |
|---|---|
| **Raspberry Pi** | Najlepiej Zero W: KlikarOS powstał z myślą o nim, więc szybszy model nie jest potrzebny. Pozostałe są na [liście poniżej](#które-raspberry-pi-działa). |
| **Ekran** | Co najmniej jeden z listy poniżej. Do jednego Raspberry Pi możesz podpiąć panel USB i ekran na GPIO naraz; każdy ma własny układ klawiszy. |
| **Karta micro SD** | Co najmniej 1 GB. System zajmuje mało miejsca i zapisuje na karcie tylko zmiany ustawień. |
| **Przejściówka OTG** | Tylko do panelu USB i tylko przy Zero: z micro USB na zwykłe gniazdo USB-A. Do niej wchodzi kabel panelu. |
| **Zasilacz 5 V** | Z wtyczką micro USB, najlepiej 2,5 A. Zasila też panel. |
| **Sieć domowa** | Wi-Fi albo kabel, zależnie od modelu Raspberry Pi. |

### Które Raspberry Pi działa

Obraz jest jeden dla wszystkich modeli.

| Model | Sieć | Podłączenie panelu USB | Sprawdzony |
|---|---|---|---|
| **Zero W**, **Zero WH** | Wi-Fi 2,4 GHz | przez przejściówkę OTG | na prawdziwym sprzęcie |
| **Zero 2 W** | Wi-Fi 2,4 GHz | przez przejściówkę OTG | tylko w symulacji |
| **3A+** | Wi-Fi 2,4 i 5 GHz | wprost | tylko w symulacji |
| **3B** | Wi-Fi 2,4 GHz albo kabel | wprost | tylko w symulacji |
| **3B+** | Wi-Fi 2,4 i 5 GHz albo kabel | wprost | tylko w symulacji |
| **2B** | tylko kabel | wprost | tylko w symulacji |
| **1B**, **1B+** | tylko kabel | wprost | tylko w symulacji |

- Symulacja nie obejmuje Wi-Fi, Bluetooth ani gniazda sieciowego tych płytek. Jeśli uruchomisz KlikarOS na którejś z nich, napisz w *Issues*, jak działa.
- Modele 1 i 2 nie mają też Bluetooth, więc nie odbiorą czujników Xiaomi bezpośrednio.
- Pi 1B ma słabe gniazda USB. Panel podłącz przez koncentrator z własnym zasilaniem. Zamiast karty micro SD potrzebuje dużej karty SD albo przejściówki.
- Modele z jednym gniazdem USB mogą dostać kabel sieciowy przez koncentrator USB z kartą sieciową.
- **Nie działają:** Raspberry Pi 4, 400, 5 i 500, Zero bez „W” w nazwie, 1A, 1A+, Compute Module i Pico.

### Jakie ekrany działają

| Ekran | Co ma | Sprawdzony |
|---|---|---|
| **Ajazz AKP03E** (USB) | 6 klawiszy z ekranami, 3 okrągłe przyciski, 3 pokrętła | na prawdziwym panelu |
| **Ajazz AKP153, AKP153E** (USB) | 15 klawiszy z ekranami i 3 małe ekraniki, które tylko pokazują | tylko w symulacji |
| **Waveshare 3.2″ RPi LCD (B)** (GPIO) | ekran dotykowy 320 × 240 i 3 przyciski | tylko w symulacji |
| **Waveshare 3.5″ RPi LCD (A), (B), (B) Rev 2.0, (C)** (GPIO) | ekran dotykowy 480 × 320 | tylko w symulacji |
| **Waveshare 4″ RPi LCD (A), (C)** (GPIO) | ekran dotykowy 480 × 320 | tylko w symulacji |
| **Inne ekrany SPI z dotykiem XPT2046** (GPIO) | wgrywasz plik `.dtbo` od producenta albo [własny opis](docs/pl/EKRANY.md) | tylko w symulacji |

Ekran dotykowy dzielisz na 6, 12 albo 15 klawiszy. Ekrany Waveshare na HDMI nie są obsługiwane.

## Połączenie sprzętu

### Panel USB

![Zasilacz do gniazda PWR, panel przez przejściówkę OTG do gniazda USB](docs/pl/polaczenie.svg)

Trzymaj Raspberry Pi rzędem pinów do góry, a gniazdem karty w lewo. Z dwóch małych gniazd na dole po prawej:

1. **Środkowe, `USB`**, jest dla panelu: włóż przejściówkę OTG, a do niej kabel panelu.
2. **Prawe, `PWR`**, jest dla zasilacza. Podłącz go na końcu, gdy karta jest już w środku.

Gniazda wyglądają tak samo, ale dane idą tylko przez `USB`. W drugim panel zaświeci swoim logo i nic więcej się nie stanie.

Na **Raspberry Pi 1, 2 i 3** jest prościej: panel podłącz do dowolnego dużego gniazda USB, a zasilacz do jedynego gniazda micro USB.

### Ekran na złączu GPIO

1. Odłącz zasilanie.
2. Nałóż ekran na rząd pinów Raspberry Pi tak, żeby zakrył płytkę. Gniazdo ekranu ma 26 pinów i wchodzi na koniec rzędu bliżej karty.
3. Podłącz zasilacz, w Zero do gniazda `PWR`.

Raspberry Pi Zero **W** często nie ma wlutowanych pinów. Są w wersji **WH**, a do zwykłej trzeba je dolutować.
Najstarsze Pi 1B (Rev 1, z 2012 roku) ma inaczej połączone piny i nie obsłuży ekranu 3.2″ (B).
Ekran pozostaje ciemny albo biały, dopóki nie wybierzesz jego modelu w konfiguratorze: takiego ekranu system nie potrafi sam rozpoznać.
Przy pierwszej instalacji postępuj według [Instalacji bez panelu USB](#instalacja-bez-panelu-usb).

## Instalacja

1. Pobierz `klikaros-….img.zip` z **[najnowszego wydania](../../releases/latest)**. Nie trzeba go rozpakowywać.
2. Zainstaluj na komputerze [Raspberry Pi Imager](https://www.raspberrypi.com/software/) i włóż kartę do czytnika.
   Wybierz swój model Raspberry Pi, potem „Use custom” na dole listy systemów i pobrany plik, a na końcu kartę.
   Dodatkowe ustawienia pomiń, bo są dla innego systemu. Zapis usuwa wszystko, co było na karcie.
3. Włóż kartę do Raspberry Pi i podłącz zasilanie. Gdy system się uruchomi, na klawiszach pojawią się pierwsze wskazówki.
4. Podłącz kabel sieciowy i przejdź do punktu 5 albo podaj Wi-Fi na jeden z dwóch sposobów:
   - **telefonem:** połącz się z siecią `KlikarOS-Setup`. Hasło jest na klawiszach. Strona z wyborem sieci otworzy się
     sama, a jeśli nie, wejdź na `http://192.168.4.1`.
   - **na komputerze:** zanim włożysz kartę do Raspberry Pi, utwórz na niej plik `wifi.txt`:
     ```
     siec=NazwaTwojejSieci
     haslo=HasloDoWifi
     ```
     Po pierwszym starcie plik zniknie z karty.
5. Otwórz `http://klikaros.local` na telefonie lub komputerze w tej samej sieci. Jeśli adres nie działa, sprawdź adres IP
   urządzenia „klikaros” w routerze.
6. Wybierz język, przepisz sześć cyfr z klawiszy i ustaw własne hasło.
7. W zakładce *Sklep* włącz moduły do swoich urządzeń, a w *Układ* umieść je na klawiszach.

Następne wersje zainstalujesz z zakładki *System*, bez wyjmowania karty.

Język zmienisz też później, w zakładce *System*.
Panele zaktualizowane ze starszej wersji zostają przy polskim, a adres `http://ajazz.local` nadal w nich działa.

### Instalacja bez panelu USB

Gdy masz tylko ekran na GPIO, kodu i hasła nie ma gdzie pokazać, ale wszystko zrobisz telefonem:

1. Połącz telefon z siecią `KlikarOS-Setup` hasłem `12345678` i podaj swoje Wi-Fi. Zamiast tego możesz użyć pliku `wifi.txt` albo kabla sieciowego.
2. Otwórz `http://klikaros.local`, zamiast kodu wpisz `12345678` i ustaw własne hasło.
3. W zakładce *System* naciśnij *Dodaj ekran na GPIO* i wybierz model. Jego nazwa jest na płytce z tyłu ekranu.
   Gdy nie ma go na liście, [wgraj jego opis z pliku](docs/pl/EKRANY.md).
   Jeśli nic nie widać, wybierz inny model. Jeśli obraz jest bokiem, zmień obrót.
4. Jeśli działa nie ten klawisz, którego dotykasz, naciśnij *Ustaw dotyk* i dotknij po kolei czterech krzyżyków.

Hasło `12345678` przestaje działać, gdy ustawisz własne. Hasło do sieci awaryjnej pokazuje odtąd zakładka *System* i plik `HASLO.txt` na karcie.

**Panel pokazuje tylko logo?** W Zero najczęściej kable są zamienione: panel ma być w porcie `USB`, a zasilacz w `PWR`. Jeśli są
dobrze, połącz telefon z siecią `KlikarOS-Setup` hasłem `12345678` i otwórz `http://192.168.4.1`, a przy kablu sieciowym `http://klikaros.local`. Strona napisze, co system widzi na
USB. Zamiast kodu z klawiszy też wpisz `12345678`. To hasło działa tylko bez panelu i do czasu ustawienia własnego. Później
hasło awaryjne jest w pliku `HASLO.txt` na karcie (po angielsku `PASSWORD.txt`).

**Panel zawiesił się i nic na nim nie działa?** Wyjmij jego wtyczkę USB na kilka sekund i włóż ponownie. Ponowne uruchomienie systemu nie
wystarczy, bo Raspberry Pi zasila panel cały czas. Jeśli to się powtarza, wymień przejściówkę lub kabel, użyj mocniejszego zasilacza albo
podłącz panel przez koncentrator USB z własnym zasilaniem. Co działo się przed awarią, pokazuje dziennik: *System*, *Raspberry Pi*.

## Kilka paneli w domu

Każde Raspberry Pi z ekranem to jeden panel. Panele w tej samej sieci znajdują się same. Przy pierwszym uruchomieniu kolejny panel pyta, jak ma działać:

- **Dołącz:** moduły działają na panelu głównym, a dołączony od razu ma wszystkie jego urządzenia. Nigdzie nie logujesz się drugi raz.
  Układ klawiszy, wygaszacz i blokadę ma własne. Gdy panel główny jest wyłączony, dołączony nie steruje urządzeniami.
- **Działaj samodzielnie:** panel ma własne moduły i logowania i nie zależy od innych.

Zmienisz to później: *System*, *Panele w domu*. Tam też nazwiesz panel, skopiujesz układ na inny i zaktualizujesz wszystkie naraz.
Panel o nazwie „Kuchnia” otwiera się pod `http://klikaros-kuchnia.local`, a `http://klikaros.local` prowadzi do głównego.

## Co potrafi

- **Klawisze** pokazują stan urządzeń. Dla każdego stanu możesz zmienić ikonę, napis i kolory, wgrać własną ikonę
  (PNG, JPG lub SVG) i wybrać jeden z motywów ikon.
- **Gotowe widoki** na cały panel: dzisiejszy dzień, pogoda, powietrze, kalendarz, odjazdy, śmieci, minutniki, pralka, klimatyzacja i muzyka z okładką.
  Dodasz je w „Układ”, „Dodaj gotowe widoki”. Duże pokrętło przechodzi po widokach i podstronach, a pozostałe sterują tym, co widać.
  Widoki mogą zmieniać się same co ustalony czas, na stronach albo jako wygaszacz („Zmienianie widoków”). Gdy ktoś używa panelu, czekają.
- **Okrągłe przyciski i pokrętła** domyślnie zmieniają strony i jasność. Każdemu możesz przypisać coś innego,
  dla jednej strony albo dla wszystkich.
- **Ekran dotykowy:** przesunięcie palcem w lewo lub w prawo zmienia stronę, a w górę lub w dół podstronę. Przytrzymanie działa jak na klawiszu.
- **Podstrony:** strona może mieć własne podstrony. Lewy i prawy przycisk przełączają na niej podstrony, a środkowy wraca na pierwszą stronę.
  Dla każdej strony możesz to zmienić albo przełączać podstrony klawiszem lub pokrętłem.
- **Pokrętła** są też przyciskami. Obrót zmienia głośność, jasność albo temperaturę, przewija utwór albo wykonuje dwa polecenia:
  jedno w lewo, drugie w prawo, na przykład poprzedni i następny utwór. Naciśnięcie i przytrzymanie robią, co wybierzesz.
  W „Gotowych zestawach” ustawisz jednym ruchem na przykład głośność z wyciszaniem na naciśnięcie.
- **Wszystko, co robi pokrętło,** może też robić klawisz: głośniej, ciemniej, 15 sekund dalej, następny album, playlista albo pozycja z ulubionych.
- **Okładki** z Sonos i Spotify: okładka tego, co gra, może być na klawiszu, a przy wybieraniu utworu lub albumu
  pokrętłem zajmuje cztery klawisze, obok tytułu i wykonawcy. Klawisz playlisty, albumu albo ulubionego Sonos też ma swoją okładkę.
- **Wygaszacz** po minucie bez używania pokazuje datę, godzinę, pogodę i okładkę. Klawisze, czas i jasność
  zmienisz w „Układ”, „Wygaszacz”. Naciśnięcie czegokolwiek wraca na ostatnią stronę,
  a naciśnięcie klawisza z okładką powiększa ją i pokazuje tytuł. Duża okładka może też pojawiać się sama, gdy gra muzyka.
- **Blokada panelu** pod klawiszem z kłódką: widać wygaszacz, a klawisze i pokrętła nic nie robią, poza powiększaniem okładki. Odblokowuje
  naciśnięcie czterech klawiszy po kolei, według numerów pokazanych na panelu albo własnego kodu. Zapomniany kod nie
  przeszkadza, bo panel odblokujesz też w przeglądarce.
- **Ustawianie na samym panelu:** przytrzymaj środkowy okrągły przycisk przez 2 sekundy, a potem naciśnij klawisz. Na ekranie bez przycisków przytrzymaj pusty klawisz. Na planszy z nazwą strony klawisz „Strony” dodaje i usuwa strony oraz podstrony.
  Na wolnym wybierasz moduł i urządzenie, a zajęty możesz zmienić, przenieść, usunąć albo ustawić jego działanie i wygląd.
  Każdy wybór zapisuje się od razu. Lewy dolny klawisz i lewy przycisk cofają, a pokrętła przewijają strony.
- **Ekran sterowania:** przytrzymaj klawisz urządzenia. Pokrętła zmieniają wtedy to, co widać w górnym rzędzie, na przykład
  nawiew, temperaturę albo głośność, a na pozostałych klawiszach są polecenia. „Wyłącz za” wyłącza urządzenie po wybranym czasie;
  odliczanie znika po odłączeniu panelu od prądu. Jeśli przypiszesz przytrzymaniu coś innego, ten ekran też znajdziesz na liście poleceń.
  Widać na nim także odczyty i ustawienia, na przykład pobór mocy gniazdka, program pralki albo prognozę na kolejne dni.
- **Własny minutnik:** naciśnij jego klawisz, pokrętłem ustaw minuty, naciśnij pokrętło, ustaw sekundy i naciśnij jeszcze raz.
  Naciśnięcie klawisza w trakcie odliczania zatrzymuje je.
- **Sceny** wykonują kilka poleceń naraz.
- **Reguły** w zakładce *Reguły*: gdy coś się stanie, panel pokaże komunikat, zamiga klawiszem, zagra sygnał na głośniku Sonos lub Chromecast
  albo wykona polecenia. Na przykład po skończonym praniu klawisz pralki miga, aż ktoś go naciśnie, a zimno w pokoju włącza ostrzeżenie.
  Sygnał może się powtarzać, aż ktoś zareaguje.
- **Noc** w *System → Noc*: wspólne godziny, w których panel i wygaszacz są ciemniejsze, a sygnały milczą.
- **Ikona na telefonie:** w menu ⋮ przeglądarki wybierz „Dodaj do ekranu głównego”. Panel dostanie własną ikonę.
- **Logo po włączeniu** w AKP03E rewizji 2 zmienisz w *System → Panel*: na KlikarOS albo własny obrazek. Potem możesz przywrócić logo Ajazz. Ekran na GPIO pokazuje przy starcie KlikarOS albo Twój obrazek.
- **Kopia ustawień** zapisuje się do pliku. Są w niej też klucze urządzeń, hasła i dostęp do kont z modułów, więc przechowuj ją jak hasło.

| Moduł | Co obsługuje | Czego wymaga |
|---|---|---|
| Tuya | gniazdka, listwy, lampy, rolety, ogrzewanie, czujniki; pobór mocy i ustawienia, jakie ma dane urządzenie | zeskanowania raz kodu QR w aplikacji Smart Life |
| Sonoff | gniazdka i przekaźniki w sieci domowej | trybu DIY albo jednorazowego logowania do eWeLink z kluczem z dev.ewelink.cc |
| Sonos | Sonos i IKEA Symfonisk | niczego |
| Chromecast | telewizory i ekrany Google Cast | niczego |
| Spotify | sterowanie odtwarzaniem | konta Premium i własnego Client ID |
| Pogoda | Open-Meteo | nazwy miejscowości |
| Czas i minutniki | stoper, minutniki, data, zegary świata | niczego |
| Kalendarz | Google i Outlook przez adres iCal | adresu iCal |
| Klimatyzacja Gree+ | Gree, część Sinclair i inne z aplikacji Gree+ i EWPE Smart | klimatyzatora w domowym Wi-Fi |
| Klimatyzacja NetHome Plus | Sinclair, Midea i inne z aplikacji NetHome Plus; pobór prądu, wilgotność i dodatkowe funkcje, jeśli ma je model | konta NetHome Plus (e-mail i hasło) |
| Pralka hOn | stan, czas do końca, zużycie prądu i wody oraz uruchamianie programu w urządzeniach Haier, Candy i Hoover | konta hOn (e-mail i hasło) |
| Xiaomi | odkurzacz, kamera (usypianie, monitoring, ustawienia), czujniki, gniazdka, lampy, sceny z Xiaomi Home | konta Xiaomi |

Ze sklepu:

| Moduł | Co obsługuje | Czego potrzebuje |
|---|---|---|
| Home Assistant | to, co masz w Home Assistant | adresu i tokenu |
| Shelly i Tasmota | przekaźniki, światła, rolety, czujniki | niczego, hasła tylko gdy je ustawiono |
| WLED | taśmy LED, jasność i presety | niczego |
| Philips Hue | światła, pokoje, sceny, czujniki | naciśnięcia przycisku na mostku |
| MQTT i Zigbee2MQTT | urządzenia Zigbee i własne tematy | adresu serwera MQTT |
| Telewizor LG, Telewizor Samsung | zasilanie, głośność, źródła, aplikacje | zgody na ekranie telewizora |
| Radio internetowe | stacje na głośnikach Sonos i Chromecast | modułu Sonos albo Chromecast |
| Komputer | włączanie przez sieć i sprawdzanie, czy działa | adresu MAC |
| Pi-hole i AdGuard | blokada reklam, przerwa w blokowaniu | adresu i hasła |
| Jakość powietrza | pomiary GIOŚ | nazwy miejscowości |
| Wywóz śmieci | terminy z kalendarza iCal albo wpisane ręcznie | harmonogramu |
| Ostrzeżenia pogodowe | ostrzeżenia IMGW dla powiatu | nazwy powiatu |
| Codzienne zadania | rzeczy do zrobienia każdego dnia, od rana od nowa | listy zadań |
| Lista zakupów | produkty dopisywane klawiszem, lista w telefonie | niczego, konto Todoist opcjonalnie |
| Kto jest w domu | domownicy rozpoznawani po telefonach w Wi-Fi | telefonów w tej samej sieci |
| Stan internetu | czy działa, czas odpowiedzi, przerwy | niczego |
| Odliczanie dni | dni do wakacji, urodzin, przeglądu | dat |
| Kursy walut | średnie kursy NBP | niczego |
| Odjazdy | najbliższe odjazdy z przystanku | nazwy przystanku |
| Własne adresy | własne adresy HTTP pod klawiszem | adresu |

### Czego nie potrafi

- Google nie udostępnia listy urządzeń z Google Home, dlatego panel łączy się z urządzeniami bezpośrednio.
- Urządzenia Tuya, których panel nie widzi w sieci domowej, oraz te za bramką Zigbee lub Bluetooth działają przez internet, przez konto Smart Life.
- Moduł Sonoff steruje tylko w sieci domowej, więc urządzenie musi mieć w eWeLink włączone sterowanie LAN.
- Moduł hON korzysta z nieoficjalnego połączenia z serwerem Haier, więc może przestać działać po zmianie po ich stronie.
- Albumy Sonos to albumy z ulubionych w aplikacji Sonos, a albumy Spotify to zapisane w bibliotece.
- Moduł Xiaomi nie pokazuje obrazu z kamery. Aby z klawisza sprzątać wybrany pokój, utwórz w aplikacji Xiaomi Home scenę.
- Ostrzeżenia pogodowe pochodzą z Instytutu Meteorologii i Gospodarki Wodnej – Państwowego Instytutu Badawczego i zostały przetworzone.
- Energię zużytą dziś liczy panel, więc obejmuje ona tylko czas, gdy był włączony.
- Starsza rewizja panelu (USB `0300:1001`–`1003`) nie zgłasza puszczenia klawisza, więc nie ma w niej akcji „po przytrzymaniu”.

## Aktualizacje

Po wejściu w konfigurację panel sprawdza, czy na GitHubie jest nowsza wersja. Aktualizację uruchamiasz przyciskiem.
Możesz też włączyć w „System” automatyczną aktualizację o wybranej godzinie (na początku 3:00). Panel czeka z nią, gdy ktoś
go używa albo działa minutnik, i nie wraca sam do wersji, z której się wycofał.
Nowa wersja startuje próbnie: jeśli nie widzi panelu, sieci albo w ogóle nie wstaje, wraca poprzednia. Ustawienia zostają.

**Repozytorium musi być publiczne**, bo panel pobiera wydania i sklep bez logowania.

## Dla właściciela repozytorium

Raz, przed pierwszym wydaniem:

1. *Settings → Secrets and variables → Actions → New repository secret*: nazwa `AJAZZ_KLUCZ`, wartość to klucz prywatny.
   Klucz publiczny jest w `internal/update/klucz-publiczny.txt`. Bez pasującego klucza prywatnego zainstalowane panele
   nie przyjmą aktualizacji, więc zachowaj jego kopię poza GitHubem.
2. *Settings → General → Change visibility*: publiczne.

Potem:

- **Nowa wersja systemu:** dopisz na początku plików [`WERSJA`](WERSJA) (po polsku) i [`WERSJA.en`](WERSJA.en) (po angielsku) nowy numer i opis zmian, a starsze zostaw niżej. Po scaleniu z `main` wydanie zbuduje się i opublikuje samo,
  a poprzednie zniknie, więc na GitHubie leży zawsze tylko najnowsze.
- **Moduły w sklepie:** publikują się same po zmianie w katalogu `modules/` na gałęzi `main`. Zmieniony moduł musi mieć wyższy numer wersji.

Budowanie u siebie (Linux): `os/build.sh 1.0.0`, wynik w `dist/`.

## Więcej

- [Jak działa system](docs/pl/SYSTEM.md)
- [Jak napisać moduł](docs/pl/MODULY.md)

## Autor i licencja

Autor: **Mateusz Barniak** · [barniak.net](https://barniak.net/) · [mateusz@barniak.net](mailto:mateusz@barniak.net)

Całość jest na licencji [Apache 2.0](LICENSE). Możesz jej używać, zmieniać ją i rozpowszechniać, także komercyjnie, pod warunkiem że zachowasz
informację o autorze z pliku [`NOTICE`](NOTICE). Obraz zawiera też [składniki innych autorów](docs/pl/LICENCJE.md).
Nazwy produktów należą do ich właścicieli i służą tylko do opisania zgodności.
Logo Ajazz jest znakiem towarowym firmy Ajazz i nie obejmuje go ta licencja. System używa go tylko do przywrócenia logo w panelu, w którym właściciel je zmienił.
