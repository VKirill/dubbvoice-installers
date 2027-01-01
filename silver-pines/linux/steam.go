package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/scanner"
)

const (
	appID                = "2333000"
	buildID              = "27470357"
	acf                  = "appmanifest_" + appID + ".acf"
	wineLibrary          = "winhttp"
	wineOverrideEntry    = wineLibrary + "=n,b"
	wineOverridePrefix   = "WINEDLLOVERRIDES="
	wineDllOverrideToken = wineOverridePrefix + `"` + wineOverrideEntry + `"`
	steamLaunchStateFile = "steam_launch_options.json"
)

type steamLaunchEntry struct {
	ConfigPath string `json:"config_path"`
	HadKey     bool   `json:"had_key"`
	Original   string `json:"original"`
	Applied    string `json:"applied"`
}

type steamLaunchState struct {
	AppID   string             `json:"app_id"`
	Entries []steamLaunchEntry `json:"entries"`
}

// Steam's quoted KeyValues. Keep nested sections separate: depot IDs and
// values in UserConfig must not satisfy the top-level AppState checks.
type section map[string]any

func (s section) value(key string) string {
	v, _ := s[key].(string)
	return v
}

func readVDF(path, key string) (section, error) {
	data, err := smallFile(path)
	if err != nil {
		return nil, err
	}
	var lex scanner.Scanner
	lex.Init(bytes.NewReader(data))
	lex.Mode = scanner.ScanStrings | scanner.ScanComments | scanner.SkipComments
	lex.Error = func(*scanner.Scanner, string) {}
	root := section{}
	stack := []section{root}
	bad := fmt.Errorf("Не удалось прочитать данные Steam: %s", path)
	for token := lex.Scan(); token != scanner.EOF; token = lex.Scan() {
		if token == '}' && len(stack) > 1 {
			stack = stack[:len(stack)-1]
			continue
		}
		if token != scanner.String {
			return nil, bad
		}
		name, err := strconv.Unquote(lex.TokenText())
		if err != nil {
			return nil, bad
		}
		name = strings.ToLower(name)
		parent := stack[len(stack)-1]
		if _, exists := parent[name]; exists {
			return nil, bad
		}
		switch lex.Scan() {
		case '{':
			if len(stack) > 32 {
				return nil, bad
			}
			child := section{}
			parent[name] = child
			stack = append(stack, child)
		case scanner.String:
			value, err := strconv.Unquote(lex.TokenText())
			if err != nil {
				return nil, bad
			}
			parent[name] = value
		default:
			return nil, bad
		}
	}
	s, ok := root[key].(section)
	if !ok || len(stack) != 1 || lex.ErrorCount > 0 {
		return nil, bad
	}
	return s, nil
}

func steamState(root string) error {
	if _, err := regular(root, "Carpenter.exe"); err != nil {
		return errors.New("Выберите папку Silver Pines с файлом Carpenter.exe.")
	}
	state, err := readVDF(filepath.Join(filepath.Dir(filepath.Dir(root)), acf), "appstate")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("Нужен файл Steam %s рядом с папкой common. %w", acf, err)
	}
	if state.value("appid") != appID || state.value("installdir") != filepath.Base(root) {
		return errors.New("Папка не совпадает с записью Silver Pines в Steam.")
	}
	// Compatibility is verified by exact size and SHA-256 of every target file;
	// never block on Steam buildid, only refuse while Steam is actively updating.
	if flags, ok := state["stateflags"]; ok && flags != "4" {
		return errors.New("Steam не закончил установку или обновление игры. Проверьте раздел «Загрузки».")
	}
	return nil
}

func steamClientRoots(home string) []string {
	flat := filepath.Join(home, ".var/app/com.valvesoftware.Steam")
	roots := []string{filepath.Join(home, ".local/share/Steam"), filepath.Join(home, ".steam/steam"),
		filepath.Join(home, ".steam/root"), filepath.Join(home, "Steam"),
		filepath.Join(flat, ".local/share/Steam"), filepath.Join(flat, "data/Steam"),
		filepath.Join(flat, ".steam/steam"), filepath.Join(flat, ".steam/root")}
	if xdg := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(xdg) {
		roots = append(roots, filepath.Join(xdg, "Steam"))
	}
	return roots
}

