using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Reflection;
using System.Security.Cryptography;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using System.Threading;
using VCDiff.Decoders;
using VCDiff.Includes;

namespace SilverPinesRuDubInstaller;

internal enum Mode { VerifyOnly, SilentInstall, SilentUninstall }

internal record Change(string Path, int OriginalBytes, int PatchedBytes, int DeltaBytes,
    string OriginalSha256, string PatchedSha256, string DeltaSha256);

internal record Manifest(string Format, string Game, int AppId, string BuildId, Change[] Files,
    string? Version = null, string? ReportSha256 = null);

internal record Result(string State, int Files, string? BuildId, bool HasBackup, string? SavedRuntime = null);

internal static partial class Patcher
{
    private const string MutexName = "DUBBVOICE_SilverPines_Installer";
    internal const string Timing = "Carpenter_Data/StreamingAssets/Master.bank";
    internal const string Pending = ".dubbvoice-update";
    internal const string Backup = "_RuDubBackup";

    private static readonly JsonSerializerOptions Json = new() { PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower };

    private static string Hash(Stream stream) => Convert.ToHexStringLower(SHA256.HashData(stream));

    private static void Check(string path, string expected, int size)
    {
        using var file = File.OpenRead(path);
        if (file.Length != size || Hash(file) != expected)
            throw new InvalidDataException($"Файл не прошёл проверку SHA-256: {path}");
    }

#if PLAYER_BUILD || PINNED_TEST
    private static string? Pin(string key) => typeof(Patcher).Assembly
        .GetCustomAttributes<AssemblyMetadataAttribute>().SingleOrDefault(a => a.Key == key)?.Value;
    internal static readonly string ReleaseVersion = Pin("ReleaseVersion")!;
    internal static readonly string? MenuSha256 = Pin("MenuSha256");
#endif

#if PLAYER_BUILD || UPDATE_CLIENT
    private static void CheckUpdateFormat(Manifest? m)
    {
        if (m is not { Format: "silver-pines-vcdiff-1", Version: not null, ReportSha256: not null }
            || !Regex.IsMatch(m.ReportSha256, @"\A[a-f0-9]{64}\z")
            || !Regex.IsMatch(m.Version, @"\A(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})(\.(0|[1-9][0-9]{0,4}))?\z"))
            throw new InvalidDataException("Для обновления нужна проверенная версия озвучки.");
    }
#endif

    private static Manifest Parse(byte[] data)
    {
        var m = JsonSerializer.Deserialize<Manifest>(data, Json);
#if UPDATE_CLIENT
        CheckUpdateFormat(m);
#elif PINNED_TEST
        string version = typeof(Patcher).Assembly.GetCustomAttribute<AssemblyInformationalVersionAttribute>()!.InformationalVersion;
        if (version != "2.0.0-test+" + Convert.ToHexStringLower(SHA256.HashData(data))
            || m is not { Format: "silver-pines-vcdiff-test-1", Version: null, ReportSha256: null, Files.Length: 4 })
            throw new InvalidDataException("Для теста 2.0 нужен исходный тестовый пакет из четырёх файлов.");
#elif PLAYER_BUILD
        string version = typeof(Patcher).Assembly.GetCustomAttribute<AssemblyInformationalVersionAttribute>()!.InformationalVersion;
        if (version != ReleaseVersion + ".0+" + Convert.ToHexStringLower(SHA256.HashData(data))
            || m is not { Format: "silver-pines-vcdiff-1", ReportSha256: not null }
            || m.Version != ReleaseVersion
            || (m.Version, m.Files?.Length) is not (("1.0", 3) or ("2.0", 4))
            || !Regex.IsMatch(m.ReportSha256, @"\A[a-f0-9]{64}\z"))
            throw new InvalidDataException("Пакет не соответствует программе установки. Распакуйте архив заново.");
#else
        if (m is not { Format: "silver-pines-vcdiff-test-1", Version: null, ReportSha256: null })
            throw new InvalidDataException("Для этой программы нужен тестовый пакет.");
#endif
        return ValidateFiles(m);
    }

