package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "Использование: dub-core [find | verify /путь | install /путь | restore /путь]")
		os.Exit(2)
	}
	action := strings.TrimPrefix(os.Args[1], "--")
	if action == "find" {
		dirs := detectGameDirs()
		if len(dirs) > 0 {
			fmt.Println(dirs[0])
		}
		return
	}
	if len(os.Args) != 3 || (action != "verify" && action != "install" && action != "restore") {
		fmt.Println("Использование: dub-core [find | verify /путь | install /путь | restore /путь]")
		os.Exit(2)
	}
	res, err := applyAction(os.Args[2], action, func(pct int, msg string) {
		fmt.Printf("%d\t%s\n", pct, msg)
	})
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Printf("100\t%s\n", res)
}
