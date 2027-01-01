package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/scanner"
)

type section map[string]any

func (s section) value(key string) string {
	v, _ := s[key].(string)
	return v
}

func readVDF(path, key string) (section, error) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 4<<20 {
		return nil, fmt.Errorf("не удалось прочитать VDF: %s", path)
	}
	var lex scanner.Scanner
	lex.Init(bytes.NewReader(data))
	lex.Mode = scanner.ScanStrings | scanner.ScanComments | scanner.SkipComments
	lex.Error = func(*scanner.Scanner, string) {}
	root := section{}
	stack := []section{root}
	for token := lex.Scan(); token != scanner.EOF; token = lex.Scan() {
		if token == '}' && len(stack) > 1 {
			stack = stack[:len(stack)-1]
			continue
		}
		if token != scanner.String {
			return nil, fmt.Errorf("ошибка формата VDF: %s", path)
		}
		name, err := strconv.Unquote(lex.TokenText())
		if err != nil {
			return nil, err
		}
		name = strings.ToLower(name)
		parent := stack[len(stack)-1]
		switch lex.Scan() {
		case '{':
			if len(stack) > 32 {
				return nil, fmt.Errorf("слишком глубокий VDF: %s", path)
			}
			child := section{}
			parent[name] = child
			stack = append(stack, child)
		case scanner.String:
			val, err := strconv.Unquote(lex.TokenText())
			if err != nil {
				return nil, err
			}
			parent[name] = val
		default:
			return nil, fmt.Errorf("ошибка структуры VDF: %s", path)
		}
	}
	s, ok := root[key].(section)
	if !ok {
		return nil, fmt.Errorf("секция %s не найдена в %s", key, path)
	}
	return s, nil
}

func steamClientRoots(home string) []string {
	flat := filepath.Join(home, ".var/app/com.valvesoftware.Steam")
	roots := []string{
		filepath.Join(home, ".local/share/Steam"),
		filepath.Join(home, ".steam/steam"),
		filepath.Join(home, ".steam/root"),
		filepath.Join(home, "Steam"),
		filepath.Join(flat, ".local/share/Steam"),
		filepath.Join(flat, "data/Steam"),
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(xdg) {
		roots = append(roots, filepath.Join(xdg, "Steam"))
	}
	return roots
}

func discoverLibraries() []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if !seen[clean] {
			if st, err := os.Stat(filepath.Join(clean, "steamapps")); err == nil && st.IsDir() {
				seen[clean] = true
				out = append(out, clean)
			}
		}
	}
	home, _ := os.UserHomeDir()
	for _, r := range steamClientRoots(home) {
		add(r)
		for _, sub := range []string{"steamapps/libraryfolders.vdf", "config/libraryfolders.vdf"} {
			if sec, err := readVDF(filepath.Join(r, sub), "libraryfolders"); err == nil {
				for _, v := range sec {
					if m, ok := v.(section); ok {
						add(m.value("path"))
					} else if s, ok := v.(string); ok {
						add(s)
					}
				}
			}
		}
	}
	// Steam Deck microSD mounts (/run/media/mmcblk0p1, /run/media/deck/*)
	for _, pattern := range []string{"/run/media/mmcblk0p1", "/run/media/deck/*", "/run/media/*"} {
		matches, _ := filepath.Glob(pattern)
		for _, m := range matches {
			add(m)
			add(filepath.Join(m, "SteamLibrary"))
		}
	}
	sort.Strings(out)
	return out
}

func isValidDeponiaDir(dir string) bool {
	if st, err := os.Stat(filepath.Join(dir, "data.vis")); err != nil || st.IsDir() {
		return false
	}
	return true
}

func detectGameDirs(appID string, folderNames []string) []string {
	seen := map[string]bool{}
	var found []string
	add := func(p string) {
		c := filepath.Clean(p)
		if !seen[c] && isValidDeponiaDir(c) {
			seen[c] = true
			found = append(found, c)
		}
	}
	acfName := fmt.Sprintf("appmanifest_%s.acf", appID)
	for _, lib := range discoverLibraries() {
		steamapps := filepath.Join(lib, "steamapps")
		if sec, err := readVDF(filepath.Join(steamapps, acfName), "appstate"); err == nil {
			if inst := sec.value("installdir"); inst != "" {
				add(filepath.Join(steamapps, "common", inst))
			}
		}
		for _, fn := range folderNames {
			add(filepath.Join(steamapps, "common", fn))
		}
	}
	return found
}

var buildIdRe = regexp.MustCompile(`"buildid"\s+"(\d+)"`)

func detectSteamBuildId(gameDir, appID string) string {
	steamapps := filepath.Dir(filepath.Dir(filepath.Clean(gameDir)))
	acf := filepath.Join(steamapps, fmt.Sprintf("appmanifest_%s.acf", appID))
	if data, err := os.ReadFile(acf); err == nil {
		if m := buildIdRe.FindSubmatch(data); len(m) == 2 {
			return string(m[1])
		}
	}
	return "unknown"
}

func matchesRunningGame(cmdline []byte, exeHints []string) (string, bool) {
	if len(cmdline) == 0 {
		return "", false
	}
	parts := bytes.Split(cmdline, []byte{0})
	var argv []string
	for _, p := range parts {
		if len(p) > 0 {
			argv = append(argv, string(p))
		}
	}
	if len(argv) == 0 {
		return "", false
	}
	baseOf := func(s string) string {
		s = strings.ReplaceAll(s, "\\", "/")
		return strings.ToLower(filepath.Base(s))
	}
	exe0 := baseOf(argv[0])
	// Never match our own installer binaries or common shells/python runners on non-.exe hints
	isWineOrProton := strings.Contains(exe0, "wine") || strings.Contains(exe0, "proton") || strings.Contains(exe0, "reaper")
	for _, h := range exeHints {
		if h == "" {
			continue
		}
		hl := strings.ToLower(h)
		if exe0 == hl {
			return h, true
		}
		// Under Proton/Wine, the Windows .exe appears as a later argv element
		if isWineOrProton && strings.HasSuffix(hl, ".exe") {
			for _, a := range argv[1:] {
				if baseOf(a) == hl {
					return h, true
				}
			}
		}
	}
	return "", false
}

func checkGameNotRunning(exeHints []string) error {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	selfPID := os.Getpid()
	parentPID := os.Getppid()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == selfPID || pid == parentPID {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || len(data) == 0 {
			continue
		}
		if hit, ok := matchesRunningGame(data, exeHints); ok {
			return fmt.Errorf("Игра запущена (%s). Закройте игру перед установкой или откатом.", hit)
		}
	}
	return nil
}
