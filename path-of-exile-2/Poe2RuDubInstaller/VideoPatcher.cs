using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;
using System.Text.Json;

namespace Poe2RuDubInstaller;

public sealed class VideoDeltaEntry
{
    public string RelPath { get; set; } = "";
    public string OrigSha256 { get; set; } = "";
    public long OrigSize { get; set; }
    public string PatchedSha256 { get; set; } = "";
    public long PatchedSize { get; set; }
    public long DeltaOffset { get; set; }
    public long DeltaSize { get; set; }
}

public sealed class VideoPackManifest
{
    public string Version { get; set; } = "1.2.0";
    public string PackFile { get; set; } = "poe2_rudub_videos.bin";
    public string PackSha256 { get; set; } = "";
    public int TotalVideos { get; set; }
    public List<VideoDeltaEntry> Entries { get; set; } = new();
}

public sealed class VideoBackupEntry
{
    public string OrigSha256 { get; set; } = "";
    public string PatchedSha256 { get; set; } = "";
}

public sealed record VideoInstallResult(
    int PatchedVideos,
    int AlreadyPatched,
    int SkippedUpdated,
    int MissingInGame
);

public sealed record VideoUninstallResult(
    int RestoredVideos,
    int SkippedSteamUpdated
);

public static class VideoPatcher
{
    public const string VideoBackupChecksumsFile = "video_backup_checksums.json";
    public const string VideoBackupSubdir = "videos";

    private static string EnsureXdelta3()
    {
        string outPath = Path.Combine(Path.GetTempPath(), "dubbvoice_xdelta3_v12.exe");
        if (File.Exists(outPath) && new FileInfo(outPath).Length > 100000)
            return outPath;

        var asm = Assembly.GetExecutingAssembly();
        string? resName = null;
        foreach (string n in asm.GetManifestResourceNames())
        {
            if (n.EndsWith("xdelta3.exe", StringComparison.OrdinalIgnoreCase))
            {
                resName = n;
                break;
            }
        }
        if (resName == null)
            throw new FileNotFoundException("Embedded resource xdelta3.exe not found inside installer.");

        using var s = asm.GetManifestResourceStream(resName)
            ?? throw new InvalidDataException($"Cannot open embedded resource {resName}");
        string tmp = outPath + "." + Guid.NewGuid().ToString("N") + ".tmp";
        using (var fs = File.Create(tmp))
            s.CopyTo(fs);
        File.Move(tmp, outPath, overwrite: true);
        return outPath;
    }

