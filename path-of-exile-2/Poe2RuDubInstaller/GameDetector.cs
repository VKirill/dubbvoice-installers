using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Text.RegularExpressions;
using Microsoft.Win32;

namespace Poe2RuDubInstaller;

public sealed record DetectedGame(string Path, string Source);

public static class GameDetector
{
    private static readonly string[] ExeNames =
    {
        "PathOfExileSteam.exe",
        "PathOfExile_x64Steam.exe",
        "PathOfExile.exe",
        "PathOfExile_x64.exe",
    };

    private static readonly string[] ProcessNames =
    {
        "PathOfExileSteam",
        "PathOfExile_x64Steam",
        "PathOfExile",
        "PathOfExile_x64",
    };

    public static bool IsGameRunning()
    {
        foreach (string p in ProcessNames)
        {
            if (Process.GetProcessesByName(p).Length > 0)
                return true;
        }
        return false;
    }

    public static bool IsValidGameDir(string? dir)
    {
        if (string.IsNullOrWhiteSpace(dir) || !Directory.Exists(dir))
            return false;
        string indexPath = Path.Combine(dir, "Bundles2", "_.index.bin");
        if (!File.Exists(indexPath))
            return false;
        foreach (string exe in ExeNames)
        {
            if (File.Exists(Path.Combine(dir, exe)))
                return true;
        }
        return false;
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
            Add(Path.Combine(steamRoot, "steamapps", "common", "Path of Exile 2"), "Steam");
            string vdf = Path.Combine(steamRoot, "steamapps", "libraryfolders.vdf");
            if (File.Exists(vdf))
            {
                try
                {
                    string txt = File.ReadAllText(vdf);
                    foreach (Match m in Regex.Matches(txt, "\"path\"\\s+\"([^\"]+)\""))
                    {
                        string lib = m.Groups[1].Value.Replace("\\\\", "\\");
                        Add(Path.Combine(lib, "steamapps", "common", "Path of Exile 2"), "Steam");
                    }
                }
                catch { }
            }
        }

        // 2. Grinding Gear Games standalone / Uninstall Registry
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
                    if (!string.IsNullOrEmpty(disp) && disp.Contains("Path of Exile 2", StringComparison.OrdinalIgnoreCase) && !string.IsNullOrEmpty(loc))
                        Add(loc, "Реестр Windows");
                }
            }
            catch { }
        }

        // 3. Common folders across all fixed drives
        string[] subPaths =
        {
            @"Program Files (x86)\Steam\steamapps\common\Path of Exile 2",
            @"SteamLibrary\steamapps\common\Path of Exile 2",
            @"Games\Steam\steamapps\common\Path of Exile 2",
            @"Program Files (x86)\Grinding Gear Games\Path of Exile 2",
            @"Program Files\Grinding Gear Games\Path of Exile 2",
            @"Games\Path of Exile 2",
            @"Path of Exile 2",
        };
        foreach (var drv in DriveInfo.GetDrives())
        {
            if (drv.DriveType != DriveType.Fixed || !drv.IsReady) continue;
            foreach (string sp in subPaths)
                Add(Path.Combine(drv.RootDirectory.FullName, sp), $"Диск {drv.Name.TrimEnd('\\')}");
        }

        foreach (var cand in candidates)
        {
            if (IsValidGameDir(cand.Path))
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
