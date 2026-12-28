using System;
using System.IO;
using System.Text.Json;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Imaging;

namespace Poe2RuDubInstaller;

public partial class MainWindow : Window
{
    private const string LegalText =
        "ЛЮБИТЕЛЬСКАЯ НЕКОММЕРЧЕСКАЯ МОДИФИКАЦИЯ (ФАНАТСКАЯ ОЗВУЧКА) — DUBBVOICE (dubbvoice.ru)\r\n\r\n" +
        "1. Неофициальный статус и права: данный русификатор звука является независимой любительской модификацией и не связан с Grinding Gear Games. Все права на игру Path of Exile 2, товарные знаки, сценарий, персонажей и исходные материалы принадлежат их законным правообладателям.\r\n" +
        "2. Отсутствие оригинальных файлов игры: установщик НЕ содержит и НЕ распространяет оригинальные файлы игры. В составе находятся исключительно файлы русской озвучки, которые применяются локально к уже установленной копии игры.\r\n" +
        "3. Безопасность и откат: перед изменением файлов автоматически создаётся резервная копия оригиналов в папке _RuDubBackup с проверкой SHA-256. Вернуть исходную английскую озвучку можно одной кнопкой «Удалить и вернуть оригинал» или проверкой целостности файлов в Steam.\r\n" +
        "4. Условия использования: модификация предоставляется бесплатно для личного некоммерческого использования «как есть» (AS IS).";

    private DubPackManifest? _manifest;
    private bool _busy;

    public MainWindow(string initialGameDir)
    {
        InitializeComponent();
        TxtLegal.Text = LegalText;
        try
        {
            Icon = BitmapFrame.Create(new Uri("pack://application:,,,/assets/dubbvoice.ico"));
        }
        catch { }

        LoadManifest();

        if (!string.IsNullOrWhiteSpace(initialGameDir))
        {
            TxtGameDir.Text = initialGameDir;
        }
        else
        {
            var found = GameDetector.FindGameDir();
            if (found != null)
            {
                TxtGameDir.Text = found.Path;
                TxtDetectBadge.Text = $"Найдено ({found.Source})";
            }
            else
            {
                TxtGameDir.Text = "";
                TxtDetectBadge.Text = "Не найдено";
            }
        }
        RefreshState();
    }

    private void LoadManifest()
    {
        try
        {
            string mp = Path.Combine(AppContext.BaseDirectory, "installer_manifest.json");
            if (File.Exists(mp))
            {
                _manifest = JsonSerializer.Deserialize<DubPackManifest>(File.ReadAllText(mp),
                    new JsonSerializerOptions { PropertyNameCaseInsensitive = true });
                if (_manifest != null)
                {
                    int vCnt = VideoPatcher.CountPackVideos(AppContext.BaseDirectory, _manifest);
                    string vPart = vCnt > 0 ? $" · {vCnt:N0} видеороликов" : "";
                    TxtSubtitle.Text = $"{_manifest.TotalDubbedClips:N0} реплик{vPart} · {_manifest.TotalBundles:N0} архивов · без оригиналов игры";
                }
            }
        }
        catch (Exception ex)
        {
            TxtStatusInfo.Text = $"Ошибка чтения installer_manifest.json: {ex.Message}";
        }
    }

