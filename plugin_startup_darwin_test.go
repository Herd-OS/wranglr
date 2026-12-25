package main

import (
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func pluginTerminal(t *testing.T, required bool) (*os.File, *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		if required {
			t.Fatalf("no pseudo-terminal: %v", err)
		}
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { master.Close() })
	fd := int(master.Fd())
	fixtureOK(unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0))
	fixtureOK(unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0))
	var name [128]byte
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0])))
	if errno != 0 {
		t.Fatalf("get pseudo-terminal name: %v", errno)
	}
	terminal := fixtureValue(os.OpenFile(unix.ByteSliceToString(name[:]), os.O_RDWR|unix.O_NOCTTY, 0))
	t.Cleanup(func() { terminal.Close() })
	return master, terminal
}
