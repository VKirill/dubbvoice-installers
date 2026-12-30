using System;
using System.Buffers.Binary;
using System.Collections.Generic;
using System.IO;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;

namespace Poe2RuDubInstaller;

public sealed class DubPackManifest
{
    public string Version { get; set; } = "1.0.0";
    public string Game { get; set; } = "Path of Exile 2";
    public int TotalDubbedClips { get; set; }
    public int TotalBundles { get; set; }
    public int TotalNonSpeechKept { get; set; }
    public string PackFile { get; set; } = "poe2_rudub_pack.bin";
    public string PackSha256 { get; set; } = "";
    public string IndexFile { get; set; } = "poe2_rudub_entries.bin";
    public string IndexSha256 { get; set; } = "";
    public int TotalDubbedVideos { get; set; } = 0;
    public string VideoPackFile { get; set; } = "poe2_rudub_videos.bin";
    public string VideoManifestFile { get; set; } = "video_manifest.json";
}

public sealed class InstallMetadata
{
    public string BuildId { get; set; } = "unknown";
    public string PackVersion { get; set; } = "1.0.0";
    public string InstalledAtUtc { get; set; } = "";
    public string OrigIndexSha256 { get; set; } = "";
    public string PatchedIndexSha256 { get; set; } = "";
    public int PatchedClips { get; set; }
    public int PatchedBundles { get; set; }
    public int UnmatchedPackEntries { get; set; }
    public int UntouchedFilesInPatchedBundles { get; set; }
    public int EstimatedNewEnglishClips { get; set; }
}

public sealed record InstallResult(
    int PatchedClips,
    int PatchedBundles,
    int UnmatchedPackEntries,
    int UntouchedFilesInPatchedBundles,
    int EstimatedNewEnglishClips,
    bool StaleBackupReset,
    string PreviousBuildId,
    string CurrentBuildId
);

public sealed record UninstallResult(
    int RestoredFiles,
    bool StaleAfterGameUpdate,
    string Message
);

public sealed record DubEntry(
    ulong Hash,
    long PackOffset,
    int PackSize,
    string BundleRelPath,
    string AudioPath
);

public static class MurmurHash64A
{
    private const ulong Seed = 0x1337b33fUL;
    private const ulong M = 0xc6a4a7935bd1e995UL;
    private const int R = 47;

    public static ulong ComputePathHash(string path)
    {
        string norm = path.Replace('\\', '/').TrimStart('/').ToLowerInvariant();
        byte[] data = Encoding.UTF8.GetBytes(norm);
        return Compute(data);
    }

    public static ulong Compute(ReadOnlySpan<byte> data)
    {
        int len = data.Length;
        ulong h = Seed ^ ((ulong)len * M);
        int nblocks = len / 8;

        for (int i = 0; i < nblocks; i++)
        {
            ulong k = BinaryPrimitives.ReadUInt64LittleEndian(data.Slice(i * 8, 8));
            k *= M;
            k ^= k >> R;
            k *= M;
            h ^= k;
            h *= M;
        }

        int tail = nblocks * 8;
        int rem = len & 7;
        if (rem > 0)
        {
            ulong t = 0;
            for (int i = rem - 1; i >= 0; i--)
            {
                t = (t << 8) | data[tail + i];
            }
            h ^= t;
            h *= M;
        }

        h ^= h >> R;
        h *= M;
        h ^= h >> R;
        return h;
    }
}

public sealed class BundleContainer
{
    public uint UncompressedSize { get; set; }
    public uint FirstFileEncode { get; set; }
    public uint Unk10 { get; set; }
    public uint Granularity { get; set; }
    public byte[] Reserved16 { get; set; } = new byte[16];
    public byte[][] CompressedChunks { get; set; } = Array.Empty<byte[]>();

    public static BundleContainer ReadFromFile(string path)
    {
        byte[] raw = File.ReadAllBytes(path);
        return ReadFromBytes(raw);
    }