    private void RefreshState()
    {
        if (_busy || TxtGameDir == null || BtnInstall == null || BtnUninstall == null || ChkAccept == null)
            return;
        string dir = TxtGameDir.Text.Trim();
        bool valid = GameDetector.IsValidGameDir(dir);
        bool hasBackup = valid && (File.Exists(Path.Combine(dir, Bundles2Patcher.BackupDirName, "backup_checksums.json"))
            || File.Exists(Path.Combine(dir, Bundles2Patcher.BackupDirName, VideoPatcher.VideoBackupChecksumsFile)));
        bool hasPack = _manifest != null
            && File.Exists(Path.Combine(AppContext.BaseDirectory, _manifest.PackFile))
            && File.Exists(Path.Combine(AppContext.BaseDirectory, _manifest.IndexFile));

        if (!hasPack)
        {
            SetBadge("Нет файлов пака", "#3F1D1D", "#EF4444", "#FCA5A5");
            TxtStatusInfo.Text = "Рядом с установщиком отсутствуют poe2_rudub_pack.bin / poe2_rudub_entries.bin / installer_manifest.json.";
        }
        else if (!valid)
        {
            SetBadge("Укажите папку", "#3F2B14", "#F59E0B", "#FCD34D");
            TxtStatusInfo.Text = "Укажите папку Path of Exile 2 (где лежит PathOfExileSteam.exe и папка Bundles2).";
        }
        else if (hasBackup && Bundles2Patcher.IsBackupStale(dir, out string prevBuild, out string curBuild))
        {
            SetBadge("Игра обновилась", "#3F2B14", "#F59E0B", "#FCD34D");
            TxtStatusInfo.Text = $"Обнаружен патч игры (build {prevBuild} → {curBuild}). Нажмите «Установить русскую озвучку» — старый бэкап сбросится автоматически и озвучка применится к новой версии.";
        }
        else if (hasBackup)
        {
            SetBadge("Озвучка установлена", "#143322", "#22C55E", "#4ADE80");
            TxtStatusInfo.Text = "Найдена резервная копия _RuDubBackup. Можно переустановить озвучку или вернуть английский оригинал в 1 клик.";
        }
        else
        {
            SetBadge("Готово к установке", "#143322", "#22C55E", "#4ADE80");
            TxtStatusInfo.Text = "Игра Path of Exile 2 найдена и проверена. Нажмите «Установить русскую озвучку» — резервная копия создастся автоматически.";
        }

        BtnInstall.IsEnabled = !_busy && valid && hasPack && (ChkAccept.IsChecked == true);
        BtnUninstall.IsEnabled = !_busy && valid && hasBackup;
        BtnBrowse.IsEnabled = !_busy;
        TxtGameDir.IsEnabled = !_busy;
    }

    private void SetBadge(string text, string bgHex, string bdrHex, string fgHex)
    {
        TxtDetectBadge.Text = text;
        BadgeDetect.Background = (SolidColorBrush)new BrushConverter().ConvertFromString(bgHex)!;
        BadgeDetect.BorderBrush = (SolidColorBrush)new BrushConverter().ConvertFromString(bdrHex)!;
        TxtDetectBadge.Foreground = (SolidColorBrush)new BrushConverter().ConvertFromString(fgHex)!;
    }

    private void TxtGameDir_TextChanged(object sender, System.Windows.Controls.TextChangedEventArgs e) => RefreshState();
    private void ChkAccept_Changed(object sender, RoutedEventArgs e) => RefreshState();

    private void BtnBrowse_Click(object sender, RoutedEventArgs e)
    {
        using var dlg = new System.Windows.Forms.FolderBrowserDialog
        {
            Description = "Выберите папку с установленной Path of Exile 2",
            UseDescriptionForTitle = true,
        };
        if (Directory.Exists(TxtGameDir.Text))
            dlg.SelectedPath = TxtGameDir.Text;
        if (dlg.ShowDialog() == System.Windows.Forms.DialogResult.OK)
        {
            TxtGameDir.Text = dlg.SelectedPath;
            RefreshState();
        }
    }

