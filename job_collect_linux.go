package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func renameDeliveryStore(source, destination string) error {
	return unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE)
}

func renameManagedSibling(parent *os.File, source, destination string) error {
	return unix.Renameat2(int(parent.Fd()), source, int(parent.Fd()), destination, unix.RENAME_NOREPLACE)
}
