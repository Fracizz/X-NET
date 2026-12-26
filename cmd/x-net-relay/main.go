package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"x-net/internal/meshrelay"
)

func main() {
	if err := meshrelay.Run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
