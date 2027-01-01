"""Independent check of the actual tarball. Never accepts a live game path."""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import time

BINARY = "silver-pines-ru"
FOLDER = "SilverPines_RuDub_SteamDeck_DUBBVOICE_v2.0"
# Сборщик использует эту сумму для выпуска 2.0, а не для проверки пилота.
MANIFEST = "6c4c9d850af00ab20f55b52b5943227f428371aecf25e4f580527b6ebfac7a32"


def sha(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def check(ok, message):
    if not ok:
        raise RuntimeError(message)


def verify(root, files, kind):
    for entry in files:
        p = root / entry["path"]
        actual = sha(p)
        check(actual == entry[kind + "_sha256"] and p.stat().st_size == entry[kind + "_bytes"], p)
        print(kind, p.name, actual, flush=True)


def smoke(exe, files, original, extended=False):
    with tempfile.TemporaryDirectory(prefix="silver-pines-test-") as tmp:
        home = Path(tmp)
        client = home / ".var/app/com.valvesoftware.Steam/.local/share/Steam"
        library = home / "SD Card/SteamLibrary"
        apps = library / "steamapps"
        (client / "steamapps").mkdir(parents=True)
        (client / "steamapps/libraryfolders.vdf").write_text(
            f'"libraryfolders" {{ "1" {{ "path" "{library}" }} }}'
        )
        config = client / "userdata/123/config/localconfig.vdf"
        config.parent.mkdir(parents=True)
        nested = b'\t\t"UserConfig"\n\t\t{\n\t\t\t"LaunchOptions"\t\t"-nested"\n\t\t}\n'
        clean_config = b'"apps"\n{\n\t"2333000"\n\t{\n' + nested + b'\t}\n}\n'
        config.write_bytes(clean_config)
        root = apps / "common/Проба Silver Pines"
        saved = root / "_RuDubBackup"
        acf = apps / "appmanifest_2333000.acf"
        record = ('"AppState" { "appid" "2333000" "buildid" "27470357" '
                  '"installdir" "Проба Silver Pines" "StateFlags" "4" }')
        root.mkdir(parents=True)
        (root / "Carpenter.exe").touch()
        acf.write_text(record)
        for f in files:
            dest = root / f["path"]
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(original / dest.name, dest)
        env = dict(HOME=tmp, PATH="/usr/bin:/bin", LANG="C.UTF-8")

        def run(action, reject=None):
            args = [exe, "--" + action]
            if action != "find":
                args.append(root)
            started = time.monotonic()
            r = subprocess.run(args, env=env, cwd=home, capture_output=True, text=True, timeout=180)
            ok = r.returncode == 0 if reject is None else r.returncode == 1 and reject in r.stderr
            check(ok, (action, r.returncode, r.stdout, r.stderr))
            print(action, "OK" if reject is None else f"blocked: {reject}",
                  f"{time.monotonic()-started:.2f}s", flush=True)
            return r.stdout

        verify(root, files, "original")
        check(str(root) in run("find").splitlines(), "Flatpak not found")
        run("verify")
        smallest = min(files, key=lambda entry: entry["original_bytes"])
        small = root / smallest["path"]
        if extended:
            # Другой buildid не должен блокировать проверку/установку при совпадении реальных файлов.
            acf.write_text(record.replace("27470357", "99999999"))
            run("verify")
            acf.write_text(record.replace('"StateFlags" "4"', '"StateFlags" "1026"'))
            run("install", "Загрузки")
            acf.write_text(record)
            with subprocess.Popen(["Carpenter.exe", "20"], executable="/bin/sleep") as fake:
                try:
                    run("install", "запущена")
                finally:
                    fake.terminate()
            lock = os.open(root, os.O_RDONLY)
            try:
                fcntl.flock(lock, fcntl.LOCK_EX)
                run("install", "заблокировать")
            finally:
                os.close(lock)
            moved = home / "moved"
            small.parent.rename(moved)
            small.parent.symlink_to(moved)
            run("install", "без ссылок")
            small.parent.rename(home / "link")
            moved.rename(small.parent)
            data = small.read_bytes()
            small.write_bytes(bytes([data[0] ^ 1]) + data[1:])
            run("install", "Файл изменён")
            small.write_bytes(data)
            check(not saved.exists(), "unexpected backup before commit")

        run("install")
        verify(root, files, "patched")
        verify(saved, files, "original")
        installed = config.read_bytes()
        check(installed.count(b"winhttp=n,b") == 1, "missing or duplicate Steam override")
        check(nested in installed and installed.count(b'"LaunchOptions"') == 2, "wrong Steam section")
        if extended:
            ino = saved.stat().st_ino
            run("install")
            check(saved.stat().st_ino == ino, "backup replaced")
            check(config.read_bytes().count(b"winhttp=n,b") == 1, "duplicate Steam override")
            run("verify")
            saved.rename(home / "away")
            run("install", "нет резервной копии")
            (home / "away").rename(saved)
            note = saved / "unrelated.txt"
            note.write_text("owner")
            run("restore", "Посторонний файл")
            check(note.read_text() == "owner", "unrelated file lost")
            note.rename(home / "owner")
            meta = saved / "install_meta.json"
            saved_meta = meta.read_bytes()
            meta.write_bytes(b"{}")
            run("restore", "резервная копия")
            meta.write_bytes(saved_meta)
            state = saved / "steam_launch_options.json"
            saved_state = state.read_bytes()
            incomplete = json.loads(saved_state)
            incomplete.pop("entries")
            for invalid in (incomplete, dict(incomplete, entries=None), dict(incomplete, entries=[])):
                state.write_text(json.dumps(invalid))
                run("restore", state.name)
                check(saved.stat().st_ino == ino, "backup replaced after rejected restore")
                check(config.read_bytes() == installed, "Steam config changed on rejected restore")
            state.write_bytes(saved_state)
            backup_small = saved / smallest["path"]
            backup_small.write_bytes(b"wrong")
            run("restore", "Файл изменён")
            shutil.copyfile(original / small.name, backup_small)
            acf.write_text(record.replace("27470357", "99999999"))
            run("verify")
            acf.write_text(record)
            verify(root, files, "patched")
            # При четырёх файлах три оригинала ещё не означают полный откат.
            for entry in files:
                if entry != smallest:
                    path = root / entry["path"]
                    shutil.copyfile(original / path.name, path)
            run("verify", "не завершена")
        run("restore")
        verify(root, files, "original")
        check(config.read_bytes() == clean_config, "Steam config not restored")
        check(not saved.exists() and not list(root.glob(".silver-pines-*")), "leftover backup/stage")
        if extended:
            run("install")
            verify(root, files, "patched")
            user_options = b'\t\t"LaunchOptions"\t\t"WINEDLLOVERRIDES=d3d11=n,b %command% -windowed"\n'
            edited = clean_config.replace(nested, nested + user_options)
            config.write_bytes(edited)
            run("install")
            merged = config.read_bytes()
            check(merged.count(b"WINEDLLOVERRIDES=") == 1 and b"winhttp=n,b;d3d11=n,b" in merged,
                  "Steam override lost or shadowed on reinstall")
            run("install")
            check(config.read_bytes() == merged, "reinstall changed merged Steam options")
            run("restore")
            verify(root, files, "original")
            check(config.read_bytes() == edited, "latest Steam options not restored after reinstall")
            check(not saved.exists(), "backup not removed")
        print(f"PASS: verified {len(files)} files and rollback", flush=True)


def verify_archive(archive, manifest, original):
    check(sha(manifest) == MANIFEST, "unexpected manifest")
    files = json.loads(manifest.read_bytes())["files"]
    allowed = {FOLDER + "/" + n for n in (BINARY, "README.txt", "LICENSE_GO.txt", "LICENSE_FAN_DUB.txt")}
    with tempfile.TemporaryDirectory() as tmp:
        with tarfile.open(archive, "r:gz") as tar:
            check(len(tar.getmembers()) == 4 and set(tar.getnames()) == allowed, "unexpected members")
            for entry in tar.getmembers():
                check(entry.isfile() and entry.mode == (0o755 if entry.name.endswith("/" + BINARY) else 0o644),
                      "unexpected member type or mode")
                tar.extract(entry, path=tmp, filter="data")
        folder = Path(tmp) / FOLDER
        check((folder / "LICENSE_FAN_DUB.txt").stat().st_size > 0, "empty license")
        exe = folder / BINARY
        with exe.open("rb") as f:
            check(f.read(4) == b"\x7fELF", "not a Linux executable")
        smoke(exe, files, original, extended=True)


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("archive", type=Path)
    cli.add_argument("manifest", type=Path)
    cli.add_argument("original", type=Path)
    args = cli.parse_args()
    verify_archive(args.archive, args.manifest, args.original)