    public static BundleContainer ReadFromBytes(byte[] raw)
    {
        if (raw.Length < 60)
            throw new InvalidDataException("Bundle file too small (< 60 bytes).");

        var b = new BundleContainer
        {
            UncompressedSize = BinaryPrimitives.ReadUInt32LittleEndian(raw.AsSpan(0x00, 4)),
            FirstFileEncode = BinaryPrimitives.ReadUInt32LittleEndian(raw.AsSpan(0x0C, 4)),
            Unk10 = BinaryPrimitives.ReadUInt32LittleEndian(raw.AsSpan(0x10, 4)),
            Granularity = BinaryPrimitives.ReadUInt32LittleEndian(raw.AsSpan(0x28, 4)),
        };
        Buffer.BlockCopy(raw, 0x2C, b.Reserved16, 0, 16);

        uint chunkCount = BinaryPrimitives.ReadUInt32LittleEndian(raw.AsSpan(0x24, 4));
        int payloadStart = 60 + (int)(chunkCount * 4);
        if (raw.Length < payloadStart)
            throw new InvalidDataException("Truncated bundle chunk table.");

        b.CompressedChunks = new byte[chunkCount][];
        int pos = payloadStart;
        for (int i = 0; i < chunkCount; i++)
        {
            int csize = (int)BinaryPrimitives.ReadUInt32LittleEndian(raw.AsSpan(60 + i * 4, 4));
            if (pos + csize > raw.Length)
                throw new InvalidDataException($"Truncated chunk {i} payload.");
            var chunk = new byte[csize];
            Buffer.BlockCopy(raw, pos, chunk, 0, csize);
            b.CompressedChunks[i] = chunk;
            pos += csize;
        }
        return b;
    }

    public int CountRawBlocks()
    {
        int raw = 0;
        for (int i = 0; i < CompressedChunks.Length; i++)
        {
            var c = CompressedChunks[i];
            if (c.Length >= 2 && c[0] == 0xCC && c[1] == 0x06)
                raw++;
        }
        return raw;
    }

    public byte[] DecompressAll()
    {
        var output = new byte[UncompressedSize];
        int offset = 0;
        int gran = (int)Granularity;
        for (int i = 0; i < CompressedChunks.Length; i++)
        {
            int rawLen = Math.Min(gran, (int)UncompressedSize - offset);
            byte[] dec = OozNative.DecompressChunk(CompressedChunks[i], rawLen);
            Buffer.BlockCopy(dec, 0, output, offset, rawLen);
            offset += rawLen;
        }
        return output;
    }

    public byte[] SerializeRaw(byte[] newUncompressed)
    {
        int gran = Granularity > 0 ? (int)Granularity : 262144;
        int totalLen = newUncompressed.Length;
        int chunkCount = totalLen == 0 ? 0 : (totalLen + gran - 1) / gran;

        var packedChunks = new byte[chunkCount][];
        long totalPayload = 0;
        for (int i = 0; i < chunkCount; i++)
        {
            int off = i * gran;
            int len = Math.Min(gran, totalLen - off);
            packedChunks[i] = OozNative.PackRawChunk(newUncompressed.AsSpan(off, len));
            totalPayload += packedChunks[i].Length;
        }

        int headPayloadSize = 48 + chunkCount * 4;
        int headerSize = 60 + chunkCount * 4;
        var outBuf = new byte[headerSize + totalPayload];

        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x00, 4), (uint)totalLen);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x04, 4), (uint)totalPayload);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x08, 4), (uint)headPayloadSize);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x0C, 4), FirstFileEncode);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x10, 4), Unk10);
        BinaryPrimitives.WriteUInt64LittleEndian(outBuf.AsSpan(0x14, 8), (ulong)totalLen);
        BinaryPrimitives.WriteUInt64LittleEndian(outBuf.AsSpan(0x1C, 8), (ulong)totalPayload);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x24, 4), (uint)chunkCount);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x28, 4), (uint)gran);
        Buffer.BlockCopy(Reserved16, 0, outBuf, 0x2C, 16);

        int payloadPos = headerSize;
        for (int i = 0; i < chunkCount; i++)
        {
            BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(60 + i * 4, 4), (uint)packedChunks[i].Length);
            Buffer.BlockCopy(packedChunks[i], 0, outBuf, payloadPos, packedChunks[i].Length);
            payloadPos += packedChunks[i].Length;
        }
        return outBuf;
    }

    public byte[] SerializeSelectiveRaw(byte[] origUncompressed, byte[] newUncompressed)
    {
        if (origUncompressed.Length != newUncompressed.Length)
            return SerializeRaw(newUncompressed);

        int gran = (int)Granularity;
        int chunkCount = CompressedChunks.Length;
        var outChunks = new byte[chunkCount][];
        long totalPayload = 0;

        for (int i = 0; i < chunkCount; i++)
        {
            int off = i * gran;
            int len = Math.Min(gran, newUncompressed.Length - off);
            if (origUncompressed.AsSpan(off, len).SequenceEqual(newUncompressed.AsSpan(off, len)))
            {
                outChunks[i] = CompressedChunks[i];
            }
            else
            {
                outChunks[i] = OozNative.PackRawChunk(newUncompressed.AsSpan(off, len));
            }
            totalPayload += outChunks[i].Length;
        }

        int headPayloadSize = 48 + chunkCount * 4;
        int headerSize = 60 + chunkCount * 4;
        var outBuf = new byte[headerSize + totalPayload];

        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x00, 4), (uint)newUncompressed.Length);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x04, 4), (uint)totalPayload);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x08, 4), (uint)headPayloadSize);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x0C, 4), FirstFileEncode);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x10, 4), Unk10);
        BinaryPrimitives.WriteUInt64LittleEndian(outBuf.AsSpan(0x14, 8), (ulong)newUncompressed.Length);
        BinaryPrimitives.WriteUInt64LittleEndian(outBuf.AsSpan(0x1C, 8), (ulong)totalPayload);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x24, 4), (uint)chunkCount);
        BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(0x28, 4), (uint)gran);
        Buffer.BlockCopy(Reserved16, 0, outBuf, 0x2C, 16);

        int payloadPos = headerSize;
        for (int i = 0; i < chunkCount; i++)
        {
            BinaryPrimitives.WriteUInt32LittleEndian(outBuf.AsSpan(60 + i * 4, 4), (uint)outChunks[i].Length);
            Buffer.BlockCopy(outChunks[i], 0, outBuf, payloadPos, outChunks[i].Length);
            payloadPos += outChunks[i].Length;
        }
        return outBuf;
    }
}

