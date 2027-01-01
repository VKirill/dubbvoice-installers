using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Security.Cryptography;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using System.Threading;
using VCDiff.Decoders;
using VCDiff.Includes;

namespace HadesRuDubInstaller;

internal enum Mode { VerifyOnly, SilentInstall, SilentUninstall }

internal record Change(string Path, int OriginalBytes, int PatchedBytes, int DeltaBytes,
    string OriginalSha256, string PatchedSha256, string DeltaSha256);

internal record Manifest(string Format, string Game, string Version, string BuildId,
    int TotalDubbedClips, Change[] Files);

internal record Result(string State, int Files, int Clips, string? BuildId, bool HasBackup);

internal static class Patcher
{
    internal const string Backup = "_RuDubBackup";
    private const string Allowed = @"\AContent/(?:Audio/FMOD/Build/Desktop/(?:VO\.fsb|[A-Za-z0-9_][A-Za-z0-9_ .-]*\.bank)|Game/Text/ru/[A-Za-z0-9_][A-Za-z0-9_ .-]*\.sjson)\z";
    private static readonly JsonSerializerOptions Json = new() { PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower };

    private static string Hash(Stream stream) => Convert.ToHexStringLower(SHA256.HashData(stream));

    private static void Check(string path, string expected, int size)
    {
        using var file = File.OpenRead(path);
        if (file.Length != size || Hash(file) != expected)
            throw new InvalidDataException($"Файл не прошёл проверку SHA-256: {path}");
    }

    private static Manifest Parse(byte[] data)
    {
        var m = JsonSerializer.Deserialize<Manifest>(data, Json);
        if (m is not { Format: "hades-vcdiff-1", Game: "Hades", Files.Length: > 0 }
            || !Regex.IsMatch(m.BuildId, @"\A[0-9]+\z") || m.TotalDubbedClips < 0)
            throw new InvalidDataException("Пакет не подходит для Hades.");
        var paths = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        foreach (var f in m.Files)
        {
            if (!Regex.IsMatch(f.Path, Allowed) || !paths.Add(f.Path)
                || f.OriginalBytes <= 0 || f.PatchedBytes <= 0 || f.DeltaBytes <= 0
                || f.OriginalSha256 == f.PatchedSha256
                || new[] { f.OriginalSha256, f.PatchedSha256, f.DeltaSha256 }
                    .Any(h => !Regex.IsMatch(h, @"\A[a-f0-9]{64}\z")))
                throw new InvalidDataException($"Некорректная запись в пакете: {f.Path}");
        }
        return m;
    }

    // Reject junctions and links in both the game and the backup tree.
    private static string Existing(string root, string relative)
    {
        string path = root;
        foreach (var part in relative.Split('/'))
        {
            path = Path.Combine(path, part);
            if ((File.GetAttributes(path) & FileAttributes.ReparsePoint) != 0)
                throw new IOException($"Путь содержит ссылку: {path}");
        }
        return path;
    }

    private static void Decode(string source, string patch, string destination, Change f)
    {
        using (var original = File.OpenRead(source))
        using (var delta = File.OpenRead(patch))
        using (var output = new FileStream(destination, FileMode.CreateNew, FileAccess.Write))
        {
            if (delta.Length != f.DeltaBytes || Hash(delta) != f.DeltaSha256)
                throw new InvalidDataException($"Повреждён файл изменений: {patch}");
            delta.Position = 0;
            using var decoder = new VcDecoder(original, delta, output, f.PatchedBytes);
            if (decoder.Decode(out long written) != VCDiffResult.SUCCESS || written != f.PatchedBytes)
                throw new InvalidDataException($"Не удалось применить изменения: {f.Path}");
        }
        Check(destination, f.PatchedSha256, f.PatchedBytes);
    }

