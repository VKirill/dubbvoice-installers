package main

/*
#cgo pkg-config: gtk+-3.0
#include "ui.h"
*/
import "C"

import (
	"fmt"
	"os"
	"runtime"
	"time"
	"unsafe"
)

func gui() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	avatar, err := payload.ReadFile("payload/voxy_avatar.png")
	if err != nil {
		return err
	}
	if C.launch(unsafe.Pointer(&avatar[0]), C.size_t(len(avatar))) == 0 {
		return fmt.Errorf("Откройте установщик в режиме рабочего стола SteamOS.")
	}
	for _, path := range detect() {
		p := C.CString(path)
		C.add_path(p)
		C.free(unsafe.Pointer(p))
	}
	for {
		id := C.choose_action()
		if id == 0 {
			return nil
		}
		p := C.selection()
		root := C.GoString(p)
		C.g_free(C.gpointer(unsafe.Pointer(p)))
		runGUI(root, map[C.int]string{2: "verify", 3: "restore", 4: "install"}[id])
	}
}

func runGUI(root, action string) {
	type event struct {
		percent int
		text    string
	}
	queue := make(chan event, 4)
	go func() {
		message, err := apply(root, action, func(n int, s string) { queue <- event{n, s} })
		if err != nil {
			queue <- event{-1, err.Error()}
		} else {
			queue <- event{100, message}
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

func run(args []string) error {
	if len(args) == 0 {
		return gui()
	}
	if len(args) == 1 && args[0] == "--find" {
		for _, p := range detect() {
			fmt.Println(p)
		}
		return nil
	}
	if len(args) != 2 || (args[0] != "--verify" && args[0] != "--install" && args[0] != "--restore") {
		return fmt.Errorf("silver-pines-ru [--find | --verify /путь | --install /путь | --restore /путь]")
	}
	result, err := apply(args[1], args[0][2:], func(n int, s string) { fmt.Printf("%d%% %s\n", n, s) })
	if err == nil {
		fmt.Println(result)
	}
	return err
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