public static class Bundles2Patcher
{
    public const string BackupDirName = "_RuDubBackup";
    private const string SteamAppId = "2694490";
    private static readonly JsonSerializerOptions JsonIndented = new() { WriteIndented = true };

    public static string Sha256File(string path)
    {
        using var sha = SHA256.Create();
        using var fs = File.OpenRead(path);
        return Convert.ToHexString(sha.ComputeHash(fs));
    }

    public static string DetectSteamBuildId(string gameDir)
    {
        try
        {
            string acf = Path.GetFullPath(Path.Combine(gameDir, "..", "..", $"appmanifest_{SteamAppId}.acf"));
            if (!File.Exists(acf))
                acf = Path.Combine(gameDir, $"appmanifest_{SteamAppId}.acf");
            if (!File.Exists(acf))
                return "unknown";
            string txt = File.ReadAllText(acf);
            var m = Regex.Match(txt, "\"buildid\"\\s+\"([^\"]+)\"", RegexOptions.IgnoreCase);
            return m.Success ? m.Groups[1].Value.Trim() : "unknown";
        }
        catch
        {
            return "unknown";
        }
    }

    /// <summary>
    /// Detects DUBBVOICE-patched _.index.bin by counting Oodle uncompressed raw blocks (0xCC 0x06).
    /// Empirically verified on PoE 2 buildid 27643583:
    ///   - Clean GGG Steam _.index.bin: 23 / 683 raw blocks
    ///   - DUBBVOICE-patched _.index.bin (1,403 dialogue bundles): 55 / 683 raw blocks (+32 raw blocks)
    /// Midpoint threshold >= 38 reliably distinguishes patched from clean with zero false positives.
    /// </summary>
    public static bool LooksLikeDubbvoicePatchedIndex(string indexPath, out int rawBlocks, out int totalBlocks)
    {
        rawBlocks = 0;
        totalBlocks = 0;
        try
        {
            var c = BundleContainer.ReadFromFile(indexPath);
            totalBlocks = c.CompressedChunks.Length;
            rawBlocks = c.CountRawBlocks();
            return rawBlocks >= 38;
        }
        catch
        {
            return false;
        }
    }

