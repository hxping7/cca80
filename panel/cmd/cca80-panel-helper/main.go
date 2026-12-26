package main

import (
	"os"

	"cca80-panel/internal/helper"
)

func main() {
	os.Exit(helper.Run(os.Args[1:]))
}
