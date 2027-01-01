package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func game(t *testing.T, library, name string) string {
	t.Helper()
	apps := filepath.Join(library, "steamapps")
	root := filepath.Join(apps, "common", name)
	put(t, filepath.Join(apps, acf), `"AppState" {
		"appid" "2333000" "buildid" "27470357" "StateFlags" "4"
		"installdir" "`+name+`" "UserConfig" { "language" "russian" }
	}`)
	put(t, filepath.Join(root, "Carpenter.exe"), "")
	return root
}

func TestSteamLibraries(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "deck")
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local/share"))
	steam := filepath.Join(home, ".local/share/Steam")
	external := filepath.Join(base, "папка с пробелами", "моя библиотека")
	legacy := filepath.Join(base, "legacy")
	sd := filepath.Join(base, "run/media/deck")
	flat := filepath.Join(home, ".var/app/com.valvesoftware.Steam/.local/share/Steam")
	want := []string{game(t, steam, "Silver Pines"), game(t, external, "Carpenter"),
		game(t, flat, "Flatpak"), game(t, filepath.Join(sd, "SD Card", "SteamLibrary"), "Silver Pines"),
		game(t, legacy, "Legacy")}
	put(t, filepath.Join(steam, "steamapps/libraryfolders.vdf"),
		`"libraryfolders" { "0" { "path" "`+steam+`" }
		"1" { "path" "`+external+`" "apps" {"2333000" "123"} } }`)
	put(t, filepath.Join(flat, "config/libraryfolders.vdf"), `"LibraryFolders" { "1" "`+legacy+`" }`)
	sort.Strings(want)
	if got := findGames(home, []string{sd}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRejectInvalidSteam(t *testing.T) {
	base := t.TempDir()
	root := game(t, base, "Silver Pines")
	path := filepath.Join(base, "steamapps", acf)
	if err := steamState(root); err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{
		`"appid" "1" "buildid" "27470357"`,
		`"appid" "2333000" "buildid" "27470357" "stateflags" "1026"`,
		`"appid" "2333000" "buildid" "123" "buildid" "27470357"`,
		`"appid" "2333000" "buildid" "27470357" "installdir" "../other"`,
	} {
		put(t, path, `"AppState" { "installdir" "Silver Pines" `+fields+" }")
		if steamState(root) == nil {
			t.Fatalf("accepted %q", fields)
		}
	}
	// Different Steam buildid must NOT block when StateFlags is 4 and files match.
	put(t, path, `"AppState" { "installdir" "Silver Pines" "appid" "2333000" "buildid" "99999999" "stateflags" "4" }`)
	if err := steamState(root); err != nil {
		t.Fatalf("rejected different buildid: %v", err)
	}
}

func TestPendingSteamUpdate(t *testing.T) {
	base := t.TempDir()
	root := game(t, base, "Silver Pines")
	put(t, filepath.Join(base, "steamapps", acf), `"AppState" {
		"appid" "`+appID+`" "installdir" "Silver Pines" "StateFlags" "6"
		"buildid" "26489514" "TargetBuildID" "`+buildID+`"
	}`)
	if err := steamState(root); err == nil || !strings.Contains(err.Error(), "Загрузки") {
		t.Fatalf("expected a Steam update prompt, got %v", err)
	}
}

func TestGameRunning(t *testing.T) {
	if !isGame("wine64", "proton\x00waitforexitandrun\x00Z:\\Steam\\Carpenter.exe\x00") ||
		!isGame("CARPENTER.EXE", "") || isGame("silver-pines-ru", "--verify\x00/Steam/Carpenter\x00") {
		t.Fatal("wrong process classification")
	}
}

func TestInvalidDelta(t *testing.T) {
	files, err := manifest()
	if err != nil {
		t.Fatal(err)
	}
	delta, err := files[2].patch()
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{nil, delta[:6], delta[:len(delta)-1]} {
		var out bytes.Buffer
		if decode(bytes.NewReader(nil), data, &out, files[2].PatchedBytes) == nil || out.Len() > 0 {
			t.Fatal("accepted truncated delta")
		}
	}
}

func TestInsufficientSpace(t *testing.T) {
	if checkSpace(t.TempDir(), []change{{PatchedBytes: 1 << 60}}, nil, false, true) == nil {
		t.Fatal("no space check")
	}
}

func TestErrorDuringCommitRestoresFirstFile(t *testing.T) {
	root := game(t, t.TempDir(), "Silver Pines")
	stage := t.TempDir()
	var files []change
	for _, name := range []string{"first", "second"} {
		f := change{Path: name, Original: digest([]byte("original")), Patched: digest([]byte("dub")), OriginalBytes: 8, PatchedBytes: 3}
		put(t, filepath.Join(root, name), "original")
		files = append(files, f)
	}
	put(t, filepath.Join(stage, "first"), "dub") // second exchange will fail
	err := commit(root, stage, files, files, false, func(int, string) {})
	if err == nil || !strings.Contains(err.Error(), "second") {
		t.Fatalf("expected failure on second exchange, got %v", err)
	}
	for _, f := range files {
		if err := f.expect(root, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := files[0].expect(stage, true); err != nil {
		t.Fatal(err)
	}
}

func TestMergeAndStripWineDllOverrides(t *testing.T) {
	if got := mergeLaunchOptions(""); got != `WINEDLLOVERRIDES="winhttp=n,b" %command%` {
		t.Fatalf("empty merge got %q", got)
	}
	if got := mergeLaunchOptions(`WINEDLLOVERRIDES="winhttp=n,b" %command%`); got != `WINEDLLOVERRIDES="winhttp=n,b" %command%` {
		t.Fatalf("idempotent merge got %q", got)
	}
	if got := mergeLaunchOptions(`WINEDLLOVERRIDES="d3d11=n,b" %command%`); got != `WINEDLLOVERRIDES="winhttp=n,b;d3d11=n,b" %command%` {
		t.Fatalf("existing override merge got %q", got)
	}
	if got := restoreWineOverride(`WINEDLLOVERRIDES="winhttp=n,b" %command%`, steamLaunchEntry{}); got != "" {
		t.Fatalf("strip standalone got %q", got)
	}
	if got := restoreWineOverride(`WINEDLLOVERRIDES="winhttp=n,b;d3d11=n,b" %command%`, steamLaunchEntry{}); got != `WINEDLLOVERRIDES="d3d11=n,b" %command%` {
		t.Fatalf("strip merged got %q", got)
	}
}

const launchConfig = `"apps"
{
	"2333000"
	{
		"LastPlayed"		"1"
	}
}
`

func TestWineOverrideForms(t *testing.T) {
	if got := mergeLaunchOptions("WINEDLLOVERRIDES=winhttp=b,n -novid"); got != wineDllOverrideToken+" %command% -novid" {
		t.Errorf("conflicting override: %q", got)
	}
	for _, value := range []string{"d3d11=n,b", "'d3d11=n,b'", `"d3d11=n,b"`} {
		before := "PROTON_LOG=1 WINEDLLOVERRIDES=" + value + " %command% -novid"
		got := mergeLaunchOptions(before)
		want := `PROTON_LOG=1 WINEDLLOVERRIDES="winhttp=n,b;d3d11=n,b" %command% -novid`
		if strings.HasPrefix(value, "'") {
			want = strings.ReplaceAll(want, `"`, "'")
		}
		if got != want || mergeLaunchOptions(got) != got {
			t.Errorf("merge %q: got %q, want %q", before, got, want)
		}
	}
}

func TestRestoreReplacedWineOverrideAfterUserEdits(t *testing.T) {
	config := func(value string) string {
		return strings.Replace(launchConfig, `"LastPlayed"`, `"LaunchOptions" `+strconv.Quote(value)+` "LastPlayed"`, 1)
	}
	original := `WINEDLLOVERRIDES="d3d11=n,b;winhttp=b,n" %command%`
	_, entry, changed, err := inspectAndApplyLaunchOptions(config(original), appID)
	if err != nil || !changed {
		t.Fatalf("install: changed=%v err=%v", changed, err)
	}
	for _, tc := range []struct{ current, want string }{
		{entry.Applied + " -novid", original + " -novid"},
		{`WINEDLLOVERRIDES="winhttp=n,b;dxgi=b" %command%`, `WINEDLLOVERRIDES="winhttp=b,n;dxgi=b" %command%`},
		{`WINEDLLOVERRIDES="winhttp=b" %command%`, `WINEDLLOVERRIDES="winhttp=b" %command%`},
		{"%command% -windowed", "%command% -windowed"},
	} {
		got, changed, err := restoreLocalConfigLaunchOptions(config(tc.current), appID, entry)
		if err != nil || changed != (tc.current != tc.want) || got != config(tc.want) {
			t.Errorf("restore %q: got %q changed=%v err=%v, want %q", tc.current, got, changed, err, config(tc.want))
		}
	}
}

func TestReinstallRestoresLatestUserOptions(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("XDG_DATA_HOME", base)
	root := game(t, base, "Silver Pines")
	saved := filepath.Join(root, backup)
	if err := os.Mkdir(saved, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(base, "userdata/1/config/localconfig.vdf")
	options := func(value string) string {
		return strings.Replace(launchConfig, `"LastPlayed"`, `"LaunchOptions" `+strconv.Quote(value)+` "LastPlayed"`, 1)
	}
	for _, pair := range [][2]string{
		{launchConfig, options("-windowed")},
		{options("-old"), options("WINEDLLOVERRIDES=d3d11=n,b %command% -new")},
		{options("-old"), launchConfig},
	} {
		for _, content := range pair {
			put(t, cfg, content)
			for _, want := range []int{1, 0} {
				if n, err := applySteamLaunchOptions(root, saved); err != nil || n != want {
					t.Fatalf("install: n=%d want=%d err=%v", n, want, err)
				}
			}
		}
		if n, err := restoreSteamLaunchOptions(saved); err != nil || n != 1 {
			t.Fatalf("restore: n=%d err=%v", n, err)
		}
		if data, err := os.ReadFile(cfg); err != nil || string(data) != pair[1] {
			t.Fatalf("restore: got %q want %q err=%v", data, pair[1], err)
		}
	}
}

func TestNestedSteamLaunchOptions(t *testing.T) {
	const nested = `		"UserConfig" {
			"Other"
			{
				"LaunchOptions"		"-nested"
			}
		}
`
	const key = "\t\t\"LaunchOptions\"\t\t"
	const closeApp = "\t}\n}\n"
	for _, tc := range []struct{ original, applied string }{
		{"", wineDllOverrideToken + " %command%"},
		{"-novid", wineDllOverrideToken + " %command% -novid"},
		{wineDllOverrideToken, wineDllOverrideToken + " %command%"},
		{"WINEDLLOVERRIDES=winhttp=n,b -novid", "WINEDLLOVERRIDES=winhttp=n,b %command% -novid"},
		{"PROTON_LOG=1 WINEDLLOVERRIDES='dxgi=b;winhttp=n,b' -windowed",
			"PROTON_LOG=1 WINEDLLOVERRIDES='dxgi=b;winhttp=n,b' %command% -windowed"},
	} {
		original, applied := tc.original, tc.applied
		t.Run("original="+original, func(t *testing.T) {
			prefix := strings.TrimSuffix(launchConfig, closeApp) + nested
			before := prefix
			if original != "" {
				before += key + strconv.Quote(original) + "\n"
			}
			before += closeApp
			want := prefix + key + strconv.Quote(applied) + "\n" + closeApp
			got, entry, changed, err := inspectAndApplyLaunchOptions(before, appID)
			if err != nil || !changed || got != want || entry.Original != original || entry.HadKey != (original != "") {
				t.Errorf("install: changed=%v err=%v entry=%+v config=%s", changed, err, entry, got)
			}
			if again, _, changed, err := inspectAndApplyLaunchOptions(want, appID); err != nil || changed || again != want {
				t.Errorf("repeat install: changed=%v err=%v config=%s", changed, err, again)
			}
			restored, changed, err := restoreLocalConfigLaunchOptions(got, appID, entry)
			if err != nil || !changed || restored != before {
				t.Errorf("restore: changed=%v err=%v config=%s", changed, err, restored)
			}
		})
	}
}

func TestSecondaryLibraryUsesOwningSteamClient(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local/share"))
	lib := filepath.Join(home, "SD Card", "SteamLibrary")
	root := game(t, lib, "Silver Pines")
	saved := filepath.Join(root, backup)
	if err := os.Mkdir(saved, 0700); err != nil {
		t.Fatal(err)
	}
	client := filepath.Join(home, ".local/share/Steam")
	unrelated := filepath.Join(home, "Steam/userdata/456/config/localconfig.vdf")
	put(t, unrelated, launchConfig)
	if _, err := applySteamLaunchOptions(root, saved); err == nil {
		t.Fatal("missing Steam client must not silently succeed")
	}
	put(t, filepath.Join(client, "steamapps/libraryfolders.vdf"),
		`"libraryfolders" { "1" { "path" "`+lib+`" } }`)
	cfg := filepath.Join(client, "userdata/123/config/localconfig.vdf")
	put(t, cfg, launchConfig)
	for _, want := range []int{1, 0} {
		if n, err := applySteamLaunchOptions(root, saved); err != nil || n != want {
			t.Fatalf("install: n=%d want=%d err=%v", n, want, err)
		}
	}
	data, err := os.ReadFile(cfg)
	if err != nil || strings.Count(string(data), wineOverrideEntry) != 1 {
		t.Fatalf("wrong override in primary userdata: %v", err)
	}
	if n, err := restoreSteamLaunchOptions(saved); err != nil || n != 1 {
		t.Fatalf("restore: n=%d err=%v", n, err)
	}
	for _, path := range []string{cfg, unrelated} {
		if data, err := os.ReadFile(path); err != nil || string(data) != launchConfig {
			t.Fatalf("unexpected config change: %s (%v)", path, err)
		}
	}
}

func TestSteamRollbackRetainsOwnershipOnCompensationFailure(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("XDG_DATA_HOME", base)
	root := game(t, base, "Silver Pines")
	saved := filepath.Join(root, backup)
	if err := os.Mkdir(saved, 0700); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(base, "userdata/1/config/localconfig.vdf")
	second := filepath.Join(base, "userdata/2/config/localconfig.vdf")
	put(t, first, launchConfig)
	put(t, second, launchConfig)
	writeErr, undoErr := errors.New("sync failed after rename"), errors.New("restore failed")
	write := func(path string, data []byte, mode os.FileMode) error {
		if path == first && string(data) == launchConfig {
			return undoErr
		}
		if err := atomicWriteRegularFile(path, data, mode); err != nil {
			return err
		}
		if path == second && string(data) != launchConfig {
			return writeErr
		}
		return nil
	}
	_, err := applySteamLaunchOptionsWithWriter(root, saved, write)
	if !errors.Is(err, writeErr) || !errors.Is(err, undoErr) || !errors.Is(err, keepStage) {
		t.Fatalf("missing install or compensation error: %v", err)
	}
	if data, err := os.ReadFile(second); err != nil || string(data) != launchConfig {
		t.Fatal("write that failed after rename was not rolled back")
	}
	if n, err := restoreSteamLaunchOptions(saved); err != nil || n != 1 {
		t.Fatalf("retry restore: n=%d err=%v", n, err)
	}
	if data, err := os.ReadFile(first); err != nil || string(data) != launchConfig {
		t.Fatal("original launch options not recovered")
	}
}

func TestConfigureSteamLaunchOptionsOnCopy(t *testing.T) {
	base := t.TempDir()
	root := game(t, base, "Silver Pines")
	backupDir := filepath.Join(root, backup)
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	vdfPath := filepath.Join(base, "userdata", "123456", "config", "localconfig.vdf")
	origVdf := `"UserLocalConfigStore"
{
	"Software"
	{
		"Valve"
		{
			"Steam"
			{
				"apps"
				{
					"2333000"
					{
						"LastPlayed"		"1700000000"
					}
				}
			}
		}
	}
}
`
	put(t, vdfPath, origVdf)
	n, err := applySteamLaunchOptions(root, backupDir)
	if err != nil || n != 1 {
		t.Fatalf("enable failed: n=%d err=%v", n, err)
	}
	afterEnable, err := os.ReadFile(vdfPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterEnable), `winhttp=n,b`) {
		t.Fatalf("expected WINEDLLOVERRIDES in localconfig.vdf, got:\n%s", string(afterEnable))
	}

	n, err = restoreSteamLaunchOptions(backupDir)
	if err != nil || n != 1 {
		t.Fatalf("restore failed: n=%d err=%v", n, err)
	}
	afterDisable, err := os.ReadFile(vdfPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterDisable) != origVdf {
		t.Fatalf("expected exact original localconfig.vdf after restore.\ngot:\n%s\nwant:\n%s", string(afterDisable), origVdf)
	}
}

func TestRestorePreservesPreExistingUserWineDllOverrides(t *testing.T) {
	base := t.TempDir()
	root := game(t, base, "Silver Pines")
	backupDir := filepath.Join(root, backup)
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	vdfPath := filepath.Join(base, "userdata", "123456", "config", "localconfig.vdf")
	preExisting := `"UserLocalConfigStore"
{
	"Software"
	{
		"Valve"
		{
			"Steam"
			{
				"apps"
				{
					"2333000"
					{
						"LaunchOptions"		"WINEDLLOVERRIDES=\"winhttp=n,b\" %command%"
					}
				}
			}
		}
	}
}
`
	put(t, vdfPath, preExisting)

	n, err := applySteamLaunchOptions(root, backupDir)
	if err != nil || n != 0 {
		t.Fatalf("expected no changes for pre-existing override, got n=%d err=%v", n, err)
	}
	n, err = restoreSteamLaunchOptions(backupDir)
	if err != nil || n != 0 {
		t.Fatalf("expected restore to leave pre-existing override untouched, got n=%d err=%v", n, err)
	}
	after, err := os.ReadFile(vdfPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != preExisting {
		t.Fatalf("pre-existing user WINEDLLOVERRIDES was altered!\ngot:\n%s\nwant:\n%s", string(after), preExisting)
	}
}

func TestRestoreRevertsMergedUserLaunchOptionsExact(t *testing.T) {
	base := t.TempDir()
	root := game(t, base, "Silver Pines")
	backupDir := filepath.Join(root, backup)
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	vdfPath := filepath.Join(base, "userdata", "123456", "config", "localconfig.vdf")
	origVdf := `"UserLocalConfigStore"
{
	"Software"
	{
		"Valve"
		{
			"Steam"
			{
				"apps"
				{
					"2333000"
					{
						"LaunchOptions"		"WINEDLLOVERRIDES=\"d3d11=n,b\" %command%"
					}
				}
			}
		}
	}
}
`
	put(t, vdfPath, origVdf)

	n, err := applySteamLaunchOptions(root, backupDir)
	if err != nil || n != 1 {
		t.Fatalf("apply failed: n=%d err=%v", n, err)
	}
	mid, _ := os.ReadFile(vdfPath)
	if !strings.Contains(string(mid), `winhttp=n,b;d3d11=n,b`) {
		t.Fatalf("expected merged override, got:\n%s", string(mid))
	}

	n, err = restoreSteamLaunchOptions(backupDir)
	if err != nil || n != 1 {
		t.Fatalf("restore failed: n=%d err=%v", n, err)
	}
	after, _ := os.ReadFile(vdfPath)
	if string(after) != origVdf {
		t.Fatalf("expected exact original LaunchOptions restored.\ngot:\n%s\nwant:\n%s", string(after), origVdf)
	}
}

func TestIncompleteSteamLaunchStateBlocksRestore(t *testing.T) {
	dir := t.TempDir()
	if err := saveBackup(t.TempDir(), dir, nil); err != nil {
		t.Fatal(err)
	}
	// Если установщик не менял параметры Steam, отчёта может не быть.
	if n, err := restoreSteamLaunchOptions(dir); err != nil || n != 0 {
		t.Fatalf("restore without state: n=%d err=%v", n, err)
	}

	path := filepath.Join(dir, steamLaunchStateFile)
	for _, fields := range []string{"", `,"entries":null`, `,"entries":[]`} {
		put(t, path, `{"app_id":"`+appID+`"`+fields+`}`)
		if err := checkBackup(dir, nil); err == nil {
			t.Errorf("backup accepted incomplete Steam state: %q", fields)
		}
		if n, err := restoreSteamLaunchOptions(dir); err == nil || n != 0 {
			t.Errorf("restore with incomplete Steam state %q: n=%d err=%v", fields, n, err)
		}
	}
}

func TestSteamLaunchOptionsErrorsAreNotSwallowed(t *testing.T) {
	base := t.TempDir()
	root := game(t, base, "Silver Pines")
	backupDir := filepath.Join(root, backup)
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(base, "userdata", "123456", "config")
	vdfPath := filepath.Join(cfgDir, "localconfig.vdf")
	put(t, vdfPath, `"UserLocalConfigStore"
{
	"Software"
	{
		"Valve"
		{
			"Steam"
			{
				"apps"
				{
					"2333000"
					{
						"LastPlayed"		"1"
					}
				}
			}
		}
	}
}
`)

	// Make config directory read-only so atomic temp creation fails on install
	if err := os.Chmod(cfgDir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfgDir, 0700) })

	if _, err := applySteamLaunchOptions(root, backupDir); err == nil {
		t.Fatal("expected error when localconfig.vdf directory is read-only during apply")
	}

	// Restore permissions, apply cleanly, then break permissions before restore
	if err := os.Chmod(cfgDir, 0700); err != nil {
		t.Fatal(err)
	}
	if n, err := applySteamLaunchOptions(root, backupDir); err != nil || n != 1 {
		t.Fatalf("apply failed: n=%d err=%v", n, err)
	}
	if err := os.Chmod(cfgDir, 0500); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreSteamLaunchOptions(backupDir); err == nil {
		t.Fatal("expected error when localconfig.vdf directory is read-only during restore")
	}
}

func TestSteamConfigFailureRollsBackCommittedFiles(t *testing.T) {
	base := t.TempDir()
	root := game(t, base, "Silver Pines")
	stage := t.TempDir()
	backupDir := filepath.Join(root, backup)
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(base, "userdata", "123456", "config")
	vdfPath := filepath.Join(cfgDir, "localconfig.vdf")
	origVdf := `"UserLocalConfigStore"
{
	"Software"
	{
		"Valve"
		{
			"Steam"
			{
				"apps"
				{
					"2333000"
					{
						"LastPlayed"		"1"
					}
				}
			}
		}
	}
}
`
	put(t, vdfPath, origVdf)

	var files []change
	for _, name := range []string{"first", "second"} {
		f := change{Path: name, Original: digest([]byte("original")), Patched: digest([]byte("dub")), OriginalBytes: 8, PatchedBytes: 3}
		put(t, filepath.Join(root, name), "original")
		put(t, filepath.Join(stage, name), "dub")
		files = append(files, f)
	}

	if err := commit(root, stage, files, files, false, func(int, string) {}); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	// Simulate read-only Steam config directory causing applySteamLaunchOptions to fail after commit.
	if err := os.Chmod(cfgDir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfgDir, 0700) })

	if _, err := applySteamLaunchOptions(root, backupDir); err == nil {
		t.Fatal("expected Steam config failure")
	}
	if err := rollbackCommitted(root, stage, files, false); err != nil {
		t.Fatalf("rollbackCommitted failed: %v", err)
	}
	for _, f := range files {
		if err := f.expect(root, false); err != nil {
			t.Fatalf("expected original file %s restored after rollback: %v", f.Path, err)
		}
		if err := f.expect(stage, true); err != nil {
			t.Fatalf("expected patched file %s returned to stage: %v", f.Path, err)
		}
	}
	gotVdf, err := os.ReadFile(vdfPath)
	if err != nil || string(gotVdf) != origVdf {
		t.Fatalf("expected localconfig.vdf unchanged after failure, err=%v", err)
	}
}