    public static bool IsBackupStale(string gameDir, out string prevBuildId, out string currentBuildId)
    {
        prevBuildId = "unknown";
        currentBuildId = DetectSteamBuildId(gameDir);
        string indexPath = Path.Combine(gameDir, "Bundles2", "_.index.bin");
        string backupDir = Path.Combine(gameDir, BackupDirName);
        string backupIdx = Path.Combine(backupDir, "_.index.bin");
        if (!File.Exists(indexPath) || !File.Exists(backupIdx))
            return false;

        string checksumsPath = Path.Combine(backupDir, "backup_checksums.json");
        string patchedPath = Path.Combine(backupDir, "patched_checksums.json");
        string metaPath = Path.Combine(backupDir, "install_meta.json");

        string? origSha = null;
        string? patchedSha = null;

        if (File.Exists(metaPath))
        {
            try
            {
                var meta = JsonSerializer.Deserialize<InstallMetadata>(File.ReadAllText(metaPath));
                if (meta != null)
                {
                    prevBuildId = meta.BuildId;
                    origSha = meta.OrigIndexSha256;
                    patchedSha = meta.PatchedIndexSha256;
                }
            }
            catch { }
        }
        if (string.IsNullOrEmpty(origSha) && File.Exists(checksumsPath))
        {
            try
            {
                var d = JsonSerializer.Deserialize<Dictionary<string, string>>(File.ReadAllText(checksumsPath));
                if (d != null && d.TryGetValue("_.index.bin", out var v))
                    origSha = v;
            }
            catch { }
        }
        if (string.IsNullOrEmpty(patchedSha) && File.Exists(patchedPath))
        {
            try
            {
                var d = JsonSerializer.Deserialize<Dictionary<string, string>>(File.ReadAllText(patchedPath));
                if (d != null && d.TryGetValue("_.index.bin", out var v))
                    patchedSha = v;
            }
            catch { }
        }

        string liveSha = Sha256File(indexPath);
        bool matchesPatched = !string.IsNullOrEmpty(patchedSha) && string.Equals(liveSha, patchedSha, StringComparison.OrdinalIgnoreCase);
        bool matchesOrig = !string.IsNullOrEmpty(origSha) && string.Equals(liveSha, origSha, StringComparison.OrdinalIgnoreCase);

        if (matchesPatched || matchesOrig)
            return false;

        // Legacy v1.0 migration guard: if backup_checksums.json exists WITHOUT install_meta.json / patched_checksums.json,
        // check whether the live _.index.bin has our 0xCC 0x06 raw blocks while _RuDubBackup\_.index.bin is a clean original.
        // If so, the game has our legacy v1.0 dub (NOT a Steam update) — DO NOT treat _RuDubBackup as stale or delete it!
        bool isLegacyBackup = File.Exists(checksumsPath) && !File.Exists(metaPath) && !File.Exists(patchedPath);
        if (isLegacyBackup)
        {
            bool livePatched = LooksLikeDubbvoicePatchedIndex(indexPath, out int liveRaw, out _);
            bool backupPatched = LooksLikeDubbvoicePatchedIndex(backupIdx, out int bakRaw, out _);
            if (livePatched && !backupPatched && liveRaw >= bakRaw + 15)
                return false;
        }

        // If live _.index.bin matches neither our last patched index nor the backed-up original index,
        // the game client was updated (e.g. by Steam) and the old _RuDubBackup MUST NOT be applied over it!
        return true;
    }

    public static List<DubEntry> ReadDubIndex(string indexBinPath)
    {
        var list = new List<DubEntry>();
        using var fs = File.OpenRead(indexBinPath);
        using var br = new BinaryReader(fs, Encoding.UTF8);
        string magic = Encoding.ASCII.GetString(br.ReadBytes(8));
        if (magic != "DVPOE2R1")
            throw new InvalidDataException($"Invalid DUBBVOICE index magic: {magic}");
        int count = br.ReadInt32();
        list.Capacity = count;
        for (int i = 0; i < count; i++)
        {
            ulong hash = br.ReadUInt64();
            long packOff = br.ReadInt64();
            int packSize = br.ReadInt32();
            string bundleRel = br.ReadString();
            string audioPath = br.ReadString();
            list.Add(new DubEntry(hash, packOff, packSize, bundleRel, audioPath));
        }
        return list;
    }

