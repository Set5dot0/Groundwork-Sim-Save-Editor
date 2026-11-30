//go:build !windows

package main

import "os"

func publishSaveCopy(source, destination string) error {
	return os.Link(source, destination)
}
