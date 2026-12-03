//go:build !linux && !darwin

package main

import "errors"

func renameDeliveryStore(_, _ string) error {
	return errors.New("exclusive delivery repository promotion is unavailable on this platform")
}
