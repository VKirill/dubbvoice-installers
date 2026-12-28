<#
.SYNOPSIS
    Установщик любительской русской озвучки Disco Elysium: The Final Cut от студии DUBBVOICE (dubbvoice.ru).
    Фирменный интерфейс с Вокси (WPF, тёмная тема), автоматический поиск игры (Steam / GOG / Epic / диски),
    дельта-патчи xdelta3 (0 оригинальных файлов игры), автобэкап с проверкой SHA-256 и тихий режим для автопроверки.
#>
param(
    [string]$GameDir = "",
    [switch]$SilentInstall,
    [switch]$SilentUninstall,
    [switch]$VerifyOnly
)

$ErrorActionPreference = "Stop"
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$ManifestPath = Join-Path $ScriptDir "installer_manifest.json"
$PatchesDir = Join-Path $ScriptDir "patches"
$AssetsDir = Join-Path $ScriptDir "assets"
$XdeltaExe = Join-Path $ScriptDir "bin\xdelta3.exe"
$BackupDirName = "_RuDubBackup"

$LegalDisclaimerText = @"
ЛЮБИТЕЛЬСКАЯ НЕКОММЕРЧЕСКАЯ МОДИФИКАЦИЯ (ФАНАТСКАЯ ОЗВУЧКА) — DUBBVOICE (dubbvoice.ru)

1. Неофициальный статус и права: данный русификатор звука является независимой любительской модификацией и не связан с разработчиком/издателем ZA/UM. Все права на игру Disco Elysium: The Final Cut, её название, товарные знаки, сценарий, персонажей и исходные материалы принадлежат их законным правообладателям.
2. Отсутствие оригинальных файлов игры: установщик НЕ содержит и НЕ распространяет оригинальные файлы игры. В составе находятся исключительно бинарные дельта-патчи (.vcdiff) с русской озвучкой, которые применяются локально к уже установленной лицензионной копии игры на вашем ПК.
3. Безопасность и откат: перед изменением каждого файла автоматически создаётся резервная копия оригинала в папке _RuDubBackup с проверкой контрольных сумм SHA-256. Файлы сохранений (SaveGames) не изменяются. Вернуть исходную английскую озвучку можно одной кнопкой «Удалить и вернуть оригинал» или проверкой целостности файлов в Steam/GOG/Epic.
4. Условия использования: модификация распространяется бесплатно для личного некоммерческого использования на условиях «как есть» (AS IS). Нажимая «Установить русскую озвучку», вы подтверждаете наличие лицензионной копии игры и согласие с указанными условиями.
"@

function Get-Sha256Hex([string]$Path) {
    return (Get-FileHash -Algorithm SHA256 -Path $Path).Hash.ToUpperInvariant()
}

