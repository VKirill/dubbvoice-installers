package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

const backupDirName = "_RuDubBackup"

var allowedPathRe = regexp.MustCompile(`^Content/(?:Audio/FMOD/Build/Desktop/(?:VO\.fsb|[A-Za-z0-9_][A-Za-z0-9_ .-]*\.bank)|Game/Text/ru/[A-Za-z0-9_][A-Za-z0-9_ .-]*\.sjson)$`)
var hex64Re = regexp.MustCompile(`^[a-f0-9]{64}$`)

type changeSpec struct {
	Path          string `json:"path"`
	OriginalBytes int64  `json:"original_bytes"`
	PatchedBytes  int64  `json:"patched_bytes"`
	DeltaBytes    int64  `json:"delta_bytes"`
	OriginalSha   string `json:"original_sha256"`
	PatchedSha    string `json:"patched_sha256"`
	DeltaSha      string `json:"delta_sha256"`
}

type hadesManifest struct {
	Format           string       `json:"format"`
	Game             string       `json:"game"`
	Version          string       `json:"version"`
	BuildId          string       `json:"build_id"`
	TotalDubbedClips int          `json:"total_dubbed_clips"`
	Files            []changeSpec `json:"files"`
}

type progressFn func(int, string)

func packDirPath() (string, error) {
	if env := os.Getenv("DUBBVOICE_PACK_DIR"); env != "" {
		return filepath.Clean(env), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	exeDir := filepath.Dir(exe)
	resDir := filepath.Clean(filepath.Join(exeDir, "..", "Resources"))
	if _, err := os.Stat(filepath.Join(resDir, "installer_manifest.json")); err == nil {
		return resDir, nil
	}
	return exeDir, nil
}

func loadManifest(packDir string) (*hadesManifest, []byte, error) {
	raw, err := os.ReadFile(filepath.Join(packDir, "installer_manifest.json"))
	if err != nil {
		return nil, nil, fmt.Errorf("рядом с установщиком отсутствует installer_manifest.json: %w", err)
	}
	var m hadesManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, fmt.Errorf("повреждён installer_manifest.json: %w", err)
	}
	if m.Format != "hades-vcdiff-1" || m.Game != "Hades" || len(m.Files) == 0 {
		return nil, nil, errors.New("пакет не подходит для Hades")
	}
	seen := map[string]bool{}
	for _, f := range m.Files {
		k := strings.ToLower(f.Path)
		if !allowedPathRe.MatchString(f.Path) || seen[k] ||
			f.OriginalBytes <= 0 || f.PatchedBytes <= 0 || f.DeltaBytes <= 0 ||
			f.OriginalSha == f.PatchedSha ||
			!hex64Re.MatchString(f.OriginalSha) || !hex64Re.MatchString(f.PatchedSha) || !hex64Re.MatchString(f.DeltaSha) {
			return nil, nil, fmt.Errorf("некорректная запись в пакете: %s", f.Path)
		}
		seen[k] = true
	}
	return &m, raw, nil
}

func hashAndSize(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), n, nil
}

func checkExact(path, expectedSha string, expectedBytes int64) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("ожидался обычный файл без ссылок: %s", path)
	}
	if st.Size() != expectedBytes {
		return fmt.Errorf("размер файла не совпал: %s", filepath.Base(path))
	}
	sum, n, err := hashAndSize(path)
	if err != nil {
		return err
	}
	if n != expectedBytes || sum != expectedSha {
		return fmt.Errorf("файл не прошёл проверку SHA-256: %s", filepath.Base(path))
	}
	return nil
}

func copyFileAtomic(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func checkDiskSpace(root string, needBytes int64) error {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(root, &fs); err != nil {
		return err
	}
	free := int64(fs.Bavail) * int64(fs.Bsize)
	if needBytes > free {
		return fmt.Errorf("нужно %d МиБ, свободно %d МиБ. Освободите место на диске с игрой.", (needBytes+(1<<20)-1)>>20, free>>20)
	}
	return nil
}

func checkBackup(bakDir string, m *hadesManifest, manifestHash string) error {
	st, err := os.Lstat(bakDir)
	if err != nil || !st.IsDir() {
		return errors.New("резервная копия _RuDubBackup не найдена или повреждена")
	}
	rawMeta, err := os.ReadFile(filepath.Join(bakDir, "install_meta.json"))
	if err != nil {
		return fmt.Errorf("повреждена резервная копия (нет install_meta.json): %w", err)
	}
	var meta map[string]any
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return errors.New("повреждён install_meta.json в _RuDubBackup")
	}
	if meta["game"] != "Hades" || meta["manifest_sha256"] != manifestHash {
		return errors.New("резервная копия _RuDubBackup от другой версии озвучки")
	}
	for _, f := range m.Files {
		if err := checkExact(filepath.Join(bakDir, filepath.FromSlash(f.Path)), f.OriginalSha, f.OriginalBytes); err != nil {
			return fmt.Errorf("повреждён файл в _RuDubBackup: %s", f.Path)
		}
	}
	return nil
}

