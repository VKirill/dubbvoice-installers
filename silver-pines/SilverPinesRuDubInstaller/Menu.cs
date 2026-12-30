#if PLAYER_BUILD || PINNED_TEST
using System;
using System.Collections.Generic;
using System.IO;
using System.IO.Compression;
using System.Linq;
using System.Net.Http;
using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;

namespace SilverPinesRuDubInstaller;

internal static partial class Patcher
{
    private sealed class Menu : IMenu
    {
        internal const string Marker = "menu.sha256.json";
        private const string Plugin = "BepInEx/plugins/Dubbvoice.UpdateMenu.dll";
        private const string Helper = "DUBBVOICE/Dubbvoice.Update.exe";
        private const string Receipt = "DUBBVOICE/installer_manifest.json";
        private const string Config = "BepInEx/config/BepInEx.cfg";
        private const string Loader = "winhttp.dll";
        private const string Core = "BepInEx/core/BepInEx.Unity.IL2CPP.dll";
        private const string CoreHash = "e46b8d51d34f09317897ad0797302055e193c5fdad7dd2cac8710c41c28a76b7";

        // Independent allowlist for the offline profile. SHA-256 of UTF-8 lines
        // "<sha256>  <relative path>\n", ordinal path order. Only stock core,
        // dotnet, Doorstop and offline config. Never ship game/interop assemblies.
        private const string RuntimeHash = "fb8361169441cc96f9a29eb272cf2752228310adad8a727e92ef9aebb4db897a";

        private const string RuntimeUrl = "https://builds.bepinex.dev/projects/bepinex_be/794/BepInEx-Unity.IL2CPP-win-x64-6.0.0-be.794%2B54792c7.zip";
        private const string RuntimeZipHash = "0db23e255f957d8c8e1eb5fa4c3a02487b14b9440eb2864abf30e9ec76ca1f60";
        private const int RuntimeBytes = 40460870;
        private const string Changelog = "DUBBVOICE/licenses/bepinex-changelog.txt";
        private record Item(string Name, int Size, string Digest, ZipArchiveEntry? Entry = null);

        // Only names, sizes and digests, not the binaries. The same inventory
        // makes rollback independent of the network and the optional bep.zip.
        private static IEnumerable<Item> RuntimeFiles()
        {
            using var index = new StreamReader(typeof(Menu).Assembly.GetManifestResourceStream("bepinex-794.tsv")!);
            while (index.ReadLine() is { } line)
            {
                var parts = line.Split('\t');
                yield return new Item(parts[2] == "changelog.txt" ? Changelog : parts[2],
                    int.Parse(parts[1], System.Globalization.CultureInfo.InvariantCulture), parts[0]);
            }
        }

        private static ZipArchive OpenRuntime(string pack, Action<int, string> progress, Func<bool>? confirm)
        {
            byte[] data;
            if (Exists(pack, "bep.zip"))
            {
                progress(30, "Проверка локального bep.zip");
                using var file = File.OpenRead(Existing(pack, "bep.zip"));
                if (file.Length != RuntimeBytes) throw new InvalidDataException("Неверный размер bep.zip.");
                data = new byte[RuntimeBytes];
                file.ReadExactly(data);
            }
            else
            {
                if (confirm?.Invoke() != true)
                    throw new IOException("Загрузка не разрешена. Положите проверенный bep.zip рядом с установщиком.");
                progress(30, "Загрузка BepInEx с builds.bepinex.dev (40,5 МБ)");
                using var client = new HttpClient(new HttpClientHandler { AllowAutoRedirect = false, UseCookies = false })
                {
                    Timeout = TimeSpan.FromSeconds(90),
                    MaxResponseContentBufferSize = RuntimeBytes
                };
                try { data = client.GetByteArrayAsync(RuntimeUrl).GetAwaiter().GetResult(); }
                catch (Exception ex) when (ex is HttpRequestException or OperationCanceledException)
                {
                    throw new IOException("Не удалось скачать BepInEx. Повторите попытку или положите bep.zip рядом с установщиком.", ex);
                }
            }
            if (data.Length != RuntimeBytes || Convert.ToHexStringLower(SHA256.HashData(data)) != RuntimeZipHash)
                throw new InvalidDataException("Архив BepInEx не прошёл проверку SHA-256.");
            return new ZipArchive(new MemoryStream(data, writable: false), ZipArchiveMode.Read);
        }

