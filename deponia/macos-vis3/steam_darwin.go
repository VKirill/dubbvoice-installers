package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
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
	roots := []string{
		filepath.Join(home, "Library/Application Support/Steam"),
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
	if vols, err := os.ReadDir("/Volumes"); err == nil {
		for _, v := range vols {
			base := filepath.Join("/Volumes", v.Name())
			add(base)
			add(filepath.Join(base, "SteamLibrary"))
			add(filepath.Join(base, "Steam"))
		}
	}
	sort.Strings(out)
	return out
}

func hasDataVis(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "data.vis"))
	return err == nil && !st.IsDir()
}

// resolveContentRoot accepts:
//  1. .../Contents/Resources (contains data.vis directly)
//  2. .../Game.app (contains Contents/Resources/data.vis)
//  3. .../steamapps/common/Game (contains *.app/Contents/Resources/data.vis or data.vis)
func resolveContentRoot(selected string) (string, bool) {
	selected = filepath.Clean(selected)
	if hasDataVis(selected) {
		return selected, true
	}
	res := filepath.Join(selected, "Contents", "Resources")
	if hasDataVis(res) {
		return res, true
	}
	entries, err := os.ReadDir(selected)
	if err == nil {
		for _, e := range entries {
			if strings.HasSuffix(strings.ToLower(e.Name()), ".app") {
				cand := filepath.Join(selected, e.Name(), "Contents", "Resources")
				if hasDataVis(cand) {
					return cand, true
				}
			}
		}
	}
	return "", false
}

func detectGameDirs(appID string, folderNames []string) []string {
	seen := map[string]bool{}
	var found []string
	add := func(p string) {
		c := filepath.Clean(p)
		if _, ok := resolveContentRoot(c); ok && !seen[c] {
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

func detectSteamBuildId(contentRoot, appID string) string {
	dir := filepath.Clean(contentRoot)
	for i := 0; i < 6; i++ {
		acf := filepath.Join(dir, fmt.Sprintf("appmanifest_%s.acf", appID))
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

func checkGameNotRunning(contentRoot string, exeHints []string) error {
	out, err := exec.Command("/bin/ps", "-axo", "pid=,args=").Output()
	if err != nil {
		return nil
	}
	selfPID := os.Getpid()
	parentPID := os.Getppid()
	appBundle := ""
	if idx := strings.Index(strings.ToLower(contentRoot), ".app/"); idx > 0 {
		appBundle = contentRoot[:idx+4]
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
		if appBundle != "" && strings.Contains(args, appBundle+"/Contents/MacOS/") {
			return fmt.Errorf("Игра запущена (%s). Закройте игру перед установкой или откатом.", filepath.Base(appBundle))
		}
		base := strings.ToLower(filepath.Base(strings.Fields(args)[0]))
		for _, h := range exeHints {
			hl := strings.ToLower(strings.TrimSuffix(h, ".exe"))
			if hl != "" && base == hl {
				return fmt.Errorf("Игра запущена (%s). Закройте игру перед установкой или откатом.", h)
			}
		}
	}
	return nil
}
