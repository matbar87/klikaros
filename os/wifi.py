"""Wypakowuje oprogramowanie kart Wi-Fi z Zero W, Zero 2 W i Pi 3: wifi.py <repo> <wersja> <katalog>.

Te same pliki mają po kilka nazw, po jednej dla każdej płytki, więc treść zapisuje raz, a reszta to dowiązania.
"""
import os, posixpath, re, subprocess, sys

repo, rev, out = sys.argv[1:]
DIR = "debian/added-firmware/brcm/"
WANT = re.compile(r"brcmfmac((43430|43430b0|43436|43436s)-sdio(\.raspberrypi,(model-zero-(2-)?w|3-model-b))?|43455-sdio(\.raspberrypi,3-model-[ab]-plus)?)\.(bin|clm_blob|txt)$")
ALTERNATIVE = {"cyfmac43455-sdio.bin": "cyfmac43455-sdio-standard.bin"}  # w Debianie wybiera to update-alternatives


def git(*a):
    return subprocess.run(["git", "-C", repo, *a], check=True, stdout=subprocess.PIPE).stdout


def read(path):
    head, name = posixpath.split(path)
    mode, _, sha = git("ls-tree", rev, posixpath.join(head, ALTERNATIVE.get(name, name))).split()[:3]
    data = git("cat-file", "blob", sha.decode())
    if mode == b"120000":  # dowiązanie
        return read(posixpath.normpath(posixpath.join(head, data.decode())))
    return sha, data


seen = {}
for path in sorted(git("ls-tree", "--name-only", rev, DIR).decode().split(), key=lambda p: (len(p), p)):
    name = posixpath.basename(path)
    if WANT.search(name):
        sha, data = read(path)
        if sha in seen:
            os.symlink(seen[sha], os.path.join(out, name))
        else:
            seen[sha] = name
            with open(os.path.join(out, name), "wb") as f:
                f.write(data)
for name in ("43430-sdio.raspberrypi,3-model-b", "43455-sdio.raspberrypi,3-model-a-plus", "43455-sdio.raspberrypi,3-model-b-plus"):
    for kind in ("bin", "clm_blob", "txt"):
        assert os.path.exists(os.path.join(out, f"brcmfmac{name}.{kind}")), (name, kind)
