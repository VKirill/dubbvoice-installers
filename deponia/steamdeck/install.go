package main

/*
#define _GNU_SOURCE
#include <stdlib.h>
#include <stdio.h>
#include <fcntl.h>
*/
import "C"

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const backupDirName = "_RuDubBackup"

type videoDeltaSpec struct {
	RelPath       string `json:"relPath"`
	DeltaFile     string `json:"deltaFile"`
	DeltaSha256   string `json:"deltaSha256"`
	OriginalBytes int64  `json:"originalBytes"`
	OriginalSha256 string `json:"originalSha256"`
	PatchedBytes  int64  `json:"patchedBytes"`
	PatchedSha256 string `json:"patchedSha256"`
}

type dubPackManifest struct {
	GameTitle        string           `json:"gameTitle"`
	Slug             string           `json:"slug"`
	Version          string           `json:"version"`
	SteamAppId       int              `json:"steamAppId"`
	SteamBuildId     string           `json:"steamBuildId"`
	PackFile         string           `json:"packFile"`
	PackSha256       string           `json:"packSha256"`
	IndexFile        string           `json:"indexFile"`
	Vis3XorKeys      []string         `json:"vis3XorKeys"`
	Vis3XorKey       string           `json:"vis3XorKey"`
	TotalDubbedClips int              `json:"totalDubbedClips"`
	TotalArchives    int              `json:"totalArchives"`
	TotalVideos      int              `json:"totalVideos"`
	FolderNames      []string         `json:"folderNames"`
	ExeHints         []string         `json:"exeHints"`
	VideoDeltas      []videoDeltaSpec `json:"videoDeltas"`
}

type installMeta struct {
	Version          string `json:"version"`
	BuildId          string `json:"buildId"`
	OrigDataVisSha256 string `json:"origDataVisSha256"`
	PatchedDataVisSha256 string `json:"patchedDataVisSha256"`
	InstalledAtUtc   string `json:"installedAtUtc"`
	PatchedClips     int    `json:"patchedClips"`
	PatchedArchives  int    `json:"patchedArchives"`
	PatchedVideos    int    `json:"patchedVideos"`
}

type originalsBaseline struct {
	BuildId  string            `json:"build_id"`
	Archives map[string]string `json:"archives"`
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
	return filepath.Dir(exe), nil
}

func loadManifest(packDir string) (*dubPackManifest, error) {
	b, err := os.ReadFile(filepath.Join(packDir, "installer_manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("рядом с установщиком отсутствует installer_manifest.json: %w", err)
	}
	var m dubPackManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("повреждён installer_manifest.json: %w", err)
	}
	if len(m.Vis3XorKeys) == 0 && m.Vis3XorKey != "" {
		m.Vis3XorKeys = []string{m.Vis3XorKey}
	}
	return &m, nil
}

