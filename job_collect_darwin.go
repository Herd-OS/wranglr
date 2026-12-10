package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func renameDeliveryStore(source, destination string) error {
	return unix.RenamexNp(source, destination, unix.RENAME_EXCL)
}

func renameManagedSibling(parent *os.File, source, destination string) error {
	return unix.RenameatxNp(int(parent.Fd()), source, int(parent.Fd()), destination, unix.RENAME_EXCL)
}