function Find-GameDir {
    $candidates = New-Object System.Collections.Generic.List[object]

    $addCandidate = {
        param([string]$p, [string]$src)
        if ([string]::IsNullOrWhiteSpace($p)) { return }
        $norm = $p.Trim().Trim('"').Replace("/", "\").TrimEnd("\")
        if ($norm) {
            $candidates.Add([pscustomobject]@{ Path = $norm; Source = $src })
        }
    }

    # 1. Steam (HKCU + HKLM + libraryfolders.vdf)
    $steamRoots = @()
    foreach ($regPath in @("HKCU:\Software\Valve\Steam", "HKLM:\SOFTWARE\WOW6432Node\Valve\Steam", "HKLM:\SOFTWARE\Valve\Steam")) {
        try {
            $props = Get-ItemProperty -Path $regPath -ErrorAction SilentlyContinue
            foreach ($propName in @("SteamPath", "InstallPath")) {
                $val = $props.$propName
                if ($val) { $steamRoots += ($val -replace "/", "\") }
            }
        } catch {}
    }
    foreach ($steamPath in ($steamRoots | Select-Object -Unique)) {
        & $addCandidate (Join-Path $steamPath "steamapps\common\Disco Elysium") "Steam"
        $vdf = Join-Path $steamPath "steamapps\libraryfolders.vdf"
        if (Test-Path $vdf) {
            try {
                $content = Get-Content -Raw -Path $vdf -Encoding UTF8
                foreach ($m in [regex]::Matches($content, '"path"\s+"([^"]+)"')) {
                    $lib = $m.Groups[1].Value -replace '\\\\', '\'
                    & $addCandidate (Join-Path $lib "steamapps\common\Disco Elysium") "Steam"
                }
            } catch {}
        }
    }

    # 2. GOG Galaxy Registry
    foreach ($gogKey in @("HKLM:\SOFTWARE\WOW6432Node\GOG.com\Games", "HKLM:\SOFTWARE\GOG.com\Games")) {
        if (Test-Path $gogKey) {
            Get-ChildItem -Path $gogKey -ErrorAction SilentlyContinue | ForEach-Object {
                try {
                    $p = Get-ItemProperty -Path $_.PSPath -ErrorAction SilentlyContinue
                    if (($p.gameName -and $p.gameName -like "*Disco Elysium*") -or ($p.exe -and $p.exe -like "*disco.exe*")) {
                        if ($p.path) { & $addCandidate $p.path "GOG Galaxy" }
                    }
                } catch {}
            }
        }
    }

    # 3. Epic Games Store Manifests
    $epicDir = "C:\ProgramData\Epic\EpicGamesLauncher\Data\Manifests"
    if (Test-Path $epicDir) {
        Get-ChildItem -Path $epicDir -Filter "*.item" -ErrorAction SilentlyContinue | ForEach-Object {
            try {
                $j = Get-Content -Raw -Path $_.FullName -Encoding UTF8 | ConvertFrom-Json
                if (($j.DisplayName -and $j.DisplayName -like "*Disco Elysium*") -or ($j.LaunchExecutable -and $j.LaunchExecutable -like "*disco.exe*")) {
                    if ($j.InstallLocation) { & $addCandidate $j.InstallLocation "Epic Games" }
                }
            } catch {}
        }
    }

    # 4. Windows Uninstall Registry (Steam / GOG / standalone)
    foreach ($uninstKey in @(
        "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall",
        "HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall",
        "HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall"
    )) {
        if (Test-Path $uninstKey) {
            Get-ChildItem -Path $uninstKey -ErrorAction SilentlyContinue | ForEach-Object {
                try {
                    $p = Get-ItemProperty -Path $_.PSPath -ErrorAction SilentlyContinue
                    if ($p.DisplayName -and $p.DisplayName -like "*Disco Elysium*" -and $p.InstallLocation) {
                        & $addCandidate $p.InstallLocation "Реестр Windows"
                    }
                } catch {}
            }
        }
    }

    # 5. Common paths across all fixed/local drives
    $subPaths = @(
        "Program Files (x86)\Steam\steamapps\common\Disco Elysium",
        "Program Files\Steam\steamapps\common\Disco Elysium",
        "SteamLibrary\steamapps\common\Disco Elysium",
        "Steam\steamapps\common\Disco Elysium",
        "Games\Disco Elysium",
        "Games\Steam\steamapps\common\Disco Elysium",
        "GOG Games\Disco Elysium",
        "GOG Games\Disco Elysium - The Final Cut",
        "Epic Games\DiscoElysium",
        "Epic Games\Disco Elysium"
    )
    try {
        $drives = Get-PSDrive -PSProvider FileSystem -ErrorAction SilentlyContinue | Where-Object { $_.Root -match '^[A-Z]:\\$' }
        foreach ($d in $drives) {
            foreach ($sp in $subPaths) {
                & $addCandidate (Join-Path $d.Root $sp) "Автопоиск на диске"
            }
        }
    } catch {}

    $seen = New-Object System.Collections.Generic.HashSet[string]([System.StringComparer]::OrdinalIgnoreCase)
    foreach ($cand in $candidates) {
        if (-not $seen.Add($cand.Path)) { continue }
        $exe = Join-Path $cand.Path "disco.exe"
        $aa = Join-Path $cand.Path "disco_Data\StreamingAssets\aa\StandaloneWindows64"
        if ((Test-Path $exe) -and (Test-Path $aa)) {
            return $cand
        }
    }
    return [pscustomobject]@{ Path = ""; Source = "" }
}

function Find-SteamGameDir {
    return (Find-GameDir).Path
}

function Test-GameDir([string]$Dir, $Manifest, [switch]$QuickCheck) {
    if (-not $Dir -or -not (Test-Path $Dir)) {
        return @{ Ok = $false; HasBackup = $false; AlreadyInstalled = $false; Message = "Игра не найдена автоматически. Укажите папку, где лежит файл disco.exe." }
    }
    $exe = Join-Path $Dir "disco.exe"
    $aaDir = Join-Path $Dir "disco_Data\StreamingAssets\aa\StandaloneWindows64"
    if (-not (Test-Path $exe) -or -not (Test-Path $aaDir)) {
        return @{ Ok = $false; HasBackup = $false; AlreadyInstalled = $false; Message = "В выбранной папке нет игры Disco Elysium (отсутствует disco.exe или папка StandaloneWindows64)." }
    }
    $backupDir = Join-Path $Dir $BackupDirName
    $hasBackup = Test-Path (Join-Path $backupDir "backup_checksums.json")

    if ($QuickCheck) {
        # Fast startup check (first 10 bundles + presence of all bundles) so GUI opens instantaneously!
        $missing = 0
        $totalBytes = 0L
        $sampleChecked = 0
        $wrongSample = 0
        $patchedMatches = 0
        foreach ($entry in $Manifest.bundles) {
            $livePath = Join-Path $aaDir $entry.bundle_name
            if (-not (Test-Path $livePath)) {
                $missing++
                continue
            }
            $totalBytes += (Get-Item $livePath).Length
            if ($sampleChecked -lt 8) {
                $sampleChecked++
                $bakPath = Join-Path $backupDir $entry.bundle_name
                $liveSha = Get-Sha256Hex $livePath
                if ($liveSha -eq $entry.patched_sha256.ToUpperInvariant()) {
                    $patchedMatches++
                } elseif ($liveSha -ne $entry.orig_sha256.ToUpperInvariant()) {
                    if (-not ($hasBackup -and (Test-Path $bakPath) -and ((Get-Sha256Hex $bakPath) -eq $entry.orig_sha256.ToUpperInvariant()))) {
                        $wrongSample++
                    }
                }
            }
        }
        if ($missing -gt 0) {
            return @{ Ok = $false; HasBackup = $hasBackup; AlreadyInstalled = $false; Message = "Не найдено игровых пакетов: $missing шт. Проверьте целостность файлов игры в Steam/GOG." }
        }
        if ($wrongSample -gt 0) {
            return @{ Ok = $false; HasBackup = $hasBackup; AlreadyInstalled = $false; Message = "Файлы игры отличаются от поддерживаемой версии (возможно, установлен другой мод). Требуется чистая Disco Elysium: The Final Cut." }
        }
        $already = ($patchedMatches -eq $sampleChecked -and $sampleChecked -gt 0)
        $msg = if ($already) {
            "Русская озвучка DUBBVOICE уже установлена. Можно переустановить или вернуть английский оригинал."
        } elseif ($hasBackup) {
            "Найдена резервная копия — готово к чистому обновлению озвучки в 1 клик."
        } else {
            "Игра найдена и проверена — нажмите «Установить русскую озвучку» (резервная копия создастся сама)."
        }
        return @{ Ok = $true; HasBackup = $hasBackup; AlreadyInstalled = $already; Message = $msg; AaDir = $aaDir; BackupDir = $backupDir }
    }

    $totalBytes = 0L
    $missing = @()
    $wrongVersion = @()
    foreach ($entry in $Manifest.bundles) {
        $livePath = Join-Path $aaDir $entry.bundle_name
        $bakPath = Join-Path $backupDir $entry.bundle_name
        if (-not (Test-Path $livePath)) {
            $missing += $entry.bundle_name
            continue
        }
        $totalBytes += (Get-Item $livePath).Length
        $checkPath = if ($hasBackup -and (Test-Path $bakPath)) { $bakPath } else { $livePath }
        $sha = Get-Sha256Hex $checkPath
        if ($sha -ne $entry.orig_sha256.ToUpperInvariant()) {
            if (-not ($hasBackup -and $sha -eq $entry.patched_sha256.ToUpperInvariant())) {
                $wrongVersion += $entry.bundle_name
            }
        }
    }
    if ($missing.Count -gt 0) {
        return @{ Ok = $false; HasBackup = $hasBackup; AlreadyInstalled = $false; Message = "Не найдены игровые файлы ($($missing.Count) шт., например $($missing[0])). Проверьте целостность файлов в Steam." }
    }
    if ($wrongVersion.Count -gt 0) {
        return @{ Ok = $false; HasBackup = $hasBackup; AlreadyInstalled = $false; Message = "Версия игры не совпадает или файлы уже изменены сторонним модом ($($wrongVersion.Count) шт., например $($wrongVersion[0])). Требуется чистая Disco Elysium: The Final Cut." }
    }
    $driveRoot = [System.IO.Path]::GetPathRoot((Resolve-Path $Dir).Path)
    $drive = New-Object System.IO.DriveInfo($driveRoot)
    $neededBytes = [long]($totalBytes * 1.25) + 314572800L
    if ($drive.AvailableFreeSpace -lt $neededBytes) {
        $needMb = [math]::Ceiling($neededBytes / 1MB)
        $freeMb = [math]::Floor($drive.AvailableFreeSpace / 1MB)
        return @{ Ok = $false; HasBackup = $hasBackup; AlreadyInstalled = $false; Message = "Недостаточно свободного места на диске $driveRoot. Нужно минимум $needMb МБ, свободно $freeMb МБ." }
    }
    return @{ Ok = $true; HasBackup = $hasBackup; AlreadyInstalled = $false; Message = "Игра найдена и проверена. Готово к установке."; AaDir = $aaDir; BackupDir = $backupDir }
}

function Invoke-Install([string]$Dir, $Manifest, [scriptblock]$OnProgress = {}) {
    if (Get-Process -Name "disco" -ErrorAction SilentlyContinue) {
        throw "Игра Disco Elysium сейчас запущена. Закройте игру перед установкой озвучки."
    }
    if (-not (Test-Path $XdeltaExe)) {
        throw "Не найден инструмент патчинга: $XdeltaExe"
    }
    & $OnProgress 0 $Manifest.bundles.Count "Проверка целостности игровых файлов перед установкой..."
    $check = Test-GameDir $Dir $Manifest
    if (-not $check.Ok) { throw $check.Message }

    $aaDir = $check.AaDir
    $backupDir = $check.BackupDir
    New-Item -ItemType Directory -Force -Path $backupDir | Out-Null
    $bakChecksumsPath = Join-Path $backupDir "backup_checksums.json"
    $bakChecksums = @{}
    if (Test-Path $bakChecksumsPath) {
        $prevObj = Get-Content -Raw -Path $bakChecksumsPath -Encoding UTF8 | ConvertFrom-Json
        foreach ($prop in $prevObj.PSObject.Properties) { $bakChecksums[$prop.Name] = $prop.Value }
    }

    $total = $Manifest.bundles.Count
    $idx = 0
    foreach ($entry in $Manifest.bundles) {
        $idx++
        if (($idx -eq 1) -or ($idx % 10 -eq 0) -or ($idx -eq $total)) {
            & $OnProgress $idx $total "Установка озвучки ($idx / $total): $($entry.bundle_name)"
        }

        $livePath = Join-Path $aaDir $entry.bundle_name
        $bakPath = Join-Path $backupDir $entry.bundle_name
        $patchPath = Join-Path $PatchesDir $entry.patch_file
        if (-not (Test-Path $patchPath)) {
            throw "Не найден файл патча: $($entry.patch_file)"
        }

        if (-not (Test-Path $bakPath)) {
            $origSha = Get-Sha256Hex $livePath
            if ($origSha -ne $entry.orig_sha256.ToUpperInvariant()) {
                throw "Хэш оригинала $($entry.bundle_name) не совпал перед резервным копированием."
            }
            Copy-Item -Path $livePath -Destination $bakPath -Force
            $bakChecksums[$entry.bundle_name] = $origSha
        } else {
            $bakSha = Get-Sha256Hex $bakPath
            if ($bakSha -ne $entry.orig_sha256.ToUpperInvariant()) {
                throw "Резервная копия $($entry.bundle_name) повреждена."
            }
        }

        $tmpOut = "$livePath.rudub.tmp"
        if (Test-Path $tmpOut) { Remove-Item -Force $tmpOut }
        $proc = Start-Process -FilePath $XdeltaExe -ArgumentList @("-d", "-f", "-s", "`"$bakPath`"", "`"$patchPath`"", "`"$tmpOut`"") -NoNewWindow -Wait -PassThru
        if ($proc.ExitCode -ne 0 -or -not (Test-Path $tmpOut)) {
            throw "Ошибка применения патча для $($entry.bundle_name) (код $($proc.ExitCode))."
        }

        $patchedSha = Get-Sha256Hex $tmpOut
        if ($patchedSha -ne $entry.patched_sha256.ToUpperInvariant()) {
            Remove-Item -Force $tmpOut
            throw "Контрольная сумма после патчинга $($entry.bundle_name) не совпала! Установка остановлена без повреждения игры."
        }
        Move-Item -Path $tmpOut -Destination $livePath -Force
    }

    $bakChecksums | ConvertTo-Json -Depth 4 | Set-Content -Path $bakChecksumsPath -Encoding UTF8
    return "Готово! Установлено пакетов: $total ($($Manifest.total_dubbed_clips) реплик). Резервная копия сохранена в _RuDubBackup."
}

function Invoke-Uninstall([string]$Dir, $Manifest, [scriptblock]$OnProgress = {}) {
    if (Get-Process -Name "disco" -ErrorAction SilentlyContinue) {
        throw "Игра Disco Elysium сейчас запущена. Закройте игру перед удалением озвучки."
    }
    $aaDir = Join-Path $Dir "disco_Data\StreamingAssets\aa\StandaloneWindows64"
    $backupDir = Join-Path $Dir $BackupDirName
    $bakChecksumsPath = Join-Path $backupDir "backup_checksums.json"
    if (-not (Test-Path $bakChecksumsPath)) {
        throw "Резервная копия русской озвучки не найдена в $backupDir."
    }
    $bakObj = Get-Content -Raw -Path $bakChecksumsPath -Encoding UTF8 | ConvertFrom-Json
    $names = @($bakObj.PSObject.Properties | ForEach-Object { $_.Name })
    $total = $names.Count
    $idx = 0
    foreach ($name in $names) {
        $idx++
        if (($idx -eq 1) -or ($idx % 10 -eq 0) -or ($idx -eq $total)) {
            & $OnProgress $idx $total "Восстановление оригинала ($idx / $total): $name"
        }
        $bakPath = Join-Path $backupDir $name
        $livePath = Join-Path $aaDir $name
        $expectedSha = $bakObj.$name.ToUpperInvariant()
        if (-not (Test-Path $bakPath)) {
            throw "Отсутствует файл резервной копии: $name"
        }
        Copy-Item -Path $bakPath -Destination $livePath -Force
        $restoredSha = Get-Sha256Hex $livePath
        if ($restoredSha -ne $expectedSha) {
            throw "После восстановления не совпал SHA-256 файла $name!"
        }
    }
    Remove-Item -Path $backupDir -Recurse -Force
    return "Оригинальная английская озвучка полностью восстановлена ($total пакетов сверено по SHA-256)."
}

if (-not (Test-Path $ManifestPath)) {
    Write-Error "Не найден файл installer_manifest.json рядом с установщиком."
    exit 1
}
$Manifest = Get-Content -Raw -Path $ManifestPath -Encoding UTF8 | ConvertFrom-Json

# Headless CLI modes for automated verification
if ($VerifyOnly) {
    $dir = if ($GameDir) { $GameDir } else { Find-SteamGameDir }
    $res = Test-GameDir $dir $Manifest
    Write-Output ($res | ConvertTo-Json -Compress)
    exit ($(if ($res.Ok) { 0 } else { 2 }))
}
if ($SilentInstall) {
    $dir = if ($GameDir) { $GameDir } else { Find-SteamGameDir }
    $msg = Invoke-Install $dir $Manifest { param($i, $t, $m) Write-Host $m }
    Write-Host "OK: $msg"
    exit 0
}
if ($SilentUninstall) {
    $dir = if ($GameDir) { $GameDir } else { Find-SteamGameDir }
    $msg = Invoke-Uninstall $dir $Manifest { param($i, $t, $m) Write-Host $m }
    Write-Host "OK: $msg"
    exit 0
}

# Branded DUBBVOICE + Voxy WPF GUI (native to Windows 10/11)
Add-Type -AssemblyName PresentationFramework, PresentationCore, WindowsBase, System.Windows.Forms

[xml]$xaml = @"
<Window xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation"
        xmlns:x="http://schemas.microsoft.com/winfx/2006/xaml"
        Title="DUBBVOICE · Русская озвучка Disco Elysium"
        Width="760" Height="640"
        WindowStartupLocation="CenterScreen"
        ResizeMode="NoResize"
        Background="#0F131A"
        Foreground="#F1F5F9"
        FontFamily="Segoe UI">
    <Window.Resources>
        <Style x:Key="PrimaryBtn" TargetType="Button">
            <Setter Property="Background" Value="#F5A623"/>
            <Setter Property="Foreground" Value="#11151C"/>
            <Setter Property="FontWeight" Value="Bold"/>
            <Setter Property="FontSize" Value="14"/>
            <Setter Property="Cursor" Value="Hand"/>
            <Setter Property="Template">
                <Setter.Value>
                    <ControlTemplate TargetType="Button">
                        <Border x:Name="bdr" Background="{TemplateBinding Background}" CornerRadius="8" Padding="18,11">
                            <ContentPresenter HorizontalAlignment="Center" VerticalAlignment="Center"/>
                        </Border>
                        <ControlTemplate.Triggers>
                            <Trigger Property="IsMouseOver" Value="True">
                                <Setter TargetName="bdr" Property="Background" Value="#FFB83D"/>
                            </Trigger>
                            <Trigger Property="IsEnabled" Value="False">
                                <Setter TargetName="bdr" Property="Background" Value="#475569"/>
                                <Setter Property="Foreground" Value="#94A3B8"/>
                            </Trigger>
                        </ControlTemplate.Triggers>
                    </ControlTemplate>
                </Setter.Value>
            </Setter>
        </Style>
        <Style x:Key="SecondaryBtn" TargetType="Button">
            <Setter Property="Background" Value="#1E2736"/>
            <Setter Property="Foreground" Value="#E2E8F0"/>
            <Setter Property="BorderBrush" Value="#334155"/>
            <Setter Property="BorderThickness" Value="1"/>
            <Setter Property="FontSize" Value="13"/>
            <Setter Property="Padding" Value="14,10"/>
            <Setter Property="Cursor" Value="Hand"/>
            <Setter Property="Template">
                <Setter.Value>
                    <ControlTemplate TargetType="Button">
                        <Border x:Name="bdr" Background="{TemplateBinding Background}" BorderBrush="{TemplateBinding BorderBrush}" BorderThickness="{TemplateBinding BorderThickness}" CornerRadius="8" Padding="{TemplateBinding Padding}">
                            <ContentPresenter HorizontalAlignment="Center" VerticalAlignment="Center"/>
                        </Border>
                        <ControlTemplate.Triggers>
                            <Trigger Property="IsMouseOver" Value="True">
                                <Setter TargetName="bdr" Property="Background" Value="#2A3548"/>
                            </Trigger>
                            <Trigger Property="IsEnabled" Value="False">
                                <Setter TargetName="bdr" Property="Opacity" Value="0.45"/>
                            </Trigger>
                        </ControlTemplate.Triggers>
                    </ControlTemplate>
                </Setter.Value>
            </Setter>
        </Style>
    </Window.Resources>

    <Grid>
        <Grid.RowDefinitions>
            <RowDefinition Height="210"/>
            <RowDefinition Height="*"/>
            <RowDefinition Height="Auto"/>
        </Grid.RowDefinitions>

        <!-- Hero Banner with Voxy in the Studio -->
        <Grid Grid.Row="0" ClipToBounds="True">
            <Image x:Name="ImgHero" Stretch="UniformToFill" VerticalAlignment="Center" HorizontalAlignment="Center"/>
            <Rectangle>
                <Rectangle.Fill>
                    <LinearGradientBrush StartPoint="0,0" EndPoint="0,1">
                        <GradientStop Color="#330F131A" Offset="0.0"/>
                        <GradientStop Color="#AA0F131A" Offset="0.62"/>
                        <GradientStop Color="#FF0F131A" Offset="1.0"/>
                    </LinearGradientBrush>
                </Rectangle.Fill>
            </Rectangle>
            <Grid Margin="22,16,22,14">
                <Grid.ColumnDefinitions>
                    <ColumnDefinition Width="Auto"/>
                    <ColumnDefinition Width="*"/>
                </Grid.ColumnDefinitions>
                <Border Grid.Column="0" Width="56" Height="56" CornerRadius="12" Background="#CC0F131A" BorderBrush="#66F5A623" BorderThickness="1.5" VerticalAlignment="Bottom" Margin="0,0,14,0" Padding="4">
                    <Image x:Name="ImgLogo" Stretch="Uniform"/>
                </Border>
                <StackPanel Grid.Column="1" VerticalAlignment="Bottom">
                    <StackPanel Orientation="Horizontal" Margin="0,0,0,4">
                        <Border Background="#F5A623" CornerRadius="4" Padding="7,2" Margin="0,0,8,0">
                            <TextBlock Text="DUBBVOICE" Foreground="#0F131A" FontWeight="Bold" FontSize="11"/>
                        </Border>
                        <Border Background="#1E293B" BorderBrush="#22D3EE" BorderThickness="1" CornerRadius="4" Padding="7,2">
                            <TextBlock Text="ЛЮБИТЕЛЬСКАЯ ОЗВУЧКА · 100%" Foreground="#22D3EE" FontWeight="SemiBold" FontSize="11"/>
                        </Border>
                    </StackPanel>
                    <TextBlock Text="Disco Elysium: The Final Cut — Русская озвучка" FontSize="21" FontWeight="Bold" Foreground="#FFFFFF"/>
                    <TextBlock x:Name="TxtSubtitle" Text="47 299 реплик · 292 персонажа · ~87 часов · без оригинальных файлов игры" FontSize="12.5" Foreground="#CBD5E1" Margin="0,2,0,0"/>
                </StackPanel>
            </Grid>
        </Grid>

        <!-- Main Body -->
        <StackPanel Grid.Row="1" Margin="22,8,22,10">
            <!-- Auto-detected Game Path Card -->
            <Border Background="#161C26" BorderBrush="#263143" BorderThickness="1" CornerRadius="10" Padding="14,12" Margin="0,0,0,12">
                <StackPanel>
                    <DockPanel Margin="0,0,0,7">
                        <TextBlock Text="ПАПКА ИГРЫ (АВТОПОИСК)" FontSize="11" FontWeight="Bold" Foreground="#94A3B8" VerticalAlignment="Center"/>
                        <Border x:Name="BadgeDetect" DockPanel.Dock="Right" Background="#143322" BorderBrush="#22C55E" BorderThickness="1" CornerRadius="4" Padding="8,2" HorizontalAlignment="Right">
                            <TextBlock x:Name="TxtDetectBadge" Text="Проверка..." FontSize="11" FontWeight="SemiBold" Foreground="#4ADE80"/>
                        </Border>
                    </DockPanel>
                    <Grid>
                        <Grid.ColumnDefinitions>
                            <ColumnDefinition Width="*"/>
                            <ColumnDefinition Width="Auto"/>
                        </Grid.ColumnDefinitions>
                        <TextBox x:Name="TxtPath" Grid.Column="0" Height="34" VerticalContentAlignment="Center" Padding="10,0"
                                 Background="#0D1117" Foreground="#F8FAFC" BorderBrush="#334155" BorderThickness="1" FontSize="12.5"/>
                        <Button x:Name="BtnBrowse" Grid.Column="1" Content="Изменить..." Style="{StaticResource SecondaryBtn}" Margin="8,0,0,0" Height="34" Padding="12,4" VerticalContentAlignment="Center"/>
                    </Grid>
                    <TextBlock x:Name="TxtDetectHint" Text="Ищу установленную игру в Steam, GOG, Epic Games и на локальных дисках..." FontSize="12" Foreground="#94A3B8" Margin="0,7,0,0" TextWrapping="Wrap"/>
                </StackPanel>
            </Border>

            <!-- Legal / Fan-Dub Notice Card -->
            <Border Background="#161C26" BorderBrush="#263143" BorderThickness="1" CornerRadius="10" Padding="14,11" Margin="0,0,0,12">
                <StackPanel>
                    <TextBlock Text="ПРАВИЛА УСТАНОВКИ И ПРАВОВАЯ ИНФОРМАЦИЯ" FontSize="11" FontWeight="Bold" Foreground="#F5A623" Margin="0,0,0,6"/>
                    <TextBox x:Name="TxtLegal" Height="116" IsReadOnly="True" TextWrapping="Wrap" VerticalScrollBarVisibility="Auto"
                             Background="#0D1117" Foreground="#CBD5E1" BorderBrush="#1E293B" BorderThickness="1" Padding="9,7" FontSize="11.5"/>
                </StackPanel>
            </Border>

            <!-- Progress Section -->
            <Grid Margin="0,2,0,4">
                <ProgressBar x:Name="ProgBar" Height="14" Minimum="0" Maximum="100" Value="0" Background="#1E293B" Foreground="#22D3EE" BorderThickness="0"/>
            </Grid>
            <TextBlock x:Name="TxtStatus" Text="Готово к установке в 1 клик. Оригинальные файлы сохраняются в _RuDubBackup." FontSize="12" Foreground="#94A3B8" TextTrimming="CharacterEllipsis"/>
        </StackPanel>

        <!-- Action Buttons & Footer -->
        <Border Grid.Row="2" Background="#131822" BorderBrush="#222C3C" BorderThickness="0,1,0,0" Padding="22,13">
            <Grid>
                <Grid.ColumnDefinitions>
                    <ColumnDefinition Width="*"/>
                    <ColumnDefinition Width="Auto"/>
                </Grid.ColumnDefinitions>
                <StackPanel Grid.Column="0" Orientation="Horizontal" VerticalAlignment="Center">
                    <Button x:Name="BtnInstall" Content="Установить русскую озвучку" Style="{StaticResource PrimaryBtn}" Margin="0,0,10,0"/>
                    <Button x:Name="BtnUninstall" Content="Удалить и вернуть оригинал" Style="{StaticResource SecondaryBtn}"/>
                </StackPanel>
                <TextBlock x:Name="TxtFooter" Grid.Column="1" Text="dubbvoice.ru" VerticalAlignment="Center" FontSize="11.5" Foreground="#64748B"/>
            </Grid>
        </Border>
    </Grid>
</Window>
"@

$reader = New-Object System.Xml.XmlNodeReader $xaml
$window = [Windows.Markup.XamlReader]::Load($reader)

$imgHero      = $window.FindName("ImgHero")
$imgLogo      = $window.FindName("ImgLogo")
$txtSubtitle  = $window.FindName("TxtSubtitle")
$badgeDetect  = $window.FindName("BadgeDetect")
$txtBadge     = $window.FindName("TxtDetectBadge")
$txtPath      = $window.FindName("TxtPath")
$txtHint      = $window.FindName("TxtDetectHint")
$txtLegal     = $window.FindName("TxtLegal")
$progBar      = $window.FindName("ProgBar")
$txtStatus    = $window.FindName("TxtStatus")
$btnBrowse    = $window.FindName("BtnBrowse")
$btnInstall   = $window.FindName("BtnInstall")
$btnUninstall = $window.FindName("BtnUninstall")
$txtFooter    = $window.FindName("TxtFooter")

function Load-BitmapImage([string]$path) {
    if (-not (Test-Path $path)) { return $null }
    $bmp = New-Object System.Windows.Media.Imaging.BitmapImage
    $bmp.BeginInit()
    $bmp.UriSource = New-Object System.Uri($path, [System.UriKind]::Absolute)
    $bmp.CacheOption = [System.Windows.Media.Imaging.BitmapCacheOption]::OnLoad
    $bmp.EndInit()
    $bmp.Freeze()
    return $bmp
}

$heroPath = Join-Path $AssetsDir "voxy_hero.png"
$logoPath = Join-Path $AssetsDir "dubbvoice_logo.png"
$icoPath  = Join-Path $AssetsDir "dubbvoice.ico"
if (Test-Path $heroPath) { $imgHero.Source = Load-BitmapImage $heroPath }
if (Test-Path $logoPath) { $imgLogo.Source = Load-BitmapImage $logoPath }
if (Test-Path $icoPath)  { $window.Icon = Load-BitmapImage $icoPath }

$txtSubtitle.Text = "Версия $($Manifest.version) · $($Manifest.total_dubbed_clips) реплик · $($Manifest.bundles.Count) пакетов · Вокси и команда DUBBVOICE"
$txtLegal.Text = $LegalDisclaimerText
$txtFooter.Text = "dubbvoice.ru · SHA-256 защита"

$doEvents = {
    $frame = New-Object System.Windows.Threading.DispatcherFrame
    [System.Windows.Threading.Dispatcher]::CurrentDispatcher.BeginInvoke(
        [System.Windows.Threading.DispatcherPriority]::Background,
        [System.Windows.Threading.DispatcherOperationCallback]{ param($f) $f.Continue = $false; return $null },
        $frame
    ) | Out-Null
    [System.Windows.Threading.Dispatcher]::PushFrame($frame)
}

$refreshDetection = {
    param([string]$dirPath, [string]$sourceLabel)
    $check = Test-GameDir $dirPath $Manifest -QuickCheck
    $btnUninstall.IsEnabled = [bool]$check.HasBackup
    if ($check.Ok) {
        if ($check.AlreadyInstalled) {
            $badgeDetect.Background = "#2E230E"
            $badgeDetect.BorderBrush = "#F5A623"
            $txtBadge.Foreground = "#FCD34D"
            $txtBadge.Text = "Озвучка уже установлена"
            $btnInstall.Content = "Переустановить озвучку"
        } else {
            $badgeDetect.Background = "#143322"
            $badgeDetect.BorderBrush = "#22C55E"
            $txtBadge.Foreground = "#4ADE80"
            $srcSuffix = if ($sourceLabel) { " ($sourceLabel)" } else { "" }
            $txtBadge.Text = "Найдена автоматически$srcSuffix"
            $btnInstall.Content = "Установить русскую озвучку"
        }
        $txtHint.Foreground = "#94A3B8"
        $txtHint.Text = $check.Message
        $btnInstall.IsEnabled = $true
    } else {
        $badgeDetect.Background = "#3B151B"
        $badgeDetect.BorderBrush = "#EF4444"
        $txtBadge.Foreground = "#FCA5A5"
        $txtBadge.Text = "Укажите папку вручную"
        $txtHint.Foreground = "#FCA5A5"
        $txtHint.Text = $check.Message
        $btnInstall.IsEnabled = $false
    }
}

$detected = if ($GameDir) { [pscustomobject]@{ Path = $GameDir; Source = "Указано вручную" } } else { Find-GameDir }
$txtPath.Text = $detected.Path
& $refreshDetection $detected.Path $detected.Source

$btnBrowse.Add_Click({
    $fbd = New-Object System.Windows.Forms.FolderBrowserDialog
    $fbd.Description = "Выберите папку с установленной игрой Disco Elysium (где лежит disco.exe)"
    if ($txtPath.Text -and (Test-Path $txtPath.Text)) { $fbd.SelectedPath = $txtPath.Text }
    if ($fbd.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
        $txtPath.Text = $fbd.SelectedPath
        & $refreshDetection $fbd.SelectedPath "Выбрано вручную"
    }
})

$txtPath.Add_LostFocus({
    & $refreshDetection $txtPath.Text ""
})

$btnInstall.Add_Click({
    $btnInstall.IsEnabled = $false
    $btnUninstall.IsEnabled = $false
    $btnBrowse.IsEnabled = $false
    try {
        $msg = Invoke-Install $txtPath.Text $Manifest {
            param($i, $t, $m)
            $progBar.Maximum = [math]::Max(1, $t)
            $progBar.Value = [math]::Min($i, $progBar.Maximum)
            $txtStatus.Foreground = "#22D3EE"
            $txtStatus.Text = $m
            & $doEvents
        }
        $progBar.Value = $progBar.Maximum
        $txtStatus.Foreground = "#4ADE80"
        $txtStatus.Text = $msg
        [System.Windows.MessageBox]::Show($msg, "DUBBVOICE — Установка завершена", "OK", "Information") | Out-Null
    } catch {
        $txtStatus.Foreground = "#FCA5A5"
        $txtStatus.Text = "Ошибка: $($_.Exception.Message)"
        [System.Windows.MessageBox]::Show($_.Exception.Message, "DUBBVOICE — Ошибка установки", "OK", "Error") | Out-Null
    } finally {
        $btnBrowse.IsEnabled = $true
        & $refreshDetection $txtPath.Text ""
    }
})

$btnUninstall.Add_Click({
    $confirm = [System.Windows.MessageBox]::Show(
        "Удалить русскую озвучку и побайтно восстановить оригинальную английскую озвучку из _RuDubBackup?",
        "DUBBVOICE — Восстановление оригинала",
        "YesNo",
        "Question"
    )
    if ($confirm -ne "Yes") { return }
    $btnInstall.IsEnabled = $false
    $btnUninstall.IsEnabled = $false
    $btnBrowse.IsEnabled = $false
    try {
        $msg = Invoke-Uninstall $txtPath.Text $Manifest {
            param($i, $t, $m)
            $progBar.Maximum = [math]::Max(1, $t)
            $progBar.Value = [math]::Min($i, $progBar.Maximum)
            $txtStatus.Foreground = "#F5A623"
            $txtStatus.Text = $m
            & $doEvents
        }
        $progBar.Value = $progBar.Maximum
        $txtStatus.Foreground = "#4ADE80"
        $txtStatus.Text = $msg
        [System.Windows.MessageBox]::Show($msg, "DUBBVOICE — Оригинал восстановлен", "OK", "Information") | Out-Null
    } catch {
        $txtStatus.Foreground = "#FCA5A5"
        $txtStatus.Text = "Ошибка: $($_.Exception.Message)"
        [System.Windows.MessageBox]::Show($_.Exception.Message, "DUBBVOICE — Ошибка удаления", "OK", "Error") | Out-Null
    } finally {
        $btnBrowse.IsEnabled = $true
        & $refreshDetection $txtPath.Text ""
    }
})

[void]$window.ShowDialog()
