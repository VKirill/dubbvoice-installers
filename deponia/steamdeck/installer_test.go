package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func buildTestVis3(t *testing.T, path string, xorKey []byte, items [][]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var hdr [11]byte
	copy(hdr[:4], "VIS3")
	binary.BigEndian.PutUint32(hdr[4:8], uint32(len(items)))
	hdr[8] = 'H' ^ xorKey[0]
	hdr[9] = 'D' ^ xorKey[1]
	hdr[10] = 'R' ^ xorKey[2]
	_, _ = f.Write(hdr[:])

	var off uint32
	for _, it := range items {
		var rec [16]byte
		binary.BigEndian.PutUint32(rec[0:4], off)
		binary.BigEndian.PutUint32(rec[4:8], uint32(len(it)))
		binary.BigEndian.PutUint32(rec[8:12], uint32(len(it)))
		binary.BigEndian.PutUint32(rec[12:16], 0)
		for j := 0; j < 16; j++ {
			rec[j] ^= xorKey[j%len(xorKey)]
		}
		_, _ = f.Write(rec[:])
		off += uint32(len(it))
	}
	endMark := [3]byte{'E' ^ xorKey[0], 'N' ^ xorKey[1], 'D' ^ xorKey[2]}
	_, _ = f.Write(endMark[:])
	for _, it := range items {
		_, _ = f.Write(it)
	}
}

