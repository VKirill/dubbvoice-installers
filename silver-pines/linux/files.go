package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const backup = "_RuDubBackup"

// The build creates this allowlisted directory outside the source tree.
//
//go:embed payload
var payload embed.FS

type change struct {
	Path          string
	OriginalBytes int64  `json:"original_bytes"`
	PatchedBytes  int64  `json:"patched_bytes"`
	DeltaBytes    int64  `json:"delta_bytes"`
	Original      string `json:"original_sha256"`
	Patched       string `json:"patched_sha256"`
	Delta         string `json:"delta_sha256"`
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func manifest() ([]change, error) {
	raw, err := payload.ReadFile("payload/installer_manifest.json")
	var m struct{ Files []change }
	// Сборщик фиксирует проверенную сумму и число файлов в manifest_pin.go.
	if err != nil || digest(raw) != manifestSum || json.Unmarshal(raw, &m) != nil || len(m.Files) != manifestFileCount {
		return nil, errors.New("Установщик повреждён. Распакуйте проверенный архив заново.")
	}
	return m.Files, nil
}

func (f change) patch() ([]byte, error) {
	b, err := payload.ReadFile("payload/" + filepath.Base(f.Path) + ".vcdiff")
	if err != nil || int64(len(b)) != f.DeltaBytes || digest(b) != f.Delta {
		return nil, fmt.Errorf("Повреждены изменения для %s. Распакуйте архив заново.", filepath.Base(f.Path))
	}
	return b, nil
}

func directory(path string) error {
	s, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !s.IsDir() {
		return fmt.Errorf("Нужна папка без ссылок: %s", path)
	}
	return nil
}

// Relative names come exclusively from the pinned manifest or constants.
func regular(root, rel string) (os.FileInfo, error) {
	p := root
	for _, part := range strings.Split(rel, "/") {
		if err := directory(p); err != nil {
			return nil, err
		}
		p = filepath.Join(p, part)
	}
	s, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !s.Mode().IsRegular() {
		return nil, fmt.Errorf("Нужен обычный файл без ссылок: %s", p)
	}
	return s, nil
}

func smallFile(path string) ([]byte, error) {
	s, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !s.Mode().IsRegular() || s.Size() > 4<<20 {
		return nil, fmt.Errorf("Неверный файл: %s", path)
	}
	return os.ReadFile(path)
}

func (f change) state(root string) (bool, error) {
	s, err := regular(root, f.Path)
	if err != nil {
		return false, err
	}
	path := filepath.Join(root, f.Path)
	bad := fmt.Errorf("Файл изменён или от другой сборки: %s. Проверьте версию игры и другие модификации.", path)
	if s.Size() != f.OriginalBytes && s.Size() != f.PatchedBytes {
		return false, bad
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false, err
	}
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(h, file)
	if err != nil {
		return false, err
	}
	sum := fmt.Sprintf("%x", h.Sum(nil))
	switch {
	case n == f.OriginalBytes && sum == f.Original:
		return false, nil
	case n == f.PatchedBytes && sum == f.Patched:
		return true, nil
	}
	return false, bad
}

func (f change) expect(root string, installed bool) error {
	state, err := f.state(root)
	if err != nil {
		return err
	}
	if state != installed {
		return fmt.Errorf("Содержимое файла не совпало с ожидаемым: %s", f.Path)
	}
	return nil
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func create(path string, mode os.FileMode, write func(io.Writer) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm())
	if err != nil {
		return err
	}
	err = write(out)
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return syncDir(dir)
}

func (f change) prepare(source, dest string, patch bool) error {
	s, err := regular(source, f.Path)
	if err != nil {
		return err
	}
	in, err := os.OpenFile(filepath.Join(source, f.Path), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	return create(filepath.Join(dest, f.Path), s.Mode(), func(out io.Writer) error {
		if patch {
			data, err := f.patch()
			if err != nil {
				return err
			}
			return decode(in, data, out, f.PatchedBytes)
		}
		_, err := io.Copy(out, in)
		return err
	})
}

func metadata(files []change) map[string][]byte {
	before, after := map[string]string{}, map[string]string{}
	for _, f := range files {
		before[f.Path], after[f.Path] = f.Original, f.Patched
	}
	meta := map[string]any{"game": "Silver Pines", "buildid": buildID, "appid": 2333000, "manifest_sha256": manifestSum}
	result := map[string][]byte{}
	for name, obj := range map[string]any{"backup_checksums.json": before, "patched_checksums.json": after, "install_meta.json": meta} {
		result[name], _ = json.Marshal(obj)
	}
	return result
}

func saveBackup(game, dir string, files []change) error {
	for _, f := range files {
		if err := f.prepare(game, dir, false); err != nil {
			return err
		}
	}
	for name, data := range metadata(files) {
		err := create(filepath.Join(dir, name), 0600, func(w io.Writer) error {
			_, err := w.Write(data)
			return err
		})
		if err != nil {
			return err
		}
	}
	return checkBackup(dir, files)
}

func checkBackup(dir string, files []change) error {
	if err := directory(dir); err != nil {
		return err
	}
	allowed := map[string]bool{".": true}
	for name, want := range metadata(files) {
		got, err := smallFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, want) {
			return fmt.Errorf("Неизвестная или повреждённая резервная копия: %s. Не меняйте её вручную.", name)
		}
		allowed[name] = true
	}
	if _, hasLaunchState, err := loadSteamLaunchState(filepath.Join(dir, steamLaunchStateFile)); err != nil {
		return fmt.Errorf("Неизвестная или повреждённая резервная копия: %s. %w", steamLaunchStateFile, err)
	} else if hasLaunchState {
		allowed[steamLaunchStateFile] = true
	}
	for _, f := range files {
		if err := f.expect(dir, false); err != nil {
			return err
		}
		for p := f.Path; p != "."; p = filepath.Dir(p) {
			allowed[p] = true
		}
	}
	// Never retire a backup containing somebody else's files or directories.
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || !allowed[rel] || d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("Посторонний файл в резервной копии: %s", path)
		}
		if d.IsDir() {
			return syncDir(path)
		}
		return nil
	})
}