func applyAction(selected, action string, report progressFn) (string, error) {
	if os.Geteuid() == 0 {
		return "", errors.New("запустите установщик от обычного пользователя (без sudo)")
	}
	selected = filepath.Clean(selected)
	if !filepath.IsAbs(selected) {
		return "", errors.New("укажите папку Hades или приложение Hades.app")
	}
	root, ok := resolveContentRoot(selected)
	if !ok {
		return "", errors.New("не найден Content/Audio/FMOD/Build/Desktop/VO.fsb — выберите папку Hades или Hades.app")
	}
	if err := checkGameNotRunning(); err != nil {
		return "", err
	}
	packDir, err := packDirPath()
	if err != nil {
		return "", err
	}
	m, rawManifest, err := loadManifest(packDir)
	if err != nil {
		return "", err
	}
	manifestHash := fmt.Sprintf("%x", sha256.Sum256(rawManifest))

	dirF, err := os.Open(root)
	if err != nil {
		return "", err
	}
	defer dirF.Close()
	if err := syscall.Flock(int(dirF.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return "", errors.New("папка игры занята другим установщиком")
	}

	bakDir := filepath.Join(root, backupDirName)
	_, statErr := os.Lstat(bakDir)
	hasBackup := statErr == nil
	restore := action == "restore"

	if restore && !hasBackup {
		return "", errors.New("резервная копия _RuDubBackup не найдена")
	}
	if hasBackup {
		report(4, "Проверка резервной копии _RuDubBackup…")
		if err := checkBackup(bakDir, m, manifestHash); err != nil {
			return "", err
		}
	}

	installed := map[string]bool{}
	for i, f := range m.Files {
		pct := 8 + 22*i/len(m.Files)
		report(pct, "Проверка: "+filepath.Base(f.Path))
		live := filepath.Join(root, filepath.FromSlash(f.Path))
		sum, n, err := hashAndSize(live)
		if err != nil {
			return "", fmt.Errorf("не найден файл игры: %s", f.Path)
		}
		if sum == f.PatchedSha && n == f.PatchedBytes && hasBackup {
			installed[f.Path] = true
		} else if sum != f.OriginalSha || n != f.OriginalBytes {
			return "", fmt.Errorf("неизвестная версия или нет исходной копии: %s", f.Path)
		}
		if !restore {
			patchPath := filepath.Join(packDir, "patches", filepath.FromSlash(f.Path)+".vcdiff")
			if err := checkExact(patchPath, f.DeltaSha, f.DeltaBytes); err != nil {
				return "", fmt.Errorf("повреждён файл изменений: %s.vcdiff", filepath.Base(f.Path))
			}
		}
	}

	if action == "verify" {
		if len(installed) == len(m.Files) {
			return fmt.Sprintf("Озвучка Hades %s установлена и проверена (%d файлов + резервная копия).", m.Version, len(m.Files)), nil
		}
		if len(installed) == 0 {
			return fmt.Sprintf("Проверено: чистая версия Hades (%d файлов готовы к установке).", len(m.Files)), nil
		}
		return "", errors.New("установка не завершена — нажмите «Вернуть оригинал»")
	}

	var pending []changeSpec
	for _, f := range m.Files {
		if installed[f.Path] == restore {
			pending = append(pending, f)
		}
	}
	if !restore && len(pending) == 0 {
		return fmt.Sprintf("Озвучка Hades %s уже установлена и проверена.", m.Version), nil
	}

	var need int64 = 256 << 20
	if !hasBackup {
		for _, f := range m.Files {
			need += f.OriginalBytes
		}
	}
	for _, f := range pending {
		if restore {
			need += f.OriginalBytes
		} else {
			need += f.PatchedBytes
		}
	}
	if err := checkDiskSpace(root, need); err != nil {
		return "", err
	}

	stage, err := os.MkdirTemp(root, ".dubbvoice-hades-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)

	origSrc := bakDir
	if !hasBackup {
		origSrc = filepath.Join(stage, backupDirName)
		report(32, "Сохранение резервной копии оригиналов…")
		for _, f := range m.Files {
			if err := copyFileAtomic(filepath.Join(root, filepath.FromSlash(f.Path)), filepath.Join(origSrc, filepath.FromSlash(f.Path))); err != nil {
				return "", err
			}
		}
		before := map[string]string{}
		after := map[string]string{}
		for _, f := range m.Files {
			before[f.Path] = f.OriginalSha
			after[f.Path] = f.PatchedSha
		}
		meta := map[string]any{
			"game":            "Hades",
			"buildid":         detectSteamBuildId(root),
			"version":         m.Version,
			"manifest_sha256": manifestHash,
		}
		for name, obj := range map[string]any{
			"backup_checksums.json":  before,
			"patched_checksums.json": after,
			"install_meta.json":      meta,
		} {
			b, _ := json.MarshalIndent(obj, "", "  ")
			if err := os.WriteFile(filepath.Join(origSrc, name), b, 0644); err != nil {
				return "", err
			}
		}
		if err := checkBackup(origSrc, m, manifestHash); err != nil {
			return "", err
		}
	}

	readyDir := filepath.Join(stage, "ready")
	for i, f := range pending {
		pct := 40 + 44*i/max(1, len(pending))
		report(pct, "Подготовка: "+filepath.Base(f.Path))
		srcPath := filepath.Join(origSrc, filepath.FromSlash(f.Path))
		dstPath := filepath.Join(readyDir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
			return "", err
		}
		if restore {
			if err := copyFileAtomic(srcPath, dstPath); err != nil {
				return "", err
			}
			if err := checkExact(dstPath, f.OriginalSha, f.OriginalBytes); err != nil {
				return "", err
			}
		} else {
			patchPath := filepath.Join(packDir, "patches", filepath.FromSlash(f.Path)+".vcdiff")
			srcF, err := os.Open(srcPath)
			if err != nil {
				return "", err
			}
			patchF, err := os.Open(patchPath)
			if err != nil {
				srcF.Close()
				return "", err
			}
			outF, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
			if err != nil {
				srcF.Close()
				patchF.Close()
				return "", err
			}
			decErr := decodeVcdiffStream(srcF, patchF, outF, f.PatchedBytes)
			srcF.Close()
			patchF.Close()
			syncErr := outF.Sync()
			closeErr := outF.Close()
			if decErr != nil {
				return "", fmt.Errorf("ошибка применения изменений к %s: %w", f.Path, decErr)
			}
			if syncErr != nil || closeErr != nil {
				return "", fmt.Errorf("ошибка записи %s", f.Path)
			}
			if err := checkExact(dstPath, f.PatchedSha, f.PatchedBytes); err != nil {
				return "", err
			}
		}
	}

	if err := checkGameNotRunning(); err != nil {
		return "", err
	}
	if !hasBackup {
		if err := os.Rename(origSrc, bakDir); err != nil {
			return "", fmt.Errorf("не удалось зафиксировать _RuDubBackup: %w", err)
		}
	}

	report(88, "Замена файлов…")
	var swapped []changeSpec
	for _, f := range pending {
		readyFile := filepath.Join(readyDir, filepath.FromSlash(f.Path))
		liveFile := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := os.Rename(readyFile, liveFile); err != nil {
			for _, prev := range swapped {
				_ = copyFileAtomic(filepath.Join(bakDir, filepath.FromSlash(prev.Path)), filepath.Join(root, filepath.FromSlash(prev.Path)))
			}
			return "", fmt.Errorf("ошибка замены %s (выполнен откат): %w", f.Path, err)
		}
		swapped = append(swapped, f)
	}

	report(96, "Сверка записанных файлов…")
	for _, f := range m.Files {
		live := filepath.Join(root, filepath.FromSlash(f.Path))
		if restore {
			if err := checkExact(live, f.OriginalSha, f.OriginalBytes); err != nil {
				return "", err
			}
		} else {
			if err := checkExact(live, f.PatchedSha, f.PatchedBytes); err != nil {
				return "", err
			}
		}
	}

	if restore {
		if err := os.RemoveAll(bakDir); err != nil {
			return "", fmt.Errorf("оригиналы восстановлены, но не удалось удалить _RuDubBackup: %w", err)
		}
		return fmt.Sprintf("Оригиналы Hades восстановлены (%d файлов проверены по SHA-256). Папка _RuDubBackup удалена.", len(m.Files)), nil
	}
	return fmt.Sprintf("Озвучка Hades %s установлена (%d реплик, %d файлов проверены). Резервная копия в _RuDubBackup.", m.Version, m.TotalDubbedClips, len(m.Files)), nil
}