    private static Manifest ValidateFiles(Manifest? m)
    {
        using var resource = typeof(Patcher).Assembly.GetManifestResourceStream("original-checksums.json")!;
        var originals = JsonSerializer.Deserialize<Dictionary<string, string>>(resource)!;
        if (m is not { Game: "Silver Pines", AppId: 2333000,
            BuildId: "27470357", Files.Length: 3 or 4 })
            throw new InvalidDataException("Пакет не подходит для Silver Pines.");
        foreach (var f in m.Files)
        {
            if (!originals.Remove(f.Path, out string? hash) || hash != f.OriginalSha256
                || f.OriginalBytes <= 0 || f.PatchedBytes <= 0 || f.DeltaBytes <= 0
                || f.OriginalSha256 == f.PatchedSha256
                || new[] { f.OriginalSha256, f.PatchedSha256, f.DeltaSha256 }
                    .Any(h => !Regex.IsMatch(h, @"\A[a-f0-9]{64}\z")))
                throw new InvalidDataException($"Некорректная запись в пакете: {f.Path}");
        }
        // Legacy packs omit only the timing bank. Reject any other partial set.
        if (originals.Keys.Any(path => path != Timing))
            throw new InvalidDataException("Неполный комплект файлов Silver Pines.");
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

    // File.Copy inherits ReadOnly, which can block both restore and cleanup
    // after an interrupted install. Only copy file contents to our staging area.
    private static void CopyContents(string source, string destination)
    {
        using var input = File.OpenRead(source);
        using var output = new FileStream(destination, FileMode.CreateNew, FileAccess.Write);
        input.CopyTo(output);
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
            if (!JsonNode.DeepEquals(saved, JsonSerializer.SerializeToNode(value, Json)))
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

    // The updater and the legacy menu test link Patcher.cs without the player UI or menu payload.
    private interface IMenu : IDisposable
    {
        long RequiredBytes { get; }
        string? SavedRuntime { get; }
        void Verify(bool installed);
        void Prepare(string stage, Action<int, string> progress, Func<bool>? confirmDownload);
        void Commit(string stage, bool restore, Stack<Action> undo);
    }

    private static void Commit(string root, string stage, Manifest m, Change[] pending, bool restore,
        Action<int, string> progress, IMenu? menu = null)
    {
        var undo = new Stack<Action>();
        try
        {
            progress(85, restore ? "Возврат оригиналов" : "Установка озвучки");
            foreach (var f in pending)
            {
                string live = Existing(root, f.Path);
                Check(live, restore ? f.PatchedSha256 : f.OriginalSha256,
                    restore ? f.PatchedBytes : f.OriginalBytes);
                string previous = Path.Combine(stage, $"previous-{undo.Count}");
                File.Replace(Path.Combine(stage, f.Path), live, previous);
                undo.Push(() =>
                {
                    Check(Existing(root, f.Path), restore ? f.OriginalSha256 : f.PatchedSha256,
                        restore ? f.OriginalBytes : f.PatchedBytes);
                    Check(previous, restore ? f.PatchedSha256 : f.OriginalSha256,
                        restore ? f.PatchedBytes : f.OriginalBytes);
                    File.Move(previous, live, overwrite: true);
                });
            }
            if (menu != null)
            {
                progress(94, restore ? "Удаление модуля обновлений" : "Установка модуля обновлений");
                menu.Commit(stage, restore, undo);
            }
            progress(99, "Проверка записанных файлов");
            foreach (var f in m.Files)
                Check(Existing(root, f.Path), restore ? f.OriginalSha256 : f.PatchedSha256,
                    restore ? f.OriginalBytes : f.PatchedBytes);
        }
        catch (Exception failure)
        {
            // One locked sidecar must not prevent restoring the other files.
            var errors = new List<Exception> { failure };
            foreach (var revert in undo)
            {
                try { revert(); }
                catch (Exception error) { errors.Add(error); }
            }
            if (errors.Count > 1)
                throw new AggregateException($"Откат не завершён. Не запускайте игру. Сохраните папку {stage}.", errors);
            throw;
        }
    }

    internal static Result Run(string root, string pack, Mode mode, Action<int, string> progress,
        Func<bool>? confirmDownload = null)
    {
        using var mutex = new Mutex(false, MutexName);
        try
        {
            if (!mutex.WaitOne(0)) throw new IOException("Другой установщик Silver Pines уже работает.");
        }
        catch (AbandonedMutexException) { /* Validate interrupted installs below. */ }
        try { return Apply(root, pack, mode, progress, confirmDownload); }
        finally { mutex.ReleaseMutex(); }
    }

    private static void CheckSpace(string root, Manifest m, Change[] pending, bool restore, bool hasBackup, long downloadBytes = 0)
    {
        if (pending.Length == 0 && downloadBytes == 0) return;
        // File.Replace moves previous files on the same volume; it does not copy them.
        const long reserve = 256L * 1024 * 1024;
        long required = reserve + downloadBytes + pending.Sum(f => (long)(restore ? f.OriginalBytes : f.PatchedBytes));
        if (!hasBackup) required += m.Files.Sum(f => (long)f.OriginalBytes);
        var drive = new DriveInfo(Path.GetPathRoot(root)!);
        long free = drive.AvailableFreeSpace;
        if (free < required)
            throw new IOException($"На диске {drive.Name} нужно {Math.Ceiling(required / 1048576d)} МБ " +
                $"с запасом 256 МБ. Свободно {free / 1048576} МБ. Освободите место и повторите попытку.");
    }

    private static Dictionary<string, object> Metadata(Manifest m, string? build, byte[] raw) =>
        new()
        {
            ["backup_checksums.json"] = m.Files.ToDictionary(f => f.Path, f => f.OriginalSha256),
            ["patched_checksums.json"] = m.Files.ToDictionary(f => f.Path, f => f.PatchedSha256),
            ["install_meta.json"] = new { game = "Silver Pines", buildid = build, appid = m.AppId,
                manifest_sha256 = Convert.ToHexStringLower(SHA256.HashData(raw)) }
        };

    private static Result Apply(string root, string pack, Mode mode, Action<int, string> progress,
        Func<bool>? confirmDownload)
    {
        bool restore = mode == Mode.SilentUninstall;
        if (!GameDetector.IsValidGameDir(root))
            throw new DirectoryNotFoundException("Укажите папку Silver Pines с файлом Carpenter.exe.");
        root = Path.TrimEndingDirectorySeparator(Path.GetFullPath(root));
        if (File.GetAttributes(root).HasFlag(FileAttributes.ReparsePoint))
            throw new IOException("Выберите папку игры напрямую, без ссылки.");
        GameDetector.CheckClosed();
        if (Directory.Exists(Path.Combine(root, Pending)))
            throw new IOException("Сначала завершите восстановление обновления DUBBVOICE.");
        var raw = File.ReadAllBytes(Existing(pack, "installer_manifest.json"));
        var m = Parse(raw);
        string? build = GameDetector.SteamBuild(root);
        if (build != null && build != m.BuildId)
            throw new InvalidDataException($"Версия Silver Pines в Steam: {build}. Пакет рассчитан на {m.BuildId}.");

        string backup = Path.Combine(root, Backup);
        bool hasBackup = Directory.Exists(backup);
#if PLAYER_BUILD || PINNED_TEST
        using var menu = Menu.Open(root, pack, raw, hasBackup, restore);
#if PLAYER_BUILD
        // Only uninstall may consume the panel's newer receipt. Parse(raw) and
        // Menu.Open above have already authenticated the ORIGINAL package.
        if (menu?.UpdatedReceipt is { } updated)
        {
            var next = ValidateFiles(JsonSerializer.Deserialize<Manifest>(updated, Json));
            CheckUpdateFormat(next);
            if (build != m.BuildId || next.Files.Length != m.Files.Length
                || Version.Parse(next.Version!) <= Version.Parse(ReleaseVersion + ".0")
                || next.Files.Any(f => f.DeltaBytes > 512 * 1024 * 1024 || f.PatchedBytes > 1536 * 1024 * 1024
                    || !m.Files.Any(old => old.Path == f.Path && old.OriginalBytes == f.OriginalBytes
                        && old.OriginalSha256 == f.OriginalSha256)))
                throw new InvalidDataException("Обновление не соответствует исходной установке Silver Pines.");
            m = next;
            raw = updated;
        }
#endif
#else
        IMenu? menu = null;
        if (File.Exists(Path.Combine(backup, "menu.sha256.json")) || File.Exists(Path.Combine(pack, "menu.zip")))
            throw new InvalidDataException("Запустите установщик из того же комплекта с модулем обновлений.");
#endif
        // CheckBackup binds the receipt bytes and every patched hash to the
        // updater's transaction, but menu ownership never follows the update.
        var metadata = Metadata(m, build, raw);
#if PLAYER_BUILD || PINNED_TEST
        if (menu != null) metadata.Add(Menu.Marker, MenuSha256!);
#endif
        if (restore && !hasBackup) throw new IOException("Нет резервной копии Silver Pines.");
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
                Check(Existing(pack, $"patches/{Path.GetFileName(f.Path)}.vcdiff"), f.DeltaSha256, f.DeltaBytes);
        }
        if (mode == Mode.VerifyOnly)
        {
            menu?.Verify(installed.Count != 0);
            if (installed.Count != 0 && installed.Count != m.Files.Length)
                throw new InvalidDataException("Установка не завершена. Верните оригиналы.");
            return new(installed.Count == 0 ? "original" : "installed", m.Files.Length,
                build, hasBackup);
        }

        var pending = m.Files.Where(f => installed.Contains(f.Path) == restore).ToArray();
        CheckSpace(root, m, pending, restore, hasBackup, restore ? 0 : menu?.RequiredBytes ?? 0);
        string stage = Directory.CreateDirectory(Path.Combine(root, $".rudub-{Guid.NewGuid():N}")).FullName;
        bool keepStage = false;
        try
        {
            if (!restore) menu?.Prepare(stage, progress, confirmDownload);
            if (!hasBackup)
            {
                var copy = Directory.CreateDirectory(Path.Combine(stage, Backup)).FullName;
                foreach (var f in m.Files)
                {
                    progress(32, "Резервная копия: " + Path.GetFileName(f.Path));
                    var dest = Path.Combine(copy, f.Path);
                    Directory.CreateDirectory(Path.GetDirectoryName(dest)!);
                    CopyContents(Existing(root, f.Path), dest);
                }
                foreach (var (name, value) in metadata)
                    File.WriteAllBytes(Path.Combine(copy, name), JsonSerializer.SerializeToUtf8Bytes(value, Json));
                CheckBackup(copy, m, metadata);
            }

            i = 0;
            foreach (var f in pending)
            {
                progress(40 + 40 * i++ / pending.Length, "Подготовка: " + Path.GetFileName(f.Path));
                string target = Path.Combine(stage, f.Path);
                Directory.CreateDirectory(Path.GetDirectoryName(target)!);
                string source = Existing(hasBackup ? backup : Path.Combine(stage, Backup), f.Path);
                if (restore)
                {
                    CopyContents(source, target);
                    Check(target, f.OriginalSha256, f.OriginalBytes);
                }
                else Decode(source, Existing(pack, $"patches/{Path.GetFileName(f.Path)}.vcdiff"), target, f);
            }

            GameDetector.CheckClosed();
            if (GameDetector.SteamBuild(root) != build)
                throw new IOException("Версия Steam изменилась во время проверки.");
            if (!hasBackup) Directory.Move(Path.Combine(stage, Backup), backup);
            Commit(root, stage, m, pending, restore, progress, menu);
            if (restore) RemoveBackup(backup, m, metadata.Keys);
            return new(restore ? "restored" : "installed", m.Files.Length, build,
                Directory.Exists(backup), menu?.SavedRuntime);
        }
        catch (AggregateException) { keepStage = true; throw; }
        finally { if (!keepStage) Directory.Delete(stage, recursive: true); }
    }
}
