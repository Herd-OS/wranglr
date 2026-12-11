//go:build !linux && !darwin

package main

import (
	"errors"
	"os"
)

func renameDeliveryStore(_, _ string) error {
	return errors.New("exclusive delivery repository promotion is unavailable on this platform")
}

func renameManagedSibling(parent *os.File, source, destination string) error {
	return errors.New("exclusive managed backup is unavailable on this platform")
}