func steamLibraries(root string) []string {
	var libraries []string
	for _, dir := range []string{"steamapps", "config"} {
		libs, _ := readVDF(filepath.Join(root, dir, "libraryfolders.vdf"), "libraryfolders")
		for key, item := range libs {
			if _, err := strconv.Atoi(key); err != nil {
				continue
			}
			path := libs.value(key) // old numeric entries
			if lib, ok := item.(section); ok {
				path = lib.value("path")
			}
			if filepath.IsAbs(path) {
				libraries = append(libraries, path)
			}
		}
	}
	return libraries
}

func findGames(home string, mounts []string) []string {
	roots := steamClientRoots(home)
	for _, base := range mounts {
		entries, _ := os.ReadDir(base)
		for _, e := range entries {
			p := filepath.Join(base, e.Name())
			roots = append(roots, p, filepath.Join(p, "SteamLibrary"), filepath.Join(p, "Steam"))
		}
	}
	// The range only visits known roots, not arbitrary recursively linked VDFs.
	for _, root := range roots {
		roots = append(roots, steamLibraries(root)...)
	}
	found := []string{}
	seen := map[string]bool{}
	for _, root := range roots {
		apps, err := filepath.EvalSymlinks(filepath.Join(root, "steamapps"))
		if err != nil || seen[apps] {
			continue
		}
		seen[apps] = true
		app, err := readVDF(filepath.Join(apps, acf), "appstate")
		name := app.value("installdir")
		if err != nil || app.value("appid") != appID || name == "" || name == "." || name == ".." ||
			filepath.Base(name) != name || strings.ContainsAny(name, "\x00\r\n") {
			continue
		}
		game := filepath.Join(apps, "common", name)
		if _, err := regular(game, "Carpenter.exe"); err == nil {
			found = append(found, game)
		}
	}
	sort.Strings(found)
	return found
}

func detect() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	user := filepath.Base(home)
	return findGames(home, []string{"/run/media", "/media", "/mnt",
		filepath.Join("/run/media", user), filepath.Join("/media", user)})
}

func gameClosed() error {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		p := filepath.Join("/proc", e.Name())
		comm, _ := os.ReadFile(filepath.Join(p, "comm"))
		cmd, _ := os.ReadFile(filepath.Join(p, "cmdline"))
		if isGame(strings.TrimSpace(string(comm)), string(cmd)) {
			return errors.New("Silver Pines запущена. Закройте игру и повторите попытку.")
		}
	}
	return nil
}

func isGame(comm, cmd string) bool {
	if strings.EqualFold(comm, "Carpenter.exe") || strings.EqualFold(comm, "Carpenter") {
		return true
	}
	for _, arg := range strings.Split(cmd, "\x00") {
		name := filepath.Base(strings.ReplaceAll(strings.Trim(arg, "\""), "\\", "/"))
		if strings.EqualFold(name, "Carpenter.exe") {
			return true
		}
	}
	return false
}

// В командной строке действует последнее присваивание. Меняем его на месте.
var wineAssignment = regexp.MustCompile(`(^|[[:space:]])` + wineOverridePrefix + `("[^"]*"|'[^']*'|[^[:space:]"']*)`)

func wineValue(options string) (start, end int, value, quote string) {
	matches := wineAssignment.FindAllStringSubmatchIndex(options, -1)
	if len(matches) == 0 {
		return -1, -1, "", ""
	}
	last := matches[len(matches)-1]
	start, end = last[4], last[5]
	value, quote = options[start:end], `"`
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
		quote, value = value[:1], value[1:len(value)-1]
	}
	return start, end, value, quote
}

