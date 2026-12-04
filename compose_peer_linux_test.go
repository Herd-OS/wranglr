package main

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
)

func TestManagedComposePeerUsesTheConnectingProcessFileDescriptor(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		t.Skip("the local test sandbox disallows loopback listeners")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	conn, err := net.Dial("tcp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	other, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	source := uint16(conn.LocalAddr().(*net.TCPAddr).Port)
	target := uint16(listener.Addr().(*net.TCPAddr).Port)

	unrelated := exec.CommandContext(t.Context(), "/bin/sleep", "10")
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unrelated.Process.Kill(); _ = unrelated.Wait() })
	for _, tc := range []struct {
		pid      int
		expected bool
	}{{os.Getpid(), true}, {unrelated.Process.Pid, false}} {
		task, err := os.OpenRoot("/proc/" + strconv.Itoa(tc.pid))
		if err != nil {
			t.Fatal(err)
		}
		actual := composeTaskSocketFor(task, source, target, os.Getuid(), os.Getgid())
		task.Close()
		if actual != tc.expected {
			t.Fatalf("socket ownership for %d = %t, want %t", tc.pid, actual, tc.expected)
		}
	}
}
