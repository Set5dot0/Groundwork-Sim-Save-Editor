package main

import "syscall"

// MoveFile fails if the destination already exists, even when another process
// creates the file just before this call.
func publishSaveCopy(source, destination string) error {
	from, err := syscall.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	return syscall.MoveFile(from, to)
}
