using System;
using System.IO;
using System.Runtime.InteropServices;
using System.Text.Json;
using System.Windows;
using System.Windows.Interop;
using System.Windows.Media;

namespace SilverPinesRuDubInstaller;

public partial class App : Application
{
    [DllImport("kernel32.dll")]
    private static extern bool AttachConsole(int processId);

    protected override void OnStartup(StartupEventArgs e)
    {
        base.OnStartup(e);
        RenderOptions.ProcessRenderMode = RenderMode.SoftwareOnly;
        if (e.Args.Length == 0)
        {
            new MainWindow().Show();
            return;
        }

        AttachConsole(-1);
        try
        {
            string? game = null;
            Mode? mode = null;
            bool allowDownload = false;
            for (var i = 0; i < e.Args.Length; ++i)
            {
                var arg = e.Args[i].ToLowerInvariant();
                if (arg == "-gamedir" && game == null && i + 1 < e.Args.Length)
                {
                    game = e.Args[++i];
                    continue;
                }
                if (arg == "-allowruntimedownload" && !allowDownload)
                {
                    allowDownload = true;
                    continue;
                }
                if (mode != null) throw new ArgumentException("Укажите только один режим.");
                mode = arg switch
                {
                    "-verifyonly" => Mode.VerifyOnly,
                    "-silentinstall" => Mode.SilentInstall,
                    "-silentuninstall" => Mode.SilentUninstall,
                    _ => throw new ArgumentException($"Неизвестный или неполный параметр: {arg}")
                };
            }
            if (mode == null) throw new ArgumentException("Не указан режим.");
            if (mode == Mode.VerifyOnly) game ??= GameDetector.FindGameDir()?.Path;
            if (string.IsNullOrWhiteSpace(game))
                throw new ArgumentException("Укажите полный путь к игре через -GameDir.");
            if (allowDownload && mode != Mode.SilentInstall)
                throw new ArgumentException("-AllowRuntimeDownload нужен только при установке.");
            var result = Patcher.Run(game, AppContext.BaseDirectory, mode.Value, (_, _) => { }, () =>
            {
                if (allowDownload) Console.Error.WriteLine("Загрузка BepInEx с builds.bepinex.dev (40,5 МБ).");
                return allowDownload;
            });
            Console.WriteLine(JsonSerializer.Serialize(new
            {
                ok = true, gameDir = game, state = result.State, buildId = result.BuildId,
                hasBackup = result.HasBackup, files = result.Files, savedRuntime = result.SavedRuntime
            }));
            Shutdown(0);
        }
        catch (Exception ex)
        {
            Console.WriteLine(JsonSerializer.Serialize(new { ok = false, error = ex.Message }));
            Shutdown(ex is ArgumentException ? 2 : 1);
        }
    }
}
