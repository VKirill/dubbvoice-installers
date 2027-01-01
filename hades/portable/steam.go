package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"text/scanner"
)

const (
	hadesAppID = "1145360"
	voiceRel   = "Content/Audio/FMOD/Build/Desktop/VO.fsb"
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

func hasVoiceFile(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(voiceRel)))
	return err == nil && !st.IsDir()
}

// resolveContentRoot resolves any user selection (game dir, Hades.app, or Resources dir)
// to the directory that directly contains Content/Audio/FMOD/Build/Desktop/VO.fsb.
func resolveContentRoot(selected string) (string, bool) {
	selected = filepath.Clean(selected)
	if hasVoiceFile(selected) {
		return selected, true
	}
	for _, sub := range []string{
		filepath.Join("Contents", "Resources"),
		filepath.Join("Hades.app", "Contents", "Resources"),
	} {
		cand := filepath.Join(selected, sub)
		if hasVoiceFile(cand) {
			return cand, true
		}
	}
	if entries, err := os.ReadDir(selected); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(strings.ToLower(e.Name()), ".app") {
				cand := filepath.Join(selected, e.Name(), "Contents", "Resources")
				if hasVoiceFile(cand) {
					return cand, true
				}
			}
		}
	}
	return "", false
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
	var roots []string
	if runtime.GOOS == "darwin" {
		roots = []string{filepath.Join(home, "Library/Application Support/Steam")}
	} else {
		flat := filepath.Join(home, ".var/app/com.valvesoftware.Steam")
		roots = []string{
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
	}
	for _, r := range roots {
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
	if runtime.GOOS == "darwin" {
		if vols, err := os.ReadDir("/Volumes"); err == nil {
			for _, v := range vols {
				base := filepath.Join("/Volumes", v.Name())
				add(base)
				add(filepath.Join(base, "SteamLibrary"))
				add(filepath.Join(base, "Steam"))
			}
		}
	} else {
		for _, pattern := range []string{"/run/media/mmcblk0p1", "/run/media/deck/*", "/run/media/*"} {
			matches, _ := filepath.Glob(pattern)
			for _, m := range matches {
				add(m)
				add(filepath.Join(m, "SteamLibrary"))
			}
		}
	}
	sort.Strings(out)
	return out
}

func detectGameDirs() []string {
	seen := map[string]bool{}
	var found []string
	add := func(p string) {
		c := filepath.Clean(p)
		if _, ok := resolveContentRoot(c); ok && !seen[c] {
			seen[c] = true
			found = append(found, c)
		}
	}
	acfName := fmt.Sprintf("appmanifest_%s.acf", hadesAppID)
	for _, lib := range discoverLibraries() {
		steamapps := filepath.Join(lib, "steamapps")
		if sec, err := readVDF(filepath.Join(steamapps, acfName), "appstate"); err == nil {
			if inst := sec.value("installdir"); inst != "" {
				add(filepath.Join(steamapps, "common", inst))
			}
		}
		add(filepath.Join(steamapps, "common", "Hades"))
	}
	return found
}

var buildIdRe = regexp.MustCompile(`"buildid"\s+"(\d+)"`)

func detectSteamBuildId(contentRoot string) string {
	dir := filepath.Clean(contentRoot)
	for i := 0; i < 6; i++ {
		acf := filepath.Join(dir, fmt.Sprintf("appmanifest_%s.acf", hadesAppID))
		if data, err := os.ReadFile(acf); err == nil {
			if m := buildIdRe.FindSubmatch(data); len(m) == 2 {
				return string(m[1])
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "unknown"
}

func checkGameNotRunning() error {
	selfPID := os.Getpid()
	parentPID := os.Getppid()
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("/bin/ps", "-axo", "pid=,args=").Output()
		if err != nil {
			return nil
		}
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			fields := strings.SplitN(line, " ", 2)
			if len(fields) < 2 {
				continue
			}
			pid, err := strconv.Atoi(strings.TrimSpace(fields[0]))
			if err != nil || pid == selfPID || pid == parentPID {
				continue
			}
			args := strings.TrimSpace(fields[1])
			if strings.Contains(args, "DUBBVOICE") || strings.Contains(args, "dub-core") {
				continue
			}
			if strings.Contains(args, "Game.macOS.app/Contents/MacOS/") ||
				strings.Contains(args, "Hades.app/Contents/MacOS/") ||
				strings.HasSuffix(strings.Fields(args)[0], "/Game.macOS") {
				return fmt.Errorf("Hades запущена. Закройте игру перед установкой или откатом.")
			}
		}
		return nil
	}
	// Linux / Steam Deck
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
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
		for _, part := range bytes.Split(data, []byte{0}) {
			s := strings.ReplaceAll(string(part), "\\", "/")
			base := strings.ToLower(filepath.Base(s))
			if base == "hades.exe" {
				return fmt.Errorf("Hades запущена. Закройте игру перед установкой или откатом.")
			}
		}
	}
	return nil
}
