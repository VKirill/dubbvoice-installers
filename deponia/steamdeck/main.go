package main

/*
#cgo pkg-config: gtk+-3.0
#include "ui.h"
#include <stdlib.h>
*/
import "C"

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"
)

func gui() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	packDir, err := packDirPath()
	if err != nil {
		return err
	}
	manifest, err := loadManifest(packDir)
	if err != nil {
		return err
	}
	var avatar []byte
	if b, err := os.ReadFile(filepath.Join(packDir, "voxy_avatar.png")); err == nil {
		avatar = b
	}

	cTitle := C.CString(manifest.GameTitle)
	defer C.free(unsafe.Pointer(cTitle))
	sub := fmt.Sprintf("Русская озвучка %s · %d реплик · %d роликов",
		manifest.Version, manifest.TotalDubbedClips, manifest.TotalVideos)
	cSub := C.CString(sub)
	defer C.free(unsafe.Pointer(cSub))

	var imgPtr unsafe.Pointer
	if len(avatar) > 0 {
		imgPtr = unsafe.Pointer(&avatar[0])
	}
	if C.launch(cTitle, cSub, imgPtr, C.size_t(len(avatar))) == 0 {
		return fmt.Errorf("откройте установщик в режиме рабочего стола SteamOS (или используйте CLI: --install /путь)")
	}

	appStr := fmt.Sprintf("%d", manifest.SteamAppId)
	for _, p := range detectGameDirs(appStr, manifest.FolderNames) {
		cp := C.CString(p)
		C.add_path(cp)
		C.free(unsafe.Pointer(cp))
	}

	for {
		id := C.choose_action()
		if id == 0 {
			return nil
		}
		p := C.selection()
		root := C.GoString(p)
		C.g_free(C.gpointer(unsafe.Pointer(p)))
		act := map[C.int]string{2: "verify", 3: "restore", 4: "install"}[id]
		runGUI(root, act)
	}
}

func runGUI(root, action string) {
	type event struct {
		percent int
		text    string
	}
	queue := make(chan event, 8)
	go func() {
		msg, err := applyAction(root, action, func(n int, s string) { queue <- event{n, s} })
		if err != nil {
			queue <- event{-1, err.Error()}
		} else {
			queue <- event{100, msg}
		}
	}()
	tick := time.NewTicker(35 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			C.update(0, nil)
		case e := <-queue:
			s := C.CString(e.text)
			if e.percent == -1 || e.percent == 100 {
				failed := 0
				if e.percent < 0 {
					failed = 1
				}
				C.finish(C.int(failed), s)
				C.free(unsafe.Pointer(s))
				return
			}
			C.update(C.int(e.percent), s)
			C.free(unsafe.Pointer(s))
		}
	}
}

func runCLI(args []string) error {
	if len(args) == 0 {
		return gui()
	}
	packDir, err := packDirPath()
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "--find" {
		m, err := loadManifest(packDir)
		if err != nil {
			return err
		}
		for _, p := range detectGameDirs(fmt.Sprintf("%d", m.SteamAppId), m.FolderNames) {
			fmt.Println(p)
		}
		return nil
	}
	if len(args) != 2 || (args[0] != "--verify" && args[0] != "--install" && args[0] != "--restore") {
		return fmt.Errorf("использование: deponia-ru [--find | --verify /путь | --install /путь | --restore /путь]")
	}
	res, err := applyAction(args[1], args[0][2:], func(n int, s string) {
		fmt.Printf("[%d%%] %s\n", n, s)
	})
	if err == nil {
		fmt.Println(res)
	}
	return err
}

func main() {
	if err := runCLI(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ОШИБКА:", err)
		os.Exit(1)
	}
}
