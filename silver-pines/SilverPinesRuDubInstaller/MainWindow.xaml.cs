using System;
using System.Diagnostics;
using System.IO;
using System.Security.Principal;
using System.Threading.Tasks;
using System.Windows;
using Microsoft.Win32;

namespace SilverPinesRuDubInstaller;

public partial class MainWindow : Window
{
#if PLAYER_BUILD
    private const string InstallLabel = "Установить озвучку";
#else
    private const string InstallLabel = "Установить тест";
#endif
    private bool busy;
    private bool licensed;

    public MainWindow()
    {
        InitializeComponent();
#if PINNED_TEST
        TxtEdition.Text = "ТЕСТ 2.0 · STEAM 27470357";
        TxtSubtitle.Text = "Только для отдельной копии игры. Проверка озвучки и модуля обновлений.";
#elif PLAYER_BUILD
        Title = "DUBBVOICE · Русская озвучка Silver Pines";
        TxtEdition.Text = $"v{Patcher.ReleaseVersion} · STEAM 27470357";
        TxtSubtitle.Text = Patcher.MenuSha256 == null
            ? "Сначала закройте игру. Установщик сохранит копии исходных файлов."
            : "Закройте игру. Вместе с озвучкой установится модуль обновлений в меню.";
        TxtFolder.Text = "ПАПКА ИГРЫ";
        TxtWarning.Visibility = Visibility.Visible;
        TxtLegal.Height = 78;
        ChkAccept.Content = "У меня есть копия Silver Pines. Я принимаю условия любительской модификации.";
#endif
        Closing += (_, e) => e.Cancel = busy;
        Loaded += async (_, _) =>
        {
            try
            {
                TxtLegal.Text = File.ReadAllText(Path.Combine(AppContext.BaseDirectory, "LICENSE_FAN_DUB.txt"));
                licensed = !string.IsNullOrWhiteSpace(TxtLegal.Text);
                var game = await Task.Run(GameDetector.FindGameDir);
                if (game != null && !busy && TxtGameDir.Text.Length == 0)
                    TxtGameDir.Text = game.Path;
            }
            catch (Exception ex) { TxtLegal.Text = ex.Message; }
            RefreshState();
        };
        RefreshState();
    }

    private void RefreshState()
    {
        if (BtnInstall == null || busy) return;
        var path = TxtGameDir.Text.Trim().Trim('"');
        bool valid = GameDetector.IsValidGameDir(path);
        bool hasBackup = valid && Directory.Exists(Path.Combine(path, Patcher.Backup));
        BadgeDetect.Visibility = valid ? Visibility.Visible : Visibility.Hidden;
        TxtDetectBadge.Text = "Папка найдена";
        TxtStatusInfo.Text = !valid ? "Укажите папку Silver Pines с файлом Carpenter.exe." :
            hasBackup ? "В папке игры есть резервная копия. Перед откатом проверим её целостность." :
            "Закройте Silver Pines. Перед установкой проверим версию и сохраним оригиналы в папке _RuDubBackup.";
        BtnVerify.IsEnabled = valid;
        BtnUninstall.IsEnabled = hasBackup;
        BtnInstall.IsEnabled = valid && licensed && ChkAccept.IsChecked == true;
        BtnInstall.Content = hasBackup ? "Проверить и доустановить" : InstallLabel;
    }

    private void TxtGameDir_TextChanged(object sender, RoutedEventArgs e)
    {
        RefreshState();
        if (TxtProgress == null || busy) return;
        TxtProgress.Text = GameDetector.IsValidGameDir(TxtGameDir.Text.Trim().Trim('"'))
            ? "Готово к проверке" : "Выберите папку игры";
        TxtPercent.Text = "0%";
        BarProgress.Value = 0;
    }

    private void ChkAccept_Changed(object sender, RoutedEventArgs e) => RefreshState();

    private void BtnBrowse_Click(object sender, RoutedEventArgs e)
    {
        var dialog = new OpenFolderDialog { Title = "Папка Silver Pines" };
        if (dialog.ShowDialog(this) == true) TxtGameDir.Text = dialog.FolderName;
    }

    private async void BtnVerify_Click(object sender, RoutedEventArgs e) =>
        await Run(Mode.VerifyOnly);

