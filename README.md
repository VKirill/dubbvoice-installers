# DUBBVOICE Game Localization Installers

Open-source Windows WPF installers for free fan-made Russian voiceover mods by **DUBBVOICE** ([dubbvoice.ru](https://dubbvoice.ru/)).

All installers are **strictly local, offline delta patchers**:
- **Zero network requests / zero telemetry / zero auto-updaters**
- **No obfuscation, no packers, no runtime code generation**
- **No administrator privileges required** (unless the game itself is installed in a write-protected folder)
- **Automatic backup & 1-click rollback** (`_RuDubBackup` with SHA-256 verification before and after patching)
- **Zero copyrighted game assets** are included in this repository or in any release archive — installers only apply our newly generated Russian voiceover audio / VCDIFF deltas onto the user's legitimate local copy of the game.

---

## Published Mods on Nexus Mods

| Game | Nexus Mods Page | Release Archive | Installer Executable | Executable SHA-256 |
| --- | --- | --- | --- | --- |
| **Path of Exile 2** (`v2.0.0`) | [nexusmods.com/pathofexile2/mods/65](https://www.nexusmods.com/pathofexile2/mods/65) | `PathOfExile2_RuDub_DUBBVOICE_v2.0.zip` (`3.27 GB`) | `PathOfExile2_RuDub_DUBBVOICE.exe` | `879058c74d399f5a9aba352429716bcbafc722875d8dd8415bc9173784b0bbb2` |
| **Hades** (`v1.0.0`) | [nexusmods.com/hades/mods/265](https://www.nexusmods.com/hades/mods/265) | `Hades_RuDub_DUBBVOICE_v1.0.zip` (`914 MB`) | `Hades_RuDub_DUBBVOICE.exe` | `29f73a4d0c1443fc62d796ef6c3aec25c9550ee800508c7747ae90af009cfdbc` |
| **Disco Elysium: The Final Cut** (`v1.0`) | [nexusmods.com/discoelysium/mods/118](https://www.nexusmods.com/discoelysium/mods/118) | `DUBBVOICE_DiscoElysium_RuDub_v1.0.zip` (`7.49 GB`) | `DiscoElysium_RuDub_DUBBVOICE.exe` | `cf6bb8f6cdd6f3876e53c9a989a15019e5dbb87fbc985a3548dd20dc14e975b8` |

---

## 1. Path of Exile 2 (`path-of-exile-2/Poe2RuDubInstaller/`)

**What it does:**
1. Auto-detects the local Path of Exile 2 folder (Steam `libraryfolders.vdf` / Windows Uninstall registry / Standalone client) via `GameDetector.cs` and verifies the game process is not running.
2. Reads `Bundles2\_.index.bin` and target `.bundle.bin` dialogue bundles using the open-source Oodle decompressor `ooz.dll` (`OozNative.cs`), creates a verified backup in `_RuDubBackup` (`backup_checksums.json`, `patched_checksums.json`, `install_meta.json`), injects Russian `.ogg` clips from `poe2_rudub_pack.bin` (`Bundles2Patcher.cs`), and verifies index read-back.
3. Applies `.vcdiff` audio-only delta patches to `.bk2` video files (`VideoPatcher.cs`) using embedded open-source `xdelta3.exe` (preserving `_RuDubBackup\videos\`).
4. Supports full 1-click rollback (`Uninstall`) with Steam patch detection so an outdated backup is never restored over a newer game patch.

### Build Steps (Windows x64, .NET 10 SDK)
1. Install **.NET 10 SDK** (`win-x64`) and **Visual Studio C++ Build Tools (MSVC)**.
2. Build open-source `ooz.dll` from [`SnosMe/ooz-wasm`](https://github.com/SnosMe/ooz-wasm) (exporting `Kraken_Decompress` with `/O2 /MT`) and place it at `path-of-exile-2/Poe2RuDubInstaller/native/ooz.dll`.
3. Download official open-source `xdelta3.exe` (x64) from [`jmacd/xdelta`](https://github.com/jmacd/xdelta/releases) and place it at `path-of-exile-2/Poe2RuDubInstaller/native/xdelta3.exe`.
4. Compile the single-file WPF installer:
   ```powershell
   cd path-of-exile-2\Poe2RuDubInstaller
   dotnet publish -c Release -r win-x64 --self-contained true -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -o publish
   ```
   Output: `publish\PathOfExile2_RuDub_DUBBVOICE.exe`.

---

## 2. Hades (`hades/HadesRuDubInstaller/`)

**What it does:**
1. Auto-detects the local Hades installation (Steam / Epic / registry) via `GameDetector.cs` and verifies `Hades.exe` is not running.
2. Reads `installer_manifest.json` and applies the 9 `.vcdiff` delta patches in `patches/` (`VO.fsb`, 6 FMOD `.bank` files, and 2 `.sjson` text files) using the open-source NuGet library **`VCDiff` 5.1.0** (`Patcher.cs` — pure managed C#, zero external `.exe`/`.dll` dependencies).
3. Verifies SHA-256 before and after patching, stores untouched originals in `_RuDubBackup`, and supports 1-click rollback.

### Build Steps (Windows x64, .NET 10 SDK)
```powershell
cd hades\HadesRuDubInstaller
dotnet publish -c Release -r win-x64 --self-contained true -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -o publish
```
Output: `publish\Hades_RuDub_DUBBVOICE.exe`.

---

## 3. Disco Elysium: The Final Cut (`disco-elysium/`)

**What it does:**
1. Auto-detects Disco Elysium (Steam / GOG / Epic Games) and checks that `disco.exe` is closed.
2. Reads `dubbvoice_data.pak` (containing 1,718 `.vcdiff` delta patches for Unity Addressables audio bundles) and applies them locally using embedded open-source `xdelta3.exe`, verifying SHA-256 of every original and patched bundle while backing up untouched originals to `_RuDubBackup`.
3. Never modifies `SaveGames` or Steam achievements; supports 1-click rollback.

**Source & verification:**
- `disco-elysium/DiscoElysiumRuDubInstaller.ps1` contains the complete reference WPF installer logic and XAML layout; `disco-elysium/build_delta_pack.py` generates the VCDIFF delta pack.
- The shipped `DiscoElysium_RuDub_DUBBVOICE.exe` (`2.8 MB`) is a compiled, **completely unobfuscated .NET Framework 4.x** C# WPF binary embedding `xdelta3.exe` and `dubbvoice.ico` (can be inspected directly with ILSpy / dnSpy).

---

## 4. Silver Pines ([installer source](silver-pines/SilverPinesRuDubInstaller/))

The installer targets Steam build `27470357` (Windows x64). It verifies the original FMOD bank and two localization bundles against [embedded checksums](silver-pines/SilverPinesRuDubInstaller/original-checksums.json), backs them up in `_RuDubBackup`, and verifies each patched file before replacing the original. Use the same package for rollback. See the [player instructions](silver-pines/LICENSE_PLAYER.txt).

This repository contains source code only. To run the installer, the matching `installer_manifest.json` and `patches/` directory must be beside the executable. No game files, audio, manifests or patches are supplied here.

### Default TEST build (.NET 10 SDK, PowerShell)

Run from the repository root. **Even `-c Release` builds TEST by default.** It accepts only a test manifest (`silver-pines-vcdiff-test-1`).

```powershell
$project = '.\silver-pines\SilverPinesRuDubInstaller'
dotnet publish $project -c Release -r win-x64 --self-contained true -o .\publish\test
```

Output: `publish\test\SilverPines_RuDub_DUBBVOICE_TEST.exe`.

### Player build (1.0, approved manifest required)

Use the original, unedited manifest from the reviewed release package. Verify its SHA-256 against the independently approved **manifest** digest, not the hash of the archive, the executable or the QA report. Do not generate the expected digest from the file being checked.

```powershell
$project = '.\silver-pines\SilverPinesRuDubInstaller'
$manifest = Read-Host 'Path to the approved installer_manifest.json'
$expected = (Read-Host 'Approved manifest SHA-256').Trim().ToLowerInvariant()
$digest = (Get-FileHash -LiteralPath $manifest -Algorithm SHA256 -ErrorAction Stop).Hash.ToLowerInvariant()
if ($digest -cne $expected) { throw 'Manifest SHA-256 mismatch' }
$metadata = Get-Content -LiteralPath $manifest -Raw -Encoding UTF8 | ConvertFrom-Json -ErrorAction Stop
if ($metadata.format -cne 'silver-pines-vcdiff-1' -or $metadata.version -cne '1.0' -or
    $metadata.report_sha256 -cnotmatch '^[0-9a-f]{64}$') { throw 'Not a release manifest' }
dotnet publish $project -c Release -r win-x64 --self-contained true -p:SilverPinesRelease=true -p:ReleaseManifestSha256=$digest -o .\publish\player
```

Output: `publish\player\SilverPines_RuDub_DUBBVOICE.exe`. The player build checks the embedded digest against the exact manifest bytes at startup of each patch operation. Changing the manifest requires a new review and rebuild.

---

## License

Installer source code in this repository is licensed under the **MIT License** (see [LICENSE](LICENSE)).
Third-party open-source tools used during build:
- **ooz** (`SnosMe/ooz-wasm`, GPLv3)
- **xdelta3** (`jmacd/xdelta`, Apache-2.0)
- **VCDiff** (NuGet `VCDiff` 5.1.0, MIT)