    private static void CheckBackup(string backup, Manifest m, Dictionary<string, object> metadata)
    {
        foreach (var (name, value) in metadata)
        {
            var saved = JsonNode.Parse(File.ReadAllBytes(Existing(backup, name)));
            var expected = JsonSerializer.SerializeToNode(value, Json);
            if (name == "install_meta.json" && saved is JsonObject savedObj && expected is JsonObject expObj)
            {
                savedObj.Remove("buildid");
                expObj.Remove("buildid");
            }
            if (!JsonNode.DeepEquals(saved, expected))
                throw new InvalidDataException($"Резервная копия от другой версии или повреждена: {name}");
        }
        foreach (var f in m.Files)
            Check(Existing(backup, f.Path), f.OriginalSha256, f.OriginalBytes);
    }

    private static void RemoveBackup(string backup, Manifest m, IEnumerable<string> metadata)
    {
        // Never recursively delete an existing user directory or unrelated files.
        foreach (var name in m.Files.Select(f => f.Path).Concat(metadata))
        {
            string path = Existing(backup, name);
            File.Delete(path);
            for (var dir = Path.GetDirectoryName(path)!; dir != backup; dir = Path.GetDirectoryName(dir)!)
            {
                if (Directory.EnumerateFileSystemEntries(dir).Any()) break;
                Directory.Delete(dir);
            }
        }
        if (!Directory.EnumerateFileSystemEntries(backup).Any()) Directory.Delete(backup);
    }

    private static void Commit(string root, string stage, Manifest m, Change[] pending, bool restore,
        Action<int, string> progress)
    {
        var changed = new Stack<(Change File, string Previous)>();
        try
        {
            progress(85, restore ? "Возврат оригиналов" : "Установка озвучки");
            foreach (var f in pending)
            {
                string live = Existing(root, f.Path);
                Check(live, restore ? f.PatchedSha256 : f.OriginalSha256,
                    restore ? f.PatchedBytes : f.OriginalBytes);
                string previous = Path.Combine(stage, $"previous-{changed.Count}");
                File.Replace(Path.Combine(stage, f.Path), live, previous);
                changed.Push((f, previous));
            }
            progress(99, "Проверка записанных файлов");
            foreach (var f in m.Files)
                Check(Existing(root, f.Path), restore ? f.OriginalSha256 : f.PatchedSha256,
                    restore ? f.OriginalBytes : f.PatchedBytes);
        }
        catch
        {
            // Undo only our own replacements. The verified _RuDubBackup remains
            // available even if a lock, an update or a crash interrupts recovery.
            foreach (var (f, previous) in changed)
            {
                string live = Existing(root, f.Path);
                Check(live, restore ? f.OriginalSha256 : f.PatchedSha256,
                    restore ? f.OriginalBytes : f.PatchedBytes);
                Check(previous, restore ? f.PatchedSha256 : f.OriginalSha256,
                    restore ? f.PatchedBytes : f.OriginalBytes);
                File.Move(previous, live, overwrite: true);
            }
            throw;
        }
    }

    internal static Result Run(string root, string pack, Mode mode, Action<int, string> progress)
    {
        using var mutex = new Mutex(false, "DUBBVOICE_Hades_Installer");
        try
        {
            if (!mutex.WaitOne(0)) throw new IOException("Другой установщик Hades уже работает.");
        }
        catch (AbandonedMutexException) { /* Validate interrupted installs below. */ }
        try { return Apply(root, pack, mode, progress); }
        finally { mutex.ReleaseMutex(); }
    }

