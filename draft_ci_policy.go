package main

import (
	"regexp"
	"strings"
)

// The reviewed digest pins the full job definitions including matrix expansion,
// needs, checkout inputs and step order. Keep these names local to this profile.
func checksGate(name string, workflow int64) ciGate {
	const (
		goSetup   = "Run actions/setup-go@44694675825211faa026b3c33043df3e48a5fa00"
		nodeSetup = "Run actions/setup-node@2028fbc5c25fe9cf00d9f06a71cc4710d4507903"
		npm       = "Run npm --prefix scripts/plugin-check ci --ignore-scripts --no-audit --no-fund"
		check     = `Run PATH="$PWD/scripts/plugin-check/node_modules/.bin:$PATH" ./scripts/check-cli`
	)
	g := ciGate{builtInChecks: true, Workflow: workflow, Path: checksPath, Digest: checksDigest, Pin: checkoutPin}
	parent := linuxGate
	if strings.HasPrefix(name, "macos-") {
		parent = macGate
	}
	switch name {
	case linuxGate, macGate:
		g.aggregate = true
		g.steps = []string{"Require both shards and identical plans"}
	case "linux-0", "macos-0":
		g.parent = parent
		g.steps = []string{goSetup, nodeSetup, npm, check + " --shard-0"}
	case "linux-1", "macos-1":
		g.parent = parent
		g.steps = []string{goSetup, `Run go run ./scripts/goshard -index 1 -plan-output "$GITHUB_OUTPUT"`}
	case "plugin-check":
		g.steps = []string{nodeSetup, npm, "Run npm --prefix scripts/plugin-check run check"}
	default:
		g.Direct = true
		g.steps = []string{goSetup, nodeSetup, "Run node --test --test-isolation=none scripts/release/*.test.mjs", npm, "Package candidate", "Verify candidate checksum and install", "Run actions/upload-artifact@ea165f8d65b6e75b540449e92b4886f43607fa02"}
	}
	g.Project = g.steps[len(g.steps)-1]
	if g.Direct {
		g.Project = "Verify candidate checksum and install"
	}
	return g
}

var ciJobKey = regexp.MustCompile(`^  ([a-zA-Z_][a-zA-Z0-9_-]*):$`)

// Accept a deliberately small, unambiguous block-style workflow subset for
// independent policies. Reject aliases, overrides and unsupported layouts.
// Each job uses its literal ID as its display name, checkout first, then run.
func independentSteps(data []byte, name string, g ciGate) []string {
	var lines []string
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimRight(line, " \r")
		if line == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if strings.ContainsAny(line, "\t\x00") {
			return nil
		}
		lines = append(lines, line)
	}
	if len(lines) > 0 && strings.HasPrefix(lines[0], "name: ") {
		lines = lines[1:]
	}
	if len(lines) < 2 || lines[0] != "on: pull_request" || lines[1] != "jobs:" {
		return nil
	}
	lines = lines[2:]
	seen := map[string]bool{}
	var selected []string
	for len(lines) > 0 {
		match := ciJobKey.FindStringSubmatch(lines[0])
		if match == nil || seen[match[1]] {
			return nil
		}
		seen[match[1]] = true
		end := 1
		for end < len(lines) && strings.HasPrefix(lines[end], "    ") {
			end++
		}
		job := lines[1:end]
		lines = lines[end:]
		if len(job) < 2 || !strings.HasPrefix(job[0], "    runs-on: ") || job[1] != "    steps:" {
			return nil
		}
		if match[1] != name {
			for _, line := range job[2:] {
				if strings.HasPrefix(line, "    name:") || strings.Contains(line, "<<:") {
					return nil
				}
			}
			continue
		}
		job = job[2:]
		if len(job) < 4 {
			return nil
		}
		pad := "    "
		if strings.HasPrefix(job[0], "      - ") {
			pad = "      "
		}
		if job[0] != pad+"- uses: actions/checkout@"+g.Pin || job[1] != pad+"  with:" {
			return nil
		}
		job = job[2:]
		persist, ref := false, false
		for len(job) > 0 && strings.HasPrefix(job[0], pad+"    ") {
			switch strings.TrimPrefix(job[0], pad+"    ") {
			case "persist-credentials: false":
				if persist {
					return nil
				}
				persist = true
			case "ref: ${{ github.event.pull_request.head.sha }}":
				if ref {
					return nil
				}
				ref = true
			default:
				return nil
			}
			job = job[1:]
		}
		if !persist || ref != g.Direct {
			return nil
		}
		matches := 0
		for _, line := range job {
			cmd, ok := strings.CutPrefix(line, pad+"- run: ")
			if !ok || cmd == "" || strings.ContainsAny(cmd, "|>#") {
				return nil
			}
			step := "Run " + cmd
			if step == g.Project {
				matches++
			}
			selected = append(selected, step)
		}
		if matches != 1 {
			return nil
		}
	}
	return selected
}
