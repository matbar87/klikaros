#!/bin/bash
# Buduje cały system: obraz karty SD i paczkę aktualizacji.
# Użycie: os/build.sh <wersja>     Wynik: dist/
set -euo pipefail
cd "$(dirname "$0")/.."
. os/versions.sh
VERSION=${1:?podaj wersję, np. 1.0.0}; VERSION=${VERSION#v}
B=$PWD/build D=$PWD/dist
export SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}
mkdir -p "$B" "$D"

# Pliki z repozytoriów Raspberry Pi. Git sam sprawdza, że odpowiadają przypiętej wersji.
clone() { # katalog url wersja
  [ -d "$1/.git" ] || git init -q "$1"
  git -C "$1" cat-file -e "$3^{commit}" 2>/dev/null && return
  git -C "$1" remote add origin "$2" 2>/dev/null || true
  git -C "$1" fetch -q --depth 1 --filter=blob:none origin "$3"
}
FW=${FIRMWARE_GIT:-$B/firmware} WF=${WIFI_GIT:-$B/wifi-firmware} BF=${BT_GIT:-$B/bt-firmware}
os/deps.sh >"$B/deps.log" 2>&1 &
deps=$!
clone "$FW" https://github.com/raspberrypi/firmware.git "$RPI_FIRMWARE_REV" & c1=$!
clone "$WF" https://github.com/RPi-Distro/firmware-nonfree.git "$WIFI_FIRMWARE_REV" & c2=$!
clone "$BF" https://github.com/RPi-Distro/bluez-firmware.git "$BT_FIRMWARE_REV" & c3=$!
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 go build -trimpath \
  -ldflags "-s -w -X main.version=$VERSION -X main.built=$SOURCE_DATE_EPOCH" -o "$B/ajazz-arm" ./cmd/ajazz & go=$!
wait $c1; wait $c2; wait $c3; wait $go; wait $deps || { cat "$B/deps.log"; exit 1; }
fw() { git -C "$FW" show "$RPI_FIRMWARE_REV:$1"; }

# --- system w pamięci ---
R=$B/rootfs; rm -rf "$R"; mkdir -p "$R"/{bin,dev,proc,sys,run,tmp,boot,data,lib/modules,lib/firmware/brcm}
cp -a os/rootfs/. "$R/"
chmod -R u=rwX,go=rX "$R"
install -m755 "$B/deps/busybox" "$B/deps/wpa_supplicant" "$R/bin/"
install -m755 "$B/ajazz-arm" "$R/bin/ajazz"
ln -s bin "$R/sbin"; ln -s ../run/resolv.conf "$R/etc/resolv.conf"; ln -s bin/busybox "$R/init"
for a in $(cat os/applets.txt); do ln -s busybox "$R/bin/$a"; done

MODULES="brcmfmac-wcc brcmfmac-cyw brcmfmac-bca brcmfmac cdc_ether rndis_host r8152 asix ax88179_178a"
for v in "$KERNEL_VERSION+" "$KERNEL_VERSION-v7+"; do
  m=$R/lib/modules/$v; mkdir -p "$m"
  fw "modules/$v/modules.dep" >"$B/modules.dep"
  unpack() { # lista modułów w kolejności ładowania
    : >"$m/$1"
    while read -r p; do
      n=$(basename "$p" .xz)
      [ -e "$m/$n" ] || fw "modules/$v/$p" | xz -d >"$m/$n"
      echo "$n" >>"$m/$1"
    done <"$B/lista"
  }
  python3 -I os/moduly.py "$B/modules.dep" $MODULES >"$B/lista"; unpack kolejnosc
  python3 -I os/moduly.py "$B/modules.dep" hci_uart >"$B/lista"; unpack bluetooth # ładowane dopiero, gdy moduł o to poprosi
  python3 -I os/moduly.py "$B/modules.dep" spi-bcm2835 spidev >"$B/lista"; unpack spi # tylko gdy jest ekran na GPIO
done

