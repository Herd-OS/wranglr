package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDoctorTerminalRows(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("LC_ALL", "C.UTF-8")
	t.Setenv("NO_COLOR", "")
	fixtureOK(os.Unsetenv("NO_COLOR"))

	rows := []doctorRow{
		{label: "Git", detail: "available"},
		{label: "Codex", detail: "Install Codex.", failed: true},
		{label: "Skills", detail: "requires Codex", skipped: true},
	}
	render := func(out io.Writer) {
		t.Helper()
		var stderr bytes.Buffer
		if code := (cli{out: out, err: &stderr}).printDoctor(rows); code != 1 || stderr.String() != "Install Codex.\n" {
			t.Fatal(code, stderr.String())
		}
	}
	terminal := func() string {
		t.Helper()
		master := fixtureValue(os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0))
		defer master.Close()
		fixtureOK(unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0))
		n := fixtureValue(unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN))
		slave := fixtureValue(os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0))
		render(slave)
		fixtureOK(slave.Close())
		data, err := io.ReadAll(master)
		if err != nil && !errors.Is(err, unix.EIO) { // Linux returns EIO after the slave closes.
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	const plain = "PASS Git: available\nFAIL Codex: Install Codex.\nNot checked Skills: requires Codex\n"
	const color = "\x1b[32m✓\x1b[0m Git: available\n\x1b[31m✗\x1b[0m Codex: Install Codex.\nNot checked Skills: requires Codex\n"
	if got := terminal(); got != color {
		t.Fatalf("terminal rows %q", got)
	}
	var redirected bytes.Buffer
	render(&redirected)
	if redirected.String() != plain {
		t.Fatalf("redirected rows %q", redirected.String())
	}
	t.Setenv("LC_ALL", "C")
	if got := terminal(); got != plain {
		t.Fatalf("ASCII rows %q", got)
	}
	t.Setenv("LC_ALL", "C.UTF-8")
	t.Setenv("NO_COLOR", "1")
	if got := terminal(); got != plain {
		t.Fatalf("NO_COLOR rows %q", got)
	}
}