        private readonly string root;
        private readonly string pack;
        private readonly ZipArchive archive;
        private readonly bool full;
        private readonly Item[] items;
        private readonly HashSet<string> present = new();
        private bool keepConfig;
        public string? SavedRuntime { get; private set; }
#if PLAYER_BUILD
        internal byte[]? UpdatedReceipt { get; }
#endif

        public long RequiredBytes => items.Where(f => !present.Contains(f.Name)).Sum(f => (long)f.Size);
        public void Dispose() => archive.Dispose();

        internal static Menu? Open(string root, string pack, byte[] raw, bool hasBackup, bool restore)
        {
            const string zip = "menu.zip";
            if (MenuSha256 == null)
            {
                if (Exists(pack, zip) || (hasBackup && Exists(root, Backup + "/" + Marker)))
                    throw new InvalidDataException("Для этого комплекта нужен установщик с модулем обновлений.");
                return null;
            }

            var file = File.OpenRead(Existing(pack, zip));
            try
            {
                if (ReleaseVersion != "2.0" || file.Length > 384L << 20 || Hash(file) != MenuSha256)
                    throw new InvalidDataException("Проверьте menu.zip. Распакуйте исходный архив версии 2.0.");
                file.Position = 0;
                return new Menu(root, pack, file, raw, hasBackup, restore);
            }
            catch { file.Dispose(); throw; }
        }

        private Menu(string root, string pack, Stream file, byte[] raw, bool hasBackup, bool restore)
        {
            this.root = root;
            this.pack = pack;
            archive = new ZipArchive(file, ZipArchiveMode.Read);
            if (archive.Entries.Count is < 3 or > 320 || archive.Entries.Sum(e => e.Length) > 384L << 20)
                throw new InvalidDataException("Неверный размер модуля обновлений.");

            var names = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
            var files = new List<Item>();
            foreach (var e in archive.Entries.OrderBy(e => e.FullName, StringComparer.Ordinal))
            {
                string name = e.FullName;
                if (!names.Add(name) || e.Length == 0 || (e.ExternalAttributes >> 16 & 0xf000) == 0xa000)
                    throw new InvalidDataException("Повтор, ссылка или пустой файл в menu.zip.");
                using var input = e.Open();
                var item = new Item(name, checked((int)e.Length), Hash(input), e);
                if (name == Receipt)
                {
                    if (item.Digest != Convert.ToHexStringLower(SHA256.HashData(raw)))
                        throw new InvalidDataException("Модуль обновлений от другой версии озвучки.");
#if PLAYER_BUILD
                    // The updater replaces only the live receipt, never menu.zip,
                    // the plugin or the helper. Pin this snapshot again on Move.
                    if (restore && hasBackup && Exists(root, Receipt))
                    {
                        using var live = File.OpenRead(Existing(root, Receipt));
                        if (live.Length is <= 0 or > 32768)
                            throw new InvalidDataException("Неверный размер описания обновления.");
                        var bytes = new byte[live.Length];
                        live.ReadExactly(bytes);
                        if (!bytes.AsSpan().SequenceEqual(raw))
                        {
                            UpdatedReceipt = bytes;
                            item = new Item(name, bytes.Length, Convert.ToHexStringLower(SHA256.HashData(bytes)));
                        }
                    }
#endif
                }
                else if (name is Helper or Plugin)
                {
                    using var pe = e.Open();
                    if (pe.ReadByte() != 'M' || pe.ReadByte() != 'Z')
                        throw new InvalidDataException($"Неверный файл: {name}");
                }
                files.Add(item);
            }

            if (new[] { Plugin, Helper, Receipt }.Any(n => !files.Any(f => f.Name == n)))
                throw new InvalidDataException("Неполный комплект модуля обновлений.");

            // Exactly three first-party files plus the offline configuration:
            // materialize the pinned runtime only when an install needs it.
            if (files.Count == 4 && files.Any(f => f.Name == Config))
            {
                files.AddRange(RuntimeFiles());
                if (!restore && Exists(pack, "bep.zip"))
                    Check(Existing(pack, "bep.zip"), RuntimeZipHash, RuntimeBytes);
            }

            var runtime = new StringBuilder();
            foreach (var f in files.OrderBy(f => f.Name, StringComparer.Ordinal))
                if (f.Name is not (Helper or Plugin or Receipt)
                    && !Regex.IsMatch(f.Name, @"\ADUBBVOICE/licenses/[a-zA-Z0-9._-]+\.txt\z"))
                    runtime.Append(f.Digest).Append("  ").Append(f.Name).Append('\n');
            full = runtime.Length != 0;
            if (full && Convert.ToHexStringLower(SHA256.HashData(Encoding.UTF8.GetBytes(runtime.ToString()))) != RuntimeHash)
                throw new InvalidDataException("Неизвестный состав menu.zip. Используйте проверенный комплект.");
            // All paths are approved before any of them reach the filesystem.
            items = files.OrderBy(f => f.Name == Loader ? 2 : f.Name == Plugin ? 1 : 0).ToArray();

            if (!hasBackup && (Exists(root, "DUBBVOICE") || (full &&
                new[] { "BepInEx", "dotnet", "MelonLoader", "version.dll" }.Any(n => Exists(root, n)))))
                throw new IOException("В папке игры уже есть модификации. Выберите чистую копию Silver Pines.");
            if (!full && !restore)
            {
                if (!Exists(root, Core) || !Exists(root, Loader))
                    throw new IOException("Этому комплекту нужен установленный BepInEx 6.0.0-be.794 для IL2CPP x64.");
                using var core = File.OpenRead(Existing(root, Core));
                if (Hash(core) != CoreHash)
                    throw new InvalidDataException("Установлена другая версия BepInEx.");
            }

            foreach (var f in items)
            {
                if (!Exists(root, f.Name)) continue;
                if (!hasBackup) throw new IOException($"Файл уже существует: {f.Name}");
                var path = Existing(root, f.Name);
                // BepInEx rewrites its config on first launch. Never remove a user's settings.
                if (f.Name == Config && !Matches(path, f))
                {
                    if (!restore && !OfflineConfig(path))
                        throw new InvalidDataException("Изменены настройки автономной работы BepInEx.");
                    keepConfig = true;
                }
                else Check(path, f.Digest, f.Size);
                present.Add(f.Name);
            }
            if (full && hasBackup && restore) CheckRuntimeTree(beforeRemoval: true);
        }

