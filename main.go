package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

const usage = `Usage: wranglr [command]

Commands:
  (none)             Start a fresh Lead for the verified project.
  plugin install     Install the matching Wranglr plugin in Codex.
  setup [--interactive] [--verbose]  Set up, upgrade, or repair the project.
  fork SESSION_ID    Fork a Lead by source Codex conversation UUID.
  doctor [--verbose] Check local prerequisites and verified project readiness.
  plan               Prepare, review, or seal a host planning checkout.
  job                Run, inspect, resume, or stop approved sandbox jobs.

Options:
  --verbose   Show setup or doctor diagnostics.
  -h, --help  Show this help.
  --version   Show the CLI version.
`

const setupRequired = "Project setup is required. Run `wranglr setup`."

var cliVersion = "wranglr 0.0.0-dev"

const forkUsage = "Usage: wranglr fork SESSION_ID\nSupply the UUID of the source Codex conversation.\n"

type cli struct {
	ciReads                    *ciReads
	verbose                    bool
	pluginHome                 pluginClient
	finalRemote                finalizationRemote
	liveDraft                  *publicationObservation
	in                         io.Reader
	out, err                   io.Writer
	setupAuthOwner             composeAuthOwner
	terminalSync               func(string) error
	terminalLedgerSync         func(string) error
	terminalVolumeClaimSync    func(string) error
	terminalBeforeVolumeCreate func(context.CancelFunc)
	terminalReviewAttached     func(string, context.CancelFunc)
	terminalReviewReceived     func(string, context.CancelFunc)
	terminalReviewSync         func(string) error
	terminalReviewerCaptured   func(string, context.CancelFunc)
	preDraftWriter             func(context.Context, string, string, string) (jobOutcome, error)

	terminalBeforeOriginSnapshot func(string)
}

func (c cli) run(args []string) int {
	// Managed recipe children inherit the selection. Guest entry points
	// must never initialize host state. Setup selects scratch after
	// discovering its target checkout.
	hostCommands := []string{"setup-proof", "setup-compose", "doctor", "fork"}
	if len(args) > 1 && args[0] == "doctor" && !slices.Equal(args[1:], []string{"--verbose"}) {
		fmt.Fprintln(c.err, "Usage: wranglr doctor [--verbose]")
		return 2
	}
	if len(args) == 0 || slices.Contains(hostCommands, args[0]) {
		// Bare startup selects and validates scratch without creating it.
		// Recipe readiness allocates it only after the Lead is enabled.
		restore, err := exportScratchForProject("", len(args) != 0)
		if err != nil {
			if len(args) > 0 && args[0] == "doctor" {
				return c.doctorScratchFailure(err)
			}
			return c.report(err)
		}
		defer restore()
	}
	switch {
	case len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		fmt.Fprint(c.out, usage)
		return 0
	case len(args) == 1 && args[0] == "--version":
		fmt.Fprintln(c.out, cliVersion)
		return 0
	case slices.Equal(args, []string{"plugin", "install"}):
		return c.report(c.pluginInstall())
	case len(args) > 0 && args[0] == "doctor":
		c.verbose = len(args) == 2
		return c.doctor()
	case len(args) > 0 && args[0] == "setup":
		interactive := false
		c.verbose = false
		for _, arg := range args[1:] {
			switch {
			case arg == "--interactive" && !interactive:
				interactive = true
			case arg == "--verbose" && !c.verbose:
				c.verbose = true
			default:
				fmt.Fprintln(c.err, "Usage: wranglr setup [--interactive] [--verbose]")
				return 2
			}
		}
		return c.report(c.setup(interactive))
	case len(args) == 0:
		return c.report(c.lead(""))
	case args[0] == "fork":
		if len(args) != 2 || !sessionPattern.MatchString(strings.ToLower(args[1])) {
			fmt.Fprint(c.err, forkUsage)
			return 2
		}
		return c.report(c.lead(args[1]))
	case (len(args) == 4 || len(args) == 6) && args[0] == "setup-proof" && args[3] == "--owner-confirmed":
		return c.report(c.prove(args[1], args[2], args[4:]))
	case args[0] == "setup-compose":
		return c.report(c.setupCompose(args[1:]))
	case len(args) == 3 && args[0] == composeRunner && args[1] == "guest":
		err := c.composeGuest(args[2])
		var failure composeOfflineFailure
		if errors.As(err, &failure) {
			return int(failure)
		}
		return c.report(err)
	case len(args) == 3 && args[0] == composeRunner && args[1] == "read-only-check":
		return c.report(composeReadOnlyCheck(args[2]))
	case len(args) == 5 && args[0] == composeRunner && args[1] == "review-view-check":
		return c.report(composeReviewViewCheck(args[2], args[3], args[4]))
	case len(args) == 2 && args[0] == composeRunner:
		return c.composeRecipeStatus((composeRecipe{cli: c}).managedCompose(args[1]))
	case args[0] == "plan":
		return c.plan(args[1:])
	case args[0] == "job":
		return c.job(args[1:])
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
	os.Exit(cli{in: os.Stdin, out: os.Stdout, err: os.Stderr}.run(os.Args[1:]))
}
