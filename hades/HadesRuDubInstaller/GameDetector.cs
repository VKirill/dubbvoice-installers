using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Text.Json;
using System.IO;
using System.Text.RegularExpressions;
using Microsoft.Win32;

namespace HadesRuDubInstaller;

public sealed record DetectedGame(string Path, string Source);

public static class GameDetector
{
    public const string Voice = "Content/Audio/FMOD/Build/Desktop/VO.fsb";

    public static bool IsValidGameDir(string? dir) =>
        !string.IsNullOrWhiteSpace(dir) && Path.IsPathFullyQualified(dir) &&
        File.Exists(Path.Combine(dir, Voice));

    public static void CheckClosed()
    {
        var running = Process.GetProcessesByName("Hades");
        foreach (var process in running) process.Dispose();
        if (running.Length > 0) throw new IOException("Закройте Hades и повторите попытку.");
    }

    public static string? SteamBuild(string root)
    {
        var acf = Path.GetFullPath(Path.Combine(root, "..", "..", "appmanifest_1145360.acf"));
        if (!File.Exists(acf)) return null;
        var match = Regex.Match(File.ReadAllText(acf), "\"buildid\"\\s+\"([0-9]+)\"", RegexOptions.IgnoreCase);
        return match.Success ? match.Groups[1].Value :
            throw new InvalidDataException("Не удалось определить версию Hades в Steam.");
    }

    public static DetectedGame? FindGameDir()
    {
        var candidates = new List<DetectedGame>();
        var seen = new HashSet<string>(StringComparer.OrdinalIgnoreCase);

        void Add(string? p, string src)
        {
            if (string.IsNullOrWhiteSpace(p)) return;
            string norm = p.Trim().Trim('"').Replace('/', '\\').TrimEnd('\\');
            if (!string.IsNullOrEmpty(norm) && seen.Add(norm))
                candidates.Add(new DetectedGame(norm, src));
        }

        // 1. Steam Registry + libraryfolders.vdf
        var steamRoots = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        TryAddRegPath(Registry.CurrentUser, @"Software\Valve\Steam", "SteamPath", steamRoots);
        TryAddRegPath(Registry.LocalMachine, @"SOFTWARE\WOW6432Node\Valve\Steam", "InstallPath", steamRoots);
        TryAddRegPath(Registry.LocalMachine, @"SOFTWARE\Valve\Steam", "InstallPath", steamRoots);

        foreach (string steamRoot in steamRoots)
        {
            Add(Path.Combine(steamRoot, "steamapps", "common", "Hades"), "Steam");
            string vdf = Path.Combine(steamRoot, "steamapps", "libraryfolders.vdf");
            if (File.Exists(vdf))
            {
                try
                {
                    string txt = File.ReadAllText(vdf);
                    foreach (Match m in Regex.Matches(txt, "\"path\"\\s+\"([^\"]+)\""))
                    {
                        string lib = m.Groups[1].Value.Replace("\\\\", "\\");
                        Add(Path.Combine(lib, "steamapps", "common", "Hades"), "Steam");
                    }
                }
                catch { }
            }
        }

        // 2. GOG / Uninstall Registry
        foreach (var (hive, sub) in new[]
        {
            (Registry.LocalMachine, @"SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall"),
            (Registry.LocalMachine, @"SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall"),
            (Registry.CurrentUser, @"SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall"),
        })
        {
            try
            {
                using var root = hive.OpenSubKey(sub);
                if (root == null) continue;
                foreach (string k in root.GetSubKeyNames())
                {
                    using var sk = root.OpenSubKey(k);
                    string? disp = sk?.GetValue("DisplayName") as string;
                    string? loc = sk?.GetValue("InstallLocation") as string;
                    if (!string.IsNullOrEmpty(disp) && disp.Equals("Hades", StringComparison.OrdinalIgnoreCase) && !string.IsNullOrEmpty(loc))
                        Add(loc, "Реестр Windows");
                }
            }
            catch { }
        }

        var epic = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.CommonApplicationData),
            @"Epic\EpicGamesLauncher\Data\Manifests");
        if (Directory.Exists(epic))
        {
            try
            {
                foreach (var item in Directory.EnumerateFiles(epic, "*.item"))
                {
                    try
                    {
                        using var json = JsonDocument.Parse(File.ReadAllBytes(item));
                        var game = json.RootElement;
                        if (game.GetProperty("DisplayName").GetString() == "Hades")
                            Add(game.GetProperty("InstallLocation").GetString(), "Epic Games");
                    }
                    catch (Exception ex) when (ex is IOException or JsonException or KeyNotFoundException
                        or InvalidOperationException or UnauthorizedAccessException) { }
                }
            }
            catch (Exception ex) when (ex is IOException or UnauthorizedAccessException) { }
        }

        // 3. Common folders across all fixed drives
        string[] subPaths =
        {
            @"Program Files (x86)\Steam\steamapps\common\Hades",
            @"SteamLibrary\steamapps\common\Hades",
            @"GOG Games\Hades",
            @"Program Files (x86)\GOG Galaxy\Games\Hades",
            @"Program Files\Epic Games\Hades",
            @"Epic Games\Hades",
            @"Games\Hades",
            @"Hades",
        };
        foreach (var drv in DriveInfo.GetDrives())
        {
            if (drv.DriveType != DriveType.Fixed || !drv.IsReady) continue;
            foreach (string sp in subPaths)
                Add(Path.Combine(drv.RootDirectory.FullName, sp), $"Диск {drv.Name.TrimEnd('\\')}");
        }

        foreach (var cand in candidates)
        {
            if (IsValidGameDir(cand.Path) && Array.Exists(new[] { "x64", "x64Vk", "x86" },
                dir => File.Exists(Path.Combine(cand.Path, dir, "Hades.exe"))))
                return cand;
        }
        return null;
    }

    private static void TryAddRegPath(RegistryKey hive, string subKey, string valueName, HashSet<string> target)
    {
        try
        {
            using var k = hive.OpenSubKey(subKey);
            if (k?.GetValue(valueName) is string s && !string.IsNullOrWhiteSpace(s))
                target.Add(s.Replace('/', '\\').TrimEnd('\\'));
        }
        catch { }
    }
}
