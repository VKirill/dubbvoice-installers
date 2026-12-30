using System.Diagnostics;
using System.Runtime.InteropServices;
using SilverPinesRuDubInstaller;

string root = Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, ".."));
bool installing = false;
try
{
    if (args is ["recover"]) { Patcher.Recover(root); return 0; }
    if (Directory.Exists(Path.Combine(root, Patcher.Pending))) return 1;
    var current = Patcher.Current(root);
    if (args is ["restore"])
    {
        Patcher.Run(root, AppContext.BaseDirectory, Mode.SilentUninstall, (_, _) => { });
        return 0;
    }
    using var http = new HttpClient(new HttpClientHandler { AllowAutoRedirect = false, UseCookies = false })
        { Timeout = Timeout.InfiniteTimeSpan };
    var feed = new ReleaseFeed(http);
    var next = await feed.Latest(current);
    if (next == null) return 0;
    if (args is ["probe"])
    {
        // Only pay for the full bank verification when an upgrade actually exists.
        if (Patcher.Current(root, true).Digest != current.Digest) return 1;
        Console.WriteLine($"{next.Version} {next.Digest}");
        return 0;
    }
    if (args is not ["apply", var digest, var id] || digest != next.Digest) return 1;
    using var game = Process.GetProcessById(int.Parse(id));
    if (!string.Equals(game.MainModule?.FileName, Path.Combine(root, "Carpenter.exe"),
        StringComparison.OrdinalIgnoreCase)) return 1;
    var stage = Directory.CreateDirectory(Path.Combine(root, ".dubbvoice-" + Guid.NewGuid().ToString("N"))).FullName;
    try
    {
        await Patcher.Prepare(root, stage, current, next, feed);
        if (game.HasExited) return 1;
        Console.WriteLine("READY");
        Console.Out.Flush();
        if (await Console.In.ReadLineAsync().WaitAsync(TimeSpan.FromSeconds(30)) != "APPLY") return 1;
        installing = true;
        if (!game.WaitForExit(90000)) throw new IOException("Игра не закрылась.");
        Patcher.Upgrade(root, stage, current, next);
    }
    finally
    {
        if (Directory.Exists(stage)) Directory.Delete(stage, true);
    }
    Notify($"Озвучка обновлена до {next.Version}. Можно запустить Silver Pines.");
    return 0;
}
catch (Exception ex)
{
    if (installing)
        Notify(Directory.Exists(Path.Combine(root, Patcher.Pending))
            ? "Обновление прервано. Не запускайте игру. Выполните Dubbvoice.Update.exe recover."
            : "Не удалось обновить озвучку. Проверьте файлы и повторите попытку.");
    Console.Error.WriteLine(ex.GetType().Name);
    return 1;
}

static void Notify(string message)
{
    if (OperatingSystem.IsWindows()) MessageBoxW(IntPtr.Zero, message, "DUBBVOICE • Silver Pines", 0x40);
}

[DllImport("user32.dll", CharSet = CharSet.Unicode, ExactSpelling = true)]
static extern int MessageBoxW(IntPtr window, string text, string title, uint flags);