func isWinHTTPOverride(part string) bool {
	name, _, _ := strings.Cut(part, "=")
	return strings.EqualFold(strings.TrimSpace(name), wineLibrary)
}

func mergeLaunchOptions(existing string) string {
	start, end, value, quote := wineValue(existing)
	if start >= 0 {
		// Даже при готовом winhttp Steam нужен маркер перед аргументами игры.
		if !strings.Contains(existing, "%command%") {
			existing = existing[:end] + " %command%" + existing[end:]
		}
		entries := []string{wineOverrideEntry}
		for _, part := range strings.Split(value, ";") {
			if isWinHTTPOverride(part) {
				if strings.EqualFold(strings.TrimSpace(part), wineOverrideEntry) {
					return existing
				}
				continue
			}
			if strings.TrimSpace(part) != "" {
				entries = append(entries, part)
			}
		}
		merged := existing[:start] + quote + strings.Join(entries, ";") + quote
		return strings.TrimSpace(merged + existing[end:])
	}
	trimmed := strings.TrimSpace(existing)
	if !strings.Contains(trimmed, "%command%") {
		trimmed = strings.TrimSpace("%command% " + trimmed)
	}
	return wineDllOverrideToken + " " + trimmed
}

func restoreWineOverride(existing string, entry steamLaunchEntry) string {
	start, end, value, quote := wineValue(existing)
	if start < 0 {
		return existing
	}
	oldStart, oldEnd, original, _ := wineValue(entry.Original)
	_, _, applied, _ := wineValue(entry.Applied)
	if oldStart >= 0 && value == applied {
		// Менялись только соседние параметры. Возвращаем и порядок, и кавычки.
		return existing[:start] + entry.Original[oldStart:oldEnd] + existing[end:]
	}
	// Список библиотек тоже изменился. Возвращаем только вытесненные правила winhttp.
	var replaced []string
	for _, part := range strings.Split(original, ";") {
		if isWinHTTPOverride(part) {
			replaced = append(replaced, part)
		}
	}
	parts := strings.Split(value, ";")
	for i, part := range parts {
		if !strings.EqualFold(strings.TrimSpace(part), wineOverrideEntry) {
			continue
		}
		if len(replaced) > 0 {
			parts[i] = strings.Join(replaced, ";")
		} else {
			parts = append(parts[:i], parts[i+1:]...)
		}
		kept := strings.Join(parts, ";")
		if kept != "" {
			return existing[:start] + quote + kept + quote + existing[end:]
		}
		before := strings.TrimSpace(existing[:start-len(wineOverridePrefix)])
		after := strings.TrimSpace(existing[end:])
		rest := strings.TrimSpace(before + " " + after)
		if rest == "%command%" {
			return ""
		}
		return rest
	}
	return existing
}

var errSteamAppMissing = errors.New("В настройках Steam нет Silver Pines. Запустите игру через Steam и закройте её.")

// Установка и откат должны выбирать один и тот же ключ, а не одноимённый ключ вложенного раздела.
type launchOptionsLocation struct {
	closeApp, keyStart, valueStart, valueEnd int
	value                                    string
}