    private static string Sha256File(string path)
    {
        using var sha = SHA256.Create();
        using var fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read, 1 << 20);
        return Convert.ToHexString(sha.ComputeHash(fs)).ToLowerInvariant();
    }

    public static bool HasVideoPack(string packDir, DubPackManifest? mainManifest = null)
    {
        string mf = mainManifest?.VideoManifestFile ?? "video_manifest.json";
        string pf = mainManifest?.VideoPackFile ?? "poe2_rudub_videos.bin";
        return File.Exists(Path.Combine(packDir, mf)) && File.Exists(Path.Combine(packDir, pf));
    }

    public static int CountPackVideos(string packDir, DubPackManifest? mainManifest = null)
    {
        string mf = Path.Combine(packDir, mainManifest?.VideoManifestFile ?? "video_manifest.json");
        if (!File.Exists(mf)) return 0;
        try
        {
            var vm = JsonSerializer.Deserialize<VideoPackManifest>(File.ReadAllText(mf),
                new JsonSerializerOptions { PropertyNameCaseInsensitive = true });
            return vm?.Entries?.Count ?? vm?.TotalVideos ?? 0;
        }
        catch { return 0; }
    }

    public static VideoInstallResult Install(
        string gameDir,
        string packDir,
        DubPackManifest mainManifest,
        Action<int, int, string>? progress = null,
        int basePct = 0,
        int spanPct = 100)
    {
        string manifestPath = Path.Combine(packDir, mainManifest.VideoManifestFile);
        string packPath = Path.Combine(packDir, mainManifest.VideoPackFile);
        if (!File.Exists(manifestPath) || !File.Exists(packPath))
            return new VideoInstallResult(0, 0, 0, 0);

        var vman = JsonSerializer.Deserialize<VideoPackManifest>(File.ReadAllText(manifestPath),
            new JsonSerializerOptions { PropertyNameCaseInsensitive = true })
            ?? throw new InvalidDataException("Invalid video_manifest.json");

        if (vman.Entries.Count == 0)
            return new VideoInstallResult(0, 0, 0, 0);

        string xdeltaExe = EnsureXdelta3();
        string backupRoot = Path.Combine(gameDir, Bundles2Patcher.BackupDirName);
        string vidBakDir = Path.Combine(backupRoot, VideoBackupSubdir);
        Directory.CreateDirectory(vidBakDir);

        string bakJsonPath = Path.Combine(backupRoot, VideoBackupChecksumsFile);
        var bakMap = File.Exists(bakJsonPath)
            ? (JsonSerializer.Deserialize<Dictionary<string, VideoBackupEntry>>(File.ReadAllText(bakJsonPath)) ?? new())
            : new Dictionary<string, VideoBackupEntry>();

        int patched = 0, already = 0, skippedUpd = 0, missing = 0;
        string tmpDelta = Path.Combine(Path.GetTempPath(), $"dubbvoice_vdelta_{Guid.NewGuid():N}.vcdiff");

        try
        {
            using var packFs = new FileStream(packPath, FileMode.Open, FileAccess.Read, FileShare.Read, 1 << 20);
            byte[] buf = new byte[1 << 20];

            for (int i = 0; i < vman.Entries.Count; i++)
            {
                var e = vman.Entries[i];
                int pct = basePct + (int)Math.Round(spanPct * ((i + 1.0) / vman.Entries.Count));
                string relNorm = e.RelPath.Replace('/', Path.DirectorySeparatorChar);
                string livePath = Path.Combine(gameDir, relNorm);

                if (i == 0 || (i + 1) % 10 == 0 || i + 1 == vman.Entries.Count)
                    progress?.Invoke(pct, 100, $"Озвучка видеороликов: {i + 1}/{vman.Entries.Count} ({Path.GetFileName(relNorm)})");

                if (!File.Exists(livePath))
                {
                    missing++;
                    continue;
                }

                string curSha = Sha256File(livePath);
                if (string.Equals(curSha, e.PatchedSha256, StringComparison.OrdinalIgnoreCase))
                {
                    already++;
                    continue;
                }

                string bakPath = Path.Combine(vidBakDir, relNorm);
                string sourceOrigPath;

                if (string.Equals(curSha, e.OrigSha256, StringComparison.OrdinalIgnoreCase))
                {
                    // Clean original on disk — back it up first if backup absent/stale
                    Directory.CreateDirectory(Path.GetDirectoryName(bakPath)!);
                    if (!File.Exists(bakPath) || !string.Equals(Sha256File(bakPath), e.OrigSha256, StringComparison.OrdinalIgnoreCase))
                        File.Copy(livePath, bakPath, overwrite: true);
                    bakMap[e.RelPath] = new VideoBackupEntry
                    {
                        OrigSha256 = e.OrigSha256.ToLowerInvariant(),
                        PatchedSha256 = e.PatchedSha256.ToLowerInvariant(),
                    };
                    sourceOrigPath = bakPath;
                }
                else if (File.Exists(bakPath) && string.Equals(Sha256File(bakPath), e.OrigSha256, StringComparison.OrdinalIgnoreCase))
                {
                    // Re-patching from verified original backup
                    sourceOrigPath = bakPath;
                }
                else
                {
                    // Steam updated this specific .bk2 — skip gracefully, never corrupt
                    skippedUpd++;
                    continue;
                }

                // Extract .vcdiff slice to temp file
                packFs.Seek(e.DeltaOffset, SeekOrigin.Begin);
                using (var df = File.Create(tmpDelta))
                {
                    long rem = e.DeltaSize;
                    while (rem > 0)
                    {
                        int n = packFs.Read(buf, 0, (int)Math.Min(buf.Length, rem));
                        if (n <= 0) throw new EndOfStreamException($"Truncated video delta pack at {e.RelPath}");
                        df.Write(buf, 0, n);
                        rem -= n;
                    }
                }

                string tmpOut = livePath + ".rudub.tmp";
                try
                {
                    var psi = new ProcessStartInfo(xdeltaExe)
                    {
                        UseShellExecute = false,
                        CreateNoWindow = true,
                        RedirectStandardError = true,
                        RedirectStandardOutput = true,
                    };
                    psi.ArgumentList.Add("-f");
                    psi.ArgumentList.Add("-d");
                    psi.ArgumentList.Add("-s");
                    psi.ArgumentList.Add(sourceOrigPath);
                    psi.ArgumentList.Add(tmpDelta);
                    psi.ArgumentList.Add(tmpOut);

                    using var proc = Process.Start(psi) ?? throw new InvalidOperationException("Failed to launch xdelta3");
                    string err = proc.StandardError.ReadToEnd();
                    proc.WaitForExit();
                    if (proc.ExitCode != 0 || !File.Exists(tmpOut))
                        throw new InvalidDataException($"xdelta3 failed on {e.RelPath} (exit {proc.ExitCode}): {err}");

                    string outSha = Sha256File(tmpOut);
                    if (!string.Equals(outSha, e.PatchedSha256, StringComparison.OrdinalIgnoreCase))
                        throw new InvalidDataException($"SHA-256 mismatch after patching {e.RelPath}: got {outSha}, expected {e.PatchedSha256}");

                    File.Move(tmpOut, livePath, overwrite: true);
                    patched++;
                }
                finally
                {
                    if (File.Exists(tmpOut))
                        try { File.Delete(tmpOut); } catch { }
                }
            }
        }
        finally
        {
            if (File.Exists(tmpDelta))
                try { File.Delete(tmpDelta); } catch { }
        }

        if (bakMap.Count > 0)
            File.WriteAllText(bakJsonPath, JsonSerializer.Serialize(bakMap, new JsonSerializerOptions { WriteIndented = true }));

        return new VideoInstallResult(patched, already, skippedUpd, missing);
    }

    public static VideoUninstallResult Uninstall(
        string gameDir,
        Action<int, int, string>? progress = null,
        int basePct = 0,
        int spanPct = 30)
    {
        string backupRoot = Path.Combine(gameDir, Bundles2Patcher.BackupDirName);
        string vidBakDir = Path.Combine(backupRoot, VideoBackupSubdir);
        string bakJsonPath = Path.Combine(backupRoot, VideoBackupChecksumsFile);
        if (!File.Exists(bakJsonPath))
            return new VideoUninstallResult(0, 0);

        var bakMap = JsonSerializer.Deserialize<Dictionary<string, VideoBackupEntry>>(File.ReadAllText(bakJsonPath)) ?? new();
        int restored = 0, skippedUpd = 0;
        int idx = 0, total = Math.Max(1, bakMap.Count);

        foreach (var kv in bakMap)
        {
            idx++;
            int pct = basePct + (int)Math.Round(spanPct * (idx / (double)total));
            string relNorm = kv.Key.Replace('/', Path.DirectorySeparatorChar);
            string livePath = Path.Combine(gameDir, relNorm);
            string bakPath = Path.Combine(vidBakDir, relNorm);

            if (idx == 1 || idx % 20 == 0 || idx == total)
                progress?.Invoke(pct, 100, $"Восстановление видеороликов: {idx}/{total}");

            if (!File.Exists(bakPath))
                continue;

            // Only restore if the live file still matches our patched hash (never overwrite a Steam-updated video!)
            if (File.Exists(livePath))
            {
                string liveSha = Sha256File(livePath);
                if (!string.Equals(liveSha, kv.Value.PatchedSha256, StringComparison.OrdinalIgnoreCase)
                    && !string.Equals(liveSha, kv.Value.OrigSha256, StringComparison.OrdinalIgnoreCase))
                {
                    skippedUpd++;
                    continue;
                }
            }

            File.Copy(bakPath, livePath, overwrite: true);
            string postSha = Sha256File(livePath);
            if (!string.Equals(postSha, kv.Value.OrigSha256, StringComparison.OrdinalIgnoreCase))
                throw new InvalidDataException($"Video backup SHA mismatch on restore for {kv.Key}");
            restored++;
        }

        try { if (Directory.Exists(vidBakDir)) Directory.Delete(vidBakDir, recursive: true); } catch { }
        try { if (File.Exists(bakJsonPath)) File.Delete(bakJsonPath); } catch { }

        return new VideoUninstallResult(restored, skippedUpd);
    }
}
