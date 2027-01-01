package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveContentRoot(t *testing.T) {
	base := t.TempDir()
	// 1. Direct Windows/Steam Deck layout
	winDir := filepath.Join(base, "HadesWin")
	voWin := filepath.Join(winDir, "Content", "Audio", "FMOD", "Build", "Desktop", "VO.fsb")
	if err := os.MkdirAll(filepath.Dir(voWin), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(voWin, []byte("test"), 0644); err != nil {
		t.Fatal(err)
	}
	if got, ok := resolveContentRoot(winDir); !ok || got != winDir {
		t.Fatalf("win layout: got %q ok=%v, want %q", got, ok, winDir)
	}

	// 2. macOS Game.macOS.app layout
	macDir := filepath.Join(base, "HadesMac")
	resDir := filepath.Join(macDir, "Game.macOS.app", "Contents", "Resources")
	voMac := filepath.Join(resDir, "Content", "Audio", "FMOD", "Build", "Desktop", "VO.fsb")
	if err := os.MkdirAll(filepath.Dir(voMac), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(voMac, []byte("test"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, pick := range []string{macDir, filepath.Join(macDir, "Game.macOS.app"), resDir} {
		if got, ok := resolveContentRoot(pick); !ok || got != resDir {
			t.Fatalf("mac layout (%s): got %q ok=%v, want %q", pick, got, ok, resDir)
		}
	}
}