func findLaunchOptions(content, targetAppID string) (launchOptionsLocation, error) {
	var lex scanner.Scanner
	lex.Init(strings.NewReader(content))
	lex.Mode = scanner.ScanStrings | scanner.ScanComments | scanner.SkipComments
	lex.Error = func(*scanner.Scanner, string) {}
	var stack []string
	var loc launchOptionsLocation
	targetDepth := 0
	invalid := errors.New("Не удалось разобрать раздел игры в настройках Steam.")
	for token := lex.Scan(); token != scanner.EOF; token = lex.Scan() {
		if token == '}' {
			if len(stack) == 0 {
				return loc, invalid
			}
			if len(stack) == targetDepth {
				loc.closeApp = lex.Position.Offset
				return loc, nil
			}
			stack = stack[:len(stack)-1]
			continue
		}
		if token != scanner.String {
			return loc, invalid
		}
		keyStart := lex.Position.Offset
		key, err := strconv.Unquote(lex.TokenText())
		if err != nil {
			return loc, invalid
		}
		switch lex.Scan() {
		case '{':
			stack = append(stack, key)
			if targetDepth == 0 && len(stack) >= 2 && key == targetAppID && strings.EqualFold(stack[len(stack)-2], "apps") {
				targetDepth = len(stack)
			}
		case scanner.String:
			if targetDepth == 0 || len(stack) != targetDepth || !strings.EqualFold(key, "LaunchOptions") {
				continue
			}
			if loc.valueEnd != 0 {
				return loc, invalid
			}
			loc.keyStart = keyStart
			loc.valueStart = lex.Position.Offset
			loc.valueEnd = loc.valueStart + len(lex.TokenText())
			loc.value, err = strconv.Unquote(lex.TokenText())
			if err != nil {
				return loc, invalid
			}
		default:
			return loc, invalid
		}
	}
	if len(stack) != 0 || lex.ErrorCount > 0 {
		return loc, invalid
	}
	return loc, errSteamAppMissing
}

func inspectAndApplyLaunchOptions(content, targetAppID string) (string, steamLaunchEntry, bool, error) {
	loc, err := findLaunchOptions(content, targetAppID)
	if err != nil {
		return content, steamLaunchEntry{}, false, err
	}
	next := mergeLaunchOptions(loc.value)
	if next == loc.value {
		return content, steamLaunchEntry{}, false, nil
	}
	entry := steamLaunchEntry{HadKey: loc.valueEnd != 0, Original: loc.value, Applied: next}
	if entry.HadKey {
		return content[:loc.valueStart] + strconv.Quote(next) + content[loc.valueEnd:], entry, true, nil
	}

	lineStart := strings.LastIndexByte(content[:loc.closeApp], '\n') + 1
	indent := content[lineStart:loc.closeApp]
	key := "\"LaunchOptions\"\t\t" + strconv.Quote(next)
	if strings.TrimSpace(indent) != "" {
		return content[:loc.closeApp] + key + " " + content[loc.closeApp:], entry, true, nil
	}
	newline := "\n"
	if strings.HasSuffix(content[:lineStart], "\r\n") {
		newline = "\r\n"
	}
	inserted := indent + "\t" + key + newline
	return content[:lineStart] + inserted + content[lineStart:], entry, true, nil
}

func restoreLocalConfigLaunchOptions(content, targetAppID string, entry steamLaunchEntry) (string, bool, error) {
	loc, err := findLaunchOptions(content, targetAppID)
	if errors.Is(err, errSteamAppMissing) {
		return content, false, nil
	}
	if err != nil || loc.valueEnd == 0 {
		return content, false, err
	}
	next := entry.Original
	if loc.value != entry.Applied {
		// Пользователь менял параметры запуска: сохраняем его правки.
		next = restoreWineOverride(loc.value, entry)
		if next == loc.value {
			return content, false, nil
		}
	}
	if entry.HadKey || next != "" {
		return content[:loc.valueStart] + strconv.Quote(next) + content[loc.valueEnd:], true, nil
	}

	start, end := loc.keyStart, loc.valueEnd
	lineStart := strings.LastIndexByte(content[:start], '\n') + 1
	suffix := content[end:]
	if strings.TrimSpace(content[lineStart:start]) == "" && (strings.HasPrefix(suffix, "\n") || strings.HasPrefix(suffix, "\r\n")) {
		start = lineStart
		end += strings.IndexByte(suffix, '\n') + 1
	} else if strings.HasPrefix(suffix, " ") {
		end++
	}
	return content[:start] + content[end:], true, nil
}

func atomicWriteRegularFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(path)+".dubbvoice-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Chmod(mode); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	ok = true
	return syncDir(dir)
}

