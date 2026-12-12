// Command pundit is the binary herdr calls. Each action opens a popup, and the
// popup does the work. See docs/herdr.md.
package main

import (
	"fmt"
	"io"
	"os"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: pundit <version|popup|end>")
		return 2
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "pundit %s\n", version)
		return 0
	default:
		fmt.Fprintf(stderr, "pundit: %s isn't built yet\n", args[0])
		return 1
	}
}