    public static InstallResult Install(
        string gameDir,
        string packDir,
        DubPackManifest manifest,
        Action<int, int, string>? onProgress = null)
    {
        string bundlesRoot = Path.Combine(gameDir, "Bundles2");
        string indexPath = Path.Combine(bundlesRoot, "_.index.bin");
        if (!File.Exists(indexPath))
            throw new FileNotFoundException("Не найден файл Bundles2\\_.index.bin в папке игры.", indexPath);

        string packPath = Path.Combine(packDir, manifest.PackFile);
        string entriesPath = Path.Combine(packDir, manifest.IndexFile);
        if (!File.Exists(packPath) || !File.Exists(entriesPath))
            throw new FileNotFoundException("Не найдены файлы озвучки рядом с установщиком (poe2_rudub_pack.bin / poe2_rudub_entries.bin).");

        onProgress?.Invoke(0, 100, "Чтение индекса русской озвучки DUBBVOICE...");
        var entries = ReadDubIndex(entriesPath);
        var byHash = new Dictionary<ulong, DubEntry>(entries.Count);
        foreach (var e in entries)
            byHash[e.Hash] = e;

        string backupDir = Path.Combine(gameDir, BackupDirName);
        string checksumsPath = Path.Combine(backupDir, "backup_checksums.json");
        string patchedChecksumsPath = Path.Combine(backupDir, "patched_checksums.json");
        string metaPath = Path.Combine(backupDir, "install_meta.json");

        // Stage 8 guard: detect if Steam/launcher updated the game since _RuDubBackup was created
        bool staleBackupReset = false;
        string prevBuildId = "unknown";
        string currentBuildId = DetectSteamBuildId(gameDir);

        if (Directory.Exists(backupDir) && File.Exists(Path.Combine(backupDir, "_.index.bin")))
        {
            if (IsBackupStale(gameDir, out prevBuildId, out currentBuildId))
            {
                staleBackupReset = true;
                onProgress?.Invoke(1, 100, $"Обнаружено обновление игры (build {prevBuildId} → {currentBuildId}): сброс устаревшего _RuDubBackup...");
                // Preserve clean video backups across bundle-only Steam updates
                string vidBakTmp = Path.Combine(gameDir, "_RuDubBackup_vidtmp");
                string vidBakOrig = Path.Combine(backupDir, VideoPatcher.VideoBackupSubdir);
                string vidChkOrig = Path.Combine(backupDir, VideoPatcher.VideoBackupChecksumsFile);
                bool savedVids = false;
                if (Directory.Exists(vidBakOrig) && File.Exists(vidChkOrig))
                {
                    if (Directory.Exists(vidBakTmp)) Directory.Delete(vidBakTmp, recursive: true);
                    Directory.CreateDirectory(vidBakTmp);
                    Directory.Move(vidBakOrig, Path.Combine(vidBakTmp, VideoPatcher.VideoBackupSubdir));
                    File.Move(vidChkOrig, Path.Combine(vidBakTmp, VideoPatcher.VideoBackupChecksumsFile));
                    savedVids = true;
                }
                Directory.Delete(backupDir, recursive: true);
                if (savedVids)
                {
                    Directory.CreateDirectory(backupDir);
                    Directory.Move(Path.Combine(vidBakTmp, VideoPatcher.VideoBackupSubdir), vidBakOrig);
                    File.Move(Path.Combine(vidBakTmp, VideoPatcher.VideoBackupChecksumsFile), vidChkOrig);
                    Directory.Delete(vidBakTmp, recursive: true);
                }
            }
        }

        Directory.CreateDirectory(backupDir);
        var checksums = File.Exists(checksumsPath)
            ? (JsonSerializer.Deserialize<Dictionary<string, string>>(File.ReadAllText(checksumsPath)) ?? new Dictionary<string, string>())
            : new Dictionary<string, string>();
        var patchedChecksums = File.Exists(patchedChecksumsPath)
            ? (JsonSerializer.Deserialize<Dictionary<string, string>>(File.ReadAllText(patchedChecksumsPath)) ?? new Dictionary<string, string>())
            : new Dictionary<string, string>();

        // Backup _.index.bin if not backed up yet for this game build
        string indexBackup = Path.Combine(backupDir, "_.index.bin");
        if (!File.Exists(indexBackup))
        {
            // Safety guard: NEVER back up an already-patched Russian _.index.bin as if it were an English original!
            if (LooksLikeDubbvoicePatchedIndex(indexPath, out int liveRaw, out int liveTot))
            {
                throw new InvalidOperationException(
                    $"Обнаружен уже пропатченный Bundles2\\_.index.bin ({liveRaw}/{liveTot} несжатых блоков 0xCC 0x06), но папка _RuDubBackup отсутствует. " +
                    "Установщик остановил копирование, чтобы не сохранить озвучку вместо английского оригинала. " +
                    "Выполните в Steam «Проверить целостность файлов игры», затем запустите установку снова.");
            }
            onProgress?.Invoke(2, 100, "Резервная копия Bundles2\\_.index.bin...");
            string origSha = Sha256File(indexPath);
            File.Copy(indexPath, indexBackup, overwrite: true);
            checksums["_.index.bin"] = origSha;
            File.WriteAllText(checksumsPath, JsonSerializer.Serialize(checksums, JsonIndented));
        }
        string origIndexSha = checksums.TryGetValue("_.index.bin", out var osha) ? osha : Sha256File(indexBackup);

        onProgress?.Invoke(5, 100, "Распаковка Bundles2\\_.index.bin (Oodle)...");
        var indexContainer = BundleContainer.ReadFromFile(indexBackup);
        byte[] origIndexBuf = indexContainer.DecompressAll();
        byte[] newIndexBuf = (byte[])origIndexBuf.Clone();

        // Parse bundlesInfo
        int pos = 0;
        int bundlesCount = BinaryPrimitives.ReadInt32LittleEndian(newIndexBuf.AsSpan(pos, 4));
        pos += 4;
        var bundleNames = new string[bundlesCount];
        var bundleSizeOffsets = new int[bundlesCount];
        for (int i = 0; i < bundlesCount; i++)
        {
            int nameLen = BinaryPrimitives.ReadInt32LittleEndian(newIndexBuf.AsSpan(pos, 4));
            pos += 4;
            bundleNames[i] = Encoding.UTF8.GetString(newIndexBuf, pos, nameLen);
            pos += nameLen;
            bundleSizeOffsets[i] = pos;
            pos += 4;
        }

        // Parse filesInfo (20 bytes/record) and identify target bundles dynamically by MurmurHash64A
        int filesCount = BinaryPrimitives.ReadInt32LittleEndian(newIndexBuf.AsSpan(pos, 4));
        pos += 4;
        int filesTableStart = pos;

        var bundleFiles = new Dictionary<int, List<(int RecOffset, ulong Hash, int OrigOff, int OrigSize)>>();
        var bundlesToPatch = new HashSet<int>();

        for (int i = 0; i < filesCount; i++)
        {
            int recOff = filesTableStart + i * 20;
            ulong hash = BinaryPrimitives.ReadUInt64LittleEndian(newIndexBuf.AsSpan(recOff, 8));
            int bIdx = BinaryPrimitives.ReadInt32LittleEndian(newIndexBuf.AsSpan(recOff + 8, 4));
            if (byHash.ContainsKey(hash))
                bundlesToPatch.Add(bIdx);
        }

        for (int i = 0; i < filesCount; i++)
        {
            int recOff = filesTableStart + i * 20;
            int bIdx = BinaryPrimitives.ReadInt32LittleEndian(newIndexBuf.AsSpan(recOff + 8, 4));
            if (!bundlesToPatch.Contains(bIdx)) continue;

            ulong hash = BinaryPrimitives.ReadUInt64LittleEndian(newIndexBuf.AsSpan(recOff, 8));
            int fOff = BinaryPrimitives.ReadInt32LittleEndian(newIndexBuf.AsSpan(recOff + 12, 4));
            int fSize = BinaryPrimitives.ReadInt32LittleEndian(newIndexBuf.AsSpan(recOff + 16, 4));
            if (!bundleFiles.TryGetValue(bIdx, out var lst))
            {
                lst = new List<(int, ulong, int, int)>();
                bundleFiles[bIdx] = lst;
            }
            lst.Add((recOff, hash, fOff, fSize));
        }

        // Upgrade guard (e.g. v2.0 -> v2.1): restore any previously-backed-up bundles that are no longer
        // patched by the new version so live files on disk match the clean _.index.bin offsets byte-for-byte.
        var activeBundleRels = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        foreach (int bIdx in bundlesToPatch)
            activeBundleRels.Add(bundleNames[bIdx].Replace('/', Path.DirectorySeparatorChar) + ".bundle.bin");

        var obsoleteBackedUp = new List<string>();
        foreach (var kv in checksums)
        {
            string relKey = kv.Key;
            if (relKey.Equals("_.index.bin", StringComparison.OrdinalIgnoreCase)) continue;
            string normRel = relKey.Replace('/', Path.DirectorySeparatorChar).Replace('\\', Path.DirectorySeparatorChar);
            if (!activeBundleRels.Contains(normRel))
                obsoleteBackedUp.Add(relKey);
        }
        foreach (string relKey in obsoleteBackedUp)
        {
            string normRel = relKey.Replace('/', Path.DirectorySeparatorChar).Replace('\\', Path.DirectorySeparatorChar);
            string bakPath = Path.Combine(backupDir, normRel);
            string livePath = Path.Combine(bundlesRoot, normRel);
            if (File.Exists(bakPath))
            {
                string tmp = livePath + ".restore.tmp";
                File.Copy(bakPath, tmp, overwrite: true);
                string restoredSha = Sha256File(tmp);
                if (!string.Equals(restoredSha, checksums[relKey], StringComparison.OrdinalIgnoreCase))
                {
                    File.Delete(tmp);
                    throw new InvalidOperationException($"SHA-256 не совпал при возврате устаревшего бандла {relKey} во время обновления версии.");
                }
                File.Move(tmp, livePath, overwrite: true);
                File.Delete(bakPath);
            }
            checksums.Remove(relKey);
            patchedChecksums.Remove(relKey);
        }

        int totalBundles = bundlesToPatch.Count;
        int doneBundles = 0;
        int patchedClips = 0;
        int untouchedInPatchedBundles = 0;

        using var packFs = new FileStream(packPath, FileMode.Open, FileAccess.Read, FileShare.Read, 1 << 20);

        foreach (int bIdx in bundlesToPatch)
        {
            doneBundles++;
            string relNoExt = bundleNames[bIdx];
            string relBundle = relNoExt.Replace('/', Path.DirectorySeparatorChar) + ".bundle.bin";
            string liveBundlePath = Path.Combine(bundlesRoot, relBundle);
            string bakBundlePath = Path.Combine(backupDir, relBundle);

            if (doneBundles == 1 || doneBundles % 20 == 0 || doneBundles == totalBundles)
            {
                int pct = 8 + (int)(86.0 * doneBundles / Math.Max(1, totalBundles));
                onProgress?.Invoke(pct, 100, $"Установка озвучки ({doneBundles} / {totalBundles}): {Path.GetFileName(relBundle)}");
            }

            if (!File.Exists(liveBundlePath))
                throw new FileNotFoundException($"Не найден бандл игры: {relBundle}", liveBundlePath);

            // Also verify individual bundle wasn't silently updated while _.index.bin was restored/changed
            if (!File.Exists(bakBundlePath))
            {
                Directory.CreateDirectory(Path.GetDirectoryName(bakBundlePath)!);
                string origSha = Sha256File(liveBundlePath);
                File.Copy(liveBundlePath, bakBundlePath, overwrite: true);
                checksums[relBundle] = origSha;
            }

            var container = BundleContainer.ReadFromFile(bakBundlePath);
            byte[] origBundleData = container.DecompressAll();

            var recs = bundleFiles[bIdx];
            recs.Sort((a, b) => a.OrigOff.CompareTo(b.OrigOff));

            using var ms = new MemoryStream(origBundleData.Length + 65536);
            foreach (var rec in recs)
            {
                int newOff = (int)ms.Position;
                int newSize;
                if (byHash.TryGetValue(rec.Hash, out var dub))
                {
                    var oggBuf = new byte[dub.PackSize];
                    packFs.Seek(dub.PackOffset, SeekOrigin.Begin);
                    packFs.ReadExactly(oggBuf, 0, dub.PackSize);
                    ms.Write(oggBuf, 0, oggBuf.Length);
                    newSize = oggBuf.Length;
                    patchedClips++;
                }
                else
                {
                    if (rec.OrigOff + rec.OrigSize > origBundleData.Length)
                        throw new InvalidDataException($"Corrupt original record in {relBundle}");
                    ms.Write(origBundleData, rec.OrigOff, rec.OrigSize);
                    newSize = rec.OrigSize;
                    untouchedInPatchedBundles++;
                }
                BinaryPrimitives.WriteInt32LittleEndian(newIndexBuf.AsSpan(rec.RecOffset + 12, 4), newOff);
                BinaryPrimitives.WriteInt32LittleEndian(newIndexBuf.AsSpan(rec.RecOffset + 16, 4), newSize);
            }

            byte[] rebuiltPayload = ms.ToArray();
            BinaryPrimitives.WriteUInt32LittleEndian(newIndexBuf.AsSpan(bundleSizeOffsets[bIdx], 4), (uint)rebuiltPayload.Length);

            byte[] serializedBundle = container.SerializeRaw(rebuiltPayload);
            string tmpBundle = liveBundlePath + ".rudub.tmp";
            File.WriteAllBytes(tmpBundle, serializedBundle);
            patchedChecksums[relBundle] = Convert.ToHexString(SHA256.HashData(serializedBundle));
            File.Move(tmpBundle, liveBundlePath, overwrite: true);
        }

        // Write updated _.index.bin (selective raw blocks — untouched 256KB chunks preserved verbatim)
        onProgress?.Invoke(96, 100, "Обновление индекса Bundles2\\_.index.bin...");
        byte[] serializedIndex = indexContainer.SerializeSelectiveRaw(origIndexBuf, newIndexBuf);
        string patchedIndexSha = Convert.ToHexString(SHA256.HashData(serializedIndex));
        string tmpIndex = indexPath + ".rudub.tmp";
        File.WriteAllBytes(tmpIndex, serializedIndex);
        File.Move(tmpIndex, indexPath, overwrite: true);
        patchedChecksums["_.index.bin"] = patchedIndexSha;

        int unmatchedPackEntries = Math.Max(0, entries.Count - patchedClips);
        int estimatedNewEnglish = Math.Max(0, untouchedInPatchedBundles - manifest.TotalNonSpeechKept);

        var meta = new InstallMetadata
        {
            BuildId = currentBuildId,
            PackVersion = manifest.Version,
            InstalledAtUtc = DateTime.UtcNow.ToString("O"),
            OrigIndexSha256 = origIndexSha,
            PatchedIndexSha256 = patchedIndexSha,
            PatchedClips = patchedClips,
            PatchedBundles = totalBundles,
            UnmatchedPackEntries = unmatchedPackEntries,
            UntouchedFilesInPatchedBundles = untouchedInPatchedBundles,
            EstimatedNewEnglishClips = estimatedNewEnglish,
        };

        File.WriteAllText(checksumsPath, JsonSerializer.Serialize(checksums, JsonIndented));
        File.WriteAllText(patchedChecksumsPath, JsonSerializer.Serialize(patchedChecksums, JsonIndented));
        File.WriteAllText(metaPath, JsonSerializer.Serialize(meta, JsonIndented));

        // Built-in read-back verification of patched _.index.bin
        onProgress?.Invoke(99, 100, "Проверка целостности обновлённого индекса (read-back)...");
        var verifyIdx = BundleContainer.ReadFromFile(indexPath);
        byte[] verifyBuf = verifyIdx.DecompressAll();
        if (verifyBuf.Length != newIndexBuf.Length || !verifyBuf.AsSpan().SequenceEqual(newIndexBuf))
            throw new InvalidOperationException("Ошибка read-back проверки Bundles2\\_.index.bin!");

        string doneMsg = staleBackupReset
            ? $"Обновлено под новый патч (build {currentBuildId}): установлено {patchedClips:N0} реплик, новых на английском: ~{estimatedNewEnglish:N0}."
            : $"Готово! Установлено {patchedClips:N0} реплик в {totalBundles:N0} архивах.";
        onProgress?.Invoke(100, 100, doneMsg);

        return new InstallResult(
            patchedClips,
            totalBundles,
            unmatchedPackEntries,
            untouchedInPatchedBundles,
            estimatedNewEnglish,
            staleBackupReset,
            prevBuildId,
            currentBuildId
        );
    }