func loadSteamLaunchState(path string) (steamLaunchState, bool, error) {
	_, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return steamLaunchState{}, false, nil
		}
		return steamLaunchState{}, false, err
	}
	raw, err := smallFile(path)
	if err != nil {
		return steamLaunchState{}, false, err
	}
	var st steamLaunchState
	if err := json.Unmarshal(raw, &st); err != nil {
		return steamLaunchState{}, false, fmt.Errorf("Повреждён файл состояния параметров Steam: %w", err)
	}
	if st.AppID != appID {
		return steamLaunchState{}, false, fmt.Errorf("Неверный идентификатор игры в %s", steamLaunchStateFile)
	}
	// Установщик создаёт отчёт только перед изменением хотя бы одного профиля.
	if len(st.Entries) == 0 {
		return steamLaunchState{}, false, fmt.Errorf("В %s нет записей для восстановления параметров Steam", steamLaunchStateFile)
	}
	return st, true, nil
}

// У дополнительной библиотеки нет своего userdata. Меняем только профили
// клиента, в котором зарегистрирована именно эта библиотека.
func steamLaunchConfigs(root string) ([]string, error) {
	library := filepath.Dir(filepath.Dir(filepath.Dir(root)))
	clients := []string{library}
	if home, err := os.UserHomeDir(); err == nil {
		apps, err := os.Stat(filepath.Join(library, "steamapps"))
		if err != nil {
			return nil, err
		}
		for _, client := range steamClientRoots(home) {
			for _, lib := range steamLibraries(client) {
				info, err := os.Stat(filepath.Join(lib, "steamapps"))
				if err == nil && os.SameFile(info, apps) {
					clients = append(clients, client)
					break
				}
			}
		}
	}

	var matches []string
	seen := map[string]bool{}
	for _, client := range clients {
		dir, err := filepath.EvalSymlinks(filepath.Join(client, "userdata"))
		if os.IsNotExist(err) || seen[dir] {
			continue
		}
		if err != nil {
			return nil, err
		}
		seen[dir] = true
		users, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, user := range users {
			if !user.IsDir() {
				continue
			}
			rel := filepath.Join(user.Name(), "config", "localconfig.vdf")
			if _, err := regular(dir, rel); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return nil, err
			}
			matches = append(matches, filepath.Join(dir, rel))
		}
	}
	if len(matches) == 0 {
		return nil, errors.New("Не найдены настройки Steam для библиотеки Silver Pines. Проверьте подключение библиотеки и вход в Steam.")
	}
	sort.Strings(matches)
	return matches, nil
}

// applySteamLaunchOptions updates Steam userdata/*/config/localconfig.vdf for WINEDLLOVERRIDES on Steam Deck,
// persisting original values and installer ownership inside backupDir before modifying any VDF file.
func applySteamLaunchOptions(root, backupDir string) (int, error) {
	return applySteamLaunchOptionsWithWriter(root, backupDir, atomicWriteRegularFile)
}

type steamWriter func(string, []byte, os.FileMode) error

