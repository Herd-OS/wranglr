package main

import "golang.org/x/sys/unix"

func renameDeliveryStore(source, destination string) error {
	return unix.RenamexNp(source, destination, unix.RENAME_EXCL)
}
