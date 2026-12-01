package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

const usage = `Usage: wranglr [command]

Commands:
  (none)             Start a fresh Lead for the verified project.
  setup              Open an interactive setup or repair session.
  fork SESSION_ID    Fork a Lead with independent-work guidance.
  doctor             Check local prerequisites and verified project readiness.

Options:
  -h, --help  Show this help.
  --version   Show the development version.
`

const setupRequired = "Project setup is required. Run `wranglr setup`."

type cli struct {
	in       io.Reader
	out, err io.Writer
}

func (c cli) run(args []string) int {
	switch {
	case len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		fmt.Fprint(c.out, usage)
		return 0
	case len(args) == 1 && args[0] == "--version":
		fmt.Fprintln(c.out, "wranglr 0.0.0-dev")
		return 0
	case len(args) == 1 && args[0] == "doctor":
		return c.doctor()
	case len(args) == 1 && args[0] == "setup":
		return c.report(c.setup())
	case len(args) == 0:
		return c.report(c.lead(false, ""))
	case len(args) == 1 && args[0] == "fork":
		return c.report(c.lead(true, ""))
	case len(args) == 2 && args[0] == "fork" && args[1] != "" && !strings.HasPrefix(args[1], "-"):
		return c.report(c.lead(true, args[1]))
	case len(args) == 4 && args[0] == "setup-proof" && args[3] == "--owner-confirmed":
		return c.report(c.prove(args[1], args[2]))
	default:
		fmt.Fprintf(c.err, "wranglr: unsupported arguments %q\nRun wranglr --help for usage.\n", args)
		return 2
	}
}

func (c cli) report(err error) int {
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
	}
	return 0
}

func main() {
	os.Exit(cli{os.Stdin, os.Stdout, os.Stderr}.run(os.Args[1:]))
}