        // A full install requires an absent BepInEx folder and a matching backup
        // marker on restore. Add-ons never own the loader or its generated state.
        // Never follow a junction, adopt another mod or move an unknown top-level file.
        private void CheckRuntimeTree(bool beforeRemoval)
        {
            if (!Exists(root, "BepInEx")) return;
            if (beforeRemoval && !present.Contains(Plugin) && !present.Contains(Core))
                throw new IOException("Не удалось подтвердить, что папку BepInEx создал этот установщик. Сохраните её отдельно.");
            var dirs = new Stack<string>();
            dirs.Push("BepInEx");
            while (dirs.TryPop(out var dir))
            {
                foreach (string path in Directory.EnumerateFileSystemEntries(Existing(root, dir)))
                {
                    string name = dir + "/" + Path.GetFileName(path);
                    var attrs = File.GetAttributes(path);
                    if (attrs.HasFlag(FileAttributes.ReparsePoint))
                        throw new IOException($"Путь содержит ссылку: {name}");
                    bool folder = attrs.HasFlag(FileAttributes.Directory);
                    if (beforeRemoval && !folder && present.Contains(name)) continue;
                    bool generated = name.StartsWith("BepInEx/cache/", StringComparison.Ordinal)
                        || name.StartsWith("BepInEx/interop/", StringComparison.Ordinal)
                        || (folder
                            ? name is "BepInEx/cache" or "BepInEx/interop" or "BepInEx/config"
                                or "BepInEx/patchers" or "BepInEx/plugins" or "BepInEx/core"
                            : name is Config or "BepInEx/config/ru.dubbvoice.silverpines.updates.cfg"
                                or "BepInEx/ErrorLog.log" or "BepInEx/LogOutput.log");
                    if (!generated)
                        throw new IOException($"В BepInEx есть посторонние файлы. Сохраните их отдельно перед удалением озвучки: {name}");
                    if (folder) dirs.Push(name);
                }
            }
        }