python3 -I os/wifi.py "$WF" "$WIFI_FIRMWARE_REV" "$R/lib/firmware/brcm"
bt() { git -C "$BF" show "$BT_FIRMWARE_REV:debian/firmware/$1" >"$R/lib/firmware/brcm/$2.hcd"; }
bt broadcom/BCM43430A1.hcd BCM43430A1; bt broadcom/BCM43430B0.hcd BCM43430B0; bt broadcom/BCM4345C0.hcd BCM4345C0
bt synaptics/SYN43430A1.hcd BCM43430A1.raspberrypi,model-zero-2-w; bt synaptics/SYN43430B0.hcd BCM43430B0.raspberrypi,model-zero-2-w
cp os/regdb/regulatory.db os/regdb/regulatory.db.p7s "$R/lib/firmware/" # bez niej jądro pomija kod kraju i kanały 12-13

find "$R" -exec touch -hd "@$SOURCE_DATE_EPOCH" {} +
(cd "$R" && find . | LC_ALL=C sort | cpio -o -H newc -R 0:0 --reproducible --quiet | gzip -9n) >"$B/initramfs"

# --- paczka aktualizacji ---
P=$B/paczka; rm -rf "$P"; mkdir -p "$P"
cp "$B/initramfs" "$P/"
echo "$VERSION" >"$P/version.txt"
echo "console=tty1 quiet consoleblank=60 panic=10 net.ifnames=0" >"$P/cmdline.txt"
for f in kernel.img kernel7.img bcm27{08-rpi-zero-w,08-rpi-b-rev1,08-rpi-b,08-rpi-b-plus,09-rpi-2-b,10-rpi-2-b,10-rpi-zero-2-w,10-rpi-3-b,10-rpi-3-b-plus}.dtb; do fw "boot/$f" >"$P/$f"; done
for f in "$P"/*.dtb; do python3 -I os/spi.py "$f"; done
tar -C "$P" --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$SOURCE_DATE_EPOCH" -cf "$D/system-$VERSION.tar" $(ls "$P")

# --- obraz karty ---
F=$B/boot; rm -rf "$F" "$B/dane"; mkdir -p "$F/a" "$F/b" "$B/dane"
for f in bootcode.bin start.elf fixup.dat LICENCE.broadcom COPYING.linux; do fw "boot/$f" >"$F/$f"; done
mkdir "$F/licencje"
git -C "$WF" show "$WIFI_FIRMWARE_REV:debian/copyright" >"$F/licencje/wifi.txt"
for l in broadcom/LICENSE.cypress synaptics/LICENSE.synaptics; do git -C "$BF" show "$BT_FIRMWARE_REV:debian/firmware/$l" >"$F/licencje/bluetooth-${l##*.}.txt"; done
cp os/regdb/LICENSE "$F/licencje/wireless-regdb.txt"; cp docs/LICENSES.md LICENSE NOTICE "$F/licencje/"; cp docs/pl/LICENCJE.md "$F/licencje/"
cp os/boot/* "$F/"; cp "$P"/* "$F/a/"
echo "$(cat "$P/cmdline.txt") ajazz.slot=a" >"$F/a/cmdline.txt"
BOOT_MB=256 DATA_MB=64
rm -f "$B/fat.img" "$B/ext4.img"
truncate -s ${BOOT_MB}M "$B/fat.img"; truncate -s ${DATA_MB}M "$B/ext4.img"
mkfs.vfat -F 32 -h 8192 -n KLIKAROS -i 414A415A "$B/fat.img" >/dev/null
MTOOLS_SKIP_CHECK=1 mcopy -s -m -i "$B/fat.img" "$F"/* ::/
mke2fs -q -t ext4 -L klikaros-dane -m 0 -E root_owner=0:0 -d "$B/dane" "$B/ext4.img"
I=$D/klikaros-$VERSION.img
python3 -I os/karta.py "$I" "$B/fat.img" "$B/ext4.img"
(cd "$D" && rm -f "$(basename "$I").zip" && zip -q "$(basename "$I").zip" "$(basename "$I")" && rm "$I")
ls -la "$D"
