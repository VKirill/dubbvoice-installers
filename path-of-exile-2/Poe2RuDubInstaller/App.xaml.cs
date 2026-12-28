using System;
using System.IO;
using System.Runtime.InteropServices;
using System.Text.Json;
using System.Windows;

namespace Poe2RuDubInstaller;

public partial class App : System.Windows.Application
{
    [DllImport("kernel32.dll")]
    private static extern bool AttachConsole(int dwProcessId);

    protected override void OnStartup(StartupEventArgs e)
    {
        base.OnStartup(e);

        string gameDir = "";
        bool silentInstall = false;
        bool silentUninstall = false;
        bool verifyOnly = false;
        bool videosOnly = false;

        for (int i = 0; i < e.Args.Length; i++)
        {
            string a = e.Args[i];
            if (a.Equals("-SilentInstall", StringComparison.OrdinalIgnoreCase) || a.Equals("--silent-install", StringComparison.OrdinalIgnoreCase))
                silentInstall = true;
            else if (a.Equals("-SilentUninstall", StringComparison.OrdinalIgnoreCase) || a.Equals("--silent-uninstall", StringComparison.OrdinalIgnoreCase))
                silentUninstall = true;
            else if (a.Equals("-VerifyOnly", StringComparison.OrdinalIgnoreCase) || a.Equals("--verify-only", StringComparison.OrdinalIgnoreCase))
                verifyOnly = true;
            else if (a.Equals("-VideosOnly", StringComparison.OrdinalIgnoreCase) || a.Equals("--videos-only", StringComparison.OrdinalIgnoreCase))
                videosOnly = true;
            else if ((a.Equals("-GameDir", StringComparison.OrdinalIgnoreCase) || a.Equals("--game-dir", StringComparison.OrdinalIgnoreCase)) && i + 1 < e.Args.Length)
                gameDir = e.Args[++i];
        }

        if (silentInstall || silentUninstall || verifyOnly)
        {
            AttachConsole(-1);
            int code = RunHeadless(gameDir, silentInstall, silentUninstall, verifyOnly, videosOnly);
            Shutdown(code);
            return;
        }

        var win = new MainWindow(gameDir);
        MainWindow = win;
        win.Show();
    }

    private static int RunHeadless(string gameDir, bool silentInstall, bool silentUninstall, bool verifyOnly, bool videosOnly)
    {
        try
        {
            string packDir = AppContext.BaseDirectory;
            string manifestPath = Path.Combine(packDir, "installer_manifest.json");
            if (!File.Exists(manifestPath))
            {
                Console.Error.WriteLine($"ERROR: installer_manifest.json not found in {packDir}");
                return 2;
            }
            var manifest = JsonSerializer.Deserialize<DubPackManifest>(File.ReadAllText(manifestPath),
                new JsonSerializerOptions { PropertyNameCaseInsensitive = true })
                ?? throw new InvalidDataException("Invalid installer_manifest.json");

            if (string.IsNullOrWhiteSpace(gameDir))
                gameDir = GameDetector.FindGameDir()?.Path ?? "";

            if (verifyOnly)
            {
                bool ok = GameDetector.IsValidGameDir(gameDir);
                bool hasBak = ok && File.Exists(Path.Combine(gameDir, Bundles2Patcher.BackupDirName, "backup_checksums.json"));
                bool hasVidBak = ok && File.Exists(Path.Combine(gameDir, Bundles2Patcher.BackupDirName, VideoPatcher.VideoBackupChecksumsFile));
                bool staleBak = hasBak && Bundles2Patcher.IsBackupStale(gameDir, out string prevB, out string curB);
                string buildId = ok ? Bundles2Patcher.DetectSteamBuildId(gameDir) : "unknown";
                int totalVideos = VideoPatcher.CountPackVideos(packDir, manifest);
                Console.WriteLine(JsonSerializer.Serialize(new { ok, gameDir, buildId, hasBackup = hasBak, hasVideoBackup = hasVidBak, staleBackup = staleBak, totalClips = manifest.TotalDubbedClips, totalVideos }));
                return ok ? 0 : 2;
            }

            if (!GameDetector.IsValidGameDir(gameDir))
            {
                Console.Error.WriteLine($"ERROR: Path of Exile 2 not found at '{gameDir}'");
                return 3;
            }
            if (GameDetector.IsGameRunning())
            {
                Console.Error.WriteLine("ERROR: Path of Exile 2 is currently running. Close it first.");
                return 4;
            }

            if (silentInstall)
            {
                if (videosOnly)
                {
                    var vres = VideoPatcher.Install(gameDir, packDir, manifest, (p, t, msg) => Console.WriteLine($"[{p}%] {msg}"), 0, 100);
                    Console.WriteLine($"OK_INSTALL_VIDEOS patched={vres.PatchedVideos} already={vres.AlreadyPatched} skipped_updated={vres.SkippedUpdated} missing={vres.MissingInGame}");
                    return 0;
                }
                var res = Bundles2Patcher.Install(gameDir, packDir, manifest, (p, t, msg) => Console.WriteLine($"[{(int)(p * 0.80)}%] {msg}"));
                var vRes = VideoPatcher.Install(gameDir, packDir, manifest, (p, t, msg) => Console.WriteLine($"[{p}%] {msg}"), 80, 20);
                Console.WriteLine(
                    $"OK_INSTALL clips={res.PatchedClips} bundles={res.PatchedBundles} " +
                    $"videos_patched={vRes.PatchedVideos} videos_already={vRes.AlreadyPatched} videos_skipped={vRes.SkippedUpdated} " +
                    $"unmatched_pack={res.UnmatchedPackEntries} est_new_en={res.EstimatedNewEnglishClips} " +
                    $"stale_backup_reset={res.StaleBackupReset} buildid={res.CurrentBuildId}");
                return 0;
            }

            if (silentUninstall)
            {
                if (videosOnly)
                {
                    var vres = VideoPatcher.Uninstall(gameDir, (p, t, msg) => Console.WriteLine($"[{p}%] {msg}"), 0, 100);
                    Console.WriteLine($"OK_UNINSTALL_VIDEOS restored={vres.RestoredVideos} skipped_updated={vres.SkippedSteamUpdated}");
                    return 0;
                }
                var vRes = VideoPatcher.Uninstall(gameDir, (p, t, msg) => Console.WriteLine($"[{p}%] {msg}"), 0, 25);
                var res = Bundles2Patcher.Uninstall(gameDir, (p, t, msg) => Console.WriteLine($"[{25 + (int)(p * 0.75)}%] {msg}"));
                Console.WriteLine($"OK_UNINSTALL restored={res.RestoredFiles} videos_restored={vRes.RestoredVideos} stale_after_update={res.StaleAfterGameUpdate}");
                return 0;
            }

            return 0;
        }
        catch (Exception ex)
        {
            Console.Error.WriteLine($"ERROR: {ex.Message}");
            return 1;
        }
    }
}
