// The public discovery service does not need any Hub keys or client code.
package main

import (
	"fmt"
	"os"
	"x-net/internal/discovery"
)

func main() {
	if err := discovery.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
