//go:build !linux

package main

import "os"

func composeTaskSocket(*os.Root, uint16, uint16) bool { return false }