        private static bool Exists(string root, string name)
        {
            try { Existing(root, name); return true; }
            catch (FileNotFoundException) { return false; }
            catch (DirectoryNotFoundException) { return false; }
        }

        private static bool Matches(string path, Item f)
        {
            using var file = File.OpenRead(path);
            return file.Length == f.Size && Hash(file) == f.Digest;
        }

        private static bool OfflineConfig(string path)
        {
            bool section = false;
            int count = 0;
            foreach (var line in File.ReadLines(path).Select(s => s.Trim()))
            {
                if (line.StartsWith('[')) section = line == "[IL2CPP]";
                if (!section || !line.StartsWith("UnityBaseLibrariesSource", StringComparison.Ordinal)) continue;
                if (!Regex.IsMatch(line, @"^UnityBaseLibrariesSource\s*=$")) return false;
                ++count;
            }
            return count == 1;
        }

        public void Verify(bool installed)
        {
            foreach (var f in items)
            {
                if (f.Name == Config && keepConfig) continue;
                if (installed) Check(Existing(root, f.Name), f.Digest, f.Size);
                else if (Exists(root, f.Name))
                    throw new InvalidDataException("Установка модуля не завершена. Верните оригиналы.");
            }
        }

        public void Prepare(string stage, Action<int, string> progress, Func<bool>? confirmDownload)
        {
            var missing = items.Where(f => !present.Contains(f.Name)).ToArray();
            using var runtime = missing.Any(f => f.Entry == null) ? OpenRuntime(pack, progress, confirmDownload) : null;
            foreach (var f in missing)
            {
                var entry = f.Entry ?? runtime!.GetEntry(f.Name == Changelog ? "changelog.txt" : f.Name);
                if (entry == null || entry.Length != f.Size)
                    throw new InvalidDataException($"Неверный файл BepInEx: {f.Name}");
                string path = Path.Combine(stage, f.Name);
                Directory.CreateDirectory(Path.GetDirectoryName(path)!);
                using (var input = entry.Open())
                using (var output = new FileStream(path, FileMode.CreateNew, FileAccess.Write))
                    input.CopyTo(output);
                Check(path, f.Digest, f.Size);
            }
        }

        public void Commit(string stage, bool restore, Stack<Action> undo)
        {
            // Activate the loader last; remove it first. All moves are same-volume,
            // non-overwriting and reversible until both the game and menu verify.
            foreach (var f in restore ? items.Reverse() : items)
            {
                if (present.Contains(f.Name) != restore || (f.Name == Config && keepConfig)) continue;
                Move(f, restore ? root : stage, restore ? stage : root);
                undo.Push(() => Move(f, restore ? stage : root, restore ? root : stage));
            }
            Verify(!restore);
            if (restore && full && Exists(root, "BepInEx"))
            {
                // A game launch generates caches, logs and a rewritten cfg. Keep
                // them outside the active loader and the auto-cleaned backup.
                CheckRuntimeTree(beforeRemoval: false);
                string name = $"_RuDubBepInEx-{Guid.NewGuid():N}";
                var destination = Path.Combine(root, name);
                Directory.Move(Existing(root, "BepInEx"), destination);
                undo.Push(() => Directory.Move(Existing(root, name), Path.Combine(root, "BepInEx")));
                SavedRuntime = destination;
            }
        }

        private void Move(Item f, string from, string to)
        {
            string source = Existing(from, f.Name);
            Check(source, f.Digest, f.Size);
            if (Exists(to, f.Name)) throw new IOException($"Файл уже существует: {f.Name}");
            string target = Path.Combine(to, f.Name);
            Directory.CreateDirectory(Path.GetDirectoryName(target)!);
            if (f.Name.Contains('/')) Existing(to, f.Name[..f.Name.LastIndexOf('/')]);
            File.Move(source, target);
            if (from != root || (!full && f.Name == Plugin)) return;
            // Do not turn a successful move into an unjournalled change if a
            // directory contains logs, settings or is held open by Windows.
            for (var dir = Path.GetDirectoryName(source)!; dir != root; dir = Path.GetDirectoryName(dir)!)
            {
                try { Directory.Delete(dir, recursive: false); }
                catch (IOException) { break; }
                catch (UnauthorizedAccessException) { break; }
            }
        }
    }
}
#endif