    private async void BtnInstall_Click(object sender, RoutedEventArgs e) =>
        await Run(Mode.SilentInstall);

    private async void BtnUninstall_Click(object sender, RoutedEventArgs e)
    {
        string question = "Вернуть исходную озвучку и текст Silver Pines?";
#if PLAYER_BUILD || PINNED_TEST
        if (Patcher.MenuSha256 != null)
            question = "Удалить модуль обновлений и вернуть исходную озвучку и текст Silver Pines?";
#endif
        if (MessageBox.Show(this, question, "DUBBVOICE",
            MessageBoxButton.YesNo, MessageBoxImage.Question) == MessageBoxResult.Yes)
            await Run(Mode.SilentUninstall);
    }

    private static bool IsAdministrator()
    {
        using var identity = WindowsIdentity.GetCurrent();
        return new WindowsPrincipal(identity).IsInRole(WindowsBuiltInRole.Administrator);
    }

    private async Task Run(Mode mode)
    {
        if (busy) return;
        busy = true;
        TxtGameDir.IsEnabled = BtnBrowse.IsEnabled = ChkAccept.IsEnabled = false;
        BtnVerify.IsEnabled = BtnInstall.IsEnabled = BtnUninstall.IsEnabled = false;
        string root = TxtGameDir.Text.Trim().Trim('"');
        void ShowProgress(int percent, string text)
        {
            BarProgress.Value = percent;
            TxtPercent.Text = $"{percent}%";
            TxtProgress.Text = text;
        }
        try
        {
            ShowProgress(0, "Проверка версии Silver Pines");
            var result = await Task.Run(() => Patcher.Run(root, AppContext.BaseDirectory, mode,
                (p, t) => Dispatcher.Invoke(() => ShowProgress(p, t)),
                () => Dispatcher.Invoke(() => MessageBox.Show(this,
                    "Для меню обновлений нужен BepInEx 6.0.0-be.794. Скачать его с builds.bepinex.dev (40,5 МБ)?\n\n" +
                    "Установщик проверит архив перед распаковкой. Для установки без сети положите bep.zip рядом с установщиком.",
                    "DUBBVOICE · Загрузка BepInEx", MessageBoxButton.YesNo, MessageBoxImage.Question,
                    MessageBoxResult.No) == MessageBoxResult.Yes)));
            ShowProgress(100, result.State switch
            {
                "original" => "Оригиналы и пакет изменений проверены.",
                "installed" => "Озвучка установлена. Файлы проверены.",
                _ => "Оригиналы восстановлены и проверены."
            });
            if (result.SavedRuntime != null)
                MessageBox.Show(this, $"Настройки и журналы BepInEx сохранены в папке:\n{result.SavedRuntime}",
                    "DUBBVOICE · Оригиналы восстановлены", MessageBoxButton.OK, MessageBoxImage.Information);
        }
        catch (UnauthorizedAccessException) when (mode != Mode.VerifyOnly && !IsAdministrator())
        {
            ShowProgress(0, "Windows запретила запись в папку игры");
            if (MessageBox.Show(this, "Для записи в защищённую папку, например Program Files, могут потребоваться права администратора. " +
                "Перезапустить установщик с этими правами? Заново выберите папку и повторите действие.",
                "DUBBVOICE", MessageBoxButton.YesNo, MessageBoxImage.Question, MessageBoxResult.No) == MessageBoxResult.Yes)
            {
                try
                {
                    // Never pass a game path or a silent action into the elevated process.
                    Process.Start(new ProcessStartInfo(Environment.ProcessPath!) { UseShellExecute = true, Verb = "runas" });
                    busy = false;
                    Close();
                }
                catch (System.ComponentModel.Win32Exception ex)
                {
                    MessageBox.Show(this, ex.Message, "DUBBVOICE", MessageBoxButton.OK, MessageBoxImage.Warning);
                }
            }
        }
        catch (Exception ex)
        {
            ShowProgress(0, "Операция не завершена");
            MessageBox.Show(this, ex.Message, "DUBBVOICE", MessageBoxButton.OK, MessageBoxImage.Error);
        }
        finally
        {
            busy = false;
            TxtGameDir.IsEnabled = BtnBrowse.IsEnabled = ChkAccept.IsEnabled = true;
            RefreshState();
        }
    }
}