    private static Result Apply(string root, string pack, Mode mode, Action<int, string> progress)
    {
        bool restore = mode == Mode.SilentUninstall;
        if (!GameDetector.IsValidGameDir(root))
            throw new DirectoryNotFoundException("Укажите папку Hades, внутри которой находится Content.");
        root = Path.TrimEndingDirectorySeparator(Path.GetFullPath(root));
        GameDetector.CheckClosed();
        var raw = File.ReadAllBytes(Existing(pack, "installer_manifest.json"));
        var m = Parse(raw);
        string? build = GameDetector.SteamBuild(root);

        var metadata = new Dictionary<string, object>
        {
            ["backup_checksums.json"] = m.Files.ToDictionary(f => f.Path, f => f.OriginalSha256),
            ["patched_checksums.json"] = m.Files.ToDictionary(f => f.Path, f => f.PatchedSha256),
            ["install_meta.json"] = new { game = "Hades", buildid = build, version = m.Version,
                manifest_sha256 = Convert.ToHexStringLower(SHA256.HashData(raw)) }
        };
        string backup = Path.Combine(root, Backup);
        bool hasBackup = Directory.Exists(backup);
        if (restore && !hasBackup) throw new IOException("Нет резервной копии Hades.");
        if (hasBackup)
        {
            progress(2, "Проверка резервной копии");
            CheckBackup(Existing(root, Backup), m, metadata);
        }

        // Check the entire set before changing anything. A mixed set is recoverable
        // only with a verified backup and a known hash for every live file.
        var installed = new HashSet<string>();
        int i = 0;
        foreach (var f in m.Files)
        {
            progress(5 + 25 * i++ / m.Files.Length, "Проверка: " + Path.GetFileName(f.Path));
            using var live = File.OpenRead(Existing(root, f.Path));
            var hash = Hash(live);
            if (hash == f.PatchedSha256 && live.Length == f.PatchedBytes && hasBackup)
                installed.Add(f.Path);
            else if (hash != f.OriginalSha256 || live.Length != f.OriginalBytes)
                throw new InvalidDataException($"Неизвестная версия или нет исходной копии: {f.Path}");
            if (!restore)
                Check(Existing(pack, $"patches/{f.Path}.vcdiff"), f.DeltaSha256, f.DeltaBytes);
        }
        if (mode == Mode.VerifyOnly)
        {
            if (installed.Count != 0 && installed.Count != m.Files.Length)
                throw new InvalidDataException("Установка не завершена. Верните оригиналы.");
            return new(installed.Count == 0 ? "original" : "installed", m.Files.Length,
                m.TotalDubbedClips, build, hasBackup);
        }

        string stage = Directory.CreateDirectory(Path.Combine(root, $".rudub-{Guid.NewGuid():N}")).FullName;
        try
        {
            if (!hasBackup)
            {
                var copy = Directory.CreateDirectory(Path.Combine(stage, Backup)).FullName;
                foreach (var f in m.Files)
                {
                    progress(32, "Резервная копия: " + Path.GetFileName(f.Path));
                    var dest = Path.Combine(copy, f.Path);
                    Directory.CreateDirectory(Path.GetDirectoryName(dest)!);
                    File.Copy(Existing(root, f.Path), dest);
                }
                foreach (var (name, value) in metadata)
                    File.WriteAllBytes(Path.Combine(copy, name), JsonSerializer.SerializeToUtf8Bytes(value, Json));
                CheckBackup(copy, m, metadata);
            }

            var pending = m.Files.Where(f => installed.Contains(f.Path) == restore).ToArray();
            i = 0;
            foreach (var f in pending)
            {
                progress(40 + 40 * i++ / pending.Length, "Подготовка: " + Path.GetFileName(f.Path));
                string target = Path.Combine(stage, f.Path);
                Directory.CreateDirectory(Path.GetDirectoryName(target)!);
                string source = Existing(hasBackup ? backup : Path.Combine(stage, Backup), f.Path);
                if (restore)
                {
                    File.Copy(source, target);
                    Check(target, f.OriginalSha256, f.OriginalBytes);
                }
                else Decode(source, Existing(pack, $"patches/{f.Path}.vcdiff"), target, f);
            }

            GameDetector.CheckClosed();
            if (!hasBackup) Directory.Move(Path.Combine(stage, Backup), backup);
            Commit(root, stage, m, pending, restore, progress);
            if (restore) RemoveBackup(backup, m, metadata.Keys);
            return new(restore ? "restored" : "installed", m.Files.Length, m.TotalDubbedClips,
                build, Directory.Exists(backup));
        }
        finally { Directory.Delete(stage, recursive: true); }
    }
}
