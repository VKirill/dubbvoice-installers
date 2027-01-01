"""Сборка архива 1.0 или проверка пилота 1.1 на Linux x86-64 без сети."""
import argparse
import gzip
import hashlib
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tarfile
import tempfile

HERE = Path(__file__).resolve().parent
GAME = HERE.parents[1]
sys.path.insert(0, str(GAME / "scripts"))
import installer_pack as pack
import update_pack
from test_linux import BINARY, FOLDER, MANIFEST, smoke

SOURCES = ("go.mod", "main.go", "ui.h", "ui.c", "files.go", "steam.go", "install.go",
           "vcdiff.go", "installer_test.go")


def payload(source, dest, *, pilot_sha256=None):
    expected = MANIFEST if pilot_sha256 is None else pilot_sha256
    manifest = update_pack.checked_inside(source, pack.MANIFEST, max_bytes=update_pack.MAX_MANIFEST_BYTES)
    if pack.sha(manifest) != expected:
        raise ValueError("Контрольная сумма манифеста Silver Pines не совпала")
    raw, data, patches = update_pack.load_pack(source)
    if hashlib.sha256(raw).hexdigest() != expected:
        raise ValueError("Манифест изменился во время проверки")
    if pilot_sha256 is None:
        if data["version"] != "2.0" or len(data["files"]) != 4:
            raise ValueError("Для выпуска нужен манифест Silver Pines 2.0 из четырёх файлов")
    elif data["version"] != "1.1":
        raise ValueError("Для пилота нужен манифест Silver Pines 1.1")

    dest.mkdir()
    (dest / pack.MANIFEST).write_bytes(raw)
    for entry, (name, path) in zip(data["files"], patches, strict=True):
        target = dest / name
        shutil.copyfile(path, target)
        if target.stat().st_size != entry["delta_bytes"] or pack.sha(target) != entry["delta_sha256"]:
            raise ValueError(f"Bad patch: {name}")
    if pilot_sha256 is None:
        avatar = GAME.parent / "disco-elysium/installer/assets/voxy_avatar.png"
        shutil.copyfile(avatar, dest / avatar.name)
    return data["files"]


def go_license():
    goroot = Path(subprocess.check_output(["go", "env", "GOROOT"], text=True).strip())
    if (goroot / "LICENSE").is_file():
        return goroot / "LICENSE"
    # Ubuntu packages the BSD notice with the Go source package.
    return Path("/usr/share/doc") / ("golang-" + goroot.name.removeprefix("go-") + "-src/copyright")


def build(source, original, out=None, *, pilot_sha256=None):
    pilot = pilot_sha256 is not None
    if (pilot and out is not None) or (not pilot and out is None):
        raise ValueError("Укажите либо архив 1.0, либо --pilot-sha256 для проверки 1.1")
    if (sys.platform, platform.machine()) != ("linux", "x86_64") or not os.geteuid():
        raise ValueError("Use an unprivileged Linux x86-64 build account")
    if not pilot:
        if out.exists() or out.is_symlink() or out.name != FOLDER + ".tar.gz":
            raise ValueError(f"Choose a new path ending in {FOLDER}.tar.gz")
        out.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=None if pilot else out.parent) as tmp:
        work = Path(tmp).absolute()
        files = payload(source, work / "payload", pilot_sha256=pilot_sha256)
        # Тесты и исполняемый файл должны принимать один и тот же проверенный набор.
        pin = pilot_sha256 if pilot else MANIFEST
        (work / "manifest_pin.go").write_text(
            f'package main\n\nconst manifestSum = "{pin}"\nconst manifestFileCount = {len(files)}\n',
            encoding="ascii",
        )
        for name in SOURCES:
            shutil.copyfile(HERE / name, work / name)
        exe = work / BINARY
        env = dict(os.environ, GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local", CGO_ENABLED="1")
        subprocess.run(["go", "test", "-v", "-count=1", "."], cwd=work, env=env, check=True)
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w",
                        "-o", str(exe), "."], cwd=work, env=env, check=True)
        smoke(exe, files, original)
        if pilot:
            smoke(exe, files, original, extended=True)
            return
        lic = source / pack.LICENSE
        if not lic.is_file():
            lic = HERE.parent / "LICENSE_PLAYER.txt"
        members = {BINARY: exe, "README.txt": HERE / "README.txt",
                   pack.LICENSE: lic, "LICENSE_GO.txt": go_license()}
        archive = work / out.name
        with gzip.GzipFile(filename=archive, mode="xb", compresslevel=1, mtime=0) as stream:
            with tarfile.open(fileobj=stream, mode="w") as tar:
                for name, path in members.items():
                    info = tarfile.TarInfo(FOLDER + "/" + name)
                    info.mode = 0o755 if name == BINARY else 0o644
                    info.size = path.stat().st_size
                    with path.open("rb") as f:
                        tar.addfile(info, f)
        os.link(archive, out)  # fail if a parallel build won the name
    print(out.name, out.stat().st_size, pack.sha(out))


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("pack", type=Path)
    cli.add_argument("original", type=Path)
    mode = cli.add_mutually_exclusive_group(required=True)
    mode.add_argument("output", type=Path, nargs="?")
    mode.add_argument("--pilot-sha256", help="Проверить комплект 1.1 на копии без создания архива")
    args = cli.parse_args()
    build(args.pack, args.original, args.output.absolute() if args.output else None,
          pilot_sha256=args.pilot_sha256)