func loadOriginals(packDir string) (*originalsBaseline, error) {
	b, err := os.ReadFile(filepath.Join(packDir, "originals.json"))
	if err != nil {
		return nil, fmt.Errorf("отсутствует originals.json: %w", err)
	}
	var o originalsBaseline
	if err := json.Unmarshal(b, &o); err != nil {
		return nil, fmt.Errorf("повреждён originals.json: %w", err)
	}
	return &o, nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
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

func renameExchange(a, b string) error {
	from, to := C.CString(a), C.CString(b)
	defer C.free(unsafe.Pointer(from))
	defer C.free(unsafe.Pointer(to))
	if rc, err := C.renameat2(C.AT_FDCWD, from, C.AT_FDCWD, to, C.RENAME_EXCHANGE); rc != 0 {
		// Fallback to standard atomic rename if filesystem (e.g. exFAT/NTFS microSD) lacks RENAME_EXCHANGE
		if err2 := os.Rename(a, b); err2 != nil {
			return fmt.Errorf("не удалось заменить %s (%v / %v)", b, err, err2)
		}
	}
	return nil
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

func resolveCasePath(root, rel string) string {
	cur := root
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "" || part == "." {
			continue
		}
		cand := filepath.Join(cur, part)
		if _, err := os.Lstat(cand); err == nil {
			cur = cand
			continue
		}
		entries, err := os.ReadDir(cur)
		matched := false
		if err == nil {
			for _, e := range entries {
				if strings.EqualFold(e.Name(), part) {
					cur = filepath.Join(cur, e.Name())
					matched = true
					break
				}
			}
		}
		if !matched {
			cur = cand
		}
	}
	return cur
}

func checkBackupState(gameDir string, base *originalsBaseline) (hasBackup bool, patched map[string]string, err error) {
	bakDir := filepath.Join(gameDir, backupDirName)
	st, err := os.Lstat(bakDir)
	if os.IsNotExist(err) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if !st.IsDir() {
		return false, nil, errors.New("вместо папки _RuDubBackup найден файл")
	}
	origBytes, err := os.ReadFile(filepath.Join(bakDir, "backup_checksums.json"))
	if err != nil {
		return true, nil, fmt.Errorf("повреждена резервная копия (нет backup_checksums.json): %w", err)
	}
	patBytes, err := os.ReadFile(filepath.Join(bakDir, "patched_checksums.json"))
	if err != nil {
		return true, nil, fmt.Errorf("повреждена резервная копия (нет patched_checksums.json): %w", err)
	}
	var origMap, patMap map[string]string
	if json.Unmarshal(origBytes, &origMap) != nil || json.Unmarshal(patBytes, &patMap) != nil {
		return true, nil, errors.New("повреждены JSON-файлы в _RuDubBackup")
	}
	for rel, expected := range base.Archives {
		if !strings.EqualFold(origMap[rel], expected) {
			return true, nil, fmt.Errorf("в _RuDubBackup не совпадает контрольная сумма %s", rel)
		}
		bakFile := filepath.Join(bakDir, filepath.FromSlash(rel))
		got, err := sha256File(bakFile)
		if err != nil || !strings.EqualFold(got, expected) {
			return true, nil, fmt.Errorf("повреждён файл резервной копии: %s", rel)
		}
	}
	return true, patMap, nil
}

func verifyGameFiles(gameDir string, base *originalsBaseline, patched map[string]string) (allOrig, allPatched bool, err error) {
	allOrig = true
	allPatched = patched != nil
	for rel, expectedOrig := range base.Archives {
		livePath := resolveCasePath(gameDir, rel)
		got, err := sha256File(livePath)
		if err != nil {
			return false, false, fmt.Errorf("не найден файл игры %s: %w", rel, err)
		}
		isOrig := strings.EqualFold(got, expectedOrig)
		isPat := patched != nil && strings.EqualFold(got, patched[rel])
		allOrig = allOrig && isOrig
		allPatched = allPatched && isPat
		if !isOrig && !isPat {
			return false, false, fmt.Errorf("файл %s изменён или от другой сборки (проверьте целостность файлов в Steam)", rel)
		}
	}
	return allOrig, allPatched, nil
}

func applyAction(root, action string, report progressFn) (string, error) {
	if os.Geteuid() == 0 {
		return "", errors.New("запустите установщик от обычного пользователя (без sudo)")
	}
	root = filepath.Clean(root)
	if !filepath.IsAbs(root) || !isValidDeponiaDir(root) {
		return "", errors.New("укажите папку с установленной игрой (где лежит data.vis)")
	}
	packDir, err := packDirPath()
	if err != nil {
		return "", err
	}
	manifest, err := loadManifest(packDir)
	if err != nil {
		return "", err
	}
	base, err := loadOriginals(packDir)
	if err != nil {
		return "", err
	}
	if err := checkGameNotRunning(manifest.ExeHints); err != nil {
		return "", err
	}

	dirF, err := os.Open(root)
	if err != nil {
		return "", err
	}
	defer dirF.Close()
	if err := syscall.Flock(int(dirF.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return "", errors.New("папка игры занята другим установщиком")
	}

	report(5, "Проверка файлов игры и резервной копии...")
	hasBackup, prevPatched, err := checkBackupState(root, base)
	if err != nil {
		return "", err
	}
	allOrig, allPatched, err := verifyGameFiles(root, base, prevPatched)
	if err != nil {
		return "", err
	}

	if action == "verify" {
		if allPatched && hasBackup {
			return fmt.Sprintf("Озвучка %s установлена и проверена (%d файлов + резервная копия _RuDubBackup в порядке).", manifest.GameTitle, len(base.Archives)), nil
		}
		if allOrig {
			return fmt.Sprintf("Проверено: чистая сборка %s (%d файлов готовы к установке).", manifest.GameTitle, len(base.Archives)), nil
		}
		return "", errors.New("состояние файлов неполное; нажмите «Вернуть оригиналы»")
	}

	if action == "restore" {
		if !hasBackup {
			return "", errors.New("резервная копия _RuDubBackup не найдена")
		}
		return doRestore(root, base, report)
	}

	if action == "install" {
		return doInstall(root, packDir, manifest, base, hasBackup, report)
	}
	return "", fmt.Errorf("неизвестное действие: %s", action)
}

func doInstall(root, packDir string, manifest *dubPackManifest, base *originalsBaseline, hasBackup bool, report progressFn) (string, error) {
	packPath := filepath.Join(packDir, manifest.PackFile)
	indexPath := filepath.Join(packDir, manifest.IndexFile)
	if _, err := os.Stat(packPath); err != nil {
		return "", fmt.Errorf("не найден файл пака %s", manifest.PackFile)
	}
	idxBytes, err := os.ReadFile(indexPath)
	if err != nil {
		return "", fmt.Errorf("не найден индекс %s", manifest.IndexFile)
	}
	var entriesByArchive map[string][]packSlotEntry
	if err := json.Unmarshal(idxBytes, &entriesByArchive); err != nil {
		return "", fmt.Errorf("повреждён индекс %s: %w", manifest.IndexFile, err)
	}

	var keys [][]byte
	for _, k := range manifest.Vis3XorKeys {
		keys = append(keys, []byte(k))
	}

	// Estimate required free space
	var need int64 = 300 << 20
	for rel := range base.Archives {
		if st, err := os.Stat(resolveCasePath(root, rel)); err == nil {
			need += st.Size()
			if !hasBackup {
				need += st.Size()
			}
		}
	}
	if err := checkDiskSpace(root, need); err != nil {
		return "", err
	}

	bakDir := filepath.Join(root, backupDirName)
	workDir, err := os.MkdirTemp(root, ".dubbvoice-work-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(workDir)

	origSrcDir := bakDir
	if !hasBackup {
		origSrcDir = filepath.Join(workDir, "originals")
		report(10, "Создание резервной копии оригиналов...")
		i := 0
		totalFiles := len(base.Archives)
		for rel, expected := range base.Archives {
			live := resolveCasePath(root, rel)
			dst := filepath.Join(origSrcDir, filepath.FromSlash(rel))
			if err := copyFileAtomic(live, dst); err != nil {
				return "", fmt.Errorf("ошибка копирования %s: %w", rel, err)
			}
			got, err := sha256File(dst)
			if err != nil || !strings.EqualFold(got, expected) {
				return "", fmt.Errorf("ошибка сверки резервной копии %s", rel)
			}
			i++
			if i%20 == 0 || i == totalFiles {
				report(10+int(15*i/totalFiles), fmt.Sprintf("Резервная копия (%d/%d)...", i, totalFiles))
			}
		}
	}

	readyDir := filepath.Join(workDir, "ready")
	patchedChecksums := make(map[string]string, len(base.Archives))

	// 1. Patch all VIS3 archives
	archives := make([]string, 0, len(entriesByArchive))
	for rel := range entriesByArchive {
		archives = append(archives, rel)
	}
	sort.Strings(archives)

	packF, err := os.Open(packPath)
	if err != nil {
		return "", err
	}
	defer packF.Close()

	patchedClips := 0
	for i, rel := range archives {
		slots := entriesByArchive[rel]
		srcPath := filepath.Join(origSrcDir, filepath.FromSlash(rel))
		outPath := filepath.Join(readyDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
			return "", err
		}
		if err := patchSingleVis3(srcPath, outPath, keys, packF, slots); err != nil {
			return "", fmt.Errorf("ошибка патчинга %s: %w", rel, err)
		}
		if len(slots) > 0 {
			if err := verifyVis3Readback(outPath, keys, slots[0]); err != nil {
				return "", fmt.Errorf("ошибка read-back %s: %w", rel, err)
			}
		}
		h, err := sha256File(outPath)
		if err != nil {
			return "", err
		}
		patchedChecksums[rel] = h
		patchedClips += len(slots)
		pct := 25 + int(45*(i+1)/max(1, len(archives)))
		report(pct, fmt.Sprintf("Патчинг VIS3 (%d/%d): %s", i+1, len(archives), rel))
	}

	// 2. Patch all video / VCDIFF deltas
	for i, vd := range manifest.VideoDeltas {
		deltaPath := filepath.Join(packDir, filepath.FromSlash(vd.DeltaFile))
		deltaBytes, err := os.ReadFile(deltaPath)
		if err != nil {
			return "", fmt.Errorf("отсутствует файл изменений видео %s: %w", vd.DeltaFile, err)
		}
		dSum := fmt.Sprintf("%x", sha256.Sum256(deltaBytes))
		if !strings.EqualFold(dSum, vd.DeltaSha256) {
			return "", fmt.Errorf("повреждён файл изменений видео %s", vd.DeltaFile)
		}
		srcPath := filepath.Join(origSrcDir, filepath.FromSlash(vd.RelPath))
		outPath := filepath.Join(readyDir, filepath.FromSlash(vd.RelPath))
		if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
			return "", err
		}
		srcF, err := os.Open(srcPath)
		if err != nil {
			return "", fmt.Errorf("не найден оригинал видео %s: %w", vd.RelPath, err)
		}
		outF, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
		if err != nil {
			srcF.Close()
			return "", err
		}
		decErr := decodeVcdiff(srcF, cursor(deltaBytes), outF, vd.PatchedBytes)
		srcF.Close()
		syncErr := outF.Sync()
		closeErr := outF.Close()
		if decErr != nil {
			return "", fmt.Errorf("ошибка применения VCDIFF к %s: %w", vd.RelPath, decErr)
		}
		if syncErr != nil || closeErr != nil {
			return "", fmt.Errorf("ошибка записи %s", vd.RelPath)
		}
		gotSha, err := sha256File(outPath)
		if err != nil || !strings.EqualFold(gotSha, vd.PatchedSha256) {
			return "", fmt.Errorf("SHA-256 видео %s не совпал после патчинга", vd.RelPath)
		}
		patchedChecksums[vd.RelPath] = gotSha
		pct := 70 + int(22*(i+1)/max(1, len(manifest.VideoDeltas)))
		report(pct, fmt.Sprintf("Обновление видео (%d/%d): %s", i+1, len(manifest.VideoDeltas), filepath.Base(vd.RelPath)))
	}

	// 3. Write backup metadata & atomically commit all files
	report(94, "Применение проверенных файлов...")
	buildId := detectSteamBuildId(root, fmt.Sprintf("%d", manifest.SteamAppId))
	if buildId == "unknown" {
		buildId = base.BuildId
	}
	meta := installMeta{
		Version:              manifest.Version,
		BuildId:              buildId,
		OrigDataVisSha256:    base.Archives["data.vis"],
		PatchedDataVisSha256: patchedChecksums["data.vis"],
		InstalledAtUtc:       time.Now().UTC().Format(time.RFC3339),
		PatchedClips:         patchedClips,
		PatchedArchives:      len(archives),
		PatchedVideos:        len(manifest.VideoDeltas),
	}
	origJson, _ := json.MarshalIndent(base.Archives, "", "  ")
	patJson, _ := json.MarshalIndent(patchedChecksums, "", "  ")
	metaJson, _ := json.MarshalIndent(meta, "", "  ")

	if !hasBackup {
		if err := os.WriteFile(filepath.Join(origSrcDir, "backup_checksums.json"), origJson, 0644); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(origSrcDir, "patched_checksums.json"), patJson, 0644); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(origSrcDir, "install_meta.json"), metaJson, 0644); err != nil {
			return "", err
		}
		if err := os.Rename(origSrcDir, bakDir); err != nil {
			return "", fmt.Errorf("не удалось зафиксировать _RuDubBackup: %w", err)
		}
	} else {
		_ = os.WriteFile(filepath.Join(bakDir, "patched_checksums.json"), patJson, 0644)
		_ = os.WriteFile(filepath.Join(bakDir, "install_meta.json"), metaJson, 0644)
	}

	var swapped []string
	for rel := range patchedChecksums {
		readyFile := filepath.Join(readyDir, filepath.FromSlash(rel))
		liveFile := resolveCasePath(root, rel)
		if err := renameExchange(readyFile, liveFile); err != nil {
			// Roll back any already-swapped files from backup
			for _, prevRel := range swapped {
				_ = copyFileAtomic(filepath.Join(bakDir, filepath.FromSlash(prevRel)), resolveCasePath(root, prevRel))
			}
			return "", fmt.Errorf("ошибка подмены %s (выполнен откат): %w", rel, err)
		}
		swapped = append(swapped, rel)
	}

	report(100, "Готово!")
	return fmt.Sprintf("Озвучка %s установлена! Реплик: %d, архивов VIS3: %d, роликов: %d. Резервная копия сохранена в _RuDubBackup.",
		manifest.GameTitle, patchedClips, len(archives), len(manifest.VideoDeltas)), nil
}

