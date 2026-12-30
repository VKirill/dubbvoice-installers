using BepInEx;
using BepInEx.Unity.IL2CPP;
using UnityEngine;
using Process = System.Diagnostics.Process;

namespace Dubbvoice.Updates;

[BepInPlugin("ru.dubbvoice.silverpines.updates", "DUBBVOICE • Обновления", "2.0.0")]
public sealed class Plugin : BasePlugin
{
    public override void Load() => AddComponent<UpdateMenu>();
}

public sealed class UpdateMenu : MonoBehaviour
{
    public UpdateMenu(IntPtr ptr) : base(ptr) { }

    private SystemMenuManager? menu;
    private Process? helper;
    private Task<string?>? reply;
    private string? version, digest;
    private bool dismissed, downloading, failed, attempted;
    private float nextCheck;

    private bool OnFrontPage()
    {
        if (!menu && Time.realtimeSinceStartup >= nextCheck)
        {
            nextCheck = Time.realtimeSinceStartup + 1;
            menu = UnityEngine.Object.FindObjectOfType<SystemMenuManager>();
        }
        return menu && menu!.m_menuActive && menu.m_frontPage && menu.m_activePage == menu.m_frontPage
            && !menu.m_levelTransitionActive && !LevelManager.LevelTransitionActive;
    }

    private void StartHelper(bool apply)
    {
        attempted = true;
        downloading = apply;
        failed = false;
        string folder = Path.Combine(Paths.GameRootPath, "DUBBVOICE");
        var info = new System.Diagnostics.ProcessStartInfo(Path.Combine(folder, "Dubbvoice.Update.exe"))
        {
            UseShellExecute = false, CreateNoWindow = true, WorkingDirectory = folder,
            RedirectStandardOutput = true, RedirectStandardInput = true
        };
        info.ArgumentList.Add(apply ? "apply" : "probe");
        if (apply)
        {
            info.ArgumentList.Add(digest!);
            info.ArgumentList.Add(Environment.ProcessId.ToString());
        }
        helper = Process.Start(info) ?? throw new IOException();
        reply = helper.StandardOutput.ReadLineAsync();
    }

    private void CloseHelper()
    {
        reply = null;
        // Closing stdin cancels the ready handshake if the player leaves the menu.
        try { helper?.StandardInput.Close(); } catch (IOException) { }
        helper?.Dispose();
        helper = null;
        downloading = false;
    }

    public void Update()
    {
        if (dismissed) return;
        try
        {
            if (!OnFrontPage())
            {
                if (downloading) { CloseHelper(); dismissed = true; }
                return;
            }
            if (!attempted) StartHelper(false);
            if (reply?.IsCompleted != true) return;
            var line = reply.GetAwaiter().GetResult();
            if (downloading)
            {
                if (line == "READY")
                {
                    helper!.StandardInput.WriteLine("APPLY");
                    helper.StandardInput.Flush();
                    dismissed = true;
                    CloseHelper();
                    Application.Quit();
                    return;
                }
                failed = true;
            }
            else if (line?.Split(' ') is [var number, var hash] && Version.TryParse(number, out _)
                && hash.Length == 64 && hash.All(Uri.IsHexDigit))
            {
                version = number;
                digest = hash;
            }
            CloseHelper();
        }
        catch { failed = downloading; CloseHelper(); }
    }

    public void OnDestroy() => CloseHelper();

    public void OnGUI()
    {
        if (dismissed || version == null || !OnFrontPage()) return;
        float x = Math.Max(8, Screen.width - 396);
        float y = 44;
        GUI.Box(new Rect(x, y, 372, 128), "");
        var tint = GUI.color;
        GUI.color = new Color(1f, 0.73f, 0.36f, 1f);
        GUI.Label(new Rect(x + 16, y + 8, 320, 24), "DUBBVOICE   /   РУССКАЯ ОЗВУЧКА");
        GUI.color = tint;
        GUI.Label(new Rect(x + 16, y + 33, 344, 24), failed ? "Не удалось обновить. Файлы не заменены."
            : downloading ? "Загрузка и проверка файлов…" : "Доступно обновление озвучки до " + version);
        GUI.Label(new Rect(x + 16, y + 55, 344, 24), "После проверки игра закроется для установки.");
        if (downloading) return;
        // Offline interop only exposes the button overload with an explicit style.
        var button = GUI.skin.button;
        if (GUI.Button(new Rect(x + 16, y + 83, 171, 32), new GUIContent(failed ? "Повторить" : "Обновить"), button))
        {
            try { StartHelper(true); }
            catch { failed = true; CloseHelper(); }
        }
        if (GUI.Button(new Rect(x + 197, y + 83, 159, 32), new GUIContent("Позже"), button)) dismissed = true;
    }
}
