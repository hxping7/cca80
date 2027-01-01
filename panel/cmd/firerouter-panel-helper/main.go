package main

import (
	"os"

	"firerouter-panel/internal/helper"
)

func main() {
	os.Exit(helper.Run(os.Args[1:]))
}