func doRestore(root string, base *originalsBaseline, report progressFn) (string, error) {
	bakDir := filepath.Join(root, backupDirName)
	rels := make([]string, 0, len(base.Archives))
	for rel := range base.Archives {
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	for i, rel := range rels {
		bakFile := filepath.Join(bakDir, filepath.FromSlash(rel))
		liveFile := resolveCasePath(root, rel)
		if err := copyFileAtomic(bakFile, liveFile); err != nil {
			return "", fmt.Errorf("ошибка восстановления %s: %w", rel, err)
		}
		got, err := sha256File(liveFile)
		if err != nil || !strings.EqualFold(got, base.Archives[rel]) {
			return "", fmt.Errorf("SHA-256 не совпал после восстановления %s", rel)
		}
		pct := 10 + int(85*(i+1)/max(1, len(rels)))
		report(pct, fmt.Sprintf("Восстановление (%d/%d): %s", i+1, len(rels), rel))
	}
	if err := os.RemoveAll(bakDir); err != nil {
		return "", fmt.Errorf("файлы восстановлены, но не удалось удалить _RuDubBackup: %w", err)
	}
	report(100, "Оригинал восстановлен!")
	return fmt.Sprintf("Оригинальные файлы полностью восстановлены (%d файлов сверены по SHA-256). Папка _RuDubBackup удалена.", len(rels)), nil
}