func TestVis3AndVcdiffInstallRestoreCycle(t *testing.T) {
	tmp := t.TempDir()
	gameDir := filepath.Join(tmp, "steamapps", "common", "Deponia")
	packDir := filepath.Join(tmp, "pack")
	if err := os.MkdirAll(filepath.Join(packDir, "videos"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(gameDir, "videos"), 0755); err != nil {
		t.Fatal(err)
	}

	xorKey := []byte("4c6a81b41023b4c6")
	origClip0 := append([]byte("OggS"), []byte("ORIGINAL_EN_CLIP_ZERO_DATA_123456")...)
	origClip1 := append([]byte("OggS"), []byte("ORIGINAL_EN_KEEP_UNTOUCHED_7890")...)
	dataVis := filepath.Join(gameDir, "data.vis")
	buildTestVis3(t, dataVis, xorKey, [][]byte{origClip0, origClip1})

	// Build a fake video file + real xdelta3 VCDIFF patch (if xdelta3 is installed)
	origVid := filepath.Join(gameDir, "videos", "video.vv003")
	origVidBytes := make([]byte, 64*1024)
	for i := range origVidBytes {
		origVidBytes[i] = byte((i * 31) & 0xFF)
	}
	if err := os.WriteFile(origVid, origVidBytes, 0644); err != nil {
		t.Fatal(err)
	}
	patchedVidBytes := append([]byte(nil), origVidBytes...)
	copy(patchedVidBytes[4096:], []byte("RUSSIAN_BARD_SONG_STREAM_REPLACED_HERE_0123456789"))
	patchedVidTmp := filepath.Join(tmp, "video_patched.vv003")
	if err := os.WriteFile(patchedVidTmp, patchedVidBytes, 0644); err != nil {
		t.Fatal(err)
	}

	origDataSha, _ := sha256File(dataVis)
	origVidSha, _ := sha256File(origVid)
	patchedVidSha := fmt.Sprintf("%x", sha256.Sum256(patchedVidBytes))

	var videoDeltas []videoDeltaSpec
	origMap := map[string]string{"data.vis": origDataSha}

	if _, err := exec.LookPath("xdelta3"); err == nil {
		deltaPath := filepath.Join(packDir, "videos", "video.vv003.vcdiff")
		cmd := exec.Command("xdelta3", "-e", "-S", "none", "-s", origVid, patchedVidTmp, deltaPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("xdelta3 failed: %v %s", err, string(out))
		}
		dSha, _ := sha256File(deltaPath)
		videoDeltas = append(videoDeltas, videoDeltaSpec{
			RelPath:        "videos/video.vv003",
			DeltaFile:      "videos/video.vv003.vcdiff",
			DeltaSha256:    dSha,
			OriginalBytes:  int64(len(origVidBytes)),
			OriginalSha256: origVidSha,
			PatchedBytes:   int64(len(patchedVidBytes)),
			PatchedSha256:  patchedVidSha,
		})
		origMap["videos/video.vv003"] = origVidSha
	}

	// Build dubbed clip pack
	ruClip0 := append([]byte("OggS"), []byte("RUSSIAN_DUBBVOICE_CLIP_0_VERIFIED_AUDIO_BYTES")...)
	ruClip0Sha := fmt.Sprintf("%x", sha256.Sum256(ruClip0))
	packBin := filepath.Join(packDir, "deponia_rudub_pack.bin")
	if err := os.WriteFile(packBin, ruClip0, 0644); err != nil {
		t.Fatal(err)
	}
	entries := map[string][]packSlotEntry{
		"data.vis": {{EntryIdx: 0, Offset: 0, Size: len(ruClip0), Sha256: ruClip0Sha}},
	}
	eb, _ := json.Marshal(entries)
	_ = os.WriteFile(filepath.Join(packDir, "deponia_rudub_entries.json"), eb, 0644)

	base := originalsBaseline{BuildId: "25203957", Archives: origMap}
	ob, _ := json.Marshal(base)
	_ = os.WriteFile(filepath.Join(packDir, "originals.json"), ob, 0644)

	man := dubPackManifest{
		GameTitle:        "Deponia",
		Slug:             "deponia",
		Version:          "1.0",
		SteamAppId:       214340,
		SteamBuildId:     "25203957",
		PackFile:         "deponia_rudub_pack.bin",
		IndexFile:        "deponia_rudub_entries.json",
		Vis3XorKeys:      []string{"4c6a81b41023b4c6"},
		TotalDubbedClips: 1,
		TotalArchives:    1,
		TotalVideos:      len(videoDeltas),
		VideoDeltas:      videoDeltas,
	}
	mb, _ := json.Marshal(man)
	_ = os.WriteFile(filepath.Join(packDir, "installer_manifest.json"), mb, 0644)

	t.Setenv("DUBBVOICE_PACK_DIR", packDir)
	noop := func(int, string) {}

	// 1. Verify clean
	msg, err := applyAction(gameDir, "verify", noop)
	if err != nil {
		t.Fatalf("verify clean failed: %v", err)
	}
	t.Log("verify clean:", msg)

	// 2. Install
	msg, err = applyAction(gameDir, "install", noop)
	if err != nil {
		t.Fatalf("install failed: %v", err)
	}
	t.Log("install:", msg)

	// Verify slot 0 replaced and slot 1 preserved
	if err := verifyVis3Readback(dataVis, [][]byte{xorKey}, entries["data.vis"][0]); err != nil {
		t.Fatalf("slot 0 readback failed: %v", err)
	}
	if len(videoDeltas) > 0 {
		gotVidSha, _ := sha256File(origVid)
		if gotVidSha != patchedVidSha {
			t.Fatalf("video patched sha mismatch: %s != %s", gotVidSha, patchedVidSha)
		}
	}

	// 3. Reinstall idempotent
	if _, err := applyAction(gameDir, "install", noop); err != nil {
		t.Fatalf("reinstall failed: %v", err)
	}

	// 4. Restore byte-for-byte
	msg, err = applyAction(gameDir, "restore", noop)
	if err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	t.Log("restore:", msg)

	afterDataSha, _ := sha256File(dataVis)
	if afterDataSha != origDataSha {
		t.Fatalf("data.vis not restored byte-for-byte")
	}
	if len(videoDeltas) > 0 {
		afterVidSha, _ := sha256File(origVid)
		if afterVidSha != origVidSha {
			t.Fatalf("video not restored byte-for-byte")
		}
	}
	if _, err := os.Stat(filepath.Join(gameDir, backupDirName)); !os.IsNotExist(err) {
		t.Fatalf("_RuDubBackup was not removed on restore")
	}
}

func TestMatchesRunningGame(t *testing.T) {
	hints := []string{"Deponia.exe", "deponia.exe", "Deponia"}
	cases := []struct {
		name    string
		cmdline string
		want    bool
	}{
		{"installer_binary_itself", "./deponia-ru\x00--install\x00/tmp/Deponia\x00", false},
		{"python_qa_script", "python3\x00ovh_qa_steamdeck.py\x00Deponia_RuDub.tar.gz\x00", false},
		{"native_linux_game", "/home/deck/.local/share/Steam/steamapps/common/Deponia/Deponia\x00", true},
		{"proton_windows_exe", "/home/deck/.steam/proton/wine64-preloader\x00Z:\\games\\Deponia\\Deponia.exe\x00", true},
		{"direct_exe", "Deponia.exe\x00", true},
	}
	for _, tc := range cases {
		if _, got := matchesRunningGame([]byte(tc.cmdline), hints); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
