package main

/*
#define _GNU_SOURCE
#include <stdlib.h>
#include <stdio.h>
#include <fcntl.h>
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

type progress func(int, string)

func rename(a, b string, exchange bool) error {
	from, to := C.CString(a), C.CString(b)
	defer C.free(unsafe.Pointer(from))
	defer C.free(unsafe.Pointer(to))
	flags := C.uint(C.RENAME_NOREPLACE)
	if exchange {
		flags = C.RENAME_EXCHANGE
	}
	if rc, err := C.renameat2(C.AT_FDCWD, from, C.AT_FDCWD, to, flags); rc != 0 {
		return fmt.Errorf("Не удалось безопасно заменить %s: %w", b, err)
	}
	return nil
}

func checkSpace(root string, pending, all []change, restore, hasBackup bool) error {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(root, &fs); err != nil {
		return err
	}
	free := int64(fs.Bavail) * fs.Bsize
	need := int64(256 << 20)
	if !hasBackup {
		for _, f := range all {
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
	if need > free {
		return fmt.Errorf("Нужно %d МиБ, свободно %d МиБ. Освободите место на диске с игрой.", (need+(1<<20)-1)>>20, free>>20)
	}
	return nil
}

func ready(root string) error {
	if err := gameClosed(); err != nil {
		return err
	}
	return steamState(root)
}

func apply(root, action string, report progress) (string, error) {
	if os.Geteuid() == 0 {
		return "", errors.New("Запустите программу от обычного пользователя.")
	}
	if !filepath.IsAbs(root) || (action != "verify" && action != "install" && action != "restore") {
		return "", errors.New("Выберите папку с игрой и действие.")
	}
	root = filepath.Clean(root)
	if err := directory(root); err != nil {
		return "", err
	}
	dir, err := os.Open(root)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return "", errors.New("Не удалось заблокировать папку. Закройте второй установщик и повторите попытку.")
	}
	if err = ready(root); err != nil {
		return "", err
	}
	files, err := manifest()
	if err != nil {
		return "", err
	}
	saved := filepath.Join(root, backup)
	_, err = os.Lstat(saved)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	hasBackup := err == nil
	restore := action == "restore"
	if restore && !hasBackup {
		return "", errors.New("Резервная копия не найдена. Вернуть оригиналы из неё нельзя.")
	}
	if hasBackup {
		report(5, "Проверка резервной копии")
		if err = checkBackup(saved, files); err != nil {
			return "", err
		}
	}

	var pending []change
	for i, f := range files {
		report(10+5*i, fmt.Sprintf("Проверка игры · %d из %d", i+1, len(files)))
		installed, err := f.state(root)
		if err != nil {
			return "", err
		}
		if installed && !hasBackup {
			return "", errors.New("Озвучка уже есть, но нет резервной копии. Проверьте файлы в Steam.")
		}
		if !restore {
			if _, err = f.patch(); err != nil {
				return "", err
			}
		}
		if installed == restore {
			pending = append(pending, f)
		}
	}
	if action == "verify" {
		switch len(pending) {
		case len(files):
			return "Проверено: все файлы оригинальные.", nil
		case 0:
			return "Озвучка установлена. Резервная копия проверена.", nil
		default:
			return "", errors.New("Установка не завершена. Нажмите «Вернуть оригиналы».")
		}
	}
	if !restore && len(pending) == 0 {
		n, cfgErr := applySteamLaunchOptions(root, saved)
		if cfgErr != nil && !errors.Is(cfgErr, errSteamAppMissing) {
			return "", fmt.Errorf("Файлы озвучки уже установлены, но не удалось обновить параметры Steam (WINEDLLOVERRIDES): %w", cfgErr)
		}
		if n > 0 {
			return fmt.Sprintf("Озвучка уже установлена. Резервная копия проверена. Параметры Steam (WINEDLLOVERRIDES) обновлены (%d).", n), nil
		}
		return "Озвучка уже установлена. Резервная копия проверена.", nil
	}
	if err = checkSpace(root, pending, files, restore, hasBackup); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(root, ".silver-pines-")
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(stage)
		}
	}()
	source := saved
	if !hasBackup {
		report(28, "Сохранение оригиналов")
		source = filepath.Join(stage, backup)
		if err = saveBackup(root, source, files); err != nil {
			return "", err
		}
	}
	for i, f := range pending {
		report(40+35*i/len(pending), fmt.Sprintf("Подготовка файлов · %d из %d", i+1, len(pending)))
		if err = f.prepare(source, stage, !restore); err != nil {
			return "", err
		}
		if err = f.expect(stage, !restore); err != nil {
			return "", err
		}
	}

	if err = ready(root); err != nil {
		return "", err
	}
	if !hasBackup {
		if err = rename(source, saved, false); err != nil {
			return "", err
		}
		if err = dir.Sync(); err != nil {
			return "", err
		}
	}
	report(78, "Замена файлов")
	if err = commit(root, stage, files, pending, restore, report); err != nil {
		if errors.Is(err, keepStage) {
			cleanup = false
		} else if !hasBackup {
			if rbBackupErr := rename(saved, filepath.Join(stage, backup), false); rbBackupErr != nil || dir.Sync() != nil {
				cleanup = false
			}
		}
		return "", err
	}
	if !restore {
		n, cfgErr := applySteamLaunchOptions(root, saved)
		if cfgErr != nil && !errors.Is(cfgErr, errSteamAppMissing) {
			if rbErr := rollbackCommitted(root, stage, pending, false); rbErr != nil {
				cleanup = false
				return "", fmt.Errorf("%w (исходная ошибка Steam: %w)", rbErr, cfgErr)
			}
			if errors.Is(cfgErr, keepStage) {
				cleanup = false
				return "", fmt.Errorf("Не удалось вернуть параметры Steam. Сохранены %s и %s: %w", saved, stage, cfgErr)
			}
			if !hasBackup {
				if rbBackupErr := rename(saved, filepath.Join(stage, backup), false); rbBackupErr != nil || dir.Sync() != nil {
					cleanup = false
					return "", fmt.Errorf("%w: %s (не удалось удалить новую резервную копию после ошибки Steam: %v)", keepStage, stage, cfgErr)
				}
			}
			return "", fmt.Errorf("Не удалось обновить параметры Steam (WINEDLLOVERRIDES), изменения файлов игры отменены: %w", cfgErr)
		}
		if n > 0 {
			return fmt.Sprintf("Озвучка установлена. Все файлы проверены. Параметры Steam (WINEDLLOVERRIDES) обновлены (%d).", n), nil
		}
		return "Озвучка установлена. Все файлы проверены.", nil
	}

	// The originals are durable; restore owned Steam launch options BEFORE retiring the backup.
	if err = checkBackup(saved, files); err != nil {
		return "", err
	}
	if _, cfgErr := restoreSteamLaunchOptions(saved); cfgErr != nil {
		return "", fmt.Errorf("Оригиналы файлов игры восстановлены, но не удалось вернуть параметры запуска Steam: %w", cfgErr)
	}
	retired := filepath.Join(stage, backup)
	if err = rename(saved, retired, false); err != nil {
		return "", err
	}
	if err = dir.Sync(); err != nil {
		cleanup = false
		return "", err
	}
	return "Оригиналы восстановлены. Все файлы совпали с исходными.", nil
}

var keepStage = errors.New("Автоматический возврат прерван. Не запускайте игру. Сохранены резервная копия и временные файлы")

func rollbackCommitted(root, stage string, changed []change, restore bool) error {
	for i := len(changed) - 1; i >= 0; i-- {
		f := changed[i]
		live := filepath.Join(root, f.Path)
		if f.expect(root, !restore) != nil || f.expect(stage, restore) != nil ||
			rename(filepath.Join(stage, f.Path), live, true) != nil || syncDir(filepath.Dir(live)) != nil {
			return fmt.Errorf("%w: %s", keepStage, stage)
		}
	}
	return nil
}

// RENAME_EXCHANGE keeps the previous inode at the staging path. If another
// program wins a race, do not overwrite its changes or discard its files.
func commit(root, stage string, files, pending []change, restore bool, report progress) (err error) {
	var changed []change
	defer func() {
		if err == nil {
			return
		}
		if rbErr := rollbackCommitted(root, stage, changed, restore); rbErr != nil {
			err = fmt.Errorf("%w (%v)", rbErr, err)
		}
	}()
	for _, f := range pending {
		if err = f.expect(root, restore); err != nil {
			return err
		}
		if err = ready(root); err != nil {
			return err
		}
		live := filepath.Join(root, f.Path)
		if err = rename(filepath.Join(stage, f.Path), live, true); err != nil {
			return err
		}
		changed = append(changed, f)
		if err = syncDir(filepath.Dir(live)); err != nil {
			return err
		}
		if err = f.expect(stage, restore); err != nil {
			return err
		}
	}
	report(93, "Сверка записанных файлов")
	for _, f := range files {
		if err = f.expect(root, !restore); err != nil {
			return err
		}
	}
	return ready(root)
}
