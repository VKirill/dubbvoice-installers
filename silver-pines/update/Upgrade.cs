using System.Security.Cryptography;
using System.Text.Json;

namespace SilverPinesRuDubInstaller;

internal static partial class Patcher
{
    internal const string Receipt = "DUBBVOICE/installer_manifest.json";


    internal static Release ReleaseData(byte[] data)
    {
        var m = Parse(data);
        if (m.Files.Any(f => f.DeltaBytes > 512 * 1024 * 1024 || f.PatchedBytes > 1536 * 1024 * 1024))
            throw new InvalidDataException("Слишком большой пакет.");
        return new(data, m, Convert.ToHexStringLower(SHA256.HashData(data)));
    }

    internal static Release Current(string root, bool verify = false)
    {
        if (!GameDetector.IsValidGameDir(root) || File.GetAttributes(root).HasFlag(FileAttributes.ReparsePoint))
            throw new InvalidDataException("Не найдена игра.");
        var local = ReleaseData(File.ReadAllBytes(Existing(root, Receipt)));
        string? build = GameDetector.SteamBuild(root);
        string backup = Existing(root, Backup);
        var meta = Metadata(local.Pack, build, local.Raw);
        if (verify)
        {
            CheckBackup(backup, local.Pack, meta);
            foreach (var f in local.Pack.Files)
                Check(Existing(root, f.Path), f.PatchedSha256, f.PatchedBytes);
        }
        else
        {
            var name = "install_meta.json";
            var saved = System.Text.Json.Nodes.JsonNode.Parse(File.ReadAllBytes(Existing(backup, name)));
            var expected = JsonSerializer.SerializeToNode(meta[name], Json);
            if (saved is System.Text.Json.Nodes.JsonObject savedObj && expected is System.Text.Json.Nodes.JsonObject expObj)
            {
                savedObj.Remove("buildid");
                expObj.Remove("buildid");
            }
            if (!System.Text.Json.Nodes.JsonNode.DeepEquals(saved, expected))
                throw new InvalidDataException("Установлен другой перевод.");
        }
        return local;
    }

    // The game can keep its bank open during download. Only temporary files are written.
    internal static async Task Prepare(string root, string stage, Release local, Release next, ReleaseFeed feed)
    {
        if (next.Number <= local.Number || Current(root, true).Digest != local.Digest)
            throw new InvalidDataException("Версия изменилась.");
        var prior = local.Pack.Files.ToDictionary(f => f.Path);
        if (prior.Keys.Except(next.Pack.Files.Select(f => f.Path)).Any())
            throw new InvalidDataException("Обновление не содержит все установленные файлы.");
        var changed = next.Pack.Files.Where(f => !prior.TryGetValue(f.Path, out var old)
            || old.PatchedSha256 != f.PatchedSha256).ToArray();
        var added = changed.SingleOrDefault(f => !prior.ContainsKey(f.Path));
        CheckSpace(root, next.Pack, changed, false, true,
            changed.Select(f => f.DeltaBytes).DefaultIfEmpty().Max() + (added?.OriginalBytes ?? 0L));
        if (added != null)
        {
            // 1.0 did not touch Master.bank. Never overwrite an unknown backup.
            Check(Existing(root, Timing), added.OriginalSha256, added.OriginalBytes);
            var copy = Path.Combine(stage, Backup, Timing);
            Directory.CreateDirectory(Path.GetDirectoryName(copy)!);
            CopyContents(Existing(root, Timing), copy);
            Check(copy, added.OriginalSha256, added.OriginalBytes);
            File.WriteAllBytes(Path.Combine(stage, Migration), next.Raw);
        }
        foreach (var f in changed)
        {
            var delta = Path.Combine(stage, Path.GetFileName(f.Path) + ".vcdiff");
            await feed.Download(next, f, delta);
            var target = Path.Combine(stage, f.Path);
            Directory.CreateDirectory(Path.GetDirectoryName(target)!);
            Decode(Existing(f == added ? stage : root, Backup + "/" + f.Path), delta, target, f);
            File.Delete(delta);
        }
        foreach (var (name, value) in Metadata(next.Pack, next.Pack.BuildId, next.Raw))
        {
            if (name == "backup_checksums.json" && added == null) continue;
            Directory.CreateDirectory(Path.Combine(stage, Backup));
            File.WriteAllBytes(Path.Combine(stage, Backup, name), JsonSerializer.SerializeToUtf8Bytes(value, Json));
        }
        Directory.CreateDirectory(Path.Combine(stage, "DUBBVOICE"));
        File.WriteAllBytes(Path.Combine(stage, Receipt), next.Raw);
        File.WriteAllBytes(Path.Combine(stage, "from.json"), local.Raw);
    }

    private const string Migration = "add-timing.json";

    private static IEnumerable<string> Paths(Release release) => release.Pack.Files.Select(f => f.Path)
        .Concat([Backup + "/backup_checksums.json", Backup + "/patched_checksums.json", Backup + "/install_meta.json", Receipt]);

