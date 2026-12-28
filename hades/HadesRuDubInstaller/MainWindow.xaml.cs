using System;
using System.IO;
using System.Threading.Tasks;
using System.Windows;
using Microsoft.Win32;

namespace HadesRuDubInstaller;

public partial class MainWindow : Window
{
    private bool busy;
    private bool licensed;

    public MainWindow()
    {
        InitializeComponent();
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
        TxtStatusInfo.Text = !valid ? "Укажите папку Hades, внутри которой находится Content." :
            hasBackup ? "В папке игры есть резервная копия. Перед откатом проверим её целостность." :
            "Закройте Hades. Перед установкой проверим версию и сохраним оригиналы в папке _RuDubBackup.";
        BtnUninstall.IsEnabled = hasBackup;
        BtnInstall.IsEnabled = valid && licensed && ChkAccept.IsChecked == true;
        BtnInstall.Content = hasBackup ? "Проверить и доустановить" : "Установить русскую озвучку";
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
        var dialog = new OpenFolderDialog { Title = "Папка Hades" };
        if (dialog.ShowDialog(this) == true) TxtGameDir.Text = dialog.FolderName;
    }

    private async void BtnInstall_Click(object sender, RoutedEventArgs e) =>
        await Run(Mode.SilentInstall);

    private async void BtnUninstall_Click(object sender, RoutedEventArgs e)
    {
        if (MessageBox.Show(this, "Вернуть исходную озвучку и текст Hades?", "DUBBVOICE",
            MessageBoxButton.YesNo, MessageBoxImage.Question) == MessageBoxResult.Yes)
            await Run(Mode.SilentUninstall);
    }

    private async Task Run(Mode mode)
    {
        if (busy) return;
        busy = true;
        TxtGameDir.IsEnabled = BtnBrowse.IsEnabled = ChkAccept.IsEnabled = false;
        BtnInstall.IsEnabled = BtnUninstall.IsEnabled = false;
        string root = TxtGameDir.Text.Trim().Trim('"');
        void ShowProgress(int percent, string text)
        {
            BarProgress.Value = percent;
            TxtPercent.Text = $"{percent}%";
            TxtProgress.Text = text;
        }
        try
        {
            ShowProgress(0, "Проверка версии Hades");
            await Task.Run(() => Patcher.Run(root, AppContext.BaseDirectory, mode,
                (p, t) => Dispatcher.Invoke(() => ShowProgress(p, t))));
            ShowProgress(100, mode == Mode.SilentInstall ?
                "Русская озвучка установлена. Файлы проверены." : "Оригиналы восстановлены и проверены.");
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
