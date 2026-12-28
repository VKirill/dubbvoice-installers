#!/usr/bin/env python3
"""
Build zero-originals binary delta pack (xdelta3) for DiscoElysiumRuDubInstaller.
Takes:
  --orig-dir     directory with clean original English .bundle files
  --patched-dir  directory with patched Russian .bundle files
  --out-dir      output installer directory (creates patches/*.vcdiff + installer_manifest.json)
  --xdelta       path to xdelta3 binary
  --version      installer version string
  --clips        number of dubbed clips included
"""
import argparse
import hashlib
import json
import os
import subprocess
from concurrent.futures import ProcessPoolExecutor, as_completed


def sha256_file(path: str) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest().upper()


def build_one_bundle(args_tuple):
    name, orig_dir, patched_dir, patches_dir, xdelta, level = args_tuple
    orig_p = os.path.join(orig_dir, name)
    patched_p = os.path.join(patched_dir, name)
    if not os.path.exists(orig_p):
        raise FileNotFoundError(f"Original bundle missing: {orig_p}")
    orig_sha = sha256_file(orig_p)
    patched_sha = sha256_file(patched_p)
    if orig_sha == patched_sha:
        return None
    patch_file = f"{name}.vcdiff"
    patch_p = os.path.join(patches_dir, patch_file)
    # The default application header exposes local production paths to players.
    subprocess.check_call([xdelta, "-e", "-A", "-f", f"-{level}", "-s", orig_p, patched_p, patch_p])

    # Verify round-trip decode
    verify_p = patch_p + ".verify"
    subprocess.check_call([xdelta, "-d", "-f", "-s", orig_p, patch_p, verify_p])
    verify_sha = sha256_file(verify_p)
    os.remove(verify_p)
    if verify_sha != patched_sha:
        raise RuntimeError(f"Round-trip SHA mismatch for {name}!")

    return {
        "bundle_name": name,
        "patch_file": patch_file,
        "patch_bytes": os.path.getsize(patch_p),
        "orig_sha256": orig_sha,
        "patched_sha256": patched_sha,
    }


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--orig-dir", required=True)
    ap.add_argument("--patched-dir", required=True)
    ap.add_argument("--out-dir", required=True)
    ap.add_argument("--xdelta", default="xdelta3")
    ap.add_argument("--version", default="1.0.0")
    ap.add_argument("--clips", type=int, default=0)
    ap.add_argument("--workers", type=int, default=6)
    ap.add_argument("--level", type=int, default=6)
    args = ap.parse_args()

    patches_dir = os.path.join(args.out_dir, "patches")
    os.makedirs(patches_dir, exist_ok=True)

    names = [n for n in sorted(os.listdir(args.patched_dir)) if n.endswith(".bundle")]
    tasks = [(n, args.orig_dir, args.patched_dir, patches_dir, args.xdelta, args.level) for n in names]

    bundles = []
    done = 0
    with ProcessPoolExecutor(max_workers=max(1, args.workers)) as ex:
        futs = [ex.submit(build_one_bundle, t) for t in tasks]
        for fut in as_completed(futs):
            res = fut.result()
            done += 1
            if res is not None:
                bundles.append(res)
            if done % 25 == 0 or done == len(tasks):
                print(f"  delta progress: {done}/{len(tasks)} (changed={len(bundles)})", flush=True)

    bundles.sort(key=lambda b: b["bundle_name"])

    manifest = {
        "game": "Disco Elysium: The Final Cut",
        "version": args.version,
        "total_dubbed_clips": args.clips,
        "bundles": bundles,
    }
    manifest_p = os.path.join(args.out_dir, "installer_manifest.json")
    with open(manifest_p, "w", encoding="utf-8") as f:
        json.dump(manifest, f, ensure_ascii=False, indent=2)
    total_mb = sum(b["patch_bytes"] for b in bundles) / (1024 * 1024)
    print(f"Built {len(bundles)} verified delta patches ({total_mb:.2f} MB) -> {manifest_p}")


if __name__ == "__main__":
    main()