    private static void Exclusive(Action action)
    {
        using var mutex = new Mutex(false, MutexName);
        try { if (!mutex.WaitOne(0)) throw new IOException("Установщик уже работает."); }
        catch (AbandonedMutexException) { }
        try { GameDetector.CheckClosed(); action(); }
        finally { mutex.ReleaseMutex(); }
    }

    internal static void Upgrade(string root, string stage, Release local, Release next, Action<int>? onStep = null)
    {
        Exclusive(() =>
        {
            if (Current(root, true).Digest != local.Digest || next.Number <= local.Number ||
                ReleaseData(File.ReadAllBytes(Existing(stage, Receipt))).Digest != next.Digest)
                throw new InvalidDataException("Файлы изменились.");
            var journal = Path.Combine(root, Pending);
            Directory.Move(stage, journal);
            try
            {
                int i = 0;
                if (next.Pack.Files.Length > local.Pack.Files.Length)
                {
                    if (ReleaseData(File.ReadAllBytes(Existing(journal, Migration))).Digest != next.Digest)
                        throw new InvalidDataException("Пакет изменился.");
                    var timing = next.Pack.Files.Single(f => f.Path == Timing);
                    Check(Existing(root, Timing), timing.OriginalSha256, timing.OriginalBytes);
                    var backup = Existing(root, Backup + "/" + Path.GetDirectoryName(Timing)!.Replace('\\', '/'));
                    File.Move(Existing(journal, Backup + "/" + Timing), Path.Combine(backup, Path.GetFileName(Timing)));
                }
                foreach (string path in Paths(next))
                {
                    if (!File.Exists(Path.Combine(journal, path))) continue;
                    GameDetector.CheckClosed();
                    var f = next.Pack.Files.SingleOrDefault(x => x.Path == path);
                    if (f != null) Check(Existing(journal, path), f.PatchedSha256, f.PatchedBytes);
                    File.Replace(Existing(journal, path), Existing(root, path), Path.Combine(journal, "old-" + Path.GetFileName(path)));
                    onStep?.Invoke(++i);
                }
                if (Current(root, true).Digest != next.Digest) throw new IOException("Ошибка обновления.");
            }
            catch
            {
                RecoverCore(root, local);
                throw;
            }
            Directory.Move(journal, stage);
        });
    }

    private static void RecoverCore(string root, Release local)
    {
        var journal = Existing(root, Pending);
        // Validate the rollback set before replacing even one file.
        foreach (var f in local.Pack.Files)
        {
            string saved = "old-" + Path.GetFileName(f.Path);
            var prior = File.Exists(Path.Combine(journal, saved))
                ? Existing(journal, saved) : Existing(root, f.Path);
            Check(prior, f.PatchedSha256, f.PatchedBytes);
        }
        var target = File.Exists(Path.Combine(journal, Migration))
            ? ReleaseData(File.ReadAllBytes(Existing(journal, Migration))) : local;
        var added = target.Pack.Files.SingleOrDefault(f => f.Path == Timing && !local.Pack.Files.Any(x => x.Path == Timing));
        if (added != null)
        {
            var old = "old-" + Path.GetFileName(Timing);
            var original = File.Exists(Path.Combine(journal, old)) ? Existing(journal, old) : Existing(root, Timing);
            Check(original, added.OriginalSha256, added.OriginalBytes);
        }
        foreach (string path in Paths(target).Reverse())
        {
            string name = "old-" + Path.GetFileName(path);
            if (File.Exists(Path.Combine(journal, name)))
                File.Replace(Existing(journal, name), Existing(root, path), null);
        }
        // A missing staged copy means our non-overwriting move succeeded.
        if (added != null && !File.Exists(Path.Combine(journal, Backup, Timing)))
        {
            var saved = Existing(root, Backup + "/" + Timing);
            Check(saved, added.OriginalSha256, added.OriginalBytes);
            File.Move(saved, Path.Combine(journal, Backup, Timing));
        }
        if (Current(root, true).Digest != local.Digest) throw new IOException("Проверьте восстановление.");
        // Preserve the journal on disk after recovery; never recursively delete unknown contents.
        Directory.Move(journal, Path.Combine(root, ".dubbvoice-recovered-" + Guid.NewGuid().ToString("N")));
    }

    internal static void Recover(string root) => Exclusive(() =>
    {
        var local = ReleaseData(File.ReadAllBytes(Existing(root, Pending + "/from.json")));
        if (!GameDetector.IsValidGameDir(root))
            throw new InvalidDataException("Не найдена игра.");
        CheckBackupOriginals(root, local);
        RecoverCore(root, local);
    });

    private static void CheckBackupOriginals(string root, Release local)
    {
        foreach (var f in local.Pack.Files)
            Check(Existing(root, Backup + "/" + f.Path), f.OriginalSha256, f.OriginalBytes);
    }
}
