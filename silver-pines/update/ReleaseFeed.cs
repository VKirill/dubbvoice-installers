using System.Security.Cryptography;

namespace SilverPinesRuDubInstaller;

internal sealed record Release(byte[] Raw, Manifest Pack, string Digest)
{
    internal string Version => Pack.Version!;
    internal Version Number => System.Version.Parse(Version.Split('.').Length == 2 ? Version + ".0" : Version);
}

// Only data patches from our HTTPS origin. No downloaded executables, URLs or zip entries.
internal sealed class ReleaseFeed(HttpClient client)
{
    private static readonly Uri Origin = new("https://dubbvoice.ru/updates/silver-pines/");
    private async Task Fetch(string path, Stream dest, int limit, TimeSpan timeout)
    {
        using var cancel = new CancellationTokenSource(timeout);
        using var response = await client.GetAsync(new Uri(Origin, path),
            HttpCompletionOption.ResponseHeadersRead, cancel.Token);
        response.EnsureSuccessStatusCode();
        if (response.Content.Headers.ContentLength > limit) throw new InvalidDataException("Слишком большой файл.");
        await using var stream = await response.Content.ReadAsStreamAsync(cancel.Token);
        byte[] buffer = new byte[65536];
        int n;
        while ((n = await stream.ReadAsync(buffer, cancel.Token)) > 0)
        {
            if ((limit -= n) < 0) throw new InvalidDataException("Превышен размер файла.");
            await dest.WriteAsync(buffer.AsMemory(0, n), cancel.Token);
        }
    }

    internal async Task<Release?> Latest(Release local)
    {
        using var dest = new MemoryStream();
        await Fetch(local.Pack.BuildId + "/latest.json", dest, 32768, TimeSpan.FromSeconds(7));
        var release = Patcher.ReleaseData(dest.ToArray());
        return release.Number > local.Number ? release : null;
    }

    internal async Task Download(Release release, Change file, string dest)
    {
        string path = $"{release.Pack.BuildId}/{release.Version}/patches/{Path.GetFileName(file.Path)}.vcdiff";
        using var output = new FileStream(dest, FileMode.CreateNew, FileAccess.ReadWrite);
        await Fetch(path, output, file.DeltaBytes, TimeSpan.FromMinutes(8));
        output.Position = 0;
        if (output.Length != file.DeltaBytes ||
            Convert.ToHexStringLower(SHA256.HashData(output)) != file.DeltaSha256)
            throw new InvalidDataException("Ошибка проверки загрузки.");
    }
}