func applySteamLaunchOptionsWithWriter(root, backupDir string, write steamWriter) (int, error) {
	matches, err := steamLaunchConfigs(root)
	if err != nil {
		return 0, err
	}

	statePath := filepath.Join(backupDir, steamLaunchStateFile)
	existingState, hadState, err := loadSteamLaunchState(statePath)
	if err != nil {
		return 0, err
	}
	byPath := map[string]steamLaunchEntry{}
	if hadState {
		for _, e := range existingState.Entries {
			byPath[e.ConfigPath] = e
		}
	}

	var planned []plannedWrite
	foundApp := false
	for _, cfgPath := range matches {
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			return 0, err
		}
		updated, entry, changed, err := inspectAndApplyLaunchOptions(string(data), appID)
		if errors.Is(err, errSteamAppMissing) {
			continue
		}
		foundApp = true
		if err != nil {
			return 0, err
		}
		if !changed {
			continue
		}
		entry.ConfigPath = cfgPath
		planned = append(planned, plannedWrite{
			path:     cfgPath,
			original: data,
			updated:  []byte(updated),
			entry:    entry,
		})
	}
	if !foundApp {
		return 0, errSteamAppMissing
	}
	if len(planned) == 0 {
		return 0, nil
	}

	for _, p := range planned {
		// Сохраняем старую точку отката только при обновлении нашей же записи.
		// Иначе Original и HadKey уже отражают последние правки пользователя.
		if prev, ok := byPath[p.path]; ok && p.entry.HadKey && p.entry.Original == prev.Applied {
			p.entry.Original = prev.Original
			p.entry.HadKey = prev.HadKey
		}
		byPath[p.path] = p.entry
	}
	keys := make([]string, 0, len(byPath))
	for k := range byPath {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	nextState := steamLaunchState{
		AppID:   appID,
		Entries: make([]steamLaunchEntry, 0, len(keys)),
	}
	for _, k := range keys {
		nextState.Entries = append(nextState.Entries, byPath[k])
	}
	stateBytes, err := json.MarshalIndent(nextState, "", "  ")
	if err != nil {
		return 0, err
	}
	stateBytes = append(stateBytes, '\n')

	var prevStateBytes []byte
	if hadState {
		prevStateBytes, err = os.ReadFile(statePath)
		if err != nil {
			return 0, err
		}
	}

	// Persist ownership and originals in backupDir BEFORE editing localconfig.vdf.
	if err := write(statePath, stateBytes, 0600); err != nil {
		return 0, err
	}

	for i, p := range planned {
		if err := write(p.path, p.updated, 0600); err != nil {
			// syncDir может вернуть ошибку уже после rename. Проверяем и текущий файл.
			var rollbackErr error
			for j := i; j >= 0; j-- {
				rollbackErr = errors.Join(rollbackErr, planned[j].undo(write))
			}
			if rollbackErr != nil {
				// Список изменений нужен для повторного восстановления.
				return 0, errors.Join(err, keepStage, rollbackErr)
			}
			if hadState {
				rollbackErr = write(statePath, prevStateBytes, 0600)
			} else if rollbackErr = os.Remove(statePath); rollbackErr == nil {
				rollbackErr = syncDir(backupDir)
			}
			if rollbackErr != nil {
				return 0, errors.Join(err, keepStage, rollbackErr)
			}
			return 0, err
		}
	}
	return len(planned), nil
}

type plannedWrite struct {
	path     string
	original []byte
	updated  []byte
	entry    steamLaunchEntry
}

func (p plannedWrite) undo(write steamWriter) error {
	current, err := os.ReadFile(p.path)
	if err != nil || bytes.Equal(current, p.original) {
		return err
	}
	if !bytes.Equal(current, p.updated) {
		return fmt.Errorf("Параметры Steam изменились во время установки: %s", p.path)
	}
	if err := write(p.path, p.original, 0600); err != nil {
		return err
	}
	restored, err := os.ReadFile(p.path)
	if err != nil {
		return err
	}
	if !bytes.Equal(restored, p.original) {
		return fmt.Errorf("Не удалось подтвердить восстановление параметров Steam: %s", p.path)
	}
	return nil
}

// restoreSteamLaunchOptions reverts only LaunchOptions changes recorded in backupDir/steam_launch_options.json.
func restoreSteamLaunchOptions(backupDir string) (int, error) {
	statePath := filepath.Join(backupDir, steamLaunchStateFile)
	st, exists, err := loadSteamLaunchState(statePath)
	if err != nil {
		return 0, err
	}
	if !exists {
		return 0, nil
	}

	restored := 0
	for _, entry := range st.Entries {
		data, err := os.ReadFile(entry.ConfigPath)
		if err != nil {
			return restored, err
		}
		updated, changed, err := restoreLocalConfigLaunchOptions(string(data), appID, entry)
		if err != nil {
			return restored, err
		}
		if !changed {
			continue
		}
		if err := atomicWriteRegularFile(entry.ConfigPath, []byte(updated), 0600); err != nil {
			return restored, err
		}
		restored++
	}
	return restored, nil
}