    public static UninstallResult Uninstall(string gameDir, Action<int, int, string>? onProgress = null)
    {
        string bundlesRoot = Path.Combine(gameDir, "Bundles2");
        string backupDir = Path.Combine(gameDir, BackupDirName);
        string checksumsPath = Path.Combine(backupDir, "backup_checksums.json");
        if (!File.Exists(checksumsPath))
            throw new FileNotFoundException("Резервная копия русской озвучки не найдена в _RuDubBackup.");

        // Stage 8 safety guard: if Steam already updated the game, NEVER overwrite the newer client with an old backup!
        if (IsBackupStale(gameDir, out string prevBuild, out string curBuild))
        {
            onProgress?.Invoke(50, 100, $"Обнаружено обновление игры (build {prevBuild} → {curBuild}): очищаю устаревший _RuDubBackup...");
            Directory.Delete(backupDir, recursive: true);
            onProgress?.Invoke(100, 100, "Устаревший _RuDubBackup удалён. Оригиналы новой версии игры уже на месте.");
            return new UninstallResult(
                0,
                true,
                $"Игра уже обновилась (build {prevBuild} → {curBuild}), поэтому оригинальная английская озвучка новой версии уже установлена. Устаревшая папка _RuDubBackup удалена без перезаписи файлов новой версии."
            );
        }

        var checksums = JsonSerializer.Deserialize<Dictionary<string, string>>(File.ReadAllText(checksumsPath))
            ?? throw new InvalidDataException("Повреждён файл backup_checksums.json.");

        int total = checksums.Count;
        int done = 0;
        foreach (var kv in checksums)
        {
            done++;
            string rel = kv.Key;
            string expectedSha = kv.Value.ToUpperInvariant();
            if (done == 1 || done % 25 == 0 || done == total)
            {
                int pct = (int)(100.0 * done / Math.Max(1, total));
                onProgress?.Invoke(pct, 100, $"Восстановление оригинала ({done} / {total}): {Path.GetFileName(rel)}");
            }

            string bakPath = Path.Combine(backupDir, rel);
            string livePath = Path.Combine(bundlesRoot, rel);
            if (!File.Exists(bakPath))
                throw new FileNotFoundException($"Отсутствует файл резервной копии: {rel}", bakPath);

            string tmp = livePath + ".restore.tmp";
            File.Copy(bakPath, tmp, overwrite: true);
            string restoredSha = Sha256File(tmp);
            if (!string.Equals(restoredSha, expectedSha, StringComparison.OrdinalIgnoreCase))
            {
                File.Delete(tmp);
                throw new InvalidOperationException($"SHA-256 не совпал после восстановления: {rel}");
            }
            File.Move(tmp, livePath, overwrite: true);
        }

        Directory.Delete(backupDir, recursive: true);
        string msg = $"Оригинальная английская озвучка полностью восстановлена ({total:N0} файлов сверено по SHA-256).";
        onProgress?.Invoke(100, 100, msg);
        return new UninstallResult(total, false, msg);
    }
}
