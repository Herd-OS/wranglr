package main

import (
	"fmt"
	"io"
	"os"
)

const usage = `Usage: wranglr [option]

Options:
  -h, --help  Show this help.
  --version   Show the development version.
`

func run(args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0, len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		fmt.Fprint(stdout, usage)
		return 0
	case len(args) == 1 && args[0] == "--version":
		fmt.Fprintln(stdout, "wranglr 0.0.0-dev")
		return 0
	default:
		fmt.Fprintf(stderr, "wranglr: unsupported arguments %q\nRun wranglr --help for usage.\n", args)
		return 2
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