    private async void BtnInstall_Click(object sender, RoutedEventArgs e)
    {
        if (_manifest == null) return;
        string dir = TxtGameDir.Text.Trim();
        if (GameDetector.IsGameRunning())
        {
            System.Windows.MessageBox.Show("Закройте Path of Exile 2 перед установкой озвучки.", "DUBBVOICE", MessageBoxButton.OK, MessageBoxImage.Warning);
            return;
        }

        SetBusy(true);
        try
        {
            var (res, vRes) = await Task.Run(() =>
            {
                bool hasVids = VideoPatcher.HasVideoPack(AppContext.BaseDirectory, _manifest);
                var r1 = Bundles2Patcher.Install(dir, AppContext.BaseDirectory, _manifest, (p, t, msg) =>
                    Dispatcher.Invoke(() =>
                    {
                        int scaled = hasVids ? (int)Math.Round(p * 0.80) : p;
                        BarProgress.Value = scaled;
                        TxtPercent.Text = $"{scaled}%";
                        TxtProgress.Text = msg;
                    }));
                var r2 = VideoPatcher.Install(dir, AppContext.BaseDirectory, _manifest, (p, t, msg) =>
                    Dispatcher.Invoke(() =>
                    {
                        BarProgress.Value = p;
                        TxtPercent.Text = $"{p}%";
                        TxtProgress.Text = msg;
                    }), 80, 20);
                Dispatcher.Invoke(() =>
                {
                    BarProgress.Value = 100;
                    TxtPercent.Text = "100%";
                    TxtProgress.Text = "Установка завершена!";
                });
                return (r1, r2);
            });

            string extra = "";
            int totalVidsDone = vRes.PatchedVideos + vRes.AlreadyPatched;
            if (totalVidsDone > 0 || vRes.SkippedUpdated > 0)
                extra += $"\nОзвучено видеороликов: {totalVidsDone:N0}" + (vRes.SkippedUpdated > 0 ? $" (пропущено обновлённых патчем: {vRes.SkippedUpdated})" : "");
            if (res.StaleBackupReset)
                extra += $"\nОбнаружено обновление игры (build {res.PreviousBuildId} → {res.CurrentBuildId}): создан свежий бэкап новой версии.";
            if (res.EstimatedNewEnglishClips > 0 || res.UnmatchedPackEntries > 0)
                extra += $"\nНовых/изменённых реплик патча, оставшихся на английском: ~{res.EstimatedNewEnglishClips:N0} (не совпало из пака: {res.UnmatchedPackEntries:N0}).";

            System.Windows.MessageBox.Show(
                $"Русская озвучка DUBBVOICE успешно установлена!\n\nЗаменено реплик: {res.PatchedClips:N0}\nОбновлено архивов: {res.PatchedBundles:N0}\nВерсия игры (buildid): {res.CurrentBuildId}\nРезервная копия оригиналов сохранена в _RuDubBackup.{extra}\n\nМожно запускать Path of Exile 2 и играть!",
                "DUBBVOICE — Установка завершена",
                MessageBoxButton.OK,
                MessageBoxImage.Information);
        }
        catch (Exception ex)
        {
            TxtProgress.Text = $"Ошибка: {ex.Message}";
            System.Windows.MessageBox.Show($"Ошибка установки:\n{ex.Message}", "DUBBVOICE — Ошибка", MessageBoxButton.OK, MessageBoxImage.Error);
        }
        finally
        {
            SetBusy(false);
        }
    }

    private async void BtnUninstall_Click(object sender, RoutedEventArgs e)
    {
        string dir = TxtGameDir.Text.Trim();
        if (GameDetector.IsGameRunning())
        {
            System.Windows.MessageBox.Show("Закройте Path of Exile 2 перед откатом озвучки.", "DUBBVOICE", MessageBoxButton.OK, MessageBoxImage.Warning);
            return;
        }
        if (System.Windows.MessageBox.Show("Восстановить оригинальную английскую озвучку из резервной копии _RuDubBackup?",
            "DUBBVOICE — Откат озвучки", MessageBoxButton.YesNo, MessageBoxImage.Question) != MessageBoxResult.Yes)
            return;

        SetBusy(true);
        try
        {
            var (res, vRes) = await Task.Run(() =>
            {
                var rVid = VideoPatcher.Uninstall(dir, (p, t, msg) =>
                    Dispatcher.Invoke(() =>
                    {
                        BarProgress.Value = p;
                        TxtPercent.Text = $"{p}%";
                        TxtProgress.Text = msg;
                    }), 0, 25);
                var rBun = Bundles2Patcher.Uninstall(dir, (p, t, msg) =>
                    Dispatcher.Invoke(() =>
                    {
                        int scaled = 25 + (int)Math.Round(p * 0.75);
                        BarProgress.Value = scaled;
                        TxtPercent.Text = $"{scaled}%";
                        TxtProgress.Text = msg;
                    }));
                return (rBun, rVid);
            });

            string vMsg = vRes.RestoredVideos > 0 ? $"\nВосстановлено видеороликов: {vRes.RestoredVideos:N0}." : "";
            System.Windows.MessageBox.Show(
                res.Message + vMsg,
                "DUBBVOICE — Откат завершён",
                MessageBoxButton.OK,
                MessageBoxImage.Information);
        }
        catch (Exception ex)
        {
            TxtProgress.Text = $"Ошибка отката: {ex.Message}";
            System.Windows.MessageBox.Show($"Ошибка отката:\n{ex.Message}", "DUBBVOICE — Ошибка", MessageBoxButton.OK, MessageBoxImage.Error);
        }
        finally
        {
            SetBusy(false);
        }
    }

    private void SetBusy(bool busy)
    {
        _busy = busy;
        if (busy)
        {
            BtnInstall.IsEnabled = false;
            BtnUninstall.IsEnabled = false;
            BtnBrowse.IsEnabled = false;
            TxtGameDir.IsEnabled = false;
        }
        else
        {
            RefreshState();
        }
    }
}
